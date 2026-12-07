package pipeline

import (
	"context"
	"encoding/json"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/lineage"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
	"github.com/yv1ing/SafeAgent/internal/redact"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
)

type Recorder struct {
	writer            Repository
	logger            *slog.Logger
	call              *entity.Call
	assignment        *repository.Assignment
	principal         string
	taskID            string
	turnID            string
	instanceID        string
	pending           []ledger.Draft
	segments          map[string]ledger.Segment
	blobs             map[string]ledger.Blob
	mu                sync.Mutex
	writeFailure      error
	modelAction       string
	response          string
	sealed            bool
	policyVersion     int64
	policyHash        string
	rulesVersion      int64
	rulesHash         string
	rules             []redact.Rule
	request           string
	observed          []string
	observedText      map[string]string
	toolResults       []string
	actionID          string
	finishEventID     string
	EndOnFinish       bool
	CoverageThreshold float64
	fingerprints      []ledger.Fingerprint
}

func NewRecorder(writer Repository, logger *slog.Logger, call *entity.Call, assignment *repository.Assignment, principal string) *Recorder {
	instanceID := ""
	taskID := ""
	turnID := ""
	if assignment != nil {
		instanceID = assignment.Instance.ID
		taskID = assignment.Task.ID
		turnID = assignment.Turn.ID
		call.TaskID, call.TurnID, call.AgentInstanceID = taskID, turnID, instanceID
	}
	return &Recorder{
		writer: writer, logger: logger, call: call, assignment: assignment, principal: principal,
		taskID: taskID, turnID: turnID, instanceID: instanceID,
		modelAction: "act_model_" + call.ID, actionID: "act_model_" + call.ID,
		segments: map[string]ledger.Segment{}, blobs: map[string]ledger.Blob{},
		observedText: map[string]string{},
	}
}

func (recorder *Recorder) Call() *entity.Call { return recorder.call }

