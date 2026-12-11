package pipeline_test

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/capability"
	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/llm/provider"
	"github.com/yv1ing/SafeAgent/internal/pipeline"
	"github.com/yv1ing/SafeAgent/internal/platform/limit"
	"github.com/yv1ing/SafeAgent/internal/platform/routing"
	"github.com/yv1ing/SafeAgent/internal/platform/signing"
	"github.com/yv1ing/SafeAgent/internal/testkit"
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
	keys := signing.New("test", ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)))
	service := pipeline.New(store, []byte(testkit.InstanceSecret), pipeline.Options{
		Settings: settings, Providers: store.Registry, Selector: selector, Limiter: limiter,
		Issuer: capability.NewIssuer(keys),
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

func TestPipelineRecordsOneTaskAndRestoresRedaction(t *testing.T) {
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
	if call.State != "completed" || call.Outcome != classify.OutcomeOK || call.AgentInstanceID == "" || call.TaskID == "" {
		t.Fatalf("call projection is wrong: %+v", call)
	}
	events := rig.store.EventsOfInstance(call.AgentInstanceID)
	kinds := map[ledger.Kind]bool{}
	for _, event := range events {
		kinds[event.Kind] = true
	}
	for _, required := range []ledger.Kind{
		ledger.KindTaskStarted, ledger.KindTurnStarted, ledger.KindInstanceStarted,
		ledger.KindLineageResolved, ledger.KindModelCallProposed,
		ledger.KindContentObserved, ledger.KindGateDecision, ledger.KindModelCallExecuted,
	} {
		if !kinds[required] {
			t.Fatalf("missing %s in %v", required, eventKinds(events))
		}
	}
	if report := ledger.VerifyChain(events); report.Status != ledger.StatusVerified {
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

func TestLinkedCallsShareOneTask(t *testing.T) {
	rig := newRig(t, func(testkit.Received) testkit.Reply { return testkit.Reply{Frames: testkit.ChatText("ok")} })
	first := `{"model":"gpt-5","messages":[{"role":"user","content":"remember BLUE"}]}`
	second := `{"model":"gpt-5","messages":[{"role":"user","content":"remember BLUE"},{"role":"assistant","content":"ok"},{"role":"user","content":"what color?"}]}`
	rig.chat(first)
	rig.chat(second)
	if len(rig.store.Calls) != 2 {
		t.Fatalf("calls=%d", len(rig.store.Calls))
	}
	if rig.store.Calls[0].TaskID != rig.store.Calls[1].TaskID {
		t.Fatalf("linked calls disagree on task: %+v", rig.store.Calls)
	}
	if rig.store.Calls[0].AgentInstanceID != rig.store.Calls[1].AgentInstanceID {
		t.Fatalf("a linked main-agent call must stay on the same instance: %+v", rig.store.Calls)
	}
}

func eventKinds(events []ledger.Event) []ledger.Kind {
	kinds := make([]ledger.Kind, len(events))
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
	kinds := map[ledger.Kind]bool{}
	for _, event := range rig.store.EventsOfInstance(call.AgentInstanceID) {
		kinds[event.Kind] = true
	}
	if !kinds[ledger.KindModelCallExecuted] || !kinds[ledger.KindModelCallProposed] {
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
	for _, event := range rig.store.EventsOfInstance(call.AgentInstanceID) {
		if event.Kind != ledger.KindModelCallExecuted {
			continue
		}
		payload, err := ledger.DecodePayload[ledger.ActionExecuted](&event)
		if err != nil {
			t.Fatal(err)
		}
		if !payload.Committed {
			t.Fatalf("a completed stream was recorded uncommitted: %+v", payload)
		}
		return
	}
	t.Fatal("no model call executed event")
}

func TestRootInstanceAcceptsToolsDeclaredAfterStart(t *testing.T) {
	rig := newRig(t, func(testkit.Received) testkit.Reply { return testkit.Reply{Frames: testkit.ChatText("ok")} })
	first := `{"model":"gpt-5","messages":[{"role":"user","content":"remember BLUE"}],"tools":[{"type":"function","function":{"name":"read_file","description":"Read a file","parameters":{"type":"object"}}}]}`
	second := `{"model":"gpt-5","messages":[{"role":"user","content":"remember BLUE"},{"role":"assistant","content":"ok"},{"role":"user","content":"again"}],"tools":[{"type":"function","function":{"name":"read_file","description":"Read a file","parameters":{"type":"object"}}},{"type":"function","function":{"name":"write_file","description":"Write a file","parameters":{"type":"object"}}}]}`
	for _, body := range []string{first, second} {
		if response := rig.chat(body); response.Code != 200 {
			t.Fatalf("status=%d body=%s", response.Code, response.Body)
		}
	}
	call := rig.store.Calls[1]
	capabilities, err := rig.store.CapabilitiesOfInstance(context.Background(), call.ProjectID, call.TaskID, call.AgentInstanceID)
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"file_read", "file_write"} {
		found := false
		for _, capability := range capabilities {
			if capability == required {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s was not granted after a later declaration: %v", required, capabilities)
		}
	}
}

func TestCountTokensSurfacesAuditFailure(t *testing.T) {
	rig := newRig(t, func(testkit.Received) testkit.Reply { return testkit.Reply{Frames: testkit.ChatText("ok")} })
	rig.store.FailAppend = func(batch ledger.Batch) error {
		for _, draft := range batch.Events {
			if draft.Kind == ledger.KindModelCallExecuted {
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

func TestMediaPartIsRecordedAsOpaqueContent(t *testing.T) {
	rig := newRig(t, func(testkit.Received) testkit.Reply { return testkit.Reply{Frames: testkit.ChatText("ok")} })
	body := `{"model":"gpt-5","messages":[{"role":"user","content":[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}]}]}`
	if response := rig.chat(body); response.Code != 200 {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	call := rig.store.Calls[0]
	references := rig.store.Refs[call.ProjectID]
	opaque := 0
	for _, reference := range references {
		if reference.Assurance == "opaque" && reference.MediaType == "image/png" {
			opaque++
		}
	}
	if opaque != 1 {
		t.Fatalf("opaque references=%d all=%+v", opaque, references)
	}
}
