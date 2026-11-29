package pipeline_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/llm/provider"
	"github.com/yv1ing/SafeAgent/internal/pipeline"
	"github.com/yv1ing/SafeAgent/internal/platform/limit"
	"github.com/yv1ing/SafeAgent/internal/platform/routing"
	"github.com/yv1ing/SafeAgent/internal/testkit"
	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

type rig struct {
	store    *testkit.Memory
	upstream *testkit.Upstream
	pipeline *pipeline.Pipeline
	selector *routing.Selector
	breakers *routing.Breakers
	limiter  *limit.Limiter
	format   string
}

func newRig(t *testing.T, script func(testkit.Received) testkit.Reply) *rig {
	return newRigFor(t, "openai_chat", script)
}

func newRigFor(t *testing.T, upstreamFormat string, script func(testkit.Received) testkit.Reply) *rig {
	return newRigSettings(t, upstreamFormat, script, pipeline.Settings{MaxRequestBytes: 8 << 20, MaxResponseBytes: 32 << 20, MaxStreamBytes: 64 << 20, StreamIdle: 5 * time.Second})
}

func newRigSettings(t *testing.T, upstreamFormat string, script func(testkit.Received) testkit.Reply, settings pipeline.Settings) *rig {
	upstream := testkit.NewUpstream(t, script)
	store := testkit.NewMemory(upstream.URL, upstreamFormat)
	store.Registry = testkit.ProviderRegistryWithTransport(upstreamFormat, upstream.URL, provider.TransportAuto)
	store.UseProvider(store.Registry)
	breakers := routing.NewBreakers(nil)
	selector := routing.NewSelector(breakers, routing.NewKeyPool(nil), routing.NewSticky(nil), 3)
	limiter := limit.New(nil)
	var sequence int
	var mu sync.Mutex
	service := pipeline.New(store, []byte(testkit.InstanceSecret), pipeline.Options{
		Settings: settings, Providers: store.Registry, Selector: selector, Limiter: limiter,
		IDs: func() string {
			mu.Lock()
			defer mu.Unlock()
			sequence++
			return "call" + string(rune('a'+sequence))
		},
	})
	return &rig{store: store, upstream: upstream, pipeline: service, selector: selector, breakers: breakers, limiter: limiter, format: upstreamFormat}
}

type recorder struct{ *httptest.ResponseRecorder }

func (recorder) Flush() {}

func (rig *rig) chat(body string) *recorder {
	writer := &recorder{httptest.NewRecorder()}
	rig.pipeline.Serve(context.Background(), pipeline.Request{
		Kind: "openai_chat", Header: http.Header{"Authorization": {"Bearer agent-key"}}, Body: []byte(body),
	}, writer)
	return writer
}

func echoEmail(received testkit.Received) testkit.Reply {
	placeholder := "[EMAIL_" + testkit.Between(received.Body, "[EMAIL_", "]") + "]"
	half := len(placeholder) / 2
	return testkit.Reply{Frames: testkit.ChatText("hi "+placeholder[:half], placeholder[half:])}
}

const mailRequest = `{"model":"gpt-5","messages":[{"role":"user","content":"mail me@example.com"}]}`

func TestPipelineRecordsOneTrajectoryAndRestoresRedaction(t *testing.T) {
	rig := newRig(t, echoEmail)
	response := rig.chat(mailRequest)
	if response.Code != 200 {
		t.Fatalf("status %d: %s", response.Code, response.Body)
	}
	if sent := rig.upstream.Requests()[0].Body; !strings.Contains(sent, "[EMAIL_") || strings.Contains(sent, "me@example.com") {
		t.Fatalf("upstream saw %s", sent)
	}
	if !strings.Contains(response.Body.String(), "me@example.com") || strings.Contains(response.Body.String(), "[EMAIL_") {
		t.Fatalf("response was not restored: %s", response.Body)
	}
	call := rig.store.Calls[0]
	if call.State != "completed" || call.Outcome != classify.OutcomeOK || call.TrajectoryID == "" {
		t.Fatalf("call projection is wrong: %+v", call)
	}
	events := rig.store.EventsOfTrajectory(call.TrajectoryID)
	kinds := map[trajectory.Kind]bool{}
	for _, event := range events {
		kinds[event.Kind] = true
	}
	for _, required := range []trajectory.Kind{trajectory.KindTrajectoryStart, trajectory.KindActionProposed, trajectory.KindObservation, trajectory.KindGateDecision, trajectory.KindActionExecuted, trajectory.KindTrajectoryEnd} {
		if !kinds[required] {
			t.Fatalf("missing %s in %v", required, eventKinds(events))
		}
	}
	if report := trajectory.VerifyChain(events, []byte(testkit.InstanceSecret)); report.Status != trajectory.StatusVerified {
		t.Fatalf("chain is broken: %+v", report)
	}
	if call.RedactionValues == 0 {
		t.Fatalf("the redaction was not projected: %+v events=%+v", call, events)
	}
}

