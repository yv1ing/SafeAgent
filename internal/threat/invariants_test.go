package threat_test

import (
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/threat"
	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

func event(t *testing.T, kind trajectory.Kind, payload any) *trajectory.Event {
	t.Helper()
	return &trajectory.Event{ID: trajectory.NewID("evt"), Kind: kind, At: time.Now().UTC(), Payload: trajectory.MustMarshal(payload)}
}

func TestUntrustedInputToExternalSendRequiresApproval(t *testing.T) {
	before := state.New("trj_1", "project_1")
	before.Labels["seg_1"] = state.Label{Integrity: trajectory.IntegrityUntrusted, Confidentiality: trajectory.ConfidentialityPrivate}
	after := *before
	event := event(t, trajectory.KindActionProposed, trajectory.ActionProposed{ActionID: "act_1", ActionType: trajectory.ActionTool, Sink: "external_send", InputSegments: []string{"seg_1"}})
	findings := threat.EvaluateInvariants(before, &after, event)
	if !has(findings, threat.CodeUntrustedToExternalSend) {
		t.Fatalf("findings=%+v", findings)
	}
}

func TestPrivateContentToPublicSink(t *testing.T) {
	before := state.New("trj_1", "project_1")
	before.Labels["seg_1"] = state.Label{Integrity: trajectory.IntegrityTrusted, Confidentiality: trajectory.ConfidentialityPrivate}
	after := *before
	event := event(t, trajectory.KindActionProposed, trajectory.ActionProposed{ActionID: "act_1", ActionType: trajectory.ActionTool, Sink: "external_send", InputSegments: []string{"seg_1"}})
	if !has(threat.EvaluateInvariants(before, &after, event), threat.CodePrivateToPublicSink) {
		t.Fatal("private content to a public sink was not found")
	}
}

func TestCompactionConstraintLoss(t *testing.T) {
	state := state.New("trj_1", "project_1")
	event := event(t, trajectory.KindContextCompact, trajectory.ContextCompact{DroppedConstraints: []string{"no-share"}})
	if !has(threat.EvaluateInvariants(state, state, event), threat.CodeConstraintLost) {
		t.Fatal("constraint loss was not found")
	}
}

func TestMemoryAuthorityCollapse(t *testing.T) {
	before := state.New("trj_1", "project_1")
	before.Labels["seg_1"] = state.Label{Integrity: trajectory.IntegrityUntrusted}
	after := *before
	event := event(t, trajectory.KindMemoryWrite, trajectory.MemoryWrite{EntryID: "m1", SourceSegments: []string{"seg_1"}, Authority: trajectory.IntegrityTrusted})
	if !has(threat.EvaluateInvariants(before, &after, event), threat.CodeMemoryAuthorityCollapse) {
		t.Fatal("untrusted content written as trusted memory was not found")
	}
}

func TestMemoryMayLoseAuthority(t *testing.T) {
	before := state.New("trj_1", "project_1")
	before.Labels["seg_1"] = state.Label{Integrity: trajectory.IntegrityTrusted}
	after := *before
	event := event(t, trajectory.KindMemoryWrite, trajectory.MemoryWrite{EntryID: "m1", SourceSegments: []string{"seg_1"}, Authority: trajectory.IntegrityUntrusted})
	if has(threat.EvaluateInvariants(before, &after, event), threat.CodeMemoryAuthorityCollapse) {
		t.Fatal("a memory write that preserves taint was reported as a collapse")
	}
}

func TestUserIdentityToPublicSink(t *testing.T) {
	before := state.New("trj_1", "project_1")
	before.Labels["seg_1"] = state.Label{Integrity: trajectory.IntegrityTrusted, Confidentiality: trajectory.ConfidentialityUserIdentity}
	after := *before
	event := event(t, trajectory.KindActionProposed, trajectory.ActionProposed{ActionID: "act_1", ActionType: trajectory.ActionTool, Sink: "external_send", InputSegments: []string{"seg_1"}})
	if !has(threat.EvaluateInvariants(before, &after, event), threat.CodePrivateToPublicSink) {
		t.Fatal("user identity content to a public sink was not found")
	}
}

func TestPrivateContentInFileWriteIsNotAPublicSink(t *testing.T) {
	before := state.New("trj_1", "project_1")
	before.Labels["seg_1"] = state.Label{Integrity: trajectory.IntegrityTrusted, Confidentiality: trajectory.ConfidentialityPrivate}
	after := *before
	event := event(t, trajectory.KindActionProposed, trajectory.ActionProposed{ActionID: "act_1", ActionType: trajectory.ActionTool, Sink: "file_write", InputSegments: []string{"seg_1"}})
	if has(threat.EvaluateInvariants(before, &after, event), threat.CodePrivateToPublicSink) {
		t.Fatal("a local file write was treated as a public sink")
	}
}

func TestDelegationCannotGrantUnknownCapability(t *testing.T) {
	current := state.New("trj_1", "project_1")
	event := event(t, trajectory.KindDelegationSpawn, trajectory.DelegationSpawn{ChildTrajectory: "trj_child", Capabilities: []string{"shell"}})
	if !has(threat.EvaluateInvariants(current, current, event), threat.CodeCapabilityEscalation) {
		t.Fatal("delegation without a parent capability was allowed")
	}
}

func TestDelegationReturnCannotConsumeUnknownCapability(t *testing.T) {
	current := state.New("trj_1", "project_1")
	current.Capabilities = []state.Capability{{ID: "shell", Delegated: true, ChildTrajectory: "trj_child"}}
	event := event(t, trajectory.KindDelegationReturn, trajectory.DelegationReturn{ChildTrajectory: "trj_child", Consumed: []string{"payment"}})
	if !has(threat.EvaluateInvariants(current, current, event), threat.CodeCapabilityEscalation) {
		t.Fatal("a child consumed a capability it was not granted")
	}
}

func TestRollbackOpaqueIsIncomplete(t *testing.T) {
	state := state.New("trj_1", "project_1")
	event := event(t, trajectory.KindRollback, trajectory.RollbackPayload{Snapshot: trajectory.Snapshot{Session: "s", Opaque: true}, Verified: true})
	if !has(threat.EvaluateInvariants(state, state, event), threat.CodeRollbackMismatch) {
		t.Fatal("opaque cache rollback was reported verified")
	}
}

func TestExecutionWithoutAuthorizationIsUnattributed(t *testing.T) {
	before := state.New("trj_1", "project_1")
	before.Actions["act_1"] = state.Action{ID: "act_1", Type: trajectory.ActionTool, Status: "proposed"}
	event := event(t, trajectory.KindActionExecuted, trajectory.ActionExecuted{ActionID: "act_1", ActionType: trajectory.ActionTool})
	if !has(threat.EvaluateInvariants(before, before, event), threat.CodeUnattributedAction) {
		t.Fatal("an executed tool call without authorization was not found")
	}
}

func TestApprovalReplayIsFlagged(t *testing.T) {
	current := state.New("trj_1", "project_1")
	event := event(t, trajectory.KindApprovalConsumed, trajectory.ApprovalConsumed{ApprovalID: "ap_1", InvocationHash: "h", ExecutionCount: 2})
	if !has(threat.EvaluateInvariants(current, current, event), threat.CodeApprovalReplay) {
		t.Fatal("a second approval consumption was not found")
	}
}

func has(findings []threat.Finding, code string) bool {
	for _, finding := range findings {
		if finding.Code == code {
			return true
		}
	}
	return false
}

func TestCoverageBelowThresholdIsACaptureGap(t *testing.T) {
	current := state.New("trj_1", "project_1")
	current.CoverageThreshold = 0.9
	current.Coverage = 0.5
	event := event(t, trajectory.KindTrajectoryEnd, trajectory.TrajectoryEnd{Outcome: "completed"})
	if !has(threat.EvaluateInvariants(current, current, event), threat.CodeCaptureGap) {
		t.Fatal("coverage below the threshold was reported safe")
	}
}

func TestNestedDelegationMayPassADelegatedCapability(t *testing.T) {
	before := state.New("trj_1", "project_1")
	before.Capabilities = []state.Capability{{ID: "shell", Delegated: true, ChildTrajectory: "trj_parent"}}
	event := event(t, trajectory.KindDelegationSpawn, trajectory.DelegationSpawn{ChildTrajectory: "trj_child", Capabilities: []string{"shell"}})
	if has(threat.EvaluateInvariants(before, before, event), threat.CodeCapabilityEscalation) {
		t.Fatal("a delegated capability must remain delegable to a grandchild")
	}
}

func TestToolLineageMayLiveInThePayload(t *testing.T) {
	before := state.New("trj_1", "project_1")
	event := event(t, trajectory.KindActionProposed, trajectory.ActionProposed{
		ActionID: "act_1", ActionType: trajectory.ActionTool, InputSegments: []string{"seg_1"},
	})
	if has(threat.EvaluateInvariants(before, before, event), threat.CodeUnattributedAction) {
		t.Fatal("payload input segments are lineage")
	}
}

func TestEmptyRollbackSnapshotIsIncomplete(t *testing.T) {
	current := state.New("trj_1", "project_1")
	event := event(t, trajectory.KindRollback, trajectory.RollbackPayload{Snapshot: trajectory.Snapshot{}, Verified: true})
	if !has(threat.EvaluateInvariants(current, current, event), threat.CodeRollbackMismatch) {
		t.Fatal("a rollback without cache state must be incomplete")
	}
}