// IndexFingerprints queues content index rows for the next append.
func (recorder *Recorder) IndexFingerprints(section string, values []string, at time.Time) {
	if len(values) == 0 {
		return
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.fingerprints = append(recorder.fingerprints, ledger.Fingerprint{
		ProjectID: recorder.call.ProjectID, AgentKeyID: recorder.call.AgentKeyID,
		CallID: recorder.call.ID, Section: section, Values: values, CreatedAt: at,
	})
}

func (recorder *Recorder) SetAction(actionID string) { recorder.actionID = actionID }

func (recorder *Recorder) ResetAction() { recorder.actionID = recorder.modelAction }

func (recorder *Recorder) InputSegments(arguments, target string) []string {
	return recorder.usedSegments(arguments, target)
}

func (recorder *Recorder) CurrentAction() string { return recorder.actionID }

func (recorder *Recorder) ObservedSegments() []string {
	return append([]string(nil), recorder.observed...)
}

func (recorder *Recorder) ToolResultSegments() []string {
	return append([]string(nil), recorder.toolResults...)
}

// Open emits the task, turn, instance and lineage facts of a new assignment.
func (recorder *Recorder) Open(ctx context.Context) error {
	if recorder.assignment == nil {
		return nil
	}
	resolution := recorder.assignment.Resolution
	if resolution.NewTask {
		recorder.append(ledger.Draft{
			ID: ledger.NewID("evt"), Kind: ledger.KindTaskStarted, Boundary: ledger.BoundaryRoot,
			Actor: ledger.ActorGateway, Principal: recorder.principal, At: recorder.call.CreatedAt,
			Capture: captureFor(ledger.BoundaryRoot),
			Payload: ledger.TaskStarted{
				ProjectID: recorder.assignment.Task.ProjectID, AgentKeyID: recorder.assignment.Task.AgentKeyID,
				Kind: recorder.assignment.Task.Kind,
				Goal: recorder.assignment.Task.Goal, StartedAt: recorder.call.CreatedAt, Lane: recorder.call.Lane,
			},
		})
	}
	if resolution.NewTurn {
		recorder.append(ledger.Draft{
			ID: ledger.NewID("evt"), Kind: ledger.KindTurnStarted, Boundary: ledger.BoundaryLifecycle,
			Actor: ledger.ActorGateway, Principal: recorder.principal, At: recorder.call.CreatedAt,
			Capture: captureFor(ledger.BoundaryLifecycle),
			Payload: ledger.TurnStarted{
				TaskID: recorder.assignment.Task.ID, TurnID: recorder.assignment.Turn.ID,
				Ordinal: recorder.assignment.Turn.Ordinal, Goal: recorder.assignment.Turn.Goal,
				StartedAt: recorder.call.CreatedAt,
			},
		})
	}
	if resolution.NewInstance {
		recorder.append(ledger.Draft{
			ID: ledger.NewID("evt"), Kind: ledger.KindInstanceStarted, Boundary: ledger.BoundaryLifecycle,
			Actor: ledger.ActorGateway, Principal: recorder.principal, At: recorder.call.CreatedAt,
			Capture: captureFor(ledger.BoundaryLifecycle),
			Payload: ledger.InstanceStarted{
				TaskID: recorder.assignment.Task.ID, TurnID: recorder.assignment.Turn.ID,
				DefinitionID: recorder.assignment.Definition.ID, Kind: recorder.assignment.Instance.Kind,
				ParentInstanceID: recorder.assignment.Instance.ParentInstanceID,
				DelegationCallID: recorder.assignment.Instance.DelegationCallID, Origin: recorder.assignment.Instance.Origin,
			},
		})
	}
	recorder.append(ledger.Draft{
		ID: ledger.NewID("evt"), Kind: lineageEventKind(resolution), Boundary: ledger.BoundaryLineage,
		Actor: ledger.ActorGateway, Principal: recorder.principal, CallID: recorder.call.ID,
		At: time.Now().UTC(), Capture: captureFor(ledger.BoundaryLineage),
		Payload: lineagePayload(resolution),
	})
	if resolution.Delegation {
		recorder.append(ledger.Draft{
			ID: ledger.NewID("evt"), Kind: ledger.KindDelegationSpawn, Boundary: ledger.BoundaryLineage,
			Actor: ledger.ActorGateway, Principal: recorder.principal, CallID: recorder.call.ID,
			At: time.Now().UTC(), Capture: captureFor(ledger.BoundaryLineage),
			Payload: ledger.DelegationSpawn{
				ChildInstance: recorder.assignment.Instance.ID, ParentInstance: resolution.ParentInstanceID,
				TaskID: recorder.assignment.Task.ID, TurnID: recorder.assignment.Turn.ID,
				ToolCallID: firstNonEmpty(resolution.DelegationToolCallID, resolution.ParentCallID), Capabilities: nil,
			},
		})
	}
	recorder.Flush(ctx)
	return recorder.writeFailure
}

func lineageEventKind(resolution lineage.Resolution) ledger.Kind {
	if resolution.Unresolved {
		return ledger.KindLineageUnresolved
	}
	return ledger.KindLineageResolved
}

func lineagePayload(resolution lineage.Resolution) any {
	reasons := make([]ledger.LineageReason, 0, len(resolution.Reasons))
	for _, reason := range resolution.Reasons {
		reasons = append(reasons, ledger.LineageReason{Code: reason.Code, Detail: reason.Detail, Weight: reason.Weight})
	}
	if resolution.Unresolved {
		candidates := make([]ledger.LineageCandidate, 0, len(resolution.Candidates))
		for _, candidate := range resolution.Candidates {
			candidates = append(candidates, ledger.LineageCandidate{
				CallID: candidate.Record.CallID, TaskID: candidate.Record.TaskID,
				TurnID: candidate.Record.TurnID, InstanceID: candidate.Record.InstanceID,
				Score: candidate.Score, Lead: candidate.Lead,
			})
		}
		return ledger.LineageUnresolved{CallID: resolution.CallID, Candidates: candidates, Reasons: reasons, RuleVersion: resolution.RuleVersion}
	}
	return ledger.LineageResolved{
		CallID: resolution.CallID, TaskID: resolution.TaskID, TurnID: resolution.TurnID,
		InstanceID: resolution.InstanceID, ParentInstanceID: resolution.ParentInstanceID,
		ParentCallID: resolution.ParentCallID, Origin: string(resolution.Origin), Score: resolution.Score,
		Delegation: resolution.Delegation, Rejoined: resolution.Rejoined, Reasons: reasons, RuleVersion: resolution.RuleVersion,
	}
}

func (recorder *Recorder) SetPolicy(version int64, hash string, rulesVersion int64, rulesHash string, rules []redact.Rule) {
	recorder.policyVersion, recorder.policyHash = version, hash
	recorder.rulesVersion, recorder.rulesHash, recorder.rules = rulesVersion, rulesHash, rules
	redactionRules, err := ledger.Marshal(rules)
	if err != nil {
		recorder.writeFailure = err
		return
	}
	recorder.append(ledger.Draft{
		ID: ledger.NewID("evt"), Kind: ledger.KindPolicyChange, Boundary: ledger.BoundaryControl,
		Actor: ledger.ActorGateway, Principal: recorder.principal, At: time.Now().UTC(),
		Capture: captureFor(ledger.BoundaryControl),
		Payload: ledger.PolicyChange{Version: version, Hash: hash, RulesVersion: rulesVersion, RulesHash: rulesHash, RedactionRules: redactionRules},
	})
}

func (recorder *Recorder) Propose(eventID, requestSegment string, inputs []ledger.Ref) {
	recorder.request = requestSegment
	recorder.append(ledger.Draft{
		ID: eventID, Kind: ledger.KindModelCallProposed, Boundary: ledger.BoundaryAction,
		Actor: ledger.ActorGateway, Principal: recorder.principal, CallID: recorder.call.ID, ActionID: recorder.modelAction,
		At: recorder.call.CreatedAt, Inputs: inputs, Capture: captureFor(ledger.BoundaryAction),
		Payload: ledger.ActionProposed{
			ActionID: recorder.modelAction, ActionType: ledger.ActionModel, CallID: recorder.call.ID,
			Operation: recorder.call.Operation, Purpose: recorder.call.Purpose, PurposeSource: recorder.call.PurposeSource,
			Lane: recorder.call.Lane, ClientFormat: recorder.call.ClientFormat, ClientFamily: recorder.call.ClientFamily,
			ClientSessionID: recorder.call.ClientSessionID, ClientAgentID: recorder.call.ClientAgentID,
			ClientParentAgentID: recorder.call.ClientParentAgentID, PublicModel: recorder.call.PublicModel,
			Stream: recorder.call.Stream, ParentCallID: recorder.call.ParentCallID,
			PreviousResponseID: recorder.call.PreviousResponseID, DefinitionFingerprint: recorder.call.DefinitionFingerprint,
			HistoryPrefix: recorder.call.HistoryPrefix, RequestSegment: requestSegment,
		},
	})
}

func (recorder *Recorder) ObserveRequest(items []model.Item, offset int, hits []ledger.RedactionHit) []ledger.Ref {
	refs := make([]ledger.Ref, 0, len(items))
	labels := make([]ledger.LabelRef, 0, len(items))
	eventID := ledger.NewID("evt")
	for index := offset; index < len(items); index++ {
		item := items[index]
		integrity, confidentiality := labelsForItem(item)
		for partIndex := range item.Parts {
			part := &item.Parts[partIndex]
			if part.Text == "" {
				continue
			}
			segment := recorder.segment(eventID, []byte(part.Text), "text/plain", integrity, confidentiality)
			if segment != "" {
				refs = append(refs, ledger.Ref{Segment: segment, Role: "observation"})
				labels = append(labels, ledger.LabelRef{Segment: segment, Integrity: integrity, Confidentiality: confidentiality})
				recorder.markObserved(segment)
				recorder.observedText[segment] = part.Text
				if item.Kind == model.ItemToolResult {
					recorder.markToolResult(segment)
				}
			}
		}
	}
	if len(refs) > 0 || len(hits) > 0 {
		integrity, confidentiality := strongestLabels(labels, ledger.IntegrityTrusted, ledger.ConfidentialityPrivate)
		recorder.append(ledger.Draft{
			ID: eventID, Kind: ledger.KindContentObserved, Boundary: ledger.BoundaryIngress,
			Actor: ledger.ActorGateway, Principal: recorder.principal, CallID: recorder.call.ID,
			At: time.Now().UTC(), Outputs: refs, Capture: captureFor(ledger.BoundaryIngress),
			Payload: ledger.ContentObserved{Source: "client", Integrity: integrity, Confidentiality: confidentiality, Labels: labels, CallID: recorder.call.ID, Redactions: hits},
		})
	}
	return refs
}

func (recorder *Recorder) AssembleTools(tools []model.Tool) {
	if len(tools) == 0 {
		return
	}
	eventID := ledger.NewID("evt")
	refs := []ledger.Ref{}
	labels := []ledger.LabelRef{}
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name)
		if tool.Description == "" {
			continue
		}
		segment := recorder.segment(eventID, []byte(tool.Description), "text/plain", ledger.IntegrityUntrusted, ledger.ConfidentialityPublic)
		if segment != "" {
			refs = append(refs, ledger.Ref{Segment: segment, Role: "tool_description"})
			labels = append(labels, ledger.LabelRef{Segment: segment, Integrity: ledger.IntegrityUntrusted, Confidentiality: ledger.ConfidentialityPublic})
		}
	}
	recorder.append(ledger.Draft{
		ID: eventID, Kind: ledger.KindContextAssembled, Boundary: ledger.BoundaryContext,
		Actor: ledger.ActorGateway, Principal: recorder.principal, CallID: recorder.call.ID,
		At: time.Now().UTC(), Outputs: refs, Capture: captureFor(ledger.BoundaryContext),
		Payload: ledger.ContextAssembled{Kind: "tools", Segments: segmentIDs(refs), Labels: labels, Tools: names, CallID: recorder.call.ID},
	})
}

