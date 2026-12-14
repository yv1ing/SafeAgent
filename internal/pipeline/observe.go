package pipeline

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/lineage"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
	"github.com/yv1ing/SafeAgent/internal/observation"
	"github.com/yv1ing/SafeAgent/internal/observation/adapter"
	"github.com/yv1ing/SafeAgent/internal/policy"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
)

func (state *call) observeOptions() adapter.Options {
	principal := observation.Principal{
		ProjectID: state.identity.Project.ID, AgentKeyID: state.identity.AgentKey.ID,
		TrustLevel: state.identity.AgentKey.TrustLevel, Role: state.identity.AgentKey.Role,
	}
	return adapter.Options{
		TraceID:   state.record.ID,
		CallID:    state.record.ID,
		Origins:   state.origins,
		Principal: principal,
		Redactor:  adapter.ScopeRedactor(state.scope),
	}
}

func (state *call) redactor() adapter.Redactor {
	redactor := adapter.ScopeRedactor(state.scope)
	if redactor == nil {
		return func(text, _ string) observation.Value {
			return observation.NewValue(text, text, nil, nil)
		}
	}
	return redactor
}

func (state *call) baseTrace() *observation.Trace {
	trace := adapter.Request(state.client, state.observeOptions())
	if trace.PreviousCallID == "" && state.parent != nil {
		trace.PreviousCallID = state.parent.ID
	}
	return trace
}

// recordRequestToolResults records the results carried by this request. A matched result is written
// to the chain of the agent instance that proposed the tool call, so a subagent's result cannot
// close the parent's action and a parent's result cannot close a child's action.
func (state *call) recordRequestToolResults() {
	offset := min(state.offset, len(state.request.Items))
	for index := offset; index < len(state.request.Items); index++ {
		item := state.request.Items[index]
		if item.Kind != model.ItemToolResult && item.Kind != model.ItemServerToolResult {
			continue
		}
		// A result can close another instance. Persist its carrier and part
		// references first so a committed result never points at pending data.
		state.recorder.Flush(state.ctx)
		if state.recorder.WriteFailure() != nil {
			return
		}
		content := item.Text()
		original := state.client.Items[index].Text()
		if item.Kind == model.ItemServerToolResult {
			content = serverToolContent(item)
			original = serverToolContent(state.client.Items[index])
		}
		state.recordToolResult(item.CallID, content, original, state.recorder.resultParts[index], item.IsError)
	}
}

func serverToolContent(item model.Item) string {
	if item.Server != nil && len(item.Server.Config) > 0 {
		return string(item.Server.Config)
	}
	return ""
}

func (state *call) recordToolResult(toolCallID, content, original string, parts []ledger.Ref, isError bool) {
	eventID := ledger.NewID("evt")
	resultSegment, segmentRow, blob, hasContent := state.recorder.ToolResultContent(eventID, content)
	outputs := parts
	if hasContent {
		outputs = append(outputs, ledger.Ref{Content: resultSegment, Role: "tool_result"})
	}
	owner, err := state.pipeline.repository.OpenToolCallByToolCall(state.ctx, state.identity.Project.ID, state.taskID, toolCallID)
	if errors.Is(err, repository.ErrNotFound) || errors.Is(err, repository.ErrAmbiguousToolCall) || toolCallID == "" {
		reason := "no_open_call"
		if errors.Is(err, repository.ErrAmbiguousToolCall) {
			reason = "ambiguous_call_id"
		}
		state.recorder.appendUnmatchedResult(eventID, toolCallID, resultSegment, outputs, isError, reason)
		return
	}
	if err != nil {
		state.recorder.writeFailure = err
		return
	}
	keys, partial := lineage.ValueKeys(state.pipeline.secret, owner.ProjectID, state.identity.AgentKey.ID, original, "")
	drafts := []ledger.Draft{
		{
			ID: eventID, Outputs: outputs, Kind: ledger.KindToolResultObserved, Boundary: ledger.BoundaryAction,
			Actor: ledger.ActorTool, Principal: state.principal, CallID: state.record.ID,
			ActionID: owner.ID, At: time.Now().UTC(), Capture: captureFor(ledger.BoundaryAction),
			Payload: ledger.ToolResultObserved{
				ActionID: owner.ID, ToolCallID: toolCallID, ResultContent: resultSegment,
				IsError: isError, Matched: true,
				ValueKeys: keys, ValueIndexPartial: partial,
			},
		},
		{
			ID: ledger.NewID("evt"), Kind: ledger.KindToolCallExecuted, Boundary: ledger.BoundaryAction,
			Actor: ledger.ActorTool, Principal: state.principal, CallID: owner.ModelCallID,
			ActionID: owner.ID, At: time.Now().UTC(), Capture: captureFor(ledger.BoundaryAction),
			Payload: ledger.ActionExecuted{
				ActionID: owner.ID, ActionType: ledger.ActionTool, CallID: owner.ModelCallID,
				State: "completed", ErrorCode: toolErrorCode(isError),
			},
		},
	}
	batch := ledger.Batch{
		IdempotencyKey: eventID, InstanceID: owner.AgentInstanceID, ProjectID: owner.ProjectID, TaskID: owner.TaskID, TurnID: owner.TurnID,
		Events: drafts,
	}
	if hasContent {
		segmentRow.ProjectID = owner.ProjectID
		segmentRow.TaskID = owner.TaskID
		segmentRow.InstanceID = owner.AgentInstanceID
		batch.ContentRefs = []ledger.ContentRef{segmentRow}
		batch.Objects = []ledger.ContentObject{blob}
	}
	ctx, cancel := persistenceContext()
	defer cancel()
	if _, err := state.pipeline.repository.Append(ctx, batch); err != nil {
		if errors.Is(err, repository.ErrToolAlreadyClosed) {
			state.recorder.appendUnmatchedResult(eventID, toolCallID, resultSegment, outputs, isError, "already_settled")
			return
		}
		if errors.Is(err, repository.ErrInstanceNotOpen) {
			// The owning instance was closed before the result arrived. Keep the result evidence on
			// the call that carried it; the owner's capture gap was already recorded at its close.
			state.recorder.appendUnmatchedResult(eventID, toolCallID, resultSegment, outputs, isError, "owner_closed")
			state.pipeline.logger.Warn("tool result recorded on the current chain because its owner closed",
				"call", state.record.ID, "owner", owner.AgentInstanceID)
			return
		}
		state.pipeline.logger.Error("tool result could not be appended to its owner", "call", state.record.ID, "owner", owner.AgentInstanceID, "error", err)
		state.recorder.writeFailure = err
		return
	}
	delete(state.recorder.refs, resultSegment)
}

