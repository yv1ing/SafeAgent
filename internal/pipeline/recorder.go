package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/yv1ing/SafeAgent/internal/authority"
	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/ifc"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/lineage"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
	"github.com/yv1ing/SafeAgent/internal/redact"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
)

type Recorder struct {
	writer               Repository
	logger               *slog.Logger
	call                 *entity.Call
	assignment           *repository.Assignment
	principal            string
	taskID               string
	turnID               string
	instanceID           string
	pending              []ledger.Draft
	taskPending          []ledger.Draft
	refs                 map[string]ledger.ContentRef
	objects              map[string]ledger.ContentObject
	mu                   sync.Mutex
	writeFailure         error
	modelAction          string
	response             string
	sealed               bool
	policyVersion        int64
	policyHash           string
	rulesVersion         int64
	rulesHash            string
	rules                []redact.Rule
	request              string
	resultParts          map[int][]ledger.Ref
	observedText         map[string]string
	labels               map[string]ifc.Label
	toolResults          []string
	priorResults         []ledger.ResultMatch
	resultOverflow       bool
	valueIndexPartial    bool
	actionID             string
	finishEventID        string
	EndOnFinish          bool
	fingerprints         []ledger.Fingerprint
	declaredCapabilities []string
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
		refs: map[string]ledger.ContentRef{}, objects: map[string]ledger.ContentObject{},
		resultParts: map[int][]ledger.Ref{}, observedText: map[string]string{}, labels: map[string]ifc.Label{},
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

func (recorder *Recorder) InputContent(arguments, target string) []string {
	return recorder.usedSegments(arguments, target)
}

func (recorder *Recorder) CurrentAction() string { return recorder.actionID }

func (recorder *Recorder) ToolResultContents() []string {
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
		capabilities := recorder.attenuatedCapabilities(ctx, resolution)
		recorder.declaredCapabilities = capabilities
		recorder.append(ledger.Draft{
			ID: ledger.NewID("evt"), Kind: ledger.KindInstanceStarted, Boundary: ledger.BoundaryLifecycle,
			Actor: ledger.ActorGateway, Principal: recorder.principal, At: recorder.call.CreatedAt,
			Capture: captureFor(ledger.BoundaryLifecycle),
			Payload: ledger.InstanceStarted{
				TaskID: recorder.assignment.Task.ID, TurnID: recorder.assignment.Turn.ID,
				DefinitionID: recorder.assignment.Definition.ID, Kind: recorder.assignment.Instance.Kind,
				ParentInstanceID: recorder.assignment.Instance.ParentInstanceID,
				DelegationCallID: recorder.assignment.Instance.DelegationCallID, Origin: recorder.assignment.Instance.Origin,
				Capabilities: capabilities,
			},
		})
		for _, capability := range capabilities {
			recorder.appendTask(ledger.Draft{
				Kind: ledger.KindCapabilityGranted, Boundary: ledger.BoundaryAction,
				Actor: ledger.ActorGateway, Principal: recorder.principal, At: recorder.call.CreatedAt,
				Payload: ledger.CapabilityGranted{
					InstanceID: recorder.assignment.Instance.ID, ParentInstance: recorder.assignment.Instance.ParentInstanceID,
					Capability: capability, Source: "instance_start",
				},
			})
		}
		if resolution.Delegation {
			recorder.appendTask(ledger.Draft{
				Kind: ledger.KindDelegationGranted, Boundary: ledger.BoundaryAction,
				Actor: ledger.ActorGateway, Principal: recorder.principal, At: recorder.call.CreatedAt,
				Payload: ledger.DelegationGranted{
					ParentInstance: resolution.ParentInstanceID, ChildInstance: recorder.assignment.Instance.ID,
					ToolCallID:   firstNonEmpty(resolution.DelegationToolCallID, resolution.ParentCallID),
					Capabilities: capabilities,
				},
			})
		}
	} else if err := recorder.syncDeclaredCapabilities(ctx); err != nil {
		return err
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
				ToolCallID:   firstNonEmpty(resolution.DelegationToolCallID, resolution.ParentCallID),
				Capabilities: recorder.declaredCapabilities,
			},
		})
	}
	recorder.Flush(ctx)
	return recorder.writeFailure
}

