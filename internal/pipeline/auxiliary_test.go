package pipeline_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
	"github.com/yv1ing/SafeAgent/internal/llm/provider"
	"github.com/yv1ing/SafeAgent/internal/pipeline"
	"github.com/yv1ing/SafeAgent/internal/platform/secure"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/testkit"
)

func agentHeader() http.Header {
	return http.Header{"Authorization": {"Bearer agent-key"}}
}

func TestCountTokensUsesTheNativeEndpoint(t *testing.T) {
	rig := newRigFor(t, string(model.Responses), func(testkit.Received) testkit.Reply {
		return testkit.Reply{Body: `{"input_tokens":42}`}
	})
	count, estimated, failure := rig.pipeline.CountTokens(context.Background(), pipeline.Request{
		Kind: model.Chat, Header: agentHeader(), Body: []byte(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`),
	})
	if failure != nil || estimated || count != 42 {
		t.Fatalf("count=%d estimated=%v failure=%+v", count, estimated, failure)
	}
	requests := rig.upstream.Requests()
	if len(requests) != 1 || requests[0].Path != "/responses/input_tokens" {
		t.Fatalf("requests = %+v", requests)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(requests[0].Body), &sent); err != nil {
		t.Fatalf("request body = %s: %v", requests[0].Body, err)
	}
	if sent["model"] != "gpt-5-upstream" || requests[0].Header.Get("Authorization") != "Bearer sk-upstream" {
		t.Fatalf("upstream request = %+v body=%s", requests[0].Header, requests[0].Body)
	}
	if len(rig.store.Calls) != 1 {
		t.Fatalf("calls = %d", len(rig.store.Calls))
	}
	call := rig.store.Calls[0]
	if call.Operation != classify.CountTokens || call.State != "completed" || call.Outcome != classify.OutcomeOK || call.ResponseContent == "" {
		t.Fatalf("call = %+v", call)
	}
}

func TestCountTokensFallsBackLocallyWithoutANativeEndpoint(t *testing.T) {
	rig := newRig(t, func(testkit.Received) testkit.Reply {
		return testkit.Reply{Status: http.StatusInternalServerError}
	})
	body := []byte(`{"model":"gpt-5","messages":[{"role":"user","content":"hello"}]}`)
	count, estimated, failure := rig.pipeline.CountTokens(context.Background(), pipeline.Request{Kind: model.Chat, Header: agentHeader(), Body: body})
	if failure != nil || !estimated || count <= 0 {
		t.Fatalf("count=%d estimated=%v failure=%+v", count, estimated, failure)
	}
	if len(rig.upstream.Requests()) != 0 || len(rig.store.Calls) != 1 || rig.store.Calls[0].Operation != classify.CountTokens {
		t.Fatalf("requests=%d calls=%+v", len(rig.upstream.Requests()), rig.store.Calls)
	}
}

func TestCountTokensFallsBackAfterATransientFailure(t *testing.T) {
	rig := newRigFor(t, string(model.Responses), func(testkit.Received) testkit.Reply {
		return testkit.Reply{Status: http.StatusInternalServerError}
	})
	count, estimated, failure := rig.pipeline.CountTokens(context.Background(), pipeline.Request{
		Kind: model.Chat, Header: agentHeader(), Body: []byte(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`),
	})
	if failure != nil || !estimated || count <= 0 {
		t.Fatalf("count=%d estimated=%v failure=%+v", count, estimated, failure)
	}
	if calls := len(rig.upstream.Requests()); calls != 1 {
		t.Fatalf("upstream calls = %d", calls)
	}
	if health := rig.selector.Health("channel_1", "model_1", string(model.Responses)); health.Failures != 1 || health.State != "closed" {
		t.Fatalf("breaker health = %+v", health)
	}
	if len(rig.store.Calls) != 1 || rig.store.Calls[0].State != "completed" || rig.store.Calls[0].Outcome != classify.OutcomeOK {
		t.Fatalf("call = %+v", rig.store.Calls)
	}
}

