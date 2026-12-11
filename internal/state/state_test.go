package state_test

import (
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/state"
)

func event(t *testing.T, kind ledger.Kind, payload any) *ledger.Event {
	t.Helper()
	return &ledger.Event{ID: ledger.NewID("evt"), Kind: kind, At: time.Now().UTC(), Payload: ledger.MustMarshal(payload)}
}

func TestReducerTracksLabelsAndCoverage(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
	var err error
	current, err = state.Reduce(current, event(t, ledger.KindTaskStarted, ledger.TaskStarted{ProjectID: "project_1", AgentKeyID: "key_1"}))
	if err != nil {
		t.Fatal(err)
	}
	observation := event(t, ledger.KindContentObserved, ledger.ContentObserved{Source: "tool", Integrity: ledger.IntegrityUntrusted, Confidentiality: ledger.ConfidentialityPrivate})
	observation.Outputs = []ledger.Ref{{Content: "seg_1", Role: "tool_result"}}
	current, err = state.Reduce(current, observation)
	if err != nil {
		t.Fatal(err)
	}
	if label := current.Label("seg_1"); label.Integrity != ledger.IntegrityUntrusted || label.Confidentiality != ledger.ConfidentialityPrivate {
		t.Fatalf("label=%+v", label)
	}
	proposed := event(t, ledger.KindToolCallProposed, ledger.ActionProposed{ActionID: "act_1", ActionType: ledger.ActionTool, Sink: "external_send"})
	current, err = state.Reduce(current, proposed)
	if err != nil {
		t.Fatal(err)
	}
	if current.Coverage >= 1 {
		t.Fatalf("an unexecuted action must lower coverage: %+v", current)
	}
}

func TestSecretLabelIsNotDowngraded(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
	secret := event(t, ledger.KindContentObserved, ledger.ContentObserved{
		Source: "client", Integrity: ledger.IntegrityTrusted, Confidentiality: ledger.ConfidentialitySecret,
		Labels: []ledger.LabelRef{{Content: "seg_secret", Integrity: ledger.IntegrityTrusted, Confidentiality: ledger.ConfidentialitySecret}},
	})
	secret.Outputs = []ledger.Ref{{Content: "seg_secret"}}
	var err error
	current, err = state.Reduce(current, secret)
	if err != nil {
		t.Fatal(err)
	}
	public := event(t, ledger.KindContentObserved, ledger.ContentObserved{
		Source: "client", Integrity: ledger.IntegrityTrusted, Confidentiality: ledger.ConfidentialityPublic,
		Labels: []ledger.LabelRef{{Content: "seg_secret", Integrity: ledger.IntegrityTrusted, Confidentiality: ledger.ConfidentialityPublic}},
	})
	public.Outputs = []ledger.Ref{{Content: "seg_secret"}}
	current, err = state.Reduce(current, public)
	if err != nil {
		t.Fatal(err)
	}
	if label := current.Label("seg_secret"); label.Confidentiality != ledger.ConfidentialitySecret {
		t.Fatalf("a later public observation downgraded the secret label: %+v", label)
	}
	if !state.ConfidentialityAtLeast(ledger.ConfidentialitySecret, ledger.ConfidentialityPrivate) {
		t.Fatal("secret must be at least as restrictive as private")
	}
	if state.ConfidentialityAtLeast("top_secret", ledger.ConfidentialityPrivate) {
		t.Fatal("an unknown confidentiality value must not rank as restrictive")
	}
}

func TestObservationKeepsPerSegmentLabels(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
	observation := event(t, ledger.KindContentObserved, ledger.ContentObserved{
		Source: "client", Integrity: ledger.IntegrityTrusted, Confidentiality: ledger.ConfidentialityPrivate,
		Labels: []ledger.LabelRef{
			{Content: "seg_user", Integrity: ledger.IntegrityTrusted, Confidentiality: ledger.ConfidentialityUserIdentity},
			{Content: "seg_tool", Integrity: ledger.IntegrityUntrusted, Confidentiality: ledger.ConfidentialityPrivate},
		},
	})
	observation.Outputs = []ledger.Ref{{Content: "seg_user"}, {Content: "seg_tool"}}
	var err error
	current, err = state.Reduce(current, observation)
	if err != nil {
		t.Fatal(err)
	}
	if label := current.Label("seg_user"); label.Confidentiality != ledger.ConfidentialityUserIdentity {
		t.Fatalf("user label=%+v", label)
	}
	if label := current.Label("seg_tool"); label.Integrity != ledger.IntegrityUntrusted {
		t.Fatalf("tool label=%+v", label)
	}
}

