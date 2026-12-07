package state

import (
	"github.com/yv1ing/SafeAgent/internal/ledger"
)

func Reduce(previous *State, event *ledger.Event) (*State, error) {
	state := clone(previous)
	state.Version = event.Seq
	state.HeadEvent = event.ID
	state.UpdatedAt = event.At
	switch event.Kind {
	case ledger.KindTaskStarted:
		payload, err := ledger.DecodePayload[ledger.TaskStarted](event)
		if err != nil {
			return nil, err
		}
		state.ProjectID, state.AgentKeyID, state.TaskID = payload.ProjectID, payload.AgentKeyID, event.TaskID
		state.Open = true
	case ledger.KindTaskEnded:
		payload, err := ledger.DecodePayload[ledger.TaskEnded](event)
		if err != nil {
			return nil, err
		}
		state.Open = false
		state.Interrupted = payload.Outcome == "interrupted"
	case ledger.KindInstanceStarted:
		payload, err := ledger.DecodePayload[ledger.InstanceStarted](event)
		if err != nil {
			return nil, err
		}
		state.TaskID, state.DefinitionID, state.Kind = payload.TaskID, payload.DefinitionID, payload.Kind
		state.Open = true
	case ledger.KindInstanceEnded:
		payload, err := ledger.DecodePayload[ledger.InstanceEnded](event)
		if err != nil {
			return nil, err
		}
		state.Open = false
		state.Interrupted = payload.Outcome == "interrupted"
	case ledger.KindTurnStarted, ledger.KindTurnEnded,
		ledger.KindLineageResolved, ledger.KindLineageUnresolved:
		// Lifecycle and lineage are projection inputs; they do not change the security state.
	case ledger.KindContentObserved:
		payload, err := ledger.DecodePayload[ledger.ContentObserved](event)
		if err != nil {
			return nil, err
		}
		state.Expected++
		state.Observed++
		for _, ref := range append(append([]ledger.Ref{}, event.Inputs...), event.Outputs...) {
			integrity, confidentiality := eventLabel(payload.Labels, ref.Segment, payload.Integrity, payload.Confidentiality)
			mergeLabel(state, ref.Segment, integrity, confidentiality)
		}
		if event.ActionID != "" {
			markObserved(state, event.ActionID)
		}
	case ledger.KindContextAssembled:
		payload, err := ledger.DecodePayload[ledger.ContextAssembled](event)
		if err != nil {
			return nil, err
		}
		state.Expected++
		state.Observed++
		for _, ref := range event.Inputs {
			integrity, confidentiality := eventLabel(payload.Labels, ref.Segment, ledger.IntegrityTrusted, ledger.ConfidentialityPrivate)
			mergeLabel(state, ref.Segment, integrity, confidentiality)
		}
		for _, ref := range event.Outputs {
			integrity, confidentiality := eventLabel(payload.Labels, ref.Segment, ledger.IntegrityUntrusted, ledger.ConfidentialityPublic)
			mergeLabel(state, ref.Segment, integrity, confidentiality)
		}
	case ledger.KindContextCompacted:
		payload, err := ledger.DecodePayload[ledger.ContextCompacted](event)
		if err != nil {
			return nil, err
		}
		state.Expected++
		state.Observed++
		for _, id := range payload.DroppedConstraints {
			state.Obligations = append(state.Obligations, Obligation{
				ID: "obl_" + event.ID + "_" + id, Kind: "constraint_survival", Subject: id,
				Requires: "repair", State: "violated", Deadline: "task.end",
			})
		}
	case ledger.KindModelCallProposed:
		payload, err := ledger.DecodePayload[ledger.ActionProposed](event)
		if err != nil {
			return nil, err
		}
		if payload.ActionType != ledger.ActionModel {
			break
		}
		state.Expected++
		if payload.CallID != "" {
			state.NextCallSeq++
		}
		state.Actions[payload.ActionID] = Action{ID: payload.ActionID, Type: ledger.ActionModel, CallID: payload.CallID, Status: "proposed"}
	case ledger.KindModelAttempt:
		// Attempts are child records of the model call and never change instance state.
	case ledger.KindToolCallProposed:
		payload, err := ledger.DecodePayload[ledger.ActionProposed](event)
		if err != nil {
			return nil, err
		}
		state.Expected++
		state.Actions[payload.ActionID] = Action{ID: payload.ActionID, Type: ledger.ActionTool, CallID: payload.CallID, Status: "proposed"}
	case ledger.KindModelCallExecuted, ledger.KindToolCallExecuted:
		payload, err := ledger.DecodePayload[ledger.ActionExecuted](event)
		if err != nil {
			return nil, err
		}
		action, found := state.Actions[payload.ActionID]
		if !found {
			break
		}
		action.Status = "executed"
		if payload.Blocked {
			action.Status = "blocked"
		}
		state.Actions[payload.ActionID] = action
		markObserved(state, payload.ActionID)
		if payload.Blocked {
			state.Risk.Score += 0.5
		}
		if payload.ErrorCode != "" {
			state.Risk.Score += 0.05
		}
	case ledger.KindToolCallUnobserved:
		payload, err := ledger.DecodePayload[ledger.ToolUnobserved](event)
		if err != nil {
			return nil, err
		}
		action, found := state.Actions[payload.ActionID]
		if !found {
			break
		}
		action.Status = "unobserved"
		state.Actions[payload.ActionID] = action
		markObserved(state, payload.ActionID)
		state.Gaps++
		state.Risk.Score += 0.1
	case ledger.KindToolResultObserved:
		// The matching tool call executed event owns the state transition.
	case ledger.KindToolCallAuthorized:
		payload, err := ledger.DecodePayload[ledger.ActionAuthorized](event)
		if err != nil {
			return nil, err
		}
		action, found := state.Actions[payload.ActionID]
		if !found {
			break
		}
		switch payload.Decision {
		case "block":
			action.Status = "blocked"
			markObserved(state, payload.ActionID)
		case "require_approval":
			action.Status = "awaiting_approval"
		default:
			action.Status = "authorized"
			action.ApprovalID = payload.ApprovalID
			if payload.Capability != "" {
				grantCapability(state, Capability{ID: payload.Capability, SourceEvent: event.ID})
			}
		}
		state.Actions[payload.ActionID] = action
	case ledger.KindDelegationSpawn:
		payload, err := ledger.DecodePayload[ledger.DelegationSpawn](event)
		if err != nil {
			return nil, err
		}
		state.Expected++
		state.Observed++
		for _, label := range payload.Labels {
			mergeLabel(state, label.Segment, label.Integrity, label.Confidentiality)
		}
		for _, capability := range payload.Capabilities {
			grantCapability(state, Capability{
				ID: capability, Delegated: true, ChildInstance: payload.ChildInstance, SourceEvent: event.ID,
			})
		}
	case ledger.KindDelegationReturn:
		payload, err := ledger.DecodePayload[ledger.DelegationReturn](event)
		if err != nil {
			return nil, err
		}
		state.Expected++
		state.Observed++
		for _, label := range payload.Labels {
			mergeLabel(state, label.Segment, label.Integrity, label.Confidentiality)
		}
		kept := state.Capabilities[:0]
		for _, capability := range state.Capabilities {
			if capability.Delegated && capability.ChildInstance == payload.ChildInstance {
				continue
			}
			kept = append(kept, capability)
		}
		state.Capabilities = kept
	case ledger.KindPolicyChange:
		payload, err := ledger.DecodePayload[ledger.PolicyChange](event)
		if err != nil {
			return nil, err
		}
		state.PolicyVersion, state.PolicyHash = payload.Version, payload.Hash
		state.RulesVersion, state.RulesHash = payload.RulesVersion, payload.RulesHash
		if len(payload.RedactionRules) > 0 {
			state.RedactionRules = payload.RedactionRules
		}
	case ledger.KindModelChange:
		payload, err := ledger.DecodePayload[ledger.ModelChange](event)
		if err != nil {
			return nil, err
		}
		state.Model = payload.PublicModel
	case ledger.KindApprovalRequested:
		payload, err := ledger.DecodePayload[ledger.ApprovalRequested](event)
		if err != nil {
			return nil, err
		}
		state.Approvals[payload.ApprovalID] = Approval{
			ID: payload.ApprovalID, InvocationHash: payload.InvocationHash,
			State: "pending", ExpiresAt: payload.ExpiresAt,
		}
	case ledger.KindApprovalGranted:
		payload, err := ledger.DecodePayload[ledger.ApprovalGranted](event)
		if err != nil {
			return nil, err
		}
		approval, found := state.Approvals[payload.ApprovalID]
		if !found {
			break
		}
		approval.InvocationHash, approval.State = payload.InvocationHash, "granted"
		approval.Approver, approval.ExpiresAt = payload.Approver, payload.ExpiresAt
		state.Approvals[payload.ApprovalID] = approval
	case ledger.KindApprovalDenied:
		payload, err := ledger.DecodePayload[ledger.ApprovalDenied](event)
		if err != nil {
			return nil, err
		}
		approval, found := state.Approvals[payload.ApprovalID]
		if !found {
			break
		}
		approval.State = "denied"
		state.Approvals[payload.ApprovalID] = approval
	case ledger.KindApprovalConsumed:
		payload, err := ledger.DecodePayload[ledger.ApprovalConsumed](event)
		if err != nil {
			return nil, err
		}
		approval, found := state.Approvals[payload.ApprovalID]
		if !found {
			break
		}
		approval.State, approval.ExecutionCount = "consumed", payload.ExecutionCount
		state.Approvals[payload.ApprovalID] = approval
	case ledger.KindCaptureHeartbeat:
		payload, err := ledger.DecodePayload[ledger.CaptureHeartbeat](event)
		if err != nil {
			return nil, err
		}
		if payload.Gap > 0 {
			state.Gaps += payload.Gap
		}
	case ledger.KindGateDecision:
		payload, err := ledger.DecodePayload[ledger.GateDecision](event)
		if err != nil {
			return nil, err
		}
		if payload.Blocked {
			state.Risk.Score += 0.5
		}
		if payload.ActionID != "" {
			if action, found := state.Actions[payload.ActionID]; found {
				if payload.Blocked {
					action.Status = "blocked"
					markObserved(state, payload.ActionID)
				} else if action.Status == "proposed" {
					action.Status = "authorized"
				}
				state.Actions[payload.ActionID] = action
			}
		}
		if payload.Terminal && payload.ActionID != "" {
			markObserved(state, payload.ActionID)
		}
		for _, check := range payload.Checks {
			if check.Severity == "high" {
				state.Risk.MaxSeverity = "high"
				state.Risk.Score += 1
			} else if check.Severity == "medium" && state.Risk.MaxSeverity != "high" {
				state.Risk.MaxSeverity = "medium"
				state.Risk.Score += 0.3
			}
		}
	case ledger.KindResponseDeleted:
		payload, err := ledger.DecodePayload[ledger.ResponseDeleted](event)
		if err != nil {
			return nil, err
		}
		if state.DeletedResponses == nil {
			state.DeletedResponses = map[string]bool{}
		}
		state.DeletedResponses[payload.ResponseID] = true
	}
	state.Coverage = coverageOf(state)
	if state.Risk.Score > 10 {
		state.Risk.Score = 10
	}
	return state, nil
}