func TestCountTokensRetriesRateLimitedKeysAndDoesNotRetryRejections(t *testing.T) {
	sealed, err := secure.SealContext([]byte(testkit.InstanceSecret), []byte("sk-second"), []byte("channel-key:ck_2"))
	if err != nil {
		t.Fatal(err)
	}
	newRigWithKey := func(status int, success bool) *rig {
		rig := newRigFor(t, string(model.Responses), func(received testkit.Received) testkit.Reply {
			if !success || received.Header.Get("Authorization") == "Bearer sk-upstream" {
				return testkit.Reply{Status: status, Body: `{"error":{"message":"upstream rejection"}}`}
			}
			return testkit.Reply{Body: `{"input_tokens":7}`}
		})
		rig.store.Secrets = append(rig.store.Secrets, entity.ChannelKey{ID: "ck_2", ChannelID: "channel_1", Secret: sealed, Enabled: true})
		return rig
	}
	body := []byte(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`)

	rateLimited := newRigWithKey(http.StatusTooManyRequests, true)
	count, estimated, failure := rateLimited.pipeline.CountTokens(context.Background(), pipeline.Request{Kind: model.Chat, Header: agentHeader(), Body: body})
	if failure != nil || estimated || count != 7 {
		t.Fatalf("rotated count=%d estimated=%v failure=%+v", count, estimated, failure)
	}
	requests := rateLimited.upstream.Requests()
	if len(requests) != 2 || requests[0].Header.Get("Authorization") != "Bearer sk-upstream" || requests[1].Header.Get("Authorization") != "Bearer sk-second" {
		t.Fatalf("rotation requests = %+v", requests)
	}
	if health := rateLimited.selector.Health("channel_1", "model_1", string(model.Responses)); health.Failures != 0 {
		t.Fatalf("a rate-limited key must not fail the backend breaker: %+v", health)
	}

	rejected := newRigWithKey(http.StatusBadRequest, true)
	count, estimated, failure = rejected.pipeline.CountTokens(context.Background(), pipeline.Request{Kind: model.Chat, Header: agentHeader(), Body: body})
	if failure != nil || !estimated || count <= 0 {
		t.Fatalf("rejected count=%d estimated=%v failure=%+v", count, estimated, failure)
	}
	if calls := len(rejected.upstream.Requests()); calls != 1 {
		t.Fatalf("a rejected request was retried across keys: %d calls", calls)
	}
}

func TestCountTokensCancellationIsNotSwallowed(t *testing.T) {
	rig := newRigFor(t, string(model.Responses), func(testkit.Received) testkit.Reply {
		return testkit.Reply{Body: `{"input_tokens":42}`}
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, failure := rig.pipeline.CountTokens(ctx, pipeline.Request{
		Kind: model.Chat, Header: agentHeader(), Body: []byte(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`),
	})
	if failure == nil || failure.Class != model.ClassCancelled {
		t.Fatalf("cancelled count failure = %+v", failure)
	}
	if len(rig.upstream.Requests()) != 0 {
		t.Fatal("a cancelled count called the upstream")
	}
	if len(rig.store.Calls) != 1 || rig.store.Calls[0].State != "cancelled" {
		t.Fatalf("calls = %+v", rig.store.Calls)
	}
}

func TestCountTokensValidationAndAuditRecording(t *testing.T) {
	rig := newRig(t, func(testkit.Received) testkit.Reply { return testkit.Reply{Body: `{}`} })
	cases := []struct {
		name  string
		input pipeline.Request
		code  string
		state int
	}{
		{"malformed body", pipeline.Request{Kind: model.Chat, Header: agentHeader(), Body: []byte(`{`)}, "invalid_request", http.StatusBadRequest},
		{"missing model", pipeline.Request{Kind: model.Gemini, Header: agentHeader(), Body: []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)}, "model_required", http.StatusBadRequest},
		{"unsupported format", pipeline.Request{Kind: model.Format("unknown"), Header: agentHeader(), Body: []byte(`{}`)}, "unsupported_format", http.StatusInternalServerError},
	}
	for _, test := range cases {
		_, _, failure := rig.pipeline.CountTokens(context.Background(), test.input)
		if failure == nil || failure.Code != test.code || (test.state != 0 && failure.Status != test.state) {
			t.Fatalf("%s: failure = %+v", test.name, failure)
		}
	}
	if len(rig.store.Calls) != 0 || len(rig.upstream.Requests()) != 0 {
		t.Fatalf("rejected requests were recorded or forwarded: calls=%d requests=%d", len(rig.store.Calls), len(rig.upstream.Requests()))
	}
}

