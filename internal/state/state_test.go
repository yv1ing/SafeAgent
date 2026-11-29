package state_test

import (
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

func event(t *testing.T, kind trajectory.Kind, payload any) *trajectory.Event {
	t.Helper()
	return &trajectory.Event{ID: trajectory.NewID("evt"), Kind: kind, At: time.Now().UTC(), Payload: trajectory.MustMarshal(payload)}
}

func TestReducerTracksLabelsAndCoverage(t *testing.T) {
	current := state.New("trj_1", "project_1")
	current, err := state.Reduce(current, event(t, trajectory.KindTrajectoryStart, trajectory.Start{ProjectID: "project_1", AgentKeyID: "key_1", CoverageThreshold: 0.9}))
	if err != nil {
		t.Fatal(err)
	}
	observation := event(t, trajectory.KindObservation, trajectory.Observation{Source: "tool", Integrity: trajectory.IntegrityUntrusted, Confidentiality: trajectory.ConfidentialityPrivate})
	observation.Outputs = []trajectory.Ref{{Segment: "seg_1", Role: "tool_result"}}
	current, err = state.Reduce(current, observation)
	if err != nil {
		t.Fatal(err)
	}
	if label := current.Label("seg_1"); label.Integrity != trajectory.IntegrityUntrusted || label.Confidentiality != trajectory.ConfidentialityPrivate {
		t.Fatalf("label=%+v", label)
	}
	proposed := event(t, trajectory.KindActionProposed, trajectory.ActionProposed{ActionID: "act_1", ActionType: trajectory.ActionTool, Sink: "external_send"})
	current, err = state.Reduce(current, proposed)
	if err != nil {
		t.Fatal(err)
	}
	if current.Coverage >= 1 {
		t.Fatalf("an unexecuted action must lower coverage: %+v", current)
	}
}

func TestObservationKeepsPerSegmentLabels(t *testing.T) {
	current := state.New("trj_1", "project_1")
	observation := event(t, trajectory.KindObservation, trajectory.Observation{
		Source: "client", Integrity: trajectory.IntegrityTrusted, Confidentiality: trajectory.ConfidentialityPrivate,
		Labels: []trajectory.LabelRef{
			{Segment: "seg_user", Integrity: trajectory.IntegrityTrusted, Confidentiality: trajectory.ConfidentialityUserIdentity},
			{Segment: "seg_tool", Integrity: trajectory.IntegrityUntrusted, Confidentiality: trajectory.ConfidentialityPrivate},
		},
	})
	observation.Outputs = []trajectory.Ref{{Segment: "seg_user"}, {Segment: "seg_tool"}}
	var err error
	current, err = state.Reduce(current, observation)
	if err != nil {
		t.Fatal(err)
	}
	if label := current.Label("seg_user"); label.Confidentiality != trajectory.ConfidentialityUserIdentity {
		t.Fatalf("user label=%+v", label)
	}
	if label := current.Label("seg_tool"); label.Integrity != trajectory.IntegrityUntrusted {
		t.Fatalf("tool label=%+v", label)
	}
}

func TestCoverageForCallIgnoresItsOpenActions(t *testing.T) {
	current := state.New("trj_1", "project_1")
	observation := event(t, trajectory.KindObservation, trajectory.Observation{Source: "client", Integrity: trajectory.IntegrityTrusted, Confidentiality: trajectory.ConfidentialityPrivate})
	observation.Outputs = []trajectory.Ref{{Segment: "seg_1"}}
	var err error
	current, err = state.Reduce(current, observation)
	if err != nil {
		t.Fatal(err)
	}
	current, err = state.Reduce(current, event(t, trajectory.KindActionProposed, trajectory.ActionProposed{ActionID: "act_1", ActionType: trajectory.ActionModel, CallID: "call_1"}))
	if err != nil {
		t.Fatal(err)
	}
	if current.Coverage >= 1 {
		t.Fatalf("the open action lowers stored coverage: %+v", current)
	}
	if coverage := current.CoverageForCall("call_1"); coverage != 1 {
		t.Fatalf("the call's own open action must not lower its gate coverage: %v", coverage)
	}
}

func TestReducerApprovalLifecycle(t *testing.T) {
	current := state.New("trj_1", "project_1")
	expiry := time.Now().Add(time.Hour)
	for _, payload := range []struct {
		kind trajectory.Kind
		data any
	}{
		{trajectory.KindApprovalRequested, trajectory.ApprovalRequested{ApprovalID: "ap_1", InvocationHash: "h", ExpiresAt: expiry}},
		{trajectory.KindApprovalGranted, trajectory.ApprovalGranted{ApprovalID: "ap_1", InvocationHash: "h", ExpiresAt: expiry}},
		{trajectory.KindApprovalConsumed, trajectory.ApprovalConsumed{ApprovalID: "ap_1", InvocationHash: "h", ExecutionCount: 1}},
	} {
		var err error
		current, err = state.Reduce(current, event(t, payload.kind, payload.data))
		if err != nil {
			t.Fatal(err)
		}
	}
	approval, found := current.Approval("ap_1")
	if !found || approval.State != "consumed" || approval.ExecutionCount != 1 {
		t.Fatalf("approval=%+v", approval)
	}
}

func TestAuthorizationGrantsTheCallCapability(t *testing.T) {
	current := state.New("trj_1", "project_1")
	var err error
	current, err = state.Reduce(current, event(t, trajectory.KindActionProposed, trajectory.ActionProposed{
		ActionID: "act_1", ActionType: trajectory.ActionTool, CallID: "call_1", ToolName: "shell", Target: "workspace",
	}))
	if err != nil {
		t.Fatal(err)
	}
	current, err = state.Reduce(current, event(t, trajectory.KindActionAuthorized, trajectory.ActionAuthorized{
		ActionID: "act_1", Decision: "allow", Capability: "shell",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(current.Capabilities) != 1 || current.Capabilities[0].ID != "shell" || current.Capabilities[0].Delegated {
		t.Fatalf("capabilities=%+v", current.Capabilities)
	}
}

func TestDelegationRecordsTheChildCapability(t *testing.T) {
	current := state.New("trj_1", "project_1")
	var err error
	current, err = state.Reduce(current, event(t, trajectory.KindDelegationSpawn, trajectory.DelegationSpawn{
		ChildTrajectory: "trj_child", Capabilities: []string{"shell"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(current.Capabilities) != 1 || current.Capabilities[0].ChildTrajectory != "trj_child" || !current.Capabilities[0].Delegated {
		t.Fatalf("capabilities=%+v", current.Capabilities)
	}
}

func TestInterruptedEndIsVisibleInState(t *testing.T) {
	current := state.New("trj_1", "project_1")
	var err error
	current, err = state.Reduce(current, event(t, trajectory.KindTrajectoryEnd, trajectory.TrajectoryEnd{Outcome: "interrupted"}))
	if err != nil {
		t.Fatal(err)
	}
	if current.Open || !current.Interrupted {
		t.Fatalf("state=%+v", current)
	}
}

func TestCoverageForCallExcludesAllUnobservedActions(t *testing.T) {
	current := state.New("trj_1", "project_1")
	current.Expected, current.Observed = 4, 1
	current.Actions["act_1"] = state.Action{ID: "act_1", CallID: "call_1", Status: "authorized"}
	current.Actions["act_2"] = state.Action{ID: "act_2", CallID: "call_1", Status: "proposed"}
	current.Actions["act_3"] = state.Action{ID: "act_3", CallID: "call_0", Status: "proposed"}
	if coverage := current.CoverageForCall("call_1"); coverage != 0.5 {
		t.Fatalf("only the current call's unfinished actions are excluded: %v", coverage)
	}
	if coverage := current.CoverageForCall("call_0"); coverage != 1.0/3.0 {
		t.Fatalf("an earlier call's unfinished action must stay in the denominator: %v", coverage)
	}
}

func TestDelegationReturnRevokesChildCapabilities(t *testing.T) {
	current := state.New("trj_1", "project_1")
	var err error
	current, err = state.Reduce(current, event(t, trajectory.KindDelegationSpawn, trajectory.DelegationSpawn{
		ChildTrajectory: "trj_child", Capabilities: []string{"shell"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	current, err = state.Reduce(current, event(t, trajectory.KindDelegationReturn, trajectory.DelegationReturn{
		ChildTrajectory: "trj_child", Consumed: []string{"shell"},
		ResultSegments: []string{"seg_result"},
		Labels:         []trajectory.LabelRef{{Segment: "seg_result", Integrity: trajectory.IntegrityUntrusted, Confidentiality: trajectory.ConfidentialityPrivate}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(current.Capabilities) != 0 {
		t.Fatalf("returned capabilities are still held: %+v", current.Capabilities)
	}
	if label := current.Label("seg_result"); label.Integrity != trajectory.IntegrityUntrusted || label.Confidentiality != trajectory.ConfidentialityPrivate {
		t.Fatalf("returned segment label=%+v", label)
	}
}

func TestMemoryReadCarriesConfidentiality(t *testing.T) {
	current := state.New("trj_1", "project_1")
	var err error
	current, err = state.Reduce(current, event(t, trajectory.KindMemoryRead, trajectory.MemoryRead{
		Segments: []string{"seg_memory"}, Integrity: trajectory.IntegrityTrusted,
		Confidentiality: trajectory.ConfidentialityUserIdentity,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if label := current.Label("seg_memory"); label.Confidentiality != trajectory.ConfidentialityUserIdentity {
		t.Fatalf("memory label=%+v", label)
	}
}

func TestMemoryConsolidationRevokesEntries(t *testing.T) {
	current := state.New("trj_1", "project_1")
	var err error
	current, err = state.Reduce(current, event(t, trajectory.KindMemoryWrite, trajectory.MemoryWrite{EntryID: "m1", Authority: trajectory.IntegrityTrusted}))
	if err != nil {
		t.Fatal(err)
	}
	current, err = state.Reduce(current, event(t, trajectory.KindMemoryConsolidate, trajectory.MemoryConsolidate{Revoked: []string{"m1"}}))
	if err != nil {
		t.Fatal(err)
	}
	if _, found := current.Memories["m1"]; found {
		t.Fatal("a revoked memory entry is still present")
	}
}

func TestStateHashIsDeterministic(t *testing.T) {
	current := state.New("trj_1", "project_1")
	current.Labels["seg_1"] = state.Label{Integrity: trajectory.IntegrityTrusted, Confidentiality: trajectory.ConfidentialityPrivate}
	first, err := state.Hash(current)
	if err != nil {
		t.Fatal(err)
	}
	second, err := state.Hash(current)
	if err != nil {
		t.Fatal(err)
	}
	if first == "" || first != second {
		t.Fatalf("first=%q second=%q", first, second)
	}
}

func TestRegistryChangeIsReduced(t *testing.T) {
	current := state.New("trj_1", "project_1")
	next, err := state.Reduce(current, event(t, trajectory.KindToolRegistryChange, trajectory.ToolRegistryChange{RegistryHash: "registry_1"}))
	if err != nil {
		t.Fatal(err)
	}
	if next.RegistryHash != "registry_1" {
		t.Fatalf("registry hash=%q", next.RegistryHash)
	}
}

func TestResponseDeletedIsReduced(t *testing.T) {
	current := state.New("trj_1", "project_1")
	next, err := state.Reduce(current, event(t, trajectory.KindResponseDeleted, trajectory.ResponseDeleted{ResponseID: "resp_1"}))
	if err != nil {
		t.Fatal(err)
	}
	if !next.DeletedResponses["resp_1"] {
		t.Fatalf("deleted responses=%v", next.DeletedResponses)
	}
}
