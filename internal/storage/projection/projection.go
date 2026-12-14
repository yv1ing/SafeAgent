// Package projection derives the rebuildable projections (calls, edges and gate findings) from the
// ledger event log. It performs no I/O: the repository and the in-memory test fixture apply the
// same functions, so both see one projection contract.
package projection

import (
	"encoding/json"

	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/observation"
	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/threat"
)

// CallID returns the call an event belongs to, from the typed envelope or the payload.
func CallID(event ledger.Event) string {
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
func ApplyCall(call *entity.Call, event ledger.Event, current *state.State) (*entity.Call, bool, error) {
	callID := CallID(event)
	if callID == "" {
		return nil, false, nil
	}
	switch event.Kind {
	case ledger.KindModelCallProposed:
		proposed, err := ledger.DecodePayload[ledger.ActionProposed](&event)
		if err != nil {
			return nil, false, err
		}
		if call == nil {
			call = &entity.Call{
				ID: proposed.CallID, TaskID: event.TaskID, TurnID: event.TurnID,
				AgentInstanceID: event.InstanceID, ProjectID: event.ProjectID,
				AgentKeyID: event.Principal, ClientFormat: proposed.ClientFormat, ClientFamily: proposed.ClientFamily,
				Operation: proposed.Operation, Purpose: proposed.Purpose, PurposeSource: proposed.PurposeSource,
				Lane: proposed.Lane, PublicModel: proposed.PublicModel, Stream: proposed.Stream,
				ParentCallID: proposed.ParentCallID, PreviousResponseID: proposed.PreviousResponseID,
				DefinitionFingerprint: proposed.DefinitionFingerprint, HistoryPrefix: proposed.HistoryPrefix,
				ClientSessionID: proposed.ClientSessionID, ClientAgentID: proposed.ClientAgentID,
				ClientParentAgentID: proposed.ClientParentAgentID, RequestContent: proposed.RequestContent,
				State: "running", CreatedAt: event.At, UpdatedAt: event.At,
				ToolCallIDs: []string{}, RedactionLabels: []string{}, RedactionValueIDs: []string{},
				Losses: []entity.Loss{}, Repairs: []entity.Repair{},
			}
			if call.ParentCallID != "" {
				call.ParentSource = "lineage"
				if proposed.PreviousResponseID != "" {
					call.ParentSource = "provider"
				}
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
		if proposed.ChannelID != "" {
			call.ChannelID, call.ModelID, call.UpstreamModel = proposed.ChannelID, proposed.ModelID, proposed.UpstreamModel
			call.UpstreamFormat = proposed.Format
		}
		call.EventCount++
		call.UpdatedAt = event.At
		return call, true, nil
	case ledger.KindModelChange:
		if call == nil {
			return nil, false, nil
		}
		change, err := ledger.DecodePayload[ledger.ModelChange](&event)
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
	case ledger.KindContentObserved:
		if call == nil {
			return nil, false, nil
		}
		observation, err := ledger.DecodePayload[ledger.ContentObserved](&event)
		if err != nil {
			return nil, false, err
		}
		applyHits(call, observation.Redactions)
		call.EventCount++
		call.UpdatedAt = event.At
		return call, true, nil
	case ledger.KindModelCallExecuted:
		executed, err := ledger.DecodePayload[ledger.ActionExecuted](&event)
		if err != nil {
			return nil, false, err
		}
		if call == nil {
			return nil, false, nil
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
		call.ResponseContent = executed.ResponseContent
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
	case ledger.KindModelAttempt:
		proposed, err := ledger.DecodePayload[ledger.ActionProposed](&event)
		if err != nil || proposed.ActionType != ledger.ActionProviderAttempt || proposed.Attempt <= 0 || call == nil {
			return nil, false, nil
		}
		if proposed.Attempt > call.Attempts {
			call.Attempts = proposed.Attempt
		}
		if proposed.ChannelID != "" {
			call.ChannelID, call.ModelID, call.UpstreamModel = proposed.ChannelID, proposed.ModelID, proposed.UpstreamModel
		}
		if proposed.Format != "" {
			call.UpstreamFormat = proposed.Format
		}
		call.UpdatedAt = event.At
		return call, true, nil
	case ledger.KindGateDecision:
		decision, err := ledger.DecodePayload[ledger.GateDecision](&event)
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
	case ledger.KindResponseDeleted:
		payload, err := ledger.DecodePayload[ledger.ResponseDeleted](&event)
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

// AttemptResult names the terminal state of one provider attempt. A client cancellation is not an
// upstream failure, so it keeps its own value; any other error code is a failed attempt.
func AttemptResult(executed ledger.ActionExecuted) string {
	switch {
	case executed.Outcome == classify.OutcomeCancelled:
		return "cancelled"
	case executed.ErrorCode != "":
		return "failed"
	default:
		return "succeeded"
	}
}

// Edges preserves the distinction between lineage, observed content and possible influence.
func Edges(event ledger.Event) []ledger.Edge {
	edges := make([]ledger.Edge, 0, len(event.Inputs)+len(event.Outputs)+1)
	anchor := event.ActionID
	if anchor == "" {
		anchor = event.ID
	}
	for _, ref := range event.Inputs {
		relation, origin := ledger.RelationUsedData, "content"
		switch ref.Role {
		case ledger.RoleTextMatch:
			relation, origin = ledger.RelationTextMatch, "literal"
		case ledger.RoleToolContext:
			relation, origin = ledger.RelationToolContext, "context"
		}
		edges = append(edges, ledger.Edge{
			ProjectID: event.ProjectID, TaskID: event.TaskID, From: ref.Content, To: anchor, Relation: relation,
			EventID: event.ID, Confidence: 1, Origin: origin, RuleVersion: "projection", CreatedAt: event.At,
		})
	}
	for _, ref := range event.Outputs {
		relation := ledger.RelationDerivedFrom
		if event.Kind == ledger.KindToolResultObserved {
			relation = ledger.RelationReportedResult
		}
		edges = append(edges, ledger.Edge{
			ProjectID: event.ProjectID, TaskID: event.TaskID, From: anchor, To: ref.Content, Relation: relation,
			EventID: event.ID, Confidence: 1, Origin: "content", RuleVersion: "projection", CreatedAt: event.At,
		})
	}
	if event.Kind == ledger.KindLineageResolved {
		link, err := ledger.DecodePayload[ledger.LineageResolved](&event)
		if err == nil && link.ParentCallID != "" && link.ParentTaskID != "" && link.CallID != "" {
			relation := ledger.RelationContinuation
			if link.Delegation {
				relation = ledger.RelationDelegation
			}
			edges = append(edges, ledger.Edge{
				ProjectID: event.ProjectID, TaskID: event.TaskID, SourceTaskID: link.ParentTaskID,
				From: "act_model_" + link.ParentCallID, To: "act_model_" + link.CallID, Relation: relation,
				Origin: link.Origin, EventID: event.ID, Confidence: link.Score, RuleVersion: link.RuleVersion, CreatedAt: event.At,
			})
		}
	}
	if event.Kind == ledger.KindToolCallProposed {
		payload, err := ledger.DecodePayload[ledger.ActionProposed](&event)
		if err == nil {
			for _, source := range payload.PriorResults {
				edges = append(edges, ledger.Edge{ProjectID: event.ProjectID, TaskID: event.TaskID, SourceTaskID: source.TaskID, SourceEventID: source.EventID, From: source.ContentID, To: anchor,
					Relation: ledger.RelationPriorResult, Origin: "value_fingerprint", EventID: event.ID, Confidence: 1, RuleVersion: "projection", CreatedAt: event.At})
			}
		}
	}
	if event.Kind == ledger.KindToolCallAuthorized && event.ActionID != "" {
		edges = append(edges, ledger.Edge{
			ProjectID: event.ProjectID, TaskID: event.TaskID, From: event.ActionID, To: event.ID, Relation: ledger.RelationAuthorizedBy,
			EventID: event.ID, Confidence: 1, Origin: "content", RuleVersion: "projection", CreatedAt: event.At,
		})
	}
	return edges
}

// GateFindings turns the checks recorded on a gate decision into findings. The check is the durable
// evidence; the finding table is only its projection.
func GateFindings(event *ledger.Event) []threat.Finding {
	if event.Kind != ledger.KindGateDecision {
		return nil
	}
	decision, err := ledger.DecodePayload[ledger.GateDecision](event)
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
			fingerprint = ledger.ContentHash([]byte(event.ID + check.Code + string(rune(index))))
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

func applyHits(call *entity.Call, hits []ledger.RedactionHit) {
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

func convertLosses(losses []ledger.Loss) []entity.Loss {
	converted := make([]entity.Loss, 0, len(losses))
	for _, loss := range losses {
		converted = append(converted, entity.Loss{
			Path: loss.Path, Code: loss.Code, Class: loss.Class, Detail: loss.Detail,
			From: loss.From, To: loss.To, ItemKey: loss.ItemKey,
		})
	}
	return converted
}

func convertRepairs(repairs []ledger.Repair) []entity.Repair {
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