func TestCoverageForCallIgnoresItsOpenActions(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
	observation := event(t, ledger.KindContentObserved, ledger.ContentObserved{Source: "client", Integrity: ledger.IntegrityTrusted, Confidentiality: ledger.ConfidentialityPrivate})
	observation.Outputs = []ledger.Ref{{Content: "seg_1"}}
	var err error
	current, err = state.Reduce(current, observation)
	if err != nil {
		t.Fatal(err)
	}
	current, err = state.Reduce(current, event(t, ledger.KindModelCallProposed, ledger.ActionProposed{ActionID: "act_1", ActionType: ledger.ActionModel, CallID: "call_1"}))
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

func TestAuthorizationGrantsTheCallCapability(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
	var err error
	current, err = state.Reduce(current, event(t, ledger.KindToolCallProposed, ledger.ActionProposed{
		ActionID: "act_1", ActionType: ledger.ActionTool, CallID: "call_1", ToolName: "shell", Target: "workspace",
	}))
	if err != nil {
		t.Fatal(err)
	}
	current, err = state.Reduce(current, event(t, ledger.KindToolCallAuthorized, ledger.ActionAuthorized{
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
	current := state.New("agi_1", "tsk_1", "project_1")
	var err error
	current, err = state.Reduce(current, event(t, ledger.KindDelegationSpawn, ledger.DelegationSpawn{
		ChildInstance: "agi_child", Capabilities: []string{"shell"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(current.Capabilities) != 1 || current.Capabilities[0].ChildInstance != "agi_child" || !current.Capabilities[0].Delegated {
		t.Fatalf("capabilities=%+v", current.Capabilities)
	}
}

func TestInterruptedEndIsVisibleInState(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
	var err error
	current, err = state.Reduce(current, event(t, ledger.KindInstanceEnded, ledger.InstanceEnded{Outcome: "interrupted"}))
	if err != nil {
		t.Fatal(err)
	}
	if current.Open || !current.Interrupted {
		t.Fatalf("state=%+v", current)
	}
}

func TestCoverageForCallExcludesAllUnobservedActions(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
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
	current := state.New("agi_1", "tsk_1", "project_1")
	var err error
	current, err = state.Reduce(current, event(t, ledger.KindDelegationSpawn, ledger.DelegationSpawn{
		ChildInstance: "agi_child", Capabilities: []string{"shell"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	current, err = state.Reduce(current, event(t, ledger.KindDelegationReturn, ledger.DelegationReturn{
		ChildInstance: "agi_child", Consumed: []string{"shell"},
		ResultContent: []string{"seg_result"},
		Labels:        []ledger.LabelRef{{Content: "seg_result", Integrity: ledger.IntegrityUntrusted, Confidentiality: ledger.ConfidentialityPrivate}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(current.Capabilities) != 0 {
		t.Fatalf("returned capabilities are still held: %+v", current.Capabilities)
	}
	if label := current.Label("seg_result"); label.Integrity != ledger.IntegrityUntrusted || label.Confidentiality != ledger.ConfidentialityPrivate {
		t.Fatalf("returned segment label=%+v", label)
	}
}

func TestStateHashIsDeterministic(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
	current.Labels["seg_1"] = state.Label{Integrity: ledger.IntegrityTrusted, Confidentiality: ledger.ConfidentialityPrivate}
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

func TestResponseDeletedIsReduced(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
	next, err := state.Reduce(current, event(t, ledger.KindResponseDeleted, ledger.ResponseDeleted{ResponseID: "resp_1"}))
	if err != nil {
		t.Fatal(err)
	}
	if !next.DeletedResponses["resp_1"] {
		t.Fatalf("deleted responses=%v", next.DeletedResponses)
	}
}

func TestInstanceStartedGrantsDeclaredCapabilities(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
	next, err := state.Reduce(current, event(t, ledger.KindInstanceStarted, ledger.InstanceStarted{
		TaskID: "tsk_1", DefinitionID: "def_1", Kind: "main", Capabilities: []string{"send_email", "read_file"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	held := map[string]bool{}
	for _, capability := range next.Capabilities {
		held[capability.ID] = true
	}
	if !held["send_email"] || !held["read_file"] || held["delete_file"] {
		t.Fatalf("capabilities=%+v", next.Capabilities)
	}
}