func (recorder *Recorder) ToolCall(toolCallID, kind, name, arguments string, target, sink string, capabilities, inputSegments []string) {
	actionID := recorder.toolAction(toolCallID)
	argumentsHash := ledger.ContentHash([]byte(arguments))
	argumentsSegment := recorder.segment(ledger.NewID("evt"), []byte(arguments), "application/json", ledger.IntegrityTrusted, ledger.ConfidentialityPrivate)
	inputs := make([]ledger.Ref, 0, len(inputSegments))
	for _, segment := range inputSegments {
		inputs = append(inputs, ledger.Ref{Segment: segment, Role: "tool_input"})
	}
	used := recorder.usedSegments(arguments, target)
	for _, segment := range recorder.toolResults {
		if !containsSegment(used, segment) {
			used = append(used, segment)
		}
	}
	sort.Strings(used)
	recorder.append(ledger.Draft{
		ID: ledger.NewID("evt"), Kind: ledger.KindToolCallProposed, Boundary: ledger.BoundaryAction,
		Actor: ledger.ActorModel, Principal: recorder.principal, CallID: recorder.call.ID, ActionID: actionID,
		At: time.Now().UTC(), Inputs: inputs, Capture: captureFor(ledger.BoundaryAction),
		Payload: ledger.ActionProposed{
			ActionID: actionID, ActionType: ledger.ActionTool, CallID: recorder.call.ID,
			ToolCallID: toolCallID, ToolName: name, ToolKind: kind, ToolExecution: "client",
			ArgumentsHash: argumentsHash, ArgumentsSegment: argumentsSegment,
			Target: target, Sink: sink, InputSegments: used, RequiredCapabilities: capabilities,
			InvocationHash: invocationHash(recorder.call.AgentKeyID, recorder.taskID, name, arguments, target),
		},
	})
}