func TestPassthroughForwardsAndRedactsAuxiliaryRequests(t *testing.T) {
	rig := newRig(t, func(testkit.Received) testkit.Reply {
		return testkit.Reply{Body: `{"data":[{"embedding":[0.1,0.2]}],"model":"gpt-5-upstream"}`}
	})
	rig.store.Models[0].Kind = entity.ModelEmbedding
	payload, failure := rig.pipeline.Passthrough(context.Background(), pipeline.Request{
		Kind: model.Chat, Header: agentHeader(), Body: []byte(`{"model":"gpt-5","input":"mail me@example.com"}`),
	}, provider.AuxiliaryEmbeddings)
	if failure != nil || !strings.Contains(string(payload), `"embedding":[0.1,0.2]`) {
		t.Fatalf("payload=%s failure=%+v", payload, failure)
	}
	requests := rig.upstream.Requests()
	if len(requests) != 1 || requests[0].Path != "/embeddings" {
		t.Fatalf("requests = %+v", requests)
	}
	if strings.Contains(requests[0].Body, "me@example.com") || !strings.Contains(requests[0].Body, "[EMAIL_") {
		t.Fatalf("upstream request was not redacted: %s", requests[0].Body)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(requests[0].Body), &sent); err != nil {
		t.Fatalf("upstream body = %s: %v", requests[0].Body, err)
	}
	if sent["model"] != "gpt-5-upstream" {
		t.Fatalf("upstream model = %v", sent["model"])
	}
	if len(rig.store.Calls) != 1 {
		t.Fatalf("calls = %d", len(rig.store.Calls))
	}
	call := rig.store.Calls[0]
	if call.Operation != classify.Embeddings || call.State != "completed" || call.Outcome != classify.OutcomeOK || call.RedactionValues == 0 || call.ResponseContent == "" {
		t.Fatalf("call = %+v", call)
	}
	if report := ledger.VerifyChain(rig.store.EventsOfInstance(call.AgentInstanceID)); report.Status != ledger.StatusVerified {
		t.Fatalf("instance chain = %+v", report)
	}
	for _, task := range rig.store.Tasks {
		if task.ID == call.TaskID && task.Kind != "auxiliary" {
			t.Fatalf("auxiliary task kind = %q", task.Kind)
		}
	}
}

func TestPassthroughModerationRoute(t *testing.T) {
	rig := newRig(t, func(testkit.Received) testkit.Reply {
		return testkit.Reply{Body: `{"results":[{"flagged":false}]}`}
	})
	rig.store.Models[0].Kind = entity.ModelModeration
	payload, failure := rig.pipeline.Passthrough(context.Background(), pipeline.Request{
		Kind: model.Chat, Operation: classify.Moderations, Header: agentHeader(), Body: []byte(`{"model":"gpt-5","input":"hello"}`),
	}, provider.AuxiliaryModerations)
	if failure != nil || !strings.Contains(string(payload), `"flagged":false`) {
		t.Fatalf("payload=%s failure=%+v", payload, failure)
	}
	if requests := rig.upstream.Requests(); len(requests) != 1 || requests[0].Path != "/moderations" {
		t.Fatalf("requests = %+v", requests)
	}
	if len(rig.store.Calls) != 1 || rig.store.Calls[0].Operation != classify.Moderations {
		t.Fatalf("calls = %+v", rig.store.Calls)
	}
}

func TestPassthroughRetriesAStaleConnection(t *testing.T) {
	var requests int
	rig := newRig(t, func(testkit.Received) testkit.Reply {
		requests++
		if requests == 1 {
			return testkit.Reply{Close: true}
		}
		return testkit.Reply{Body: `{"data":[]}`}
	})
	rig.store.Models[0].Kind = entity.ModelEmbedding
	if _, failure := rig.pipeline.Passthrough(context.Background(), pipeline.Request{
		Kind: model.Chat, Header: agentHeader(), Body: []byte(`{"model":"gpt-5","input":"hello"}`),
	}, provider.AuxiliaryEmbeddings); failure != nil {
		t.Fatal(failure)
	}
	if len(rig.upstream.Requests()) != 2 {
		t.Fatalf("stale connection was not retried once: %d requests", len(rig.upstream.Requests()))
	}
	if len(rig.store.Calls) != 1 {
		t.Fatalf("calls = %d", len(rig.store.Calls))
	}
	rows := rig.store.AttemptRows[rig.store.Calls[0].ID]
	if len(rows) != 2 || rows[1].Result != "failed" || rows[1].ErrorCode != "upstream_unreachable" || rows[2].Result != "succeeded" {
		t.Fatalf("retry attempts = %+v", rows)
	}
}