func (recorder *Recorder) attenuatedCapabilities(ctx context.Context, resolution lineage.Resolution) []string {
	declared := append([]string(nil), recorder.declaredCapabilities...)
	if !resolution.Delegation || resolution.ParentInstanceID == "" {
		return declared
	}
	parent, err := recorder.writer.CapabilitiesOfInstance(ctx, recorder.call.ProjectID, resolution.TaskID, resolution.ParentInstanceID)
	if err != nil {
		return nil
	}
	return authority.Attenuate(parent, declared)
}

// syncDeclaredCapabilities records effects that the same instance newly declared. A root instance
// may grow its effect set because the client can connect a server or load a deferred tool mid-task.
// A delegated instance may add an effect only when its parent already holds it.
func (recorder *Recorder) syncDeclaredCapabilities(ctx context.Context) error {
	parent := recorder.assignment.Instance.ParentInstanceID
	held, err := recorder.writer.CapabilitiesOfInstance(ctx, recorder.call.ProjectID, recorder.taskID, recorder.instanceID)
	if err != nil {
		return err
	}
	allowed := held
	if parent != "" {
		allowed, err = recorder.writer.CapabilitiesOfInstance(ctx, recorder.call.ProjectID, recorder.taskID, parent)
		if err != nil {
			return err
		}
	}
	for _, capability := range recorder.declaredCapabilities {
		if capabilityHeld(held, capability) || (parent != "" && !capabilityHeld(allowed, capability)) {
			continue
		}
		held = append(held, capability)
		recorder.appendTask(ledger.Draft{
			Kind: ledger.KindCapabilityGranted, Boundary: ledger.BoundaryAction,
			Actor: ledger.ActorGateway, Principal: recorder.principal, At: time.Now().UTC(),
			Payload: ledger.CapabilityGranted{
				InstanceID: recorder.instanceID, ParentInstance: parent,
				Capability: capability, Source: "request_declared",
			},
		})
	}
	return nil
}

func capabilityHeld(capabilities []string, wanted string) bool {
	for _, capability := range capabilities {
		if capability == wanted {
			return true
		}
	}
	return false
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
		ParentTaskID: resolution.ParentTaskID, ParentCallID: resolution.ParentCallID, Origin: string(resolution.Origin), Score: resolution.Score,
		Delegation: resolution.Delegation, Duplicate: resolution.Duplicate, Reasons: reasons, RuleVersion: resolution.RuleVersion,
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

func (recorder *Recorder) Propose(eventID, requestContent string, inputs []ledger.Ref) {
	recorder.request = requestContent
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
			HistoryPrefix: recorder.call.HistoryPrefix, RequestContent: requestContent,
		},
	})
}

func (recorder *Recorder) ObserveRequest(items []model.Item, offset int, hits []ledger.RedactionHit) []ledger.Ref {
	refs := make([]ledger.Ref, 0, len(items))
	labels := make([]ledger.LabelRef, 0, len(items))
	eventID := ledger.NewID("evt")
	for index := offset; index < len(items); index++ {
		item := items[index]
		first := len(refs)
		label := recorder.LabelFor(item, "client")
		for partIndex := range item.Parts {
			part := &item.Parts[partIndex]
			if part.Text == "" {
				if part.Media == nil && len(part.Native) == 0 {
					continue
				}
				mediaType := "application/octet-stream"
				if part.Media != nil && part.Media.MIMEType != "" {
					mediaType = part.Media.MIMEType
				}
				content := recorder.OpaqueRef(eventID, "observation", mediaType, label)
				refs = append(refs, ledger.Ref{Content: content, Role: "observation"})
				labels = append(labels, ledger.LabelRef{Content: content, Integrity: string(label.Integrity), Confidentiality: string(label.Confidentiality), Taint: taintStrings(label.Taint)})
				continue
			}
			content := recorder.recordLabelled(eventID, "observation", []byte(part.Text), "text/plain", label)
			if content != "" {
				refs = append(refs, ledger.Ref{Content: content, Role: "observation"})
				labels = append(labels, ledger.LabelRef{Content: content, Integrity: string(label.Integrity), Confidentiality: string(label.Confidentiality), Taint: taintStrings(label.Taint)})
				recorder.observedText[content] = part.Text
			}
		}
		if item.Kind == model.ItemToolResult || item.Kind == model.ItemServerToolResult {
			for _, ref := range refs[first:] {
				recorder.markToolResult(ref.Content)
				recorder.resultParts[index] = append(recorder.resultParts[index], ledger.Ref{Content: ref.Content, Role: "result_part"})
			}
		}
	}
	if len(refs) > 0 || len(hits) > 0 {
		integrity, confidentiality := strongestLabels(labels, ledger.IntegrityTrusted, ledger.ConfidentialityPrivate)
		recorder.append(ledger.Draft{
			ID: eventID, Kind: ledger.KindContentObserved, Boundary: ledger.BoundaryIngress,
			Actor: ledger.ActorGateway, Principal: recorder.principal, CallID: recorder.call.ID,
			At: time.Now().UTC(), Outputs: refs, Capture: captureFor(ledger.BoundaryIngress),
			Payload: ledger.ContentObserved{
				Source: "client", Integrity: integrity, Confidentiality: confidentiality,
				Taint: strongestTaints(labels), Labels: labels, CallID: recorder.call.ID, Redactions: hits,
			},
		})
	}
	return refs
}