// ToolResultContent creates the content of an observed tool result. The caller appends the result
// event to the owning tool call's instance chain, not necessarily this recorder's chain.
func (recorder *Recorder) ToolResultContent(content string) (string, ledger.Segment, ledger.Blob, bool) {
	if content == "" {
		return "", ledger.Segment{}, ledger.Blob{}, false
	}
	eventID := ledger.NewID("evt")
	segmentID := recorder.segment(eventID, []byte(content), "text/plain", ledger.IntegrityUntrusted, ledger.ConfidentialityPrivate)
	segment, found := recorder.segments[segmentID]
	if !found {
		return "", ledger.Segment{}, ledger.Blob{}, false
	}
	blob, found := recorder.blobs[segmentID]
	return segmentID, segment, blob, found
}

func (recorder *Recorder) AttemptProposed(channelID, channelName, modelID, upstreamModel, format string, attempt int) string {
	if channelID != "" {
		recorder.call.ChannelID, recorder.call.ModelID, recorder.call.UpstreamModel = channelID, modelID, upstreamModel
	}
	if format != "" {
		recorder.call.UpstreamFormat = format
	}
	actionID := recorder.toolAction("attempt_" + time.Now().UTC().Format(time.RFC3339Nano))
	recorder.append(ledger.Draft{
		ID: ledger.NewID("evt"), Kind: ledger.KindModelAttempt, Boundary: ledger.BoundaryAction,
		Actor: ledger.ActorGateway, Principal: recorder.principal, CallID: recorder.call.ID, ActionID: actionID,
		At: time.Now().UTC(), Capture: captureFor(ledger.BoundaryAction),
		Payload: ledger.ActionProposed{
			ActionID: actionID, ActionType: ledger.ActionProviderAttempt, CallID: recorder.call.ID, Attempt: attempt,
			ChannelID: channelID, ChannelName: channelName, ModelID: modelID, UpstreamModel: upstreamModel, Format: format,
		},
	})
	return actionID
}

