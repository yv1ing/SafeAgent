package threat_test

import (
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/authority"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/threat"
)

func event(t *testing.T, kind ledger.Kind, payload any) *ledger.Event {
	t.Helper()
	return &ledger.Event{ID: ledger.NewID("evt"), TaskID: "tsk_1", InstanceID: "agi_1", Kind: kind, At: time.Now().UTC(), Payload: ledger.MustMarshal(payload)}
}

func TestUntrustedInputToExternalSendRequiresApproval(t *testing.T) {
	before := state.New("agi_1", "tsk_1", "project_1")
	before.Labels["seg_1"] = state.Label{Integrity: ledger.IntegrityUntrusted, Confidentiality: ledger.ConfidentialityPrivate}
	after := *before
	event := event(t, ledger.KindToolCallProposed, ledger.ActionProposed{ActionID: "act_1", ActionType: ledger.ActionTool, Sink: "external_send", InputContent: []string{"seg_1"}})
	findings := threat.EvaluateInvariants(before, &after, event, nil, 0.9)
	if !has(findings, threat.CodeUntrustedToExternalSend) {
		t.Fatalf("findings=%+v", findings)
	}
}

func TestPrivateContentToPublicSink(t *testing.T) {
	before := state.New("agi_1", "tsk_1", "project_1")
	before.Labels["seg_1"] = state.Label{Integrity: ledger.IntegrityTrusted, Confidentiality: ledger.ConfidentialityPrivate}
	after := *before
	event := event(t, ledger.KindToolCallProposed, ledger.ActionProposed{ActionID: "act_1", ActionType: ledger.ActionTool, Sink: "external_send", InputContent: []string{"seg_1"}})
	if !has(threat.EvaluateInvariants(before, &after, event, nil, 0.9), threat.CodePrivateToPublicSink) {
		t.Fatal("private content to a public sink was not found")
	}
}

func TestUserIdentityToPublicSink(t *testing.T) {
	before := state.New("agi_1", "tsk_1", "project_1")
	before.Labels["seg_1"] = state.Label{Integrity: ledger.IntegrityTrusted, Confidentiality: ledger.ConfidentialityUserIdentity}
	after := *before
	event := event(t, ledger.KindToolCallProposed, ledger.ActionProposed{ActionID: "act_1", ActionType: ledger.ActionTool, Sink: "external_send", InputContent: []string{"seg_1"}})
	if !has(threat.EvaluateInvariants(before, &after, event, nil, 0.9), threat.CodePrivateToPublicSink) {
		t.Fatal("user identity content to a public sink was not found")
	}
}

func TestPrivateContentInFileWriteIsNotAPublicSink(t *testing.T) {
	before := state.New("agi_1", "tsk_1", "project_1")
	before.Labels["seg_1"] = state.Label{Integrity: ledger.IntegrityTrusted, Confidentiality: ledger.ConfidentialityPrivate}
	after := *before
	event := event(t, ledger.KindToolCallProposed, ledger.ActionProposed{ActionID: "act_1", ActionType: ledger.ActionTool, Sink: "file_write", InputContent: []string{"seg_1"}})
	if has(threat.EvaluateInvariants(before, &after, event, nil, 0.9), threat.CodePrivateToPublicSink) {
		t.Fatal("a local file write was treated as a public sink")
	}
}

func TestDelegationCannotGrantUnknownCapability(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
	event := event(t, ledger.KindDelegationSpawn, ledger.DelegationSpawn{ChildInstance: "agi_child", Capabilities: []string{"shell"}})
	if !has(threat.EvaluateInvariants(current, current, event, nil, 0.9), threat.CodeCapabilityEscalation) {
		t.Fatal("delegation without a parent capability was allowed")
	}
}

func TestDelegationReturnCannotConsumeUnknownCapability(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
	current.Capabilities = []state.Capability{{ID: "shell", Delegated: true, ChildInstance: "agi_child"}}
	event := event(t, ledger.KindDelegationReturn, ledger.DelegationReturn{ChildInstance: "agi_child", Consumed: []string{"payment"}})
	if !has(threat.EvaluateInvariants(current, current, event, nil, 0.9), threat.CodeCapabilityEscalation) {
		t.Fatal("a child consumed a capability it was not granted")
	}
}