// ObserveSystem records the Responses instructions field, which is not part of Items. Chat,
// Messages and Gemini system messages are already observed through their items.
func (recorder *Recorder) ObserveSystem(text string) {
	if text == "" {
		return
	}
	eventID := ledger.NewID("evt")
	label := contentLabel("system", recorder.call.ID, recorder.instanceID, ledger.IntegrityTrusted, ledger.ConfidentialityPrivate)
	content := recorder.recordLabelled(eventID, "system", []byte(text), "text/plain", label)
	if content == "" {
		return
	}
	recorder.observedText[content] = text
	ref := ledger.Ref{Content: content, Role: "system"}
	labels := []ledger.LabelRef{{Content: content, Integrity: string(label.Integrity), Confidentiality: string(label.Confidentiality), Taint: taintStrings(label.Taint)}}
	recorder.append(ledger.Draft{
		ID: eventID, Kind: ledger.KindContentObserved, Boundary: ledger.BoundaryIngress,
		Actor: ledger.ActorGateway, Principal: recorder.principal, CallID: recorder.call.ID,
		At: time.Now().UTC(), Outputs: []ledger.Ref{ref}, Capture: captureFor(ledger.BoundaryIngress),
		Payload: ledger.ContentObserved{
			Source: "client", Integrity: ledger.IntegrityTrusted, Confidentiality: ledger.ConfidentialityPrivate,
			Taint: strongestTaints(labels), Labels: labels, CallID: recorder.call.ID,
		},
	})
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
		label := contentLabel("tool_description", recorder.call.ID, recorder.instanceID, ledger.IntegrityUntrusted, ledger.ConfidentialityPublic)
		content := recorder.recordLabelled(eventID, "tool_description", []byte(tool.Description), "text/plain", label)
		if content != "" {
			refs = append(refs, ledger.Ref{Content: content, Role: "tool_description"})
			labels = append(labels, ledger.LabelRef{Content: content, Integrity: string(label.Integrity), Confidentiality: string(label.Confidentiality), Taint: taintStrings(label.Taint)})
		}
	}
	recorder.append(ledger.Draft{
		ID: eventID, Kind: ledger.KindContextAssembled, Boundary: ledger.BoundaryContext,
		Actor: ledger.ActorGateway, Principal: recorder.principal, CallID: recorder.call.ID,
		At: time.Now().UTC(), Outputs: refs, Capture: captureFor(ledger.BoundaryContext),
		Payload: ledger.ContextAssembled{Kind: "tools", Content: contentIDs(refs), Labels: labels, Tools: names, CallID: recorder.call.ID},
	})
}