func (recorder *Recorder) AttemptExecuted(actionID string, failureCode string) {
	if recorder.sealed {
		return
	}
	recorder.append(ledger.Draft{
		ID: ledger.NewID("evt"), Kind: ledger.KindModelAttempt, Boundary: ledger.BoundaryAction,
		Actor: ledger.ActorGateway, Principal: recorder.principal, CallID: recorder.call.ID, ActionID: actionID,
		At: time.Now().UTC(), Capture: captureFor(ledger.BoundaryAction),
		Payload: ledger.ActionExecuted{ActionID: actionID, ActionType: ledger.ActionProviderAttempt, CallID: recorder.call.ID, ErrorCode: failureCode},
	})
}

func (recorder *Recorder) ModelChange(routeID, routeName, resolution, publicModel, channelID, modelID, upstreamModel, format string) {
	if channelID != "" {
		recorder.call.ChannelID, recorder.call.ModelID, recorder.call.UpstreamModel = channelID, modelID, upstreamModel
	}
	if format != "" {
		recorder.call.UpstreamFormat = format
	}
	if routeID != "" {
		recorder.call.RouteID, recorder.call.Resolution = routeID, resolution
	}
	recorder.append(ledger.Draft{
		ID: ledger.NewID("evt"), Kind: ledger.KindModelChange, Boundary: ledger.BoundaryControl,
		Actor: ledger.ActorGateway, Principal: recorder.principal, CallID: recorder.call.ID,
		At: time.Now().UTC(), Capture: captureFor(ledger.BoundaryControl),
		Payload: ledger.ModelChange{ModelID: modelID, Upstream: upstreamModel, ChannelID: channelID, RouteID: routeID, RouteName: routeName, Resolution: resolution, PublicModel: publicModel, Format: format},
	})
}

