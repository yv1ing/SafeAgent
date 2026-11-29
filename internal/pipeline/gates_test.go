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
	"github.com/yv1ing/SafeAgent/internal/pipeline"
	"github.com/yv1ing/SafeAgent/internal/policy"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/testkit"
	"github.com/yv1ing/SafeAgent/internal/trajectory"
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
	events := rig.store.EventsOfTrajectory(call.TrajectoryID)
	requested, blocked := false, false
	for _, event := range events {
		switch event.Kind {
		case trajectory.KindApprovalRequested:
			requested = true
		case trajectory.KindGateDecision:
			decision, err := trajectory.DecodePayload[trajectory.GateDecision](&event)
			if err != nil {
				t.Fatal(err)
			}
			if decision.Code == "approval_required" && decision.Blocked {
				blocked = true
			}
		}
	}
	if !requested || !blocked {
		for _, event := range events {
			t.Logf("%s %s", event.Kind, event.Payload)
		}
		t.Fatalf("status=%d approval requested=%v blocked=%v kinds=%v", response.Code, requested, blocked, eventKinds(events))
	}
}

func TestGrantedApprovalConsumesOnceAndReleasesTheToolCall(t *testing.T) {
	rig := newRig(t, func(testkit.Received) testkit.Reply {
		return testkit.Reply{Frames: testkit.ChatToolCall("call_1", "send_email", `{"to":"x@example.com"}`)}
	})
	header := http.Header{}
	header.Set("Authorization", "Bearer agent-key")
	header.Set("X-SafeAgent-Session", "approval-session")
	first := &recorder{httptest.NewRecorder()}
	rig.pipeline.Serve(context.Background(), pipeline.Request{Kind: "openai_chat", Header: header, Body: []byte(untrustedToolRequest)}, first)
	if first.Code != http.StatusForbidden {
		t.Fatalf("first status=%d body=%s", first.Code, first.Body)
	}
	call := rig.store.Calls[0]
	events := rig.store.EventsOfTrajectory(call.TrajectoryID)
	approvalID, invocation := "", ""
	var expires time.Time
	for _, event := range events {
		if event.Kind != trajectory.KindApprovalRequested {
			continue
		}
		requested, err := trajectory.DecodePayload[trajectory.ApprovalRequested](&event)
		if err != nil {
			t.Fatal(err)
		}
		approvalID, invocation, expires = requested.ApprovalID, requested.InvocationHash, requested.ExpiresAt
	}
	if approvalID == "" || invocation == "" {
		t.Fatalf("no approval request in %v", eventKinds(events))
	}
	if _, err := rig.store.Append(context.Background(), trajectory.Batch{
		TrajectoryID: call.TrajectoryID, ProjectID: call.ProjectID,
		Events: []trajectory.Draft{{
			Kind: trajectory.KindApprovalGranted, Boundary: trajectory.BoundaryAction,
			Actor: trajectory.ActorHuman, Principal: "admin", At: time.Now().UTC(),
			Payload: trajectory.ApprovalGranted{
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
	for _, event := range rig.store.EventsOfTrajectory(call.TrajectoryID) {
		switch event.Kind {
		case trajectory.KindApprovalConsumed:
			payload, err := trajectory.DecodePayload[trajectory.ApprovalConsumed](&event)
			if err == nil && payload.ApprovalID == approvalID && payload.ExecutionCount == 1 {
				consumed = true
			}
		case trajectory.KindActionAuthorized:
			payload, err := trajectory.DecodePayload[trajectory.ActionAuthorized](&event)
			if err == nil && payload.ApprovalID == approvalID && payload.Decision == "allow" {
				authorized = true
			}
		}
	}
	if !consumed || !authorized {
		t.Fatalf("consumed=%v authorized=%v kinds=%v", consumed, authorized, eventKinds(rig.store.EventsOfTrajectory(call.TrajectoryID)))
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
	rig.store.FailAppend = func(batch trajectory.Batch) error {
		for _, draft := range batch.Events {
			if draft.Kind == trajectory.KindActionExecuted {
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
	for _, event := range rig.store.EventsOfTrajectory(call.TrajectoryID) {
		if event.Kind == trajectory.KindApprovalRequested {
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
	for _, event := range rig.store.EventsOfTrajectory(rig.store.Calls[0].TrajectoryID) {
		if event.Kind == trajectory.KindApprovalRequested {
			t.Fatal("a clean call requested an approval")
		}
	}
}