func (recorder *Recorder) ToolCall(toolCallID, kind, name, arguments, execution, target, sink string, capabilities []string) {
	actionID := recorder.toolAction(toolCallID)
	eventID := ledger.NewID("evt")
	used := recorder.usedSegments(arguments, target)
	inputs := make([]ledger.Ref, 0, len(used)+len(recorder.toolResults))
	label := contentLabel("tool_arguments", recorder.call.ID, recorder.instanceID, ledger.IntegrityTrusted, ledger.ConfidentialityPrivate)
	label.Provenance.SourceRefs = used
	for _, content := range used {
		inputs = append(inputs, ledger.Ref{Content: content, Role: ledger.RoleTextMatch})
		if source, ok := recorder.Label(content); ok {
			label = ifc.Join(label, source)
		}
	}
	for _, content := range recorder.toolResults {
		if !containsContent(used, content) {
			inputs = append(inputs, ledger.Ref{Content: content, Role: ledger.RoleToolContext})
		}
	}
	argumentsHash := ledger.ContentHash([]byte(arguments))
	argumentsContent := recorder.recordLabelled(eventID, "tool_arguments", []byte(arguments), "application/json", label)
	if argumentsContent != "" {
		inputs = append(inputs, ledger.Ref{Content: argumentsContent, Role: "tool_arguments"})
	}
	recorder.append(ledger.Draft{
		ID: eventID, Kind: ledger.KindToolCallProposed, Boundary: ledger.BoundaryAction,
		Actor: ledger.ActorModel, Principal: recorder.principal, CallID: recorder.call.ID, ActionID: actionID,
		At: time.Now().UTC(), Inputs: inputs, Capture: captureFor(ledger.BoundaryAction),
		Payload: ledger.ActionProposed{
			ActionID: actionID, ActionType: ledger.ActionTool, CallID: recorder.call.ID,
			ToolCallID: toolCallID, ToolName: name, ToolKind: kind, ToolExecution: execution,
			ArgumentsHash: argumentsHash, ArgumentsContent: argumentsContent,
			Target: target, Sink: sink, InputContent: used, RequiredCapabilities: capabilities,
			PriorResults: recorder.priorResults, ResultOverflow: recorder.resultOverflow, ValueIndexPartial: recorder.valueIndexPartial,
			InvocationHash: invocationHash(recorder.call.AgentKeyID, recorder.taskID, name, arguments, target),
		},
	})
}