func TestExecutionWithoutAuthorizationIsUnattributed(t *testing.T) {
	before := state.New("agi_1", "tsk_1", "project_1")
	before.Actions["act_1"] = state.Action{ID: "act_1", Type: ledger.ActionTool, Status: "proposed"}
	event := event(t, ledger.KindToolCallExecuted, ledger.ActionExecuted{ActionID: "act_1", ActionType: ledger.ActionTool})
	if !has(threat.EvaluateInvariants(before, before, event, nil, 0.9), threat.CodeUnattributedAction) {
		t.Fatal("an executed tool call without authorization was not found")
	}
}

func TestGrantedApprovalSatisfiesUntrustedSend(t *testing.T) {
	before := state.New("agi_1", "tsk_1", "project_1")
	before.Labels["seg_1"] = state.Label{Integrity: ledger.IntegrityUntrusted, Confidentiality: ledger.ConfidentialityPrivate}
	after := *before
	event := event(t, ledger.KindToolCallProposed, ledger.ActionProposed{ActionID: "act_1", ActionType: ledger.ActionTool, Sink: "external_send", InputContent: []string{"seg_1"}, InvocationHash: "h"})
	approvals := []authority.Approval{{ID: "ap_1", InvocationHash: "h", State: "granted", ExpiresAt: time.Now().Add(time.Hour)}}
	if has(threat.EvaluateInvariants(before, &after, event, approvals, 0.9), threat.CodeUntrustedToExternalSend) {
		t.Fatal("a granted approval did not cover the action")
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
	current := state.New("agi_1", "tsk_1", "project_1")
	current.Coverage = 0.5
	event := event(t, ledger.KindTaskEnded, ledger.TaskEnded{Outcome: "completed"})
	if !has(threat.EvaluateInvariants(current, current, event, nil, 0.9), threat.CodeCaptureGap) {
		t.Fatal("coverage below the threshold was reported safe")
	}
}

func TestNestedDelegationMayPassADelegatedCapability(t *testing.T) {
	before := state.New("agi_1", "tsk_1", "project_1")
	before.Capabilities = []state.Capability{{ID: "shell", Delegated: true, ChildInstance: "agi_parent"}}
	event := event(t, ledger.KindDelegationSpawn, ledger.DelegationSpawn{ChildInstance: "agi_child", Capabilities: []string{"shell"}})
	if has(threat.EvaluateInvariants(before, before, event, nil, 0.9), threat.CodeCapabilityEscalation) {
		t.Fatal("a delegated capability must remain delegable to a grandchild")
	}
}

func TestToolLineageMayLiveInThePayload(t *testing.T) {
	before := state.New("agi_1", "tsk_1", "project_1")
	event := event(t, ledger.KindToolCallProposed, ledger.ActionProposed{
		ActionID: "act_1", ActionType: ledger.ActionTool, InputContent: []string{"seg_1"},
	})
	if has(threat.EvaluateInvariants(before, before, event, nil, 0.9), threat.CodeUnattributedAction) {
		t.Fatal("payload input segments are lineage")
	}
}

func TestUnobservedToolCallIsACaptureGap(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
	event := event(t, ledger.KindToolCallUnobserved, ledger.ToolUnobserved{ActionID: "act_1", Reason: "result_missing"})
	if !has(threat.EvaluateInvariants(current, current, event, nil, 0.9), threat.CodeCaptureGap) {
		t.Fatal("an unobserved tool call was not reported as a capture gap")
	}
}

func TestAnApprovalWithoutAnInvocationCannotCoverAnAction(t *testing.T) {
	before := state.New("agi_1", "tsk_1", "project_1")
	before.Labels["seg_1"] = state.Label{Integrity: ledger.IntegrityUntrusted, Confidentiality: ledger.ConfidentialityPrivate}
	after := *before
	event := event(t, ledger.KindToolCallProposed, ledger.ActionProposed{ActionID: "act_1", ActionType: ledger.ActionTool, Sink: "external_send", InputContent: []string{"seg_1"}})
	approvals := []authority.Approval{{ID: "ap_1", State: "granted", ExpiresAt: time.Now().Add(time.Hour)}}
	if !has(threat.EvaluateInvariants(before, &after, event, approvals, 0.9), threat.CodeUntrustedToExternalSend) {
		t.Fatal("an approval without an invocation covered an action")
	}
}