func TestLinkedConversationStillRedactsRepeatedHistory(t *testing.T) {
	rig := newRig(t, echoEmail)
	if response := rig.chat(mailRequest); response.Code != 200 {
		t.Fatalf("first turn status %d: %s", response.Code, response.Body)
	}
	repeated := `{"model":"gpt-5","messages":[{"role":"user","content":"mail me@example.com"},{"role":"assistant","content":"hi me@example.com"},{"role":"user","content":"and again?"}]}`
	if response := rig.chat(repeated); response.Code != 200 {
		t.Fatalf("second turn status %d: %s", response.Code, response.Body)
	}
	requests := rig.upstream.Requests()
	if len(requests) != 2 {
		t.Fatalf("upstream requests=%d", len(requests))
	}
	if sent := requests[1].Body; strings.Contains(sent, "me@example.com") || !strings.Contains(sent, "[EMAIL_") {
		t.Fatalf("the repeated history was forwarded unredacted: %s", sent)
	}
	if len(rig.store.Calls) != 2 || rig.store.Calls[1].ParentCallID == "" {
		t.Fatalf("the second call was not linked to the first: %+v", rig.store.Calls)
	}
}

func TestSessionCallsShareOneTrajectory(t *testing.T) {
	rig := newRig(t, func(testkit.Received) testkit.Reply { return testkit.Reply{Frames: testkit.ChatText("ok")} })
	first := &recorder{httptest.NewRecorder()}
	second := &recorder{httptest.NewRecorder()}
	header := http.Header{}
	header.Set("Authorization", "Bearer agent-key")
	header.Set("X-SafeAgent-Session", "session-1")
	rig.pipeline.Serve(context.Background(), pipeline.Request{Kind: "openai_chat", Header: header, Body: []byte(mailRequest)}, first)
	rig.pipeline.Serve(context.Background(), pipeline.Request{Kind: "openai_chat", Header: header, Body: []byte(mailRequest)}, second)
	if len(rig.store.Calls) != 2 {
		t.Fatalf("calls=%d", len(rig.store.Calls))
	}
	if rig.store.Calls[0].TrajectoryID != rig.store.Calls[1].TrajectoryID {
		t.Fatalf("session calls disagree on trajectory: %s %s sessions=%q/%q all=%+v", rig.store.Calls[0].TrajectoryID, rig.store.Calls[1].TrajectoryID, rig.store.Calls[0].SessionID, rig.store.Calls[1].SessionID, rig.store.Trajectories)
	}
}

func eventKinds(events []trajectory.Event) []trajectory.Kind {
	kinds := make([]trajectory.Kind, len(events))
	for index, event := range events {
		kinds[index] = event.Kind
	}
	return kinds
}

func TestResponseSizeLimitSettlesAndReplies(t *testing.T) {
	rig := newRigSettings(t, "openai_chat", func(testkit.Received) testkit.Reply {
		return testkit.Reply{Frames: testkit.ChatText(strings.Repeat("x", 4096))}
	}, pipeline.Settings{MaxRequestBytes: 8 << 20, MaxResponseBytes: 1024, MaxStreamBytes: 64 << 20, StreamIdle: 5 * time.Second})
	response := rig.chat(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`)
	if response.Code != 502 {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	if !strings.Contains(response.Body.String(), "size limit") {
		t.Fatalf("the size refusal was not reported: %s", response.Body)
	}
	if len(rig.store.Calls) != 1 {
		t.Fatalf("calls=%d", len(rig.store.Calls))
	}
	call := rig.store.Calls[0]
	if call.State == "running" || call.Outcome == "" {
		t.Fatalf("the refused call was left running: %+v", call)
	}
	kinds := map[trajectory.Kind]bool{}
	for _, event := range rig.store.EventsOfTrajectory(call.TrajectoryID) {
		kinds[event.Kind] = true
	}
	if !kinds[trajectory.KindActionExecuted] || !kinds[trajectory.KindTrajectoryEnd] {
		t.Fatalf("the refusal was not settled: %v", kinds)
	}
	if len(rig.store.Settled) != 1 {
		t.Fatalf("the quota reservation was not settled: %+v", rig.store.Settled)
	}
}

func TestCompletedStreamIsRecordedAsCommitted(t *testing.T) {
	rig := newRig(t, func(testkit.Received) testkit.Reply {
		return testkit.Reply{Frames: testkit.ChatText("hello")}
	})
	response := rig.chat(`{"model":"gpt-5","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if response.Code != 200 {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	call := rig.store.Calls[0]
	for index, event := range rig.store.EventsOfTrajectory(call.TrajectoryID) {
		if event.Kind != trajectory.KindActionExecuted {
			continue
		}
		payload, err := trajectory.DecodePayload[trajectory.ActionExecuted](&rig.store.EventsOfTrajectory(call.TrajectoryID)[index])
		if err != nil {
			t.Fatal(err)
		}
		if !payload.Committed {
			t.Fatalf("a completed stream was recorded uncommitted: %+v", payload)
		}
		return
	}
	t.Fatal("no action executed event")
}

func TestCountTokensSurfacesAuditFailure(t *testing.T) {
	rig := newRig(t, func(testkit.Received) testkit.Reply { return testkit.Reply{Frames: testkit.ChatText("ok")} })
	rig.store.FailAppend = func(batch trajectory.Batch) error {
		for _, draft := range batch.Events {
			if draft.Kind == trajectory.KindActionExecuted {
				return errors.New("audit storage is down")
			}
		}
		return nil
	}
	header := http.Header{"Authorization": {"Bearer agent-key"}}
	_, _, failure := rig.pipeline.CountTokens(context.Background(), pipeline.Request{
		Kind: "openai_chat", Header: header,
		Body: []byte(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`),
	})
	if failure == nil || failure.Code != "audit_unavailable" {
		t.Fatalf("a failed terminal append must be surfaced: %+v", failure)
	}
}
