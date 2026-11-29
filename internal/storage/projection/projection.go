// Package projection derives the rebuildable projections (calls, edges and gate findings) from the
// trajectory event log. It performs no I/O: the repository and the in-memory test fixture apply the
// same functions, so both see one projection contract.
package projection

import (
	"encoding/json"

	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/observation"
	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/threat"
	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

// CallID returns the call an event belongs to, from the typed envelope or the payload.
func CallID(event trajectory.Event) string {
	if event.CallID != "" {
		return event.CallID
	}
	var payload struct {
		CallID string `json:"call_id"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return ""
	}
	return payload.CallID
}

// ApplyCall updates one call projection with one event. The caller resolves the existing call (nil
// when absent) and persists the returned row when changed is true. The state pointer is the reduced
// state after the event; the reducer owns the call sequence counter.
func ApplyCall(call *entity.Call, summary *entity.TrajectorySummary, event trajectory.Event, current *state.State) (*entity.Call, bool, error) {
	callID := CallID(event)
	if callID == "" {
		return nil, false, nil
	}
	switch event.Kind {
	case trajectory.KindActionProposed:
		proposed, err := trajectory.DecodePayload[trajectory.ActionProposed](&event)
		if err != nil {
			return nil, false, err
		}
		if proposed.ActionType == trajectory.ActionProviderAttempt {
			if call == nil {
				return nil, false, nil
			}
			call.Attempts++
			call.ChannelID, call.ModelID, call.UpstreamModel = proposed.ChannelID, proposed.ModelID, proposed.UpstreamModel
			call.UpstreamFormat = proposed.Format
			call.UpdatedAt = event.At
			return call, true, nil
		}
		if call == nil {
			call = &entity.Call{
				ID: proposed.CallID, TrajectoryID: event.TrajectoryID, ProjectID: summary.ProjectID,
				AgentKeyID: event.Principal, ClientFormat: proposed.ClientFormat, Operation: proposed.Operation,
				Purpose: proposed.Purpose, PurposeSource: proposed.PurposeSource, Lane: proposed.Lane,
				PublicModel: proposed.PublicModel, Stream: proposed.Stream, SessionID: proposed.SessionID,
				ParentCallID: proposed.ParentCallID, State: "running", CreatedAt: event.At, UpdatedAt: event.At,
				ToolCallIDs: []string{}, RedactionLabels: []string{}, RedactionValueIDs: []string{},
				Losses: []entity.Loss{}, Repairs: []entity.Repair{},
			}
			if call.Operation == "" {
				call.Operation = "generation"
			}
			if call.Purpose == "" {
				call.Purpose = "unknown"
			}
			if call.PurposeSource == "" {
				call.PurposeSource = "default"
			}
			if call.Lane == "" {
				call.Lane = "main"
			}
			call.CallSeq = current.NextCallSeq
		}
		if proposed.ActionType == trajectory.ActionTool {
			if proposed.ToolCallID != "" && !contains(call.ToolCallIDs, proposed.ToolCallID) {
				call.ToolCallIDs = append(call.ToolCallIDs, proposed.ToolCallID)
			}
		}
		if proposed.ChannelID != "" {
			call.ChannelID, call.ModelID, call.UpstreamModel = proposed.ChannelID, proposed.ModelID, proposed.UpstreamModel
			call.UpstreamFormat = proposed.Format
		}
		call.EventCount++
		call.UpdatedAt = event.At
		return call, true, nil
	case trajectory.KindModelChange:
		if call == nil {
			return nil, false, nil
		}
		change, err := trajectory.DecodePayload[trajectory.ModelChange](&event)
		if err != nil {
			return nil, false, err
		}
		call.RouteID, call.Resolution = change.RouteID, change.Resolution
		if change.PublicModel != "" {
			call.PublicModel = change.PublicModel
		}
		call.EventCount++
		call.UpdatedAt = event.At
		return call, true, nil
	case trajectory.KindObservation:
		if call == nil {
			return nil, false, nil
		}
		observation, err := trajectory.DecodePayload[trajectory.Observation](&event)
		if err != nil {
			return nil, false, err
		}
		applyHits(call, observation.Redactions)
		call.EventCount++
		call.UpdatedAt = event.At
		return call, true, nil
	case trajectory.KindActionExecuted:
		executed, err := trajectory.DecodePayload[trajectory.ActionExecuted](&event)
		if err != nil {
			return nil, false, err
		}
		if call == nil {
			return nil, false, nil
		}
		if executed.ActionType != trajectory.ActionModel {
			call.EventCount++
			call.UpdatedAt = event.At
			return call, true, nil
		}
		call.State, call.Outcome, call.ErrorCode = executed.State, executed.Outcome, executed.ErrorCode
		if call.State == "" {
			if executed.ErrorCode == "" {
				call.State, call.Outcome = "completed", "ok"
			} else {
				call.State = "failed"
			}
		}
		call.FirstTokenMilliseconds = executed.FirstTokenMS
		call.DurationMilliseconds = executed.DurationMS
		call.InputTokens = executed.Usage.Input
		call.OutputTokens = executed.Usage.Output
		call.CacheReadTokens = executed.Usage.CacheRead
		call.CacheWriteTokens = executed.Usage.CacheWrite
		call.ReasoningTokens = executed.Usage.Reasoning
		call.UsageKnown = executed.Usage.Known
		call.CostMicros, call.Currency = executed.CostMicros, executed.Currency
		call.ResponseID, call.ResponseStore = executed.ResponseID, executed.ResponseStore
		call.ConversationHash = executed.ConversationHash
		call.Losses, call.Repairs = convertLosses(executed.Losses), convertRepairs(executed.Repairs)
		for _, id := range executed.ToolCallIDs {
			if !contains(call.ToolCallIDs, id) {
				call.ToolCallIDs = append(call.ToolCallIDs, id)
			}
		}
		terminated := event.At
		call.TerminatedAt = &terminated
		call.EventCount++
		call.UpdatedAt = event.At
		return call, true, nil
	case trajectory.KindGateDecision:
		decision, err := trajectory.DecodePayload[trajectory.GateDecision](&event)
		if err != nil {
			return nil, false, err
		}
		if call == nil {
			return nil, false, nil
		}
		call.EventCount++
		if decision.Terminal {
			call.State, call.Outcome, call.ErrorCode = decision.CallState, classify.Outcome(decision.Outcome), decision.ErrorCode
			if call.State == "" {
				call.State = "completed"
			}
			if call.Outcome == "" && decision.Blocked {
				call.Outcome = "blocked"
			}
			if call.ErrorCode == "" {
				call.ErrorCode = decision.Code
			}
			terminated := event.At
			call.TerminatedAt = &terminated
		}
		call.UpdatedAt = event.At
		return call, true, nil
	case trajectory.KindResponseDeleted:
		payload, err := trajectory.DecodePayload[trajectory.ResponseDeleted](&event)
		if err != nil {
			return nil, false, err
		}
		if call == nil || (call.ResponseID != "" && call.ResponseID != payload.ResponseID) {
			return nil, false, nil
		}
		deleted := event.At
		call.ResponseDeletedAt, call.ResponseStore = &deleted, false
		call.EventCount++
		call.UpdatedAt = event.At
		return call, true, nil
	default:
		if call == nil {
			return nil, false, nil
		}
		call.EventCount++
		call.UpdatedAt = event.At
		return call, true, nil
	}
}

// Edges derives the causal edges one event contributes.
func Edges(event trajectory.Event) []trajectory.Edge {
	edges := make([]trajectory.Edge, 0, len(event.Inputs)+len(event.Outputs)+1)
	anchor := event.ActionID
	if anchor == "" {
		anchor = event.ID
	}
	for _, ref := range event.Inputs {
		edges = append(edges, trajectory.Edge{
			TrajectoryID: event.TrajectoryID, From: ref.Segment, To: anchor, Relation: trajectory.RelationUsedData,
			EventID: event.ID, Confidence: 1,
		})
	}
	for _, ref := range event.Outputs {
		edges = append(edges, trajectory.Edge{
			TrajectoryID: event.TrajectoryID, From: anchor, To: ref.Segment, Relation: trajectory.RelationDerivedFrom,
			EventID: event.ID, Confidence: 1,
		})
	}
	if event.Kind == trajectory.KindActionAuthorized && event.ActionID != "" {
		edges = append(edges, trajectory.Edge{
			TrajectoryID: event.TrajectoryID, From: event.ActionID, To: event.ID, Relation: trajectory.RelationAuthorizedBy,
			EventID: event.ID, Confidence: 1,
		})
	}
	return edges
}

// GateFindings turns the checks recorded on a gate decision into findings. The check is the durable
// evidence; the finding table is only its projection.
func GateFindings(event *trajectory.Event) []threat.Finding {
	if event.Kind != trajectory.KindGateDecision {
		return nil
	}
	decision, err := trajectory.DecodePayload[trajectory.GateDecision](event)
	if err != nil {
		return nil
	}
	findings := make([]threat.Finding, 0, len(decision.Checks))
	for index, check := range decision.Checks {
		if check.Code == "" || check.Status != "finding" {
			continue
		}
		fingerprint := check.ID
		if fingerprint == "" {
			fingerprint = trajectory.ContentHash([]byte(event.ID + check.Code + string(rune(index))))
		}
		control := "record"
		if decision.Blocked {
			control = "block"
		}
		origin := observation.Origin(check.Origin)
		if origin == "" {
			origin = observation.OriginEnvironment
		}
		sink := observation.Sink(check.Sink)
		if sink == "" {
			sink = observation.SinkNone
		}
		finding := threat.Finding{
			Fingerprint: fingerprint, Code: check.Code, Severity: check.Severity,
			Origin: origin, Trust: threat.TrustOf(origin), Sink: sink,
			Axes:       threat.AxisFor(check.Code, origin, sink),
			Confidence: check.Confidence, Detector: threat.DetectorRef{ID: "gate", Version: "1"},
			Evidence: []threat.Evidence{{Section: "event", Path: event.ID, View: "event", Quote: check.Detail}},
			EventID:  event.ID, Transfer: string(event.Kind), Control: control,
		}
		if finding.Severity == "" {
			finding.Severity = threat.SeverityInfo
		}
		findings = append(findings, finding)
	}
	return findings
}

func applyHits(call *entity.Call, hits []trajectory.RedactionHit) {
	labels := map[string]bool{}
	for _, value := range call.RedactionLabels {
		labels[value] = true
	}
	values := map[string]bool{}
	for _, value := range call.RedactionValueIDs {
		values[value] = true
	}
	for _, hit := range hits {
		if hit.ValueID != "" && !values[hit.ValueID] {
			values[hit.ValueID] = true
			call.RedactionValueIDs = append(call.RedactionValueIDs, hit.ValueID)
			call.RedactionValues++
		}
		if hit.Label != "" && !labels[hit.Label] {
			labels[hit.Label] = true
			call.RedactionLabels = append(call.RedactionLabels, hit.Label)
		}
	}
}

func convertLosses(losses []trajectory.Loss) []entity.Loss {
	converted := make([]entity.Loss, 0, len(losses))
	for _, loss := range losses {
		converted = append(converted, entity.Loss{
			Path: loss.Path, Code: loss.Code, Class: loss.Class, Detail: loss.Detail,
			From: loss.From, To: loss.To, ItemKey: loss.ItemKey,
		})
	}
	return converted
}

func convertRepairs(repairs []trajectory.Repair) []entity.Repair {
	converted := make([]entity.Repair, 0, len(repairs))
	for _, repair := range repairs {
		converted = append(converted, entity.Repair{Kind: repair.Kind, Path: repair.Path, Detail: repair.Detail, ItemKey: repair.ItemKey})
	}
	return converted
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}
