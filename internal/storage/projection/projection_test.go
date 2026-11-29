package projection_test

import (
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/projection"
	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

func event(kind trajectory.Kind, payload any) trajectory.Event {
	return trajectory.Event{
		ID: trajectory.NewID("evt"), TrajectoryID: "trj_1", ProjectID: "project_1",
		Kind: kind, At: time.Unix(1, 0).UTC(), CallID: "call_1", ActionID: "act_1",
		Payload: trajectory.MustMarshal(payload),
	}
}

func TestApplyCallBuildsTheInterval(t *testing.T) {
	summary := &entity.TrajectorySummary{ID: "trj_1", ProjectID: "project_1"}
	current := state.New("trj_1", "project_1")
	proposed := event(trajectory.KindActionProposed, trajectory.ActionProposed{
		ActionID: "act_1", ActionType: trajectory.ActionModel, CallID: "call_1",
		Operation: classify.Generation, Purpose: classify.PurposeChat, Lane: classify.LaneMain, PublicModel: "gpt-5",
	})
	call, changed, err := projection.ApplyCall(nil, summary, proposed, current)
	if err != nil || !changed || call == nil {
		t.Fatalf("call=%+v changed=%v err=%v", call, changed, err)
	}
	if call.ID != "call_1" || call.TrajectoryID != "trj_1" || call.State != "running" || call.PublicModel != "gpt-5" {
		t.Fatalf("call=%+v", call)
	}
	executed := event(trajectory.KindActionExecuted, trajectory.ActionExecuted{
		ActionID: "act_1", ActionType: trajectory.ActionModel, CallID: "call_1",
		State: "completed", Outcome: classify.OutcomeOK, DurationMS: 12,
	})
	call, changed, err = projection.ApplyCall(call, summary, executed, current)
	if err != nil || !changed || call.State != "completed" || call.DurationMilliseconds != 12 || call.TerminatedAt == nil {
		t.Fatalf("call=%+v changed=%v err=%v", call, changed, err)
	}
	deleted := event(trajectory.KindResponseDeleted, trajectory.ResponseDeleted{ResponseID: "resp_1"})
	call.ResponseID = "resp_1"
	call.ResponseStore = true
	call, changed, err = projection.ApplyCall(call, summary, deleted, current)
	if err != nil || !changed || call.ResponseStore || call.ResponseDeletedAt == nil {
		t.Fatalf("call=%+v changed=%v err=%v", call, changed, err)
	}
}

func TestEdgesLinkToolInputsToTheAction(t *testing.T) {
	input := event(trajectory.KindActionProposed, trajectory.ActionProposed{ActionID: "act_tool", ActionType: trajectory.ActionTool})
	input.ActionID = "act_tool"
	input.Inputs = []trajectory.Ref{{Segment: "seg_1"}}
	edges := projection.Edges(input)
	if len(edges) != 1 || edges[0].From != "seg_1" || edges[0].To != "act_tool" || edges[0].Relation != trajectory.RelationUsedData {
		t.Fatalf("edges=%+v", edges)
	}
	authorized := trajectory.Event{
		ID: "evt_auth", TrajectoryID: "trj_1", Kind: trajectory.KindActionAuthorized, ActionID: "act_tool",
	}
	edges = projection.Edges(authorized)
	if len(edges) != 1 || edges[0].Relation != trajectory.RelationAuthorizedBy {
		t.Fatalf("authorization edges=%+v", edges)
	}
}

func TestCallIDFallsBackToThePayload(t *testing.T) {
	input := trajectory.Event{
		ID: "evt_1", TrajectoryID: "trj_1", Kind: trajectory.KindActionProposed,
		Payload: trajectory.MustMarshal(trajectory.ActionProposed{
			ActionID: "act_1", ActionType: trajectory.ActionModel, CallID: "call_payload",
		}),
	}
	if got := projection.CallID(input); got != "call_payload" {
		t.Fatalf("call id=%q", got)
	}
}

func TestGateFindingsCarryOriginTrustAndAxes(t *testing.T) {
	decision := trajectory.GateDecision{
		DecisionID: "dec_1", Gate: "action", Action: "block", Blocked: true, CallID: "call_1", ActionID: "act_1",
		Checks: []trajectory.Check{{
			ID: "finding_1", Kind: "deterministic", Status: "finding", Code: "untrusted_value_reuse",
			Origin: "tool_result", Sink: "external_send", Severity: "high", Confidence: 0.9,
		}},
	}
	event := trajectory.Event{
		ID: "evt_gate", TrajectoryID: "trj_1", Kind: trajectory.KindGateDecision,
		CallID: "call_1", ActionID: "act_1", Payload: trajectory.MustMarshal(decision),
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
	summary := &entity.TrajectorySummary{ID: "trj_1", ProjectID: "project_1"}
	current := state.New("trj_1", "project_1")
	current.NextCallSeq = 2
	call := &entity.Call{ID: "call_1", TrajectoryID: "trj_1", ProjectID: "project_1"}
	proposed := event(trajectory.KindActionProposed, trajectory.ActionProposed{
		ActionID: "act_tool", ActionType: trajectory.ActionTool, CallID: "call_1", ToolCallID: "tool_1",
	})
	if _, _, err := projection.ApplyCall(call, summary, proposed, current); err != nil {
		t.Fatal(err)
	}
	if current.NextCallSeq != 2 {
		t.Fatalf("projection mutated the reducer call sequence: %d", current.NextCallSeq)
	}
}
