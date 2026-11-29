package pipeline

import (
	"encoding/json"

	"github.com/yv1ing/SafeAgent/internal/llm/model"
	"github.com/yv1ing/SafeAgent/internal/observation"
	"github.com/yv1ing/SafeAgent/internal/observation/adapter"
	"github.com/yv1ing/SafeAgent/internal/policy"
	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

func (state *call) observeOptions() adapter.Options {
	principal := observation.Principal{
		ProjectID: state.identity.Project.ID, AgentKeyID: state.identity.AgentKey.ID,
		TrustLevel: state.identity.AgentKey.TrustLevel, Role: state.identity.AgentKey.Role,
	}
	return adapter.Options{
		TraceID:   state.recorder.Call().ID,
		CallID:    state.recorder.Call().ID,
		Origins:   state.origins,
		Principal: principal,
		Redactor:  adapter.ScopeRedactor(state.scope),
	}
}

// redactor is the online side of the one redaction-to-observation bridge. A nil scope keeps the
// views identical, matching a project without redaction rules.
func (state *call) redactor() adapter.Redactor {
	redactor := adapter.ScopeRedactor(state.scope)
	if redactor == nil {
		return func(text, _ string) observation.Value {
			return observation.NewValue(text, text, nil, nil)
		}
	}
	return redactor
}

// baseTrace is the client request as an observation; online phases append their items to it. The
// adapter, the identities and the shown ranges are the same ones the replay path builds, so an
// online verdict and a stored finding describe the same node.
func (state *call) baseTrace() *observation.Trace {
	trace := adapter.Request(state.client, state.observeOptions())
	if trace.PreviousCallID == "" && state.parent != nil {
		trace.PreviousCallID = state.parent.ID
	}
	return trace
}

// recordRequest stores what the client sent: the messages this call added, in plaintext, the
// parameters and the effective tool definitions. A continuation therefore carries its own tools.
func (state *call) recordRequestToolResults() {
	offset := min(state.offset, len(state.request.Items))
	for index := offset; index < len(state.request.Items); index++ {
		item := state.request.Items[index]
		if item.Kind != model.ItemToolResult {
			continue
		}
		actionCallID := state.record.ID
		if found, err := state.pipeline.repository.CallByToolCall(state.ctx, state.identity.Project.ID, state.identity.AgentKey.ID, item.CallID); err == nil && found != nil {
			actionCallID = found.ID
		}
		state.recorder.ToolResult(actionCallID, item.CallID, item.IsError, item)
	}
}

func (state *call) newToolResults() []policy.ToolResult {
	offset := min(state.offset, len(state.request.Items))
	results := []policy.ToolResult{}
	for index := offset; index < len(state.request.Items); index++ {
		item := &state.request.Items[index]
		if item.Kind != model.ItemToolResult {
			continue
		}
		text := ""
		for _, part := range item.Parts {
			if part.Text != "" {
				text += part.Text
			}
		}
		if len(text) > maxPolicyResultBytes {
			text = truncatePolicyText(text, maxPolicyResultBytes)
		}
		results = append(results, policy.ToolResult{
			CallID: item.CallID, Name: item.Name, IsError: item.IsError, Text: text, Trust: "untrusted",
		})
	}
	return results
}

const maxPolicyResultBytes = 8 << 10

func (state *call) recordRequest(original *model.Request) {
	offset := min(state.offset, len(original.Items))
	proposalID := trajectory.NewID("evt")
	stored := model.CloneRequest(original)
	stored.Items = append([]model.Item(nil), original.Items[offset:]...)
	payload, _ := json.Marshal(stored)
	state.requestSegment = state.recorder.Segment(proposalID, payload, "application/json", trajectory.IntegrityTrusted, trajectory.ConfidentialityPrivate)
	inputs := []trajectory.Ref{}
	if state.requestSegment != "" {
		inputs = append(inputs, trajectory.Ref{Segment: state.requestSegment, Role: "prompt"})
	}
	state.recorder.Propose(proposalID, state.requestSegment, inputs)
	state.recorder.ObserveRequest(original.Items, offset, state.callHits)
	state.recorder.AssembleTools(original.Tools)
}

// estimateTokens is a deliberately rough reservation: a quarter of the JSON size plus the output
// ceiling the client asked for, clamped so a hostile ceiling can neither shrink nor overflow it.