// ToolResultContent creates the content of an observed tool result. The caller appends the result
// event to the owning tool call's instance chain, not necessarily this recorder's chain.
func (recorder *Recorder) ToolResultContent(eventID, content string) (string, ledger.ContentRef, ledger.ContentObject, bool) {
	if content == "" {
		return "", ledger.ContentRef{}, ledger.ContentObject{}, false
	}
	label := contentLabel("tool_result", recorder.call.ID, recorder.instanceID, ledger.IntegrityUntrusted, ledger.ConfidentialityPrivate)
	contentID := recorder.recordLabelled(eventID, "tool_result", []byte(content), "text/plain", label)
	reference, found := recorder.refs[contentID]
	if !found {
		return "", ledger.ContentRef{}, ledger.ContentObject{}, false
	}
	object, found := recorder.objects[reference.ObjectHash]
	return contentID, reference, object, found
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

// AttemptExecuted closes one provider attempt. The attempt number identifies its row explicitly, so
// a settlement batch and an earlier failover batch can never update each other's record.
func (recorder *Recorder) AttemptExecuted(actionID string, attempt int, outcome classify.Outcome, failureCode string) {
	if recorder.sealed {
		return
	}
	recorder.append(ledger.Draft{
		ID: ledger.NewID("evt"), Kind: ledger.KindModelAttempt, Boundary: ledger.BoundaryAction,
		Actor: ledger.ActorGateway, Principal: recorder.principal, CallID: recorder.call.ID, ActionID: actionID,
		At: time.Now().UTC(), Capture: captureFor(ledger.BoundaryAction),
		Payload: ledger.ActionExecuted{
			ActionID: actionID, ActionType: ledger.ActionProviderAttempt, CallID: recorder.call.ID,
			Attempt: attempt, Outcome: outcome, ErrorCode: failureCode,
		},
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
	recorder.response = recorder.ContentRef(recorder.finishEventID, "response", payload, "application/json", ledger.IntegrityTrusted, ledger.ConfidentialityPrivate)
	return recorder.response
}

func (recorder *Recorder) Finish(ctx context.Context, state, outcome, code string, usage *model.Usage, cost *int64, currency string, duration int, firstToken int, losses []model.Loss, repairs []model.Repair, toolCallIDs []string, committed, partial, truncated, blocked bool, responseContent string) error {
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
		Committed: committed, Partial: partial, Truncated: truncated, Blocked: blocked, ResponseContent: responseContent,
	}
	if usage != nil {
		executed.Usage = ledger.Usage{Input: usage.Input, Output: usage.Output, CacheRead: usage.CacheRead, CacheWrite: usage.CacheWrite, Reasoning: usage.Reasoning, Known: true}
	}
	outputs := []ledger.Ref{}
	if responseContent != "" {
		outputs = append(outputs, ledger.Ref{Content: responseContent, Role: "response"})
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

// appendRetries bounds how often a transient database error is retried before the call is declared
// unauditable. Event identifiers are stable across retries, so an append that the database committed
// but the connection lost is not written twice.
const appendRetries = 3

// Flush writes every pending event in one transaction. A transient failure is retried with a bounded
// backoff; a permanent one marks the recorder failed, and the caller must then refuse to release any
// further action for this call.
func (recorder *Recorder) Flush(ctx context.Context) {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if recorder.writeFailure != nil || (len(recorder.pending) == 0 && len(recorder.taskPending) == 0) {
		return
	}
	taskID, turnID := recorder.taskID, recorder.turnID
	if recorder.assignment != nil {
		taskID, turnID = recorder.assignment.Task.ID, recorder.assignment.Turn.ID
	}
	batch := ledger.Batch{
		InstanceID: recorder.instanceID, ProjectID: recorder.call.ProjectID,
		TaskID: taskID, TurnID: turnID, Events: recorder.pending, TaskEvents: recorder.taskPending,
		// The key is derived from the first pending event, so every retry of this batch names the same
		// attempt while a later batch starts a new one.
		IdempotencyKey: firstEventKey(recorder.pending, recorder.taskPending),
	}
	for _, reference := range recorder.refs {
		batch.ContentRefs = append(batch.ContentRefs, reference)
	}
	for _, object := range recorder.objects {
		batch.Objects = append(batch.Objects, object)
	}
	batch.Fingerprints = recorder.fingerprints
	var result repository.AppendResult
	var err error
	for attempt := 0; attempt < appendRetries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				recorder.writeFailure = ctx.Err()
				return
			case <-time.After(time.Duration(50<<attempt) * time.Millisecond):
			}
		}
		result, err = recorder.writer.Append(ctx, batch)
		if err == nil {
			break
		}
		if !transientWrite(err) {
			break
		}
		recorder.logger.Warn("agent events could not be appended; retrying", "instance", recorder.instanceID, "call", recorder.call.ID, "attempt", attempt+1, "error", err)
	}
	if err != nil {
		recorder.logger.Error("agent events could not be appended", "instance", recorder.instanceID, "call", recorder.call.ID, "error", err)
		recorder.writeFailure = err
		return
	}
	if recorder.assignment != nil {
		recorder.assignment.Instance = result.Instance
	}
	recorder.pending = nil
	recorder.taskPending = nil
	recorder.refs = map[string]ledger.ContentRef{}
	recorder.objects = map[string]ledger.ContentObject{}
	recorder.fingerprints = nil
}

// transientWrite reports whether an append failure may succeed on retry. A constraint or validation
// error is a programming error and must not be retried, because the same bytes will fail again.
func transientWrite(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return false
	}
	text := err.Error()
	for _, permanent := range []string{
		"does not match", "is not", "must not", "belongs to another", "not open",
		"duplicate key", "constraint", "invalid input",
	} {
		if strings.Contains(text, permanent) {
			return false
		}
	}
	return true
}

func (recorder *Recorder) WriteFailure() error { return recorder.writeFailure }

// firstEventKey names one append attempt by its first event. Event identifiers are assigned when the
// event is queued and never regenerated, so a retry reuses the key and a new batch does not.
func firstEventKey(events, taskEvents []ledger.Draft) string {
	if len(events) > 0 && events[0].ID != "" {
		return events[0].ID
	}
	if len(taskEvents) > 0 {
		return taskEvents[0].ID
	}
	return ""
}

func (recorder *Recorder) append(draft ledger.Draft) {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.pending = append(recorder.pending, draft)
}

