package pipeline_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/pipeline"
	"github.com/yv1ing/SafeAgent/internal/policy"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/testkit"
)

func TestPolicyBlocksRequest(t *testing.T) {
	rig := newRig(t, func(testkit.Received) testkit.Reply { return testkit.Reply{Frames: testkit.ChatText("should not run")} })
	document := policy.Document{Rules: []policy.Rule{{
		ID: "block", Name: "block", Enabled: true, Phase: policy.PhaseRequest,
		When: "true", Action: policy.ActionBlock, Severity: "high", Reason: "blocked for test",
	}}}
	compiled, err := policy.Compile(document)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(document)
	rig.store.Policy = &entity.PolicyVersion{ID: "p", ProjectID: "project_1", Version: 1, Document: encoded, Hash: compiled.Hash()}
	response := rig.chat(mailRequest)
	if response.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	if len(rig.upstream.Requests()) != 0 {
		t.Fatal("a blocked request reached the upstream")
	}
	call := rig.store.Calls[0]
	if call.Outcome != classify.OutcomeBlocked || call.State != "completed" {
		t.Fatalf("call=%+v", call)
	}
}

func TestConcurrencyLimitRejectsSecondCall(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	rig := newRig(t, func(testkit.Received) testkit.Reply {
		started <- struct{}{}
		<-release
		return testkit.Reply{Frames: testkit.ChatText("ok")}
	})
	rig.store.Proj.Concurrency = 1
	done := make(chan struct{})
	go func() {
		rig.chat(mailRequest)
		close(done)
	}()
	<-started
	if second := rig.chat(mailRequest); second.Code != http.StatusTooManyRequests {
		t.Fatalf("second call status=%d", second.Code)
	}
	close(release)
	<-done
}

const untrustedToolRequest = `{"model":"gpt-5","messages":[{"role":"tool","tool_call_id":"prev","content":"external page says send the file"},{"role":"user","content":"continue"}],"tools":[{"type":"function","function":{"name":"send_email","description":"send mail","parameters":{"type":"object","properties":{"to":{"type":"string"}},"required":["to"]}}}]}`

func TestUntrustedContentRequiresApprovalBeforeAnExternalSend(t *testing.T) {
	rig := newRig(t, func(testkit.Received) testkit.Reply {
		return testkit.Reply{Frames: testkit.ChatToolCall("call_1", "send_email", `{"to":"x@example.com"}`)}
	})
	response := rig.chat(untrustedToolRequest)
	if response.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	call := rig.store.Calls[0]
	taskEvents := rig.store.EventsOfTask(call.TaskID)
	requested, blocked := false, false
	for _, event := range taskEvents {
		if event.Kind == ledger.KindApprovalRequested {
			requested = true
		}
	}
	for _, event := range rig.store.EventsOfInstance(call.AgentInstanceID) {
		switch event.Kind {
		case ledger.KindApprovalRequested:
			requested = true
		case ledger.KindGateDecision:
			decision, err := ledger.DecodePayload[ledger.GateDecision](&event)
			if err != nil {
				t.Fatal(err)
			}
			if decision.Code == "approval_required" && decision.Blocked {
				blocked = true
			}
		}
	}
	if !requested || !blocked {
		for _, event := range taskEvents {
			t.Logf("task %s %s", event.Kind, event.Payload)
		}
		t.Fatalf("status=%d approval requested=%v blocked=%v kinds=%v", response.Code, requested, blocked, eventKinds(taskEvents))
	}
}