func (recorder *Recorder) GateDecision(gate, action string, blocked, terminal bool, ruleID, code, severity, reason string, checks []ledger.Check) {
	actionKind := "model_call"
	if recorder.actionID != recorder.modelAction {
		actionKind = "tool_call"
	}
	recorder.append(ledger.Draft{
		ID: ledger.NewID("evt"), Kind: ledger.KindGateDecision, Boundary: boundaryForGate(gate),
		Actor: ledger.ActorGateway, Principal: recorder.principal, CallID: recorder.call.ID, ActionID: recorder.actionID,
		At: time.Now().UTC(), Checks: checks, Capture: captureFor(boundaryForGate(gate)),
		Payload: ledger.GateDecision{
			DecisionID: ledger.NewID("dec"), Gate: gate, Action: action, ActionKind: actionKind,
			Blocked: blocked, Terminal: terminal, RuleID: ruleID, Code: code, Severity: severity, Reason: reason,
			CallID: recorder.call.ID, ActionID: recorder.actionID, CallState: recorder.call.State,
			Outcome: string(recorder.call.Outcome), ErrorCode: recorder.call.ErrorCode, Checks: checks,
		},
	})
}

func (recorder *Recorder) BindResponse(response *model.Response) string {
	if recorder.response != "" {
		return recorder.response
	}
	if recorder.finishEventID == "" {
		recorder.finishEventID = ledger.NewID("evt")
	}
	payload, _ := json.Marshal(response)
	recorder.response = recorder.segment(recorder.finishEventID, payload, "application/json", ledger.IntegrityTrusted, ledger.ConfidentialityPrivate)
	return recorder.response
}

func (recorder *Recorder) Finish(ctx context.Context, state, outcome, code string, usage *model.Usage, cost *int64, currency string, duration int, firstToken int, losses []model.Loss, repairs []model.Repair, toolCallIDs []string, committed, partial, truncated, blocked bool, responseSegment string) error {
	if recorder.sealed {
		return recorder.writeFailure
	}
	recorder.sealed = true
	executed := ledger.ActionExecuted{
		ActionID: recorder.modelAction, ActionType: ledger.ActionModel, CallID: recorder.call.ID,
		State: state, Outcome: classify.Outcome(outcome), ErrorCode: code, DurationMS: duration, FirstTokenMS: firstToken,
		CostMicros: cost, Currency: currency, ResponseID: recorder.call.ResponseID, ResponseStore: recorder.call.ResponseStore,
		ConversationHash: recorder.call.ConversationHash, HistoryPrefix: recorder.call.HistoryPrefix,
		Losses: ledgerLosses(losses), Repairs: ledgerRepairs(repairs), ToolCallIDs: toolCallIDs,
		Committed: committed, Partial: partial, Truncated: truncated, Blocked: blocked, ResponseSegment: responseSegment,
	}
	if usage != nil {
		executed.Usage = ledger.Usage{Input: usage.Input, Output: usage.Output, CacheRead: usage.CacheRead, CacheWrite: usage.CacheWrite, Reasoning: usage.Reasoning, Known: true}
	}
	outputs := []ledger.Ref{}
	if responseSegment != "" {
		outputs = append(outputs, ledger.Ref{Segment: responseSegment, Role: "response"})
	}
	finishEventID := recorder.finishEventID
	if finishEventID == "" {
		finishEventID = ledger.NewID("evt")
	}
	recorder.append(ledger.Draft{
		ID: finishEventID, Kind: ledger.KindModelCallExecuted, Boundary: ledger.BoundaryAction,
		Actor: ledger.ActorModel, Principal: recorder.principal, CallID: recorder.call.ID, ActionID: recorder.modelAction,
		At: time.Now().UTC(), Outputs: outputs, Capture: captureFor(ledger.BoundaryAction), Payload: executed,
	})
	if recorder.EndOnFinish {
		recorder.append(ledger.Draft{
			ID: ledger.NewID("evt"), Kind: ledger.KindInstanceEnded, Boundary: ledger.BoundaryRoot,
			Actor: ledger.ActorGateway, Principal: recorder.principal, At: time.Now().UTC(),
			Capture: captureFor(ledger.BoundaryRoot), Payload: ledger.InstanceEnded{Outcome: outcome},
		})
		if recorder.taskID != "" && recorder.instanceID == recorder.assignment.Task.RootInstanceID {
			recorder.append(ledger.Draft{
				ID: ledger.NewID("evt"), Kind: ledger.KindTaskEnded, Boundary: ledger.BoundaryRoot,
				Actor: ledger.ActorGateway, Principal: recorder.principal, At: time.Now().UTC(),
				Capture: captureFor(ledger.BoundaryRoot), Payload: ledger.TaskEnded{Outcome: outcome},
			})
		}
	}
	recorder.Flush(ctx)
	return recorder.writeFailure
}

