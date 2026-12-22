package projection_test

import (
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/observation"
	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/projection"
	"github.com/yv1ing/SafeAgent/internal/threat"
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

func TestApplyCallCoversMetadataAndTerminalEvents(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
	proposed := event(ledger.KindModelCallProposed, ledger.ActionProposed{
		ActionID: "act_1", ActionType: ledger.ActionModel, CallID: "call_1", PublicModel: "gpt-5",
	})
	call, _, err := projection.ApplyCall(nil, proposed, current)
	if err != nil {
		t.Fatal(err)
	}
	change := event(ledger.KindModelChange, ledger.ModelChange{RouteID: "route_1", Resolution: "exact", PublicModel: "gpt-6"})
	call, changed, err := projection.ApplyCall(call, change, current)
	if err != nil || !changed || call.RouteID != "route_1" || call.Resolution != "exact" || call.PublicModel != "gpt-6" {
		t.Fatalf("model change = %+v changed=%v err=%v", call, changed, err)
	}
	if _, changed, _ := projection.ApplyCall(nil, change, current); changed {
		t.Fatal("ModelChange without a call must not create one")
	}
	attempt := event(ledger.KindModelAttempt, ledger.ActionProposed{
		ActionType: ledger.ActionProviderAttempt, Attempt: 2, ChannelID: "channel_2", ModelID: "model_2", UpstreamModel: "upstream_2", Format: "openai_chat",
	})
	call, changed, err = projection.ApplyCall(call, attempt, current)
	if err != nil || !changed || call.Attempts != 2 || call.ChannelID != "channel_2" {
		t.Fatalf("attempt = %+v changed=%v err=%v", call, changed, err)
	}
	observed := event(ledger.KindContentObserved, ledger.ContentObserved{Redactions: []ledger.RedactionHit{
		{Label: "EMAIL", ValueID: "v1"},
		{Label: "EMAIL", ValueID: "v1"},
		{Label: "SECRET", ValueID: "v2"},
	}})
	call, changed, err = projection.ApplyCall(call, observed, current)
	if err != nil || !changed || call.RedactionValues != 2 || len(call.RedactionLabels) != 2 {
		t.Fatalf("redaction hits = %+v changed=%v err=%v", call, changed, err)
	}
	executed := event(ledger.KindModelCallExecuted, ledger.ActionExecuted{
		ActionID: "act_1", ActionType: ledger.ActionModel, CallID: "call_1", Outcome: classify.OutcomeOK,
		ToolCallIDs: []string{"tool_1", "tool_1", "tool_2"}, Usage: ledger.Usage{Input: 4, Output: 2, Known: true},
	})
	call, changed, err = projection.ApplyCall(call, executed, current)
	if err != nil || !changed || call.State != "completed" || len(call.ToolCallIDs) != 2 || call.UsageKnown != true {
		t.Fatalf("executed = %+v changed=%v err=%v", call, changed, err)
	}
	gate := event(ledger.KindGateDecision, ledger.GateDecision{Terminal: true, Blocked: true, Code: "blocked"})
	call, changed, err = projection.ApplyCall(call, gate, current)
	if err != nil || !changed || call.State != "completed" || call.Outcome != "blocked" || call.TerminatedAt == nil {
		t.Fatalf("terminal gate = %+v changed=%v err=%v", call, changed, err)
	}
	mismatch := event(ledger.KindResponseDeleted, ledger.ResponseDeleted{ResponseID: "other"})
	call.ResponseID = "resp_1"
	if _, changed, err := projection.ApplyCall(call, mismatch, current); err != nil || changed {
		t.Fatalf("mismatched response delete changed=%v err=%v", changed, err)
	}
	other := event(ledger.KindTurnStarted, ledger.TurnStarted{TaskID: "tsk_1"})
	call, changed, err = projection.ApplyCall(call, other, current)
	if err != nil || !changed || call.EventCount == 0 {
		t.Fatalf("default event = %+v changed=%v err=%v", call, changed, err)
	}
	if _, changed, _ := projection.ApplyCall(nil, other, current); changed {
		t.Fatal("unrelated event without a call must not create one")
	}
}

func TestEdgesCoverRolesLineageAndPriorResults(t *testing.T) {
	proposed := event(ledger.KindToolCallProposed, ledger.ActionProposed{
		ActionID: "act_tool", ActionType: ledger.ActionTool,
		PriorResults: []ledger.ResultMatch{{TaskID: "tsk_old", EventID: "evt_old", ContentID: "seg_prior"}},
	})
	proposed.ActionID = "act_tool"
	proposed.Inputs = []ledger.Ref{{Content: "seg_text", Role: ledger.RoleTextMatch}, {Content: "seg_ctx", Role: ledger.RoleToolContext}}
	proposed.Outputs = []ledger.Ref{{Content: "seg_out"}}
	edges := projection.Edges(proposed)
	relations := map[string]bool{}
	for _, edge := range edges {
		relations[edge.Relation] = true
	}
	for _, relation := range []string{ledger.RelationTextMatch, ledger.RelationToolContext, ledger.RelationDerivedFrom, ledger.RelationPriorResult} {
		if !relations[relation] {
			t.Fatalf("missing %s in %+v", relation, edges)
		}
	}
	result := event(ledger.KindToolResultObserved, ledger.ToolResultObserved{})
	result.ActionID = "act_tool"
	result.Outputs = []ledger.Ref{{Content: "seg_result"}}
	if edge := projection.Edges(result); len(edge) != 1 || edge[0].Relation != ledger.RelationReportedResult {
		t.Fatalf("reported result edge = %+v", edge)
	}
	lineage := event(ledger.KindLineageResolved, ledger.LineageResolved{
		ParentCallID: "parent", ParentTaskID: "tsk_parent", CallID: "call_1", Origin: "exact", Score: 0.9, RuleVersion: "lineage.v3",
	})
	lineage.ActionID = ""
	edges = projection.Edges(lineage)
	if len(edges) != 1 || edges[0].Relation != ledger.RelationContinuation || edges[0].To != "act_model_call_1" {
		t.Fatalf("continuation edge = %+v", edges)
	}
	lineage.Payload = ledger.MustMarshal(ledger.LineageResolved{
		ParentCallID: "parent", ParentTaskID: "tsk_parent", CallID: "call_1", Delegation: true, Origin: "native", RuleVersion: "lineage.v3",
	})
	if edges = projection.Edges(lineage); len(edges) != 1 || edges[0].Relation != ledger.RelationDelegation {
		t.Fatalf("delegation edge = %+v", edges)
	}
}

func TestGateFindingsSkipNonFindingsAndFillDefaults(t *testing.T) {
	if findings := projection.GateFindings(&ledger.Event{Kind: ledger.KindTaskStarted}); findings != nil {
		t.Fatalf("non-gate event produced findings: %+v", findings)
	}
	bad := &ledger.Event{Kind: ledger.KindGateDecision, Payload: []byte("{")}
	if findings := projection.GateFindings(bad); findings != nil {
		t.Fatalf("malformed gate event produced findings: %+v", findings)
	}
	event := &ledger.Event{
		ID: "evt_gate", Kind: ledger.KindGateDecision,
		Payload: ledger.MustMarshal(ledger.GateDecision{Checks: []ledger.Check{
			{Status: "ok", Code: "ignored"},
			{Status: "finding"},
			{Status: "finding", Code: "prompt_injection", Detail: "detail"},
		}}),
	}
	findings := projection.GateFindings(event)
	if len(findings) != 1 {
		t.Fatalf("findings = %+v", findings)
	}
	finding := findings[0]
	if finding.Severity != threat.SeverityInfo || finding.Control != "record" || finding.Origin != observation.OriginEnvironment || finding.Sink != observation.SinkNone || finding.Fingerprint == "" {
		t.Fatalf("finding defaults = %+v", finding)
	}
}