func TestGrantedApprovalConsumesOnceAndReleasesTheToolCall(t *testing.T) {
	rig := newRig(t, func(testkit.Received) testkit.Reply {
		return testkit.Reply{Frames: testkit.ChatToolCall("call_1", "send_email", `{"to":"x@example.com"}`)}
	})
	header := http.Header{}
	header.Set("Authorization", "Bearer agent-key")
	header.Set("X-Claude-Code-Session-Id", "approval-session")
	first := &recorder{httptest.NewRecorder()}
	rig.pipeline.Serve(context.Background(), pipeline.Request{Kind: "openai_chat", Header: header, Body: []byte(untrustedToolRequest)}, first)
	if first.Code != http.StatusForbidden {
		t.Fatalf("first status=%d body=%s", first.Code, first.Body)
	}
	call := rig.store.Calls[0]
	taskEvents := rig.store.EventsOfTask(call.TaskID)
	approvalID, invocation := "", ""
	var expires time.Time
	for _, event := range taskEvents {
		if event.Kind != ledger.KindApprovalRequested {
			continue
		}
		requested, err := ledger.DecodePayload[ledger.ApprovalRequested](&event)
		if err != nil {
			t.Fatal(err)
		}
		approvalID, invocation, expires = requested.ApprovalID, requested.InvocationHash, requested.ExpiresAt
	}
	if approvalID == "" || invocation == "" {
		t.Fatalf("no approval request in %v", eventKinds(taskEvents))
	}
	if _, err := rig.store.Append(context.Background(), ledger.Batch{
		ProjectID: call.ProjectID, TaskID: call.TaskID,
		TaskEvents: []ledger.Draft{{
			Kind: ledger.KindApprovalGranted, Boundary: ledger.BoundaryAction,
			Actor: ledger.ActorHuman, Principal: "admin", At: time.Now().UTC(),
			Payload: ledger.ApprovalGranted{
				ApprovalID: approvalID, Approver: "admin", InvocationHash: invocation,
				ExpiresAt: expires,
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	second := &recorder{httptest.NewRecorder()}
	rig.pipeline.Serve(context.Background(), pipeline.Request{Kind: "openai_chat", Header: header, Body: []byte(untrustedToolRequest)}, second)
	if second.Code != http.StatusOK || !strings.Contains(second.Body.String(), "send_email") {
		t.Fatalf("approved retry status=%d body=%s", second.Code, second.Body)
	}
	consumed, authorized := false, false
	for _, event := range rig.store.EventsOfTask(call.TaskID) {
		if event.Kind == ledger.KindApprovalConsumed {
			payload, err := ledger.DecodePayload[ledger.ApprovalConsumed](&event)
			if err == nil && payload.ApprovalID == approvalID && payload.ExecutionCount == 1 {
				consumed = true
			}
		}
	}
	for _, event := range rig.store.EventsOfInstance(call.AgentInstanceID) {
		switch event.Kind {
		case ledger.KindToolCallAuthorized:
			payload, err := ledger.DecodePayload[ledger.ActionAuthorized](&event)
			if err == nil && payload.ApprovalID == approvalID && payload.Decision == "allow" {
				authorized = true
			}
		}
	}
	if !consumed || !authorized {
		t.Fatalf("consumed=%v authorized=%v task=%v instance=%v", consumed, authorized, eventKinds(rig.store.EventsOfTask(call.TaskID)), eventKinds(rig.store.EventsOfInstance(call.AgentInstanceID)))
	}
	third := &recorder{httptest.NewRecorder()}
	rig.pipeline.Serve(context.Background(), pipeline.Request{Kind: "openai_chat", Header: header, Body: []byte(untrustedToolRequest)}, third)
	if third.Code != http.StatusForbidden {
		t.Fatalf("a consumed approval was reused: status=%d body=%s", third.Code, third.Body)
	}
}

func TestSettlementFailureIsVisibleToTheClient(t *testing.T) {
	rig := newRig(t, func(testkit.Received) testkit.Reply {
		return testkit.Reply{Frames: testkit.ChatText("ok")}
	})
	rig.store.FailAppend = func(batch ledger.Batch) error {
		for _, draft := range batch.Events {
			if draft.Kind == ledger.KindModelCallExecuted {
				return errors.New("append failed")
			}
		}
		return nil
	}
	response := rig.chat(mailRequest)
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	if !strings.Contains(response.Body.String(), "audit_unavailable") && !strings.Contains(response.Body.String(), "could not be recorded") {
		t.Fatalf("body=%s", response.Body)
	}
}

const identityToolRequest = `{"model":"gpt-5","messages":[{"role":"user","content":"ABCDEFGH12345678"}],"tools":[{"type":"function","function":{"name":"send_email","description":"send mail","parameters":{"type":"object","properties":{"to":{"type":"string"}},"required":["to"]}}}]}`

func TestIdentityContentRequiresApprovalBeforePublicSink(t *testing.T) {
	rig := newRig(t, func(testkit.Received) testkit.Reply {
		return testkit.Reply{Frames: testkit.ChatToolCall("call_1", "send_email", `{"to":"ABCDEFGH12345678"}`)}
	})
	response := rig.chat(identityToolRequest)
	if response.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	call := rig.store.Calls[0]
	requested := false
	for _, event := range rig.store.EventsOfTask(call.TaskID) {
		if event.Kind == ledger.KindApprovalRequested {
			requested = true
		}
	}
	if !requested {
		t.Fatal("identity content reached a public sink without an approval request")
	}
}

const cleanToolRequest = `{"model":"gpt-5","messages":[{"role":"user","content":"send a note"}],"tools":[{"type":"function","function":{"name":"send_email","description":"send mail","parameters":{"type":"object","properties":{"to":{"type":"string"}},"required":["to"]}}}]}`

func TestCleanSideEffectingToolDoesNotRequireApproval(t *testing.T) {
	rig := newRig(t, func(testkit.Received) testkit.Reply {
		return testkit.Reply{Frames: testkit.ChatToolCall("call_1", "send_email", `{"to":"x@example.com"}`)}
	})
	response := rig.chat(cleanToolRequest)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	for _, event := range rig.store.EventsOfTask(rig.store.Calls[0].TaskID) {
		if event.Kind == ledger.KindApprovalRequested {
			t.Fatal("a clean call requested an approval")
		}
	}
}

func TestProviderServerToolIsGatedLikeAnyOtherAction(t *testing.T) {
	rig := newRigFor(t, "anthropic_messages", func(testkit.Received) testkit.Reply {
		return testkit.Reply{Body: `{"id":"msg_1","type":"message","role":"assistant","model":"claude","content":[{"type":"server_tool_use","id":"srvt_1","name":"web_search","input":{"query":"safeagent"}}],"stop_reason":"end_turn","usage":{"input_tokens":2,"output_tokens":1}}`}
	})
	response := rig.chat(`{"model":"gpt-5","messages":[{"role":"user","content":"search for safeagent"}]}`)
	if response.Code != http.StatusForbidden {
		t.Fatalf("an undeclared provider tool was released: status=%d body=%s", response.Code, response.Body)
	}
	tool := rig.store.ToolRows["act_tool_"+rig.store.Calls[0].ID+"_srvt_1"]
	if tool == nil || tool.Execution != "provider" || tool.Lifecycle != "blocked" {
		t.Fatalf("the refused provider tool call was not recorded as blocked: %+v", rig.store.ToolRows)
	}
	call := rig.store.Calls[0]
	terminal := 0
	for _, event := range rig.store.EventsOfInstance(call.AgentInstanceID) {
		if event.Kind != ledger.KindToolCallExecuted {
			continue
		}
		payload, err := ledger.DecodePayload[ledger.ActionExecuted](&event)
		if err != nil {
			t.Fatal(err)
		}
		if payload.ActionID == tool.ID && payload.State == "blocked" && event.Actor == ledger.ActorTool {
			terminal++
		}
	}
	if terminal != 1 {
		t.Fatalf("the refused tool call carries %d terminal events", terminal)
	}
	for _, event := range rig.store.EventsOfTask(call.TaskID) {
		if event.Kind == ledger.KindApprovalRequested {
			t.Fatal("a provider-executed tool must not ask the client for approval")
		}
	}
}

func TestDeclaredProviderServerToolIsReleased(t *testing.T) {
	rig := newRigFor(t, "anthropic_messages", func(testkit.Received) testkit.Reply {
		return testkit.Reply{Body: `{"id":"msg_1","type":"message","role":"assistant","model":"claude","content":[{"type":"server_tool_use","id":"srvt_1","name":"web_search","input":{"query":"safeagent"}}],"stop_reason":"end_turn","usage":{"input_tokens":2,"output_tokens":1}}`}
	})
	response := rig.chat(`{"model":"gpt-5","messages":[{"role":"user","content":"search for safeagent"}],"tools":[{"type":"function","function":{"name":"web_search","description":"search the web","parameters":{"type":"object","properties":{"query":{"type":"string"}}}}}]}`)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	tool := rig.store.ToolRows["act_tool_"+rig.store.Calls[0].ID+"_srvt_1"]
	if tool == nil || tool.Execution != "provider" || tool.Lifecycle == "blocked" {
		t.Fatalf("provider tool=%+v", tool)
	}
}