func (state *call) newToolResults() []policy.ToolResult {
	offset := min(state.offset, len(state.request.Items))
	results := []policy.ToolResult{}
	for index := offset; index < len(state.request.Items); index++ {
		item := &state.request.Items[index]
		if item.Kind != model.ItemToolResult && item.Kind != model.ItemServerToolResult {
			continue
		}
		text := ""
		for _, part := range item.Parts {
			if part.Text != "" {
				text += part.Text
			}
		}
		if item.Kind == model.ItemServerToolResult {
			text = serverToolContent(*item)
		}
		truncated := false
		if len(text) > maxPolicyTextBytes {
			text = truncatePolicyText(text, maxPolicyTextBytes)
			truncated = true
		}
		results = append(results, policy.ToolResult{
			CallID: item.CallID, Name: item.Name, IsError: item.IsError, Text: text, Trust: "untrusted",
			Truncated: truncated,
		})
	}
	return results
}

const maxPolicyTextBytes = 1 << 20

func (state *call) recordRequest(original *model.Request) {
	offset := min(state.offset, len(original.Items))
	proposalID := ledger.NewID("evt")
	stored := model.CloneRequest(original)
	stored.Items = append([]model.Item(nil), original.Items[offset:]...)
	payload, _ := json.Marshal(stored)
	state.requestContent = state.recorder.ContentRef(proposalID, "request", payload, "application/json", ledger.IntegrityTrusted, ledger.ConfidentialityPrivate)
	state.record.RequestContent = state.requestContent
	state.record.PreviousResponseID = original.PreviousResponseID
	state.record.DefinitionFingerprint = state.definitionFingerprint
	state.record.HistoryPrefix = state.historyPrefix
	state.record.ClientFamily = state.clientFamily
	state.record.ClientSessionID = state.nativeHints.SessionID
	state.record.ClientAgentID = state.nativeHints.AgentID
	state.record.ClientParentAgentID = state.nativeHints.ParentAgentID
	inputs := []ledger.Ref{}
	if state.requestContent != "" {
		inputs = append(inputs, ledger.Ref{Content: state.requestContent, Role: "prompt"})
	}
	state.recorder.Propose(proposalID, state.requestContent, inputs)
	state.recorder.ObserveRequest(original.Items, offset, state.callHits)
	state.recorder.ObserveSystem(model.SystemText(original.System))
	state.recorder.AssembleTools(original.Tools)
}

// appendUnmatchedResult records a result that names no known tool call on the current chain.
func (recorder *Recorder) appendUnmatchedResult(eventID, toolCallID, resultSegment string, outputs []ledger.Ref, isError bool, reason string) {
	recorder.append(ledger.Draft{
		ID: eventID, Outputs: outputs, Kind: ledger.KindToolResultObserved, Boundary: ledger.BoundaryAction,
		Actor: ledger.ActorTool, Principal: recorder.principal, CallID: recorder.call.ID,
		At: time.Now().UTC(), Capture: captureFor(ledger.BoundaryAction),
		Payload: ledger.ToolResultObserved{
			ActionID: "", ToolCallID: toolCallID, ResultContent: resultSegment, IsError: isError, Matched: false, MatchReason: reason,
		},
	})
}

func toolErrorCode(isError bool) string {
	if isError {
		return "tool_error"
	}
	return ""
}