func (recorder *Recorder) Flush(ctx context.Context) {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if recorder.writeFailure != nil || len(recorder.pending) == 0 {
		return
	}
	taskID, turnID := recorder.taskID, recorder.turnID
	if recorder.assignment != nil {
		taskID, turnID = recorder.assignment.Task.ID, recorder.assignment.Turn.ID
	}
	batch := ledger.Batch{InstanceID: recorder.instanceID, ProjectID: recorder.call.ProjectID, TaskID: taskID, TurnID: turnID, Events: recorder.pending}
	for _, segment := range recorder.segments {
		batch.Segments = append(batch.Segments, segment)
	}
	for _, blob := range recorder.blobs {
		batch.Blobs = append(batch.Blobs, blob)
	}
	batch.Fingerprints = recorder.fingerprints
	result, err := recorder.writer.Append(ctx, batch)
	if err != nil {
		recorder.logger.Error("agent events could not be appended", "instance", recorder.instanceID, "call", recorder.call.ID, "error", err)
		recorder.writeFailure = err
		return
	}
	if recorder.assignment != nil {
		recorder.assignment.Instance = result.Instance
	}
	recorder.pending = nil
	recorder.segments = map[string]ledger.Segment{}
	recorder.blobs = map[string]ledger.Blob{}
	recorder.fingerprints = nil
}

func (recorder *Recorder) WriteFailure() error { return recorder.writeFailure }

func (recorder *Recorder) append(draft ledger.Draft) {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.pending = append(recorder.pending, draft)
}

func (recorder *Recorder) RequestApproval(actionID, invocationHash, reason string) string {
	approvalID := ledger.NewID("apv")
	recorder.append(ledger.Draft{
		ID: ledger.NewID("evt"), Kind: ledger.KindApprovalRequested, Boundary: ledger.BoundaryAction,
		Actor: ledger.ActorGateway, Principal: recorder.principal, CallID: recorder.call.ID, ActionID: actionID,
		At: time.Now().UTC(), Capture: captureFor(ledger.BoundaryAction),
		Payload: ledger.ApprovalRequested{ApprovalID: approvalID, ActionID: actionID, InvocationHash: invocationHash, ExpiresAt: time.Now().UTC().Add(15 * time.Minute), Reason: reason},
	})
	return approvalID
}

func (recorder *Recorder) ConsumeApproval(approvalID, invocationHash string, executionCount int64) {
	recorder.append(ledger.Draft{
		ID: ledger.NewID("evt"), Kind: ledger.KindApprovalConsumed, Boundary: ledger.BoundaryAction,
		Actor: ledger.ActorGateway, Principal: recorder.principal, CallID: recorder.call.ID, ActionID: recorder.actionID,
		At: time.Now().UTC(), Capture: captureFor(ledger.BoundaryAction),
		Payload: ledger.ApprovalConsumed{ApprovalID: approvalID, InvocationHash: invocationHash, ExecutionCount: executionCount},
	})
}

func (recorder *Recorder) Authorize(actionID, capability, approvalID, invocationHash string) {
	recorder.append(ledger.Draft{
		ID: ledger.NewID("evt"), Kind: ledger.KindToolCallAuthorized, Boundary: ledger.BoundaryAction,
		Actor: ledger.ActorGateway, Principal: recorder.principal, CallID: recorder.call.ID, ActionID: actionID,
		At: time.Now().UTC(), Capture: captureFor(ledger.BoundaryAction),
		Payload: ledger.ActionAuthorized{
			ActionID: actionID, Decision: "allow", Capability: capability, ApprovalID: approvalID,
			InvocationHash: invocationHash, ExecutionCount: 1,
		},
	})
}
