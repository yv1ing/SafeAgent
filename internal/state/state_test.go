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

func TestReducerRetainsAndUnionsTaint(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
	first := event(t, ledger.KindContentObserved, ledger.ContentObserved{
		Source: "client", Integrity: ledger.IntegrityTrusted, Confidentiality: ledger.ConfidentialityPrivate,
		Labels: []ledger.LabelRef{{Content: "seg_1", Integrity: ledger.IntegrityUntrusted, Confidentiality: ledger.ConfidentialityPrivate, Taint: []string{"instruction"}}},
	})
	first.Outputs = []ledger.Ref{{Content: "seg_1"}}
	var err error
	current, err = state.Reduce(current, first)
	if err != nil {
		t.Fatal(err)
	}
	second := event(t, ledger.KindContentObserved, ledger.ContentObserved{
		Source: "client", Integrity: ledger.IntegrityTrusted, Confidentiality: ledger.ConfidentialityPublic,
		Labels: []ledger.LabelRef{{Content: "seg_1", Integrity: ledger.IntegrityTrusted, Confidentiality: ledger.ConfidentialityPublic, Taint: []string{"personal", "instruction"}}},
	})
	second.Outputs = []ledger.Ref{{Content: "seg_1"}}
	current, err = state.Reduce(current, second)
	if err != nil {
		t.Fatal(err)
	}
	label := current.Label("seg_1")
	if label.Integrity != ledger.IntegrityUntrusted || len(label.Taint) != 2 || label.Taint[0] != "instruction" || label.Taint[1] != "personal" {
		t.Fatalf("merged taint label = %+v", label)
	}
}

func reduceAll(t *testing.T, current *state.State, events ...*ledger.Event) *state.State {
	t.Helper()
	for _, item := range events {
		next, err := state.Reduce(current, item)
		if err != nil {
			t.Fatalf("reduce %s: %v", item.Kind, err)
		}
		current = next
	}
	return current
}

func TestReduceTracksLifecycleContextAndSettings(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
	started := event(t, ledger.KindTaskStarted, ledger.TaskStarted{ProjectID: "project_2", AgentKeyID: "key_2"})
	started.TaskID = "tsk_2"
	context := event(t, ledger.KindContextAssembled, ledger.ContextAssembled{Kind: "request", Labels: []ledger.LabelRef{
		{Content: "seg_in", Integrity: ledger.IntegrityUntrusted, Confidentiality: ledger.ConfidentialitySecret, Taint: []string{"instruction"}},
		{Content: "seg_out", Integrity: ledger.IntegrityTrusted, Confidentiality: ledger.ConfidentialityPrivate},
	}})
	context.Inputs = []ledger.Ref{{Content: "seg_in"}}
	context.Outputs = []ledger.Ref{{Content: "seg_out"}}
	rules := []byte(`[{"id":"r"}]`)
	policy := event(t, ledger.KindPolicyChange, ledger.PolicyChange{
		Version: 2, Hash: "policy-hash", RulesVersion: 3, RulesHash: "rules-hash", RedactionRules: rules,
	})
	model := event(t, ledger.KindModelChange, ledger.ModelChange{PublicModel: "gpt-x"})
	instance := event(t, ledger.KindInstanceStarted, ledger.InstanceStarted{
		TaskID: "tsk_2", DefinitionID: "def_2", Kind: "worker", Capabilities: []string{"read_file", "read_file"},
	})
	current = reduceAll(t, current, started, context, policy, model, instance)

	if !current.Open || current.ProjectID != "project_2" || current.AgentKeyID != "key_2" || current.TaskID != "tsk_2" {
		t.Fatalf("task start was not applied: %+v", current)
	}
	if current.DefinitionID != "def_2" || current.Kind != "worker" || len(current.Capabilities) != 1 {
		t.Fatalf("instance start was not deduplicated: %+v", current)
	}
	if label := current.Label("seg_in"); label.Integrity != ledger.IntegrityUntrusted || label.Confidentiality != ledger.ConfidentialitySecret || len(label.Taint) != 1 {
		t.Fatalf("input context label = %+v", label)
	}
	if label := current.Label("seg_out"); label.Integrity != ledger.IntegrityTrusted || label.Confidentiality != ledger.ConfidentialityPrivate {
		t.Fatalf("output context label = %+v", label)
	}
	if current.Expected != 1 || current.Observed != 1 || current.Coverage != 1 {
		t.Fatalf("context coverage = expected %d observed %d coverage %v", current.Expected, current.Observed, current.Coverage)
	}
	if current.PolicyVersion != 2 || current.PolicyHash != "policy-hash" || current.RulesVersion != 3 || current.RulesHash != "rules-hash" || string(current.RedactionRules) != string(rules) {
		t.Fatalf("policy settings = %+v", current)
	}
	if current.Model != "gpt-x" {
		t.Fatalf("model = %q", current.Model)
	}

	withoutRules := &ledger.Event{ID: ledger.NewID("evt"), Kind: ledger.KindPolicyChange, At: time.Now().UTC(),
		Payload: []byte(`{"version":4,"hash":"next","rules_version":3,"rules_hash":"rules-hash"}`)}
	current = reduceAll(t, current, withoutRules)
	if string(current.RedactionRules) != string(rules) || current.PolicyVersion != 4 || current.RulesVersion != 3 {
		t.Fatalf("policy change without rules replaced them: %+v", current)
	}

	ended := event(t, ledger.KindTaskEnded, ledger.TaskEnded{Outcome: "interrupted"})
	current = reduceAll(t, current, ended)
	if current.Open || !current.Interrupted {
		t.Fatalf("task end = %+v", current)
	}
}

