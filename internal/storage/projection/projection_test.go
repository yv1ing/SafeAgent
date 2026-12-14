package projection_test

import (
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/projection"
)

func event(kind ledger.Kind, payload any) ledger.Event {
	return ledger.Event{
		ID: ledger.NewID("evt"), TaskID: "tsk_1", TurnID: "trn_1", InstanceID: "agi_1", ProjectID: "project_1",
		Kind: kind, At: time.Unix(1, 0).UTC(), CallID: "call_1", ActionID: "act_1",
		Payload: ledger.MustMarshal(payload),
	}
}

func TestApplyCallBuildsTheInterval(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
	proposed := event(ledger.KindModelCallProposed, ledger.ActionProposed{
		ActionID: "act_1", ActionType: ledger.ActionModel, CallID: "call_1",
		Operation: classify.Generation, Purpose: classify.PurposeChat, Lane: classify.LaneMain, PublicModel: "gpt-5",
	})
	call, changed, err := projection.ApplyCall(nil, proposed, current)
	if err != nil || !changed || call == nil {
		t.Fatalf("call=%+v changed=%v err=%v", call, changed, err)
	}
	if call.ID != "call_1" || call.AgentInstanceID != "agi_1" || call.TaskID != "tsk_1" || call.State != "running" || call.PublicModel != "gpt-5" {
		t.Fatalf("call=%+v", call)
	}
	executed := event(ledger.KindModelCallExecuted, ledger.ActionExecuted{
		ActionID: "act_1", ActionType: ledger.ActionModel, CallID: "call_1",
		State: "completed", Outcome: classify.OutcomeOK, DurationMS: 12,
	})
	call, changed, err = projection.ApplyCall(call, executed, current)
	if err != nil || !changed || call.State != "completed" || call.DurationMilliseconds != 12 || call.TerminatedAt == nil {
		t.Fatalf("call=%+v changed=%v err=%v", call, changed, err)
	}
	deleted := event(ledger.KindResponseDeleted, ledger.ResponseDeleted{ResponseID: "resp_1"})
	call.ResponseID = "resp_1"
	call.ResponseStore = true
	call, changed, err = projection.ApplyCall(call, deleted, current)
	if err != nil || !changed || call.ResponseStore || call.ResponseDeletedAt == nil {
		t.Fatalf("call=%+v changed=%v err=%v", call, changed, err)
	}
}

func TestEdgesLinkToolInputsToTheAction(t *testing.T) {
	input := event(ledger.KindToolCallProposed, ledger.ActionProposed{ActionID: "act_tool", ActionType: ledger.ActionTool})
	input.ActionID = "act_tool"
	input.Inputs = []ledger.Ref{{Content: "seg_1"}}
	edges := projection.Edges(input)
	if len(edges) != 1 || edges[0].From != "seg_1" || edges[0].To != "act_tool" || edges[0].Relation != ledger.RelationUsedData {
		t.Fatalf("edges=%+v", edges)
	}
	if edges[0].ProjectID != "project_1" || edges[0].TaskID != "tsk_1" {
		t.Fatalf("edge scope=%+v", edges[0])
	}
	authorized := ledger.Event{
		ID: "evt_auth", TaskID: "tsk_1", InstanceID: "agi_1", Kind: ledger.KindToolCallAuthorized, ActionID: "act_tool",
	}
	edges = projection.Edges(authorized)
	if len(edges) != 1 || edges[0].Relation != ledger.RelationAuthorizedBy {
		t.Fatalf("authorization edges=%+v", edges)
	}
}

func TestAttemptResultDistinguishesCancellation(t *testing.T) {
	cases := []struct {
		executed ledger.ActionExecuted
		want     string
	}{
		{ledger.ActionExecuted{Outcome: classify.OutcomeCancelled, ErrorCode: "client_cancelled"}, "cancelled"},
		{ledger.ActionExecuted{ErrorCode: "response_blocked"}, "failed"},
		{ledger.ActionExecuted{}, "succeeded"},
	}
	for _, entry := range cases {
		if got := projection.AttemptResult(entry.executed); got != entry.want {
			t.Fatalf("%+v: got %q want %q", entry.executed, got, entry.want)
		}
	}
}

func TestCallIDFallsBackToThePayload(t *testing.T) {
	input := ledger.Event{
		ID: "evt_1", InstanceID: "agi_1", Kind: ledger.KindModelCallProposed,
		Payload: ledger.MustMarshal(ledger.ActionProposed{
			ActionID: "act_1", ActionType: ledger.ActionModel, CallID: "call_payload",
		}),
	}
	if got := projection.CallID(input); got != "call_payload" {
		t.Fatalf("call id=%q", got)
	}
}

func TestGateFindingsCarryOriginTrustAndAxes(t *testing.T) {
	decision := ledger.GateDecision{
		DecisionID: "dec_1", Gate: "action", Action: "block", ActionKind: "tool_call", Blocked: true, CallID: "call_1", ActionID: "act_1",
		Checks: []ledger.Check{{
			ID: "finding_1", Kind: "deterministic", Status: "finding", Code: "untrusted_value_reuse",
			Origin: "tool_result", Sink: "external_send", Severity: "high", Confidence: 0.9,
		}},
	}
	event := ledger.Event{
		ID: "evt_gate", TaskID: "tsk_1", InstanceID: "agi_1", Kind: ledger.KindGateDecision,
		CallID: "call_1", ActionID: "act_1", Payload: ledger.MustMarshal(decision),
	}
	findings := projection.GateFindings(&event)
	if len(findings) != 1 {
		t.Fatalf("findings=%+v", findings)
	}
	finding := findings[0]
	if finding.Origin != "tool_result" || finding.Trust != "untrusted" || finding.Sink != "external_send" {
		t.Fatalf("provenance=%+v", finding)
	}
	if finding.Axes.Source != "indirect_prompt_injection" || finding.Axes.Mode == "" || finding.Axes.Harm == "" {
		t.Fatalf("axes=%+v", finding.Axes)
	}
	if finding.Control != "block" {
		t.Fatalf("control=%q", finding.Control)
	}
}

func TestProjectionDoesNotAdvanceTheCallSequence(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
	current.NextCallSeq = 2
	call := &entity.Call{ID: "call_1", TaskID: "tsk_1", AgentInstanceID: "agi_1", ProjectID: "project_1"}
	proposed := event(ledger.KindToolCallProposed, ledger.ActionProposed{
		ActionID: "act_tool", ActionType: ledger.ActionTool, CallID: "call_1", ToolCallID: "tool_1",
	})
	if _, _, err := projection.ApplyCall(call, proposed, current); err != nil {
		t.Fatal(err)
	}
	if current.NextCallSeq != 2 {
		t.Fatalf("projection mutated the reducer call sequence: %d", current.NextCallSeq)
	}
}