func (recorder *Recorder) appendTask(draft ledger.Draft) {
	if recorder.taskID == "" {
		recorder.writeFailure = errors.New("a task authority event needs a task")
		return
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.taskPending = append(recorder.taskPending, draft)
}

func (recorder *Recorder) RequestApproval(actionID, invocationHash, reason string) string {
	approvalID := ledger.NewID("apv")
	recorder.appendTask(ledger.Draft{
		Kind: ledger.KindApprovalRequested, Boundary: ledger.BoundaryAction,
		Actor: ledger.ActorGateway, Principal: recorder.principal, CallID: recorder.call.ID, ActionID: actionID,
		At:      time.Now().UTC(),
		Payload: ledger.ApprovalRequested{ApprovalID: approvalID, ActionID: actionID, InvocationHash: invocationHash, ExpiresAt: time.Now().UTC().Add(15 * time.Minute), Reason: reason},
	})
	return approvalID
}

func (recorder *Recorder) ConsumeApproval(approvalID, invocationHash string, executionCount int64) {
	recorder.appendTask(ledger.Draft{
		Kind: ledger.KindApprovalConsumed, Boundary: ledger.BoundaryAction,
		Actor: ledger.ActorGateway, Principal: recorder.principal, CallID: recorder.call.ID, ActionID: recorder.actionID,
		At:      time.Now().UTC(),
		Payload: ledger.ApprovalConsumed{ApprovalID: approvalID, InvocationHash: invocationHash, ExecutionCount: executionCount},
	})
}

// GrantToken records a signed per-call capability token on the task authority chain. Declaration
// grants say which effects an instance may perform; a token binds one concrete invocation to its
// arguments, target and approval, so replaying it against a different payload fails on the intent
// hash instead of silently authorising a second action.
func (recorder *Recorder) GrantToken(token ledger.CapabilityToken) {
	recorder.appendTask(ledger.Draft{
		Kind: ledger.KindCapabilityGranted, Boundary: ledger.BoundaryAction,
		Actor: ledger.ActorGateway, Principal: recorder.principal, CallID: recorder.call.ID, ActionID: recorder.actionID,
		At: time.Now().UTC(),
		Payload: ledger.CapabilityGranted{
			InstanceID: token.InstanceID, ParentInstance: "", Capability: token.Capability,
			Source: "action_authorized", Token: &token,
		},
	})
}

// ConsumeToken records that one token has been spent. It is written in the same batch as the
// authorization, so a token can never be consumed without the action it authorised being recorded.
func (recorder *Recorder) ConsumeToken(token ledger.CapabilityToken, actionID, intentHash string, uses int64, tool, sink string) {
	recorder.appendTask(ledger.Draft{
		Kind: ledger.KindCapabilityConsumed, Boundary: ledger.BoundaryAction,
		Actor: ledger.ActorGateway, Principal: recorder.principal, CallID: recorder.call.ID, ActionID: actionID,
		At: time.Now().UTC(),
		Payload: ledger.CapabilityConsumed{
			TokenID: token.ID, InstanceID: token.InstanceID, Capability: token.Capability,
			ActionID: actionID, Tool: tool, Sink: sink, IntentHash: intentHash, Uses: uses,
		},
	})
}

// ToolBlocked records that a proposed tool call ended without executing because a gate refused it.
// Without the terminal event the action would stay open in the projection forever, even though the
// call it belonged to was already settled. The tool actor owns the terminal event, as it does for a
// result observed back from the tool; a refused call is one the tool never ran.
func (recorder *Recorder) ToolBlocked(actionID, code string) {
	recorder.append(ledger.Draft{
		ID: ledger.NewID("evt"), Kind: ledger.KindToolCallExecuted, Boundary: ledger.BoundaryAction,
		Actor: ledger.ActorTool, Principal: recorder.principal, CallID: recorder.call.ID, ActionID: actionID,
		At: time.Now().UTC(), Capture: captureFor(ledger.BoundaryAction),
		Payload: ledger.ActionExecuted{
			ActionID: actionID, ActionType: ledger.ActionTool, CallID: recorder.call.ID,
			State: "blocked", Outcome: classify.OutcomeBlocked, ErrorCode: code, Blocked: true,
		},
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

// MatchPriorResults is per action, not per response. A parallel sibling must
// never inherit the previous tool's evidence or review decision.
func (recorder *Recorder) MatchPriorResults(ctx context.Context, keys []string, partial bool) error {
	recorder.valueIndexPartial = partial
	recorder.priorResults, recorder.resultOverflow = nil, false
	if len(keys) == 0 {
		return nil
	}
	const limit = 8
	matches, err := recorder.writer.PriorToolResults(ctx, recorder.call.ProjectID, recorder.call.AgentKeyID, recorder.call.ID, keys, recorder.call.CreatedAt, limit+1)
	if err != nil {
		return err
	}
	if len(matches) > limit {
		recorder.resultOverflow = true
		return nil
	}
	recorder.priorResults = matches
	return nil
}