func TestReduceActionLifecycleAndRisk(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
	current = reduceAll(t, current,
		event(t, ledger.KindModelCallProposed, ledger.ActionProposed{ActionID: "act_model", ActionType: ledger.ActionModel, CallID: "call_1"}),
		event(t, ledger.KindToolCallProposed, ledger.ActionProposed{ActionID: "act_tool", ActionType: ledger.ActionTool, CallID: "call_1"}),
		event(t, ledger.KindToolCallProposed, ledger.ActionProposed{ActionID: "act_unobserved", ActionType: ledger.ActionTool, CallID: "call_1"}),
	)
	if current.NextCallSeq != 1 || current.Expected != 3 || len(current.Actions) != 3 {
		t.Fatalf("proposed actions = %+v", current)
	}

	current = reduceAll(t, current,
		event(t, ledger.KindToolCallAuthorized, ledger.ActionAuthorized{ActionID: "act_tool", Decision: "require_approval"}),
	)
	if action := current.Actions["act_tool"]; action.Status != "awaiting_approval" || len(current.Capabilities) != 0 {
		t.Fatalf("approval action = %+v capabilities=%+v", action, current.Capabilities)
	}

	current = reduceAll(t, current,
		event(t, ledger.KindToolCallAuthorized, ledger.ActionAuthorized{ActionID: "act_tool", Decision: "allow", Capability: "shell", ApprovalID: "ap_1"}),
		event(t, ledger.KindToolCallExecuted, ledger.ActionExecuted{ActionID: "act_tool", ActionType: ledger.ActionTool, Blocked: true, ErrorCode: "blocked"}),
		event(t, ledger.KindToolCallUnobserved, ledger.ToolUnobserved{ActionID: "act_unobserved", Reason: "no result"}),
	)
	if action := current.Actions["act_tool"]; action.Status != "blocked" || !action.Observed || action.ApprovalID != "ap_1" {
		t.Fatalf("executed action = %+v", action)
	}
	if len(current.Capabilities) != 1 || current.Capabilities[0].ID != "shell" {
		t.Fatalf("authorized capability = %+v", current.Capabilities)
	}
	if action := current.Actions["act_unobserved"]; action.Status != "unobserved" || !action.Observed || current.Gaps != 1 {
		t.Fatalf("unobserved action = %+v gaps=%d", action, current.Gaps)
	}
	if action := current.Actions["act_model"]; action.Status != "proposed" || action.Observed {
		t.Fatalf("untouched model action = %+v", action)
	}
	if current.Risk.Score != 0.65 {
		t.Fatalf("risk before gate = %+v", current.Risk)
	}

	current.Risk.Score = 9.8
	current.Actions["act_decision"] = state.Action{ID: "act_decision", CallID: "call_1", Status: "proposed"}
	decision := event(t, ledger.KindGateDecision, ledger.GateDecision{
		DecisionID: "dec_1", Blocked: true, Terminal: true, ActionID: "act_decision", CallID: "call_1",
		Checks: []ledger.Check{{Severity: "high"}, {Severity: "high"}, {Severity: "medium"}},
	})
	current = reduceAll(t, current, decision)
	if current.Risk.Score != 10 || current.Risk.MaxSeverity != "high" {
		t.Fatalf("risk cap = %+v", current.Risk)
	}
	if action := current.Actions["act_decision"]; action.Status != "blocked" || !action.Observed {
		t.Fatalf("gate decision action = %+v", action)
	}

	medium := state.New("agi_1", "tsk_1", "project_1")
	medium = reduceAll(t, medium,
		event(t, ledger.KindToolCallProposed, ledger.ActionProposed{ActionID: "act_1", ActionType: ledger.ActionTool}),
		event(t, ledger.KindGateDecision, ledger.GateDecision{DecisionID: "dec_2", ActionID: "act_1", Checks: []ledger.Check{{Severity: "medium"}}}),
	)
	if action := medium.Actions["act_1"]; action.Status != "authorized" || action.Observed {
		t.Fatalf("non-blocking gate decision = %+v", action)
	}
	if medium.Risk.MaxSeverity != "medium" || medium.Risk.Score != 0.3 {
		t.Fatalf("medium risk = %+v", medium.Risk)
	}
}

func TestReducerRejectsMalformedPayloadsAndClampsCoverage(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
	malformed := &ledger.Event{ID: "evt_bad", Kind: ledger.KindContentObserved, Payload: []byte("{")}
	if _, err := state.Reduce(current, malformed); err == nil {
		t.Fatal("a malformed payload was accepted")
	}
	current.Expected, current.Observed = 1, 3
	current.Actions["act_1"] = state.Action{ID: "act_1", CallID: "call_1"}
	next := reduceAll(t, current, event(t, ledger.KindTurnStarted, ledger.TurnStarted{TaskID: "tsk_1"}))
	if next.Coverage != 1 {
		t.Fatalf("coverage was not clamped: %v", next.Coverage)
	}
	empty := state.New("agi_1", "tsk_1", "project_1")
	if empty.CoverageForCall("call_1") != 1 {
		t.Fatalf("empty coverage for call = %v", empty.CoverageForCall("call_1"))
	}
}

func TestStateHashIgnoresTheUpdateTimestamp(t *testing.T) {
	first := state.New("agi_1", "tsk_1", "project_1")
	second := state.New("agi_1", "tsk_1", "project_1")
	first.UpdatedAt = time.Unix(1, 0).UTC()
	second.UpdatedAt = time.Unix(2, 0).UTC()
	firstHash, err := state.Hash(first)
	if err != nil {
		t.Fatal(err)
	}
	secondHash, err := state.Hash(second)
	if err != nil {
		t.Fatal(err)
	}
	if firstHash != secondHash {
		t.Fatalf("timestamps changed the state hash: %s != %s", firstHash, secondHash)
	}
}
