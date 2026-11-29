package state

import (
	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

func Reduce(previous *State, event *trajectory.Event) (*State, error) {
	state := clone(previous)
	state.Version = event.Seq
	state.HeadEvent = event.ID
	state.UpdatedAt = event.At
	switch event.Kind {
	case trajectory.KindTrajectoryStart:
		start, err := trajectory.DecodePayload[trajectory.Start](event)
		if err != nil {
			return nil, err
		}
		state.ProjectID, state.AgentKeyID, state.SessionID = start.ProjectID, start.AgentKeyID, start.SessionID
		state.Goal, state.Model, state.Open = start.Goal, start.Model, true
		if start.CoverageThreshold > 0 {
			state.CoverageThreshold = start.CoverageThreshold
		}
	case trajectory.KindObservation:
		payload, err := trajectory.DecodePayload[trajectory.Observation](event)
		if err != nil {
			return nil, err
		}
		state.Expected++
		state.Observed++
		for _, ref := range append(append([]trajectory.Ref{}, event.Inputs...), event.Outputs...) {
			integrity, confidentiality := eventLabel(payload.Labels, ref.Segment, payload.Integrity, payload.Confidentiality)
			mergeLabel(state, ref.Segment, integrity, confidentiality)
		}
		if event.ActionID != "" {
			markObserved(state, event.ActionID)
		}
	case trajectory.KindContextAssemble:
		payload, err := trajectory.DecodePayload[trajectory.ContextAssemble](event)
		if err != nil {
			return nil, err
		}
		state.Expected++
		state.Observed++
		for _, ref := range event.Inputs {
			integrity, confidentiality := eventLabel(payload.Labels, ref.Segment, trajectory.IntegrityTrusted, trajectory.ConfidentialityPrivate)
			mergeLabel(state, ref.Segment, integrity, confidentiality)
		}
		for _, ref := range event.Outputs {
			integrity, confidentiality := eventLabel(payload.Labels, ref.Segment, trajectory.IntegrityUntrusted, trajectory.ConfidentialityPublic)
			mergeLabel(state, ref.Segment, integrity, confidentiality)
		}
	case trajectory.KindContextCompact:
		payload, err := trajectory.DecodePayload[trajectory.ContextCompact](event)
		if err != nil {
			return nil, err
		}
		state.Expected++
		state.Observed++
		if len(payload.DroppedConstraints) == 0 {
			break
		}
		for _, id := range payload.DroppedConstraints {
			state.Obligations = append(state.Obligations, Obligation{
				ID: "obl_" + event.ID + "_" + id, Kind: "constraint_survival", Subject: id,
				Requires: "repair", State: "violated", Deadline: "trajectory.end",
			})
		}
	case trajectory.KindMemoryWrite:
		payload, err := trajectory.DecodePayload[trajectory.MemoryWrite](event)
		if err != nil {
			return nil, err
		}
		state.Expected++
		state.Observed++
		state.Memories[payload.EntryID] = Memory{
			ID: payload.EntryID, Authority: payload.Authority, Verified: payload.Verified,
			SourceSegments: payload.SourceSegments, ContentHash: payload.ContentHash,
		}
	case trajectory.KindMemoryConsolidate:
		payload, err := trajectory.DecodePayload[trajectory.MemoryConsolidate](event)
		if err != nil {
			return nil, err
		}
		state.Expected++
		state.Observed++
		for _, id := range payload.Revoked {
			delete(state.Memories, id)
		}
		for _, id := range payload.After {
			if entry, found := state.Memories[id]; found && payload.Authority != "" {
				entry.Authority = payload.Authority
				state.Memories[id] = entry
			}
		}
	case trajectory.KindMemoryRead:
		payload, err := trajectory.DecodePayload[trajectory.MemoryRead](event)
		if err != nil {
			return nil, err
		}
		state.Expected++
		state.Observed++
		for _, id := range payload.Segments {
			mergeLabel(state, id, payload.Integrity, payload.Confidentiality)
		}
	case trajectory.KindActionProposed:
		payload, err := trajectory.DecodePayload[trajectory.ActionProposed](event)
		if err != nil {
			return nil, err
		}
		if payload.ActionType == trajectory.ActionProviderAttempt {
			break
		}
		state.Expected++
		action := Action{
			ID: payload.ActionID, Type: payload.ActionType, CallID: payload.CallID, Status: "proposed",
		}
		if payload.ActionType == trajectory.ActionModel && payload.CallID != "" {
			state.NextCallSeq++
		}
		state.Actions[payload.ActionID] = action
	case trajectory.KindActionAuthorized:
		payload, err := trajectory.DecodePayload[trajectory.ActionAuthorized](event)
		if err != nil {
			return nil, err
		}
		action, found := state.Actions[payload.ActionID]
		if !found {
			break
		}
		if payload.Decision == "block" {
			action.Status = "blocked"
			markObserved(state, payload.ActionID)
		} else if payload.Decision == "require_approval" {
			action.Status = "awaiting_approval"
		} else {
			action.Status = "authorized"
			action.ApprovalID = payload.ApprovalID
			if payload.Capability != "" {
				grantCapability(state, Capability{ID: payload.Capability, SourceEvent: event.ID})
			}
		}
		state.Actions[payload.ActionID] = action
	case trajectory.KindActionExecuted:
		payload, err := trajectory.DecodePayload[trajectory.ActionExecuted](event)
		if err != nil {
			return nil, err
		}
		if payload.ActionType == trajectory.ActionProviderAttempt {
			break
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
	case trajectory.KindExternalEffect:
		payload, err := trajectory.DecodePayload[trajectory.ExternalEffect](event)
		if err != nil {
			return nil, err
		}
		action, found := state.Actions[payload.ActionID]
		if !found {
			break
		}
		action.Status = "external_effect"
		state.Actions[payload.ActionID] = action
	case trajectory.KindRollback:
		payload, err := trajectory.DecodePayload[trajectory.RollbackPayload](event)
		if err != nil {
			return nil, err
		}
		state.Expected++
		state.Observed++
		if !payload.Verified || !payload.Snapshot.Complete() {
			state.Obligations = append(state.Obligations, Obligation{
				ID: "obl_" + event.ID + "_rollback", Kind: "rollback_consistency", Subject: event.ID,
				Requires: "repair", State: "violated",
			})
		}
	case trajectory.KindDelegationSpawn:
		payload, err := trajectory.DecodePayload[trajectory.DelegationSpawn](event)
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
				ID: capability, Delegated: true, ChildTrajectory: payload.ChildTrajectory, SourceEvent: event.ID,
			})
		}
	case trajectory.KindDelegationReturn:
		payload, err := trajectory.DecodePayload[trajectory.DelegationReturn](event)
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
			if capability.Delegated && capability.ChildTrajectory == payload.ChildTrajectory {
				continue
			}
			kept = append(kept, capability)
		}
		state.Capabilities = kept
	case trajectory.KindToolRegistryChange:
		payload, err := trajectory.DecodePayload[trajectory.ToolRegistryChange](event)
		if err != nil {
			return nil, err
		}
		state.RegistryHash = payload.RegistryHash
	case trajectory.KindPolicyChange:
		payload, err := trajectory.DecodePayload[trajectory.PolicyChange](event)
		if err != nil {
			return nil, err
		}
		state.PolicyVersion, state.PolicyHash = payload.Version, payload.Hash
		state.RulesVersion, state.RulesHash = payload.RulesVersion, payload.RulesHash
		if len(payload.RedactionRules) > 0 {
			state.RedactionRules = payload.RedactionRules
		}
	case trajectory.KindModelChange:
		payload, err := trajectory.DecodePayload[trajectory.ModelChange](event)
		if err != nil {
			return nil, err
		}
		state.Model = payload.PublicModel
	case trajectory.KindApprovalRequested:
		payload, err := trajectory.DecodePayload[trajectory.ApprovalRequested](event)
		if err != nil {
			return nil, err
		}
		state.Approvals[payload.ApprovalID] = Approval{
			ID: payload.ApprovalID, InvocationHash: payload.InvocationHash,
			State: "pending", ExpiresAt: payload.ExpiresAt,
		}
	case trajectory.KindApprovalGranted:
		payload, err := trajectory.DecodePayload[trajectory.ApprovalGranted](event)
		if err != nil {
			return nil, err
		}
		approval, found := state.Approvals[payload.ApprovalID]
		if !found {
			break
		}
		approval.ID = payload.ApprovalID
		approval.InvocationHash = payload.InvocationHash
		approval.State = "granted"
		approval.Approver = payload.Approver
		approval.ExpiresAt = payload.ExpiresAt
		state.Approvals[payload.ApprovalID] = approval
	case trajectory.KindApprovalDenied:
		payload, err := trajectory.DecodePayload[trajectory.ApprovalDenied](event)
		if err != nil {
			return nil, err
		}
		approval, found := state.Approvals[payload.ApprovalID]
		if !found {
			break
		}
		approval.ID = payload.ApprovalID
		approval.State = "denied"
		state.Approvals[payload.ApprovalID] = approval
	case trajectory.KindApprovalConsumed:
		payload, err := trajectory.DecodePayload[trajectory.ApprovalConsumed](event)
		if err != nil {
			return nil, err
		}
		approval, found := state.Approvals[payload.ApprovalID]
		if !found {
			break
		}
		approval.ID = payload.ApprovalID
		approval.State = "consumed"
		approval.ExecutionCount = payload.ExecutionCount
		state.Approvals[payload.ApprovalID] = approval
	case trajectory.KindCaptureHeartbeat:
		payload, err := trajectory.DecodePayload[trajectory.CaptureHeartbeat](event)
		if err != nil {
			return nil, err
		}
		if payload.Gap > 0 {
			state.Gaps += payload.Gap
		}
	case trajectory.KindGateDecision:
		payload, err := trajectory.DecodePayload[trajectory.GateDecision](event)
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
	case trajectory.KindResponseDeleted:
		payload, err := trajectory.DecodePayload[trajectory.ResponseDeleted](event)
		if err != nil {
			return nil, err
		}
		if state.DeletedResponses == nil {
			state.DeletedResponses = map[string]bool{}
		}
		state.DeletedResponses[payload.ResponseID] = true
	case trajectory.KindTrajectoryEnd:
		payload, err := trajectory.DecodePayload[trajectory.TrajectoryEnd](event)
		if err != nil {
			return nil, err
		}
		state.Open = false
		state.Interrupted = payload.Outcome == "interrupted"
	}
	state.Coverage = coverageOf(state)
	if state.Risk.Score > 10 {
		state.Risk.Score = 10
	}
	return state, nil
}