func TestPassthroughCancellationAndRefusals(t *testing.T) {
	t.Run("cancelled during forwarding", func(t *testing.T) {
		started := make(chan struct{})
		var once sync.Once
		rig := newRig(t, func(testkit.Received) testkit.Reply {
			once.Do(func() { close(started) })
			time.Sleep(200 * time.Millisecond)
			return testkit.Reply{Body: `{"data":[]}`}
		})
		rig.store.Models[0].Kind = entity.ModelEmbedding
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			<-started
			cancel()
		}()
		_, failure := rig.pipeline.Passthrough(ctx, pipeline.Request{
			Kind: model.Chat, Header: agentHeader(), Body: []byte(`{"model":"gpt-5","input":"hello"}`),
		}, provider.AuxiliaryEmbeddings)
		if failure == nil || failure.Class != model.ClassCancelled {
			t.Fatalf("cancelled passthrough failure = %+v", failure)
		}
		if len(rig.store.Calls) != 1 || rig.store.Calls[0].State != "cancelled" || rig.store.Calls[0].Outcome != classify.OutcomeCancelled {
			t.Fatalf("cancelled call = %+v", rig.store.Calls)
		}
	})

	t.Run("invalid request and model kind", func(t *testing.T) {
		rig := newRig(t, func(testkit.Received) testkit.Reply { return testkit.Reply{Body: `{}`} })
		cases := []struct {
			name   string
			body   string
			code   string
			status int
		}{
			{"malformed", `{`, "invalid_request", http.StatusBadRequest},
			{"missing model", `{"input":"hello"}`, "model_required", http.StatusBadRequest},
		}
		for _, test := range cases {
			_, failure := rig.pipeline.Passthrough(context.Background(), pipeline.Request{
				Kind: model.Chat, Header: agentHeader(), Body: []byte(test.body),
			}, provider.AuxiliaryEmbeddings)
			if failure == nil || failure.Code != test.code || failure.Status != test.status {
				t.Fatalf("%s: failure = %+v", test.name, failure)
			}
		}

		_, failure := rig.pipeline.Passthrough(context.Background(), pipeline.Request{
			Kind: model.Chat, Header: agentHeader(), Body: []byte(`{"model":"gpt-5","input":"hello"}`),
		}, provider.AuxiliaryEmbeddings)
		if failure == nil || failure.Code != "model_kind_mismatch" || failure.Status != http.StatusUnprocessableEntity {
			t.Fatalf("generation model accepted for embeddings: %+v", failure)
		}
		if len(rig.store.Calls) != 1 || rig.store.Calls[0].Outcome != classify.OutcomeUnsupported {
			t.Fatalf("kind mismatch call = %+v", rig.store.Calls)
		}
	})
}

func TestCountTokensParsesEveryNativeShapeAndRejectsInvalidCounts(t *testing.T) {
	for _, field := range []string{"input_tokens", "totalTokens", "total_tokens", "count", "prompt_tokens"} {
		rig := newRigFor(t, string(model.Responses), func(testkit.Received) testkit.Reply {
			return testkit.Reply{Body: `{"` + field + `":12}`}
		})
		count, estimated, failure := rig.pipeline.CountTokens(context.Background(), pipeline.Request{
			Kind: model.Chat, Header: agentHeader(), Body: []byte(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`),
		})
		if failure != nil || estimated || count != 12 {
			t.Fatalf("%s: count=%d estimated=%v failure=%+v", field, count, estimated, failure)
		}
	}
	for _, response := range []string{`{"input_tokens":-1}`, `{"unexpected":1}`, `not-json`} {
		rig := newRigFor(t, string(model.Responses), func(testkit.Received) testkit.Reply {
			return testkit.Reply{Body: response}
		})
		count, estimated, failure := rig.pipeline.CountTokens(context.Background(), pipeline.Request{
			Kind: model.Chat, Header: agentHeader(), Body: []byte(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`),
		})
		if failure != nil || !estimated || count <= 0 {
			t.Fatalf("%s: count=%d estimated=%v failure=%+v", response, count, estimated, failure)
		}
		rows := rig.store.AttemptRows[rig.store.Calls[0].ID]
		if len(rows) != 1 || rows[1].ErrorCode != "invalid_count_response" {
			t.Fatalf("%s: attempts = %+v", response, rows)
		}
	}
}
