package pipeline

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/lineage"
	"github.com/yv1ing/SafeAgent/internal/llm/codec"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
	"github.com/yv1ing/SafeAgent/internal/llm/stream"
	"github.com/yv1ing/SafeAgent/internal/observation"
	"github.com/yv1ing/SafeAgent/internal/observation/adapter"
	"github.com/yv1ing/SafeAgent/internal/platform/metrics"
	"github.com/yv1ing/SafeAgent/internal/platform/routing"
	"github.com/yv1ing/SafeAgent/internal/policy"
	"github.com/yv1ing/SafeAgent/internal/redact"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/threat"
)

// run walks the candidate list until one produces a response. Each candidate is admitted by its
// circuit breaker immediately before use and every admission is answered with exactly one verdict.
func (state *call) run() {
	var last *model.Error
	for _, candidate := range state.candidates {
		if state.attempts >= state.pipeline.settings.MaxAttempts {
			break
		}
		channel := state.available.byID[candidate.Target.ChannelID]
		if channel == nil {
			continue
		}
		admission, admitted := state.pipeline.selector.Admit(candidate)
		if !admitted {
			continue
		}
		if state.ctx.Err() != nil {
			state.pipeline.selector.RecordNeutral(admission)
			state.finish(cancelled())
			return
		}
		outcome := state.try(channel, admission)
		if outcome.done {
			return
		}
		last = outcome.failure
		if !failsOver(last) {
			break
		}
	}
	if last == nil {
		last = failure("upstream_failure", model.ClassNoChannel, "no_available_channel", "No channel could serve the request.", http.StatusServiceUnavailable)
	}
	state.finish(last)
}

type outcome struct {
	done    bool
	failure *model.Error
}

// try runs every key of one candidate. It settles the breaker exactly once.
func (state *call) try(channel *entity.Channel, admission routing.Admission) outcome {
	selector, candidate := state.pipeline.selector, admission.Candidate
	var last *model.Error
	for _, key := range candidate.Keys {
		for state.attempts < state.pipeline.settings.MaxAttempts {
			if state.ctx.Err() != nil {
				selector.RecordNeutral(admission)
				state.finish(cancelled())
				return outcome{done: true}
			}
			state.attempts++
			state.recorder.Call().Attempts = state.attempts
			attemptAction := state.recorder.AttemptProposed(channel.ID, channel.Name, candidate.Target.ModelID, candidate.Target.UpstreamModel, candidate.Target.Format, state.attempts)
			state.openAttempt(attemptAction, state.attempts)
			result, failure := state.attempt(channel, candidate, key)
			switch result {
			case attemptCompleted:
				// The response path settled the call, and settlement closed the attempt in that batch.
				selector.RecordSuccess(state.stickyKey, admission)
				return outcome{done: true}
			case attemptEnded:
				// The terminal path settled the call, and settlement closed the attempt in that batch.
				state.judge(admission, failure)
				return outcome{done: true}
			}
			last = failure
			if failure == nil {
				break
			}
			state.closeAttempt(settlementFor(failure, state.lane).outcome, failure.Code)
			// A connection that never produced a response is usually a pooled socket the upstream
			// already closed; Go will not replay a POST on its own, so retrying here keeps one dead
			// socket from opening the breaker. The attempt stays visible in the call record.
			if failure.Code == "upstream_unreachable" && state.attempts < state.pipeline.settings.MaxAttempts {
				continue
			}
			break
		}
		if last == nil || (last.Class != model.ClassAuth && last.Class != model.ClassRateLimit) {
			break
		}
	}
	state.judge(admission, last)
	return outcome{failure: last}
}

func (state *call) openAttempt(actionID string, number int) {
	state.attemptAction, state.attemptNumber = actionID, number
}

// closeAttempt records the in-flight attempt's terminal state. Settlement calls it before sealing
// the recorder, so the attempt close and the call close always share one append batch.
func (state *call) closeAttempt(outcome classify.Outcome, code string) {
	if state.attemptAction == "" {
		return
	}
	state.recorder.AttemptExecuted(state.attemptAction, state.attemptNumber, outcome, code)
	state.attemptAction, state.attemptNumber = "", 0
}

// judge reports an attempt's outcome to the breaker: only upstream health problems count against it.
func (state *call) judge(admission routing.Admission, failure *model.Error) {
	selector := state.pipeline.selector
	if failure != nil && failure.Class == model.ClassTransient {
		selector.RecordFailure(admission)
		return
	}
	selector.RecordNeutral(admission)
}

type attemptResult int

const (
	attemptFailed attemptResult = iota
	attemptEnded
	attemptCompleted
)

// attempt prepares and opens one upstream response and drives it to the end.
func (state *call) attempt(channel *entity.Channel, candidate routing.Candidate, key routing.Key) (attemptResult, *model.Error) {
	metrics.UpstreamAttempts.Inc()
	ctx, cancel := attemptContext(state.ctx, channel)
	defer cancel()
	state.applyLossHeaders(nil)
	prepared, failure := state.prepare(candidate)
	if failure != nil {
		return attemptFailed, failure
	}
	state.recorder.Flush(ctx)
	if state.recorder.WriteFailure() != nil {
		return attemptFailed, internal("audit_unavailable", "The attempt could not be recorded.")
	}
	upstream, failure, field := state.openUpstream(ctx, prepared, key)
	if field != "" && upstream == nil && state.attempts < state.pipeline.settings.MaxAttempts {
		// The rejected field ends this attempt. Close it before the retry becomes the attempt in
		// flight, so the retry's outcome is never written onto the rejected request.
		code, outcome := "unsupported_field", classify.OutcomeUpstreamError
		if failure != nil {
			code, outcome = failure.Code, settlementFor(failure, state.lane).outcome
		}
		state.closeAttempt(outcome, code)
		if retried, retriedPrepared, retryFailure := state.retryWithoutField(ctx, channel, candidate, key, field); retried != nil {
			upstream, prepared, failure = retried, retriedPrepared, nil
		} else if retryFailure != nil {
			failure = retryFailure
		}
	}
	if failure != nil {
		if failure.Class == model.ClassCancelled {
			return attemptEnded, state.finish(failure)
		}
		return attemptFailed, failure
	}
	defer upstream.close()
	record := state.recorder.Call()
	record.ChannelID, record.ModelID, record.UpstreamModel = channel.ID, candidate.Target.ModelID, candidate.Target.UpstreamModel
	record.Currency = upstream.endpoint.model.Currency
	record.UpstreamFormat = string(upstream.endpoint.format)
	if state.stream {
		state.applyLossHeaders(mergeLosses(state.failureLedger.Losses, prepared.losses))
		return state.streamResponse(ctx, upstream, candidate)
	}
	return state.collectResponse(ctx, upstream, candidate)
}

func attemptContext(parent context.Context, channel *entity.Channel) (context.Context, context.CancelFunc) {
	if channel.TimeoutSeconds > 0 {
		return context.WithTimeout(parent, time.Duration(channel.TimeoutSeconds)*time.Second)
	}
	return context.WithCancel(parent)
}

// retryWithoutField drops one request field the upstream rejected and retries the same key once.
func (state *call) retryWithoutField(ctx context.Context, channel *entity.Channel, candidate routing.Candidate, key routing.Key, field string) (*upstreamCall, *prepared, *model.Error) {
	endpoint, found := state.endpoints[endpointKey(candidate.Target.ChannelID, candidate.Target.ModelID, model.Format(candidate.Target.Format))]
	if !found {
		return nil, nil, nil
	}
	applyCapabilityOverride(&endpoint.endpoint, field)
	state.endpoints[endpointKey(candidate.Target.ChannelID, candidate.Target.ModelID, model.Format(candidate.Target.Format))] = endpoint
	removed := model.Loss{Path: field, Code: model.LossCapabilityRemoved, Class: model.LossDegraded, Detail: "the upstream rejected this field; it is now omitted for this channel", To: endpoint.format}
	state.failureLedger.Losses = append(state.failureLedger.Losses, removed)
	persist, cancel := persistenceContext()
	if err := state.pipeline.repository.AddCapabilityOverride(persist, entity.CapabilityOverride{
		ChannelID: endpoint.channel.ID, ModelID: endpoint.model.ID, Format: string(endpoint.format),
		Field: field, Reason: "rejected by the upstream",
	}); err != nil {
		state.pipeline.logger.Warn("capability override could not be stored", "channel", endpoint.channel.ID, "field", field, "error", err)
	}
	cancel()
	prepared, failure := state.prepare(candidate)
	if failure != nil {
		return nil, nil, failure
	}
	prepared.losses = append(prepared.losses, removed)
	// The retry is a second upstream call, so it is counted and audited as its own provider attempt.
	// Its outcome is recorded when the retried request settles, not when the connection opens.
	state.attempts++
	state.recorder.Call().Attempts = state.attempts
	attemptAction := state.recorder.AttemptProposed(channel.ID, channel.Name, candidate.Target.ModelID, candidate.Target.UpstreamModel, candidate.Target.Format, state.attempts)
	state.openAttempt(attemptAction, state.attempts)
	upstream, failure, _ := state.openUpstream(ctx, prepared, key)
	return upstream, prepared, failure
}

func (state *call) streamResponse(ctx context.Context, upstream *upstreamCall, candidate routing.Candidate) (attemptResult, *model.Error) {
	meta := model.ResponseMeta{ID: model.ResponseID(state.kind, state.recorder.Call().ID, ""), Model: state.request.Model}
	options := stream.Options{
		Encoder:       state.coder.NewStreamEncoder(meta, state.clientPeer()),
		Writer:        state.writer,
		Journal:       model.NewJournal(),
		Restorers:     scopeRestorers{scope: state.scope},
		Gate:          state.toolGate,
		ToolKinds:     state.toolKinds,
		Format:        state.kind,
		IncludeUsage:  state.request.StreamOptions != nil && state.request.StreamOptions.IncludeUsage,
		ResponseID:    meta.ID,
		ResponseModel: meta.Model,
		Raw:           upstream.endpoint.format == state.kind && state.kind != model.Responses && !state.historyExpanded && state.rawResponseSafe(),
		Keepalive:     state.pipeline.settings.Keepalive,
		HoldLimit:     state.pipeline.settings.ToolHoldBytes,
		OnFirstToken:  state.recordFirstToken,
		FailureEncoder: func() codec.StreamEncoder {
			return state.coder.NewStreamEncoder(meta, state.clientPeer())
		},
	}
	if state.reviewBytes > 0 {
		options.Review = state.reviewStream
		options.ReviewBytes = state.reviewBytes
		options.ReviewTimeout = state.reviewTimeout
	}
	session := stream.New(options)
	if upstream.response != nil {
		state.failureLedger.Losses = append(state.failureLedger.Losses, upstream.losses...)
		for _, event := range stream.Events(upstream.response) {
			if failure := session.Handle([]model.Event{event}, nil); failure != nil {
				return state.endSessionFailure(session, upstream, failure)
			}
		}
	} else {
		if failure := state.consume(ctx, upstream, session); failure != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) && state.ctx.Err() == nil {
				failure = timedOut()
			}
			return state.endSessionFailure(session, upstream, failure)
		}
	}
	if session.Journal().Failure() == nil {
		if failure := session.ReviewNow(); failure != nil {
			return state.blockReviewedStream(session, upstream, failure)
		}
	}
	return state.completeStream(session, upstream)
}

func (state *call) rawResponseSafe() bool {
	return state.redactedOccurrences == 0 && !state.hasSignatures
}

func (state *call) clientPeer() codec.Peer {
	peer := state.peer
	peer.Model = state.request.Model
	peer.IncludeUsage = state.request.StreamOptions != nil && state.request.StreamOptions.IncludeUsage
	return peer
}

func (state *call) consume(ctx context.Context, upstream *upstreamCall, session *stream.Session) *model.Error {
	for {
		frame, err := upstream.reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if state.ctx.Err() != nil {
				return cancelled()
			}
			return transient("upstream_stream_failed", "The upstream stream failed.")
		}
		events, losses, err := upstream.decoder.Feed(frame)
		session.Journal().Apply(model.Event{Losses: losses})
		state.failureLedger.Losses = append(state.failureLedger.Losses, losses...)
		if err != nil {
			return upstreamDecodeFailure(err)
		}
		if failure := session.Handle(events, &frame); failure != nil {
			return failure
		}
		if ctx.Err() != nil && state.ctx.Err() == nil {
			return timedOut()
		}
	}
	trailing, losses, err := upstream.decoder.End()
	state.failureLedger.Losses = append(state.failureLedger.Losses, losses...)
	session.Journal().Apply(model.Event{Losses: losses})
	if errors.Is(err, codec.ErrTruncated) {
		return transient("upstream_stream_truncated", "The upstream stream ended before completion.")
	}
	if err != nil {
		return upstreamDecodeFailure(err)
	}
	return session.Handle(trailing, nil)
}

func (state *call) endSessionFailure(session *stream.Session, upstream *upstreamCall, failure *model.Error) (attemptResult, *model.Error) {
	if !session.Committed() {
		switch {
		case failure.Class == model.ClassPolicy:
			if state.reviewBlocked && session.Journal().Content() {
				return state.blockReviewedStream(session, upstream, failure)
			}
			session.Close()
			state.recorder.GateDecision("release", "block", true, false, "", failure.Code, threat.SeverityHigh, failure.Message, checksFromFindings(state.findings))
			return attemptEnded, state.finish(failure)
		case failure.Class == model.ClassCancelled:
			session.Close()
			return attemptEnded, state.finish(failure)
		}
		session.Close()
		return attemptFailed, failure
	}
	if failure.Class == model.ClassPolicy {
		state.recorder.GateDecision("release", "block", true, false, "", failure.Code, threat.SeverityHigh, failure.Message, checksFromFindings(state.findings))
		state.failStream(session, upstream, failure)
		return attemptEnded, failure
	}
	if failure.Class == model.ClassCancelled {
		state.failStream(session, upstream, failure)
		return attemptEnded, failure
	}
	state.failStream(session, upstream, failure)
	return attemptEnded, failure
}

func (state *call) toolGate(item model.Item) *model.Error {
	if item.Kind == model.ItemServerToolResult {
		text := serverToolContent(item)
		truncated := len(text) > maxPolicyTextBytes
		if truncated {
			text = truncatePolicyText(text, maxPolicyTextBytes)
		}
		return state.evaluateToolResults(state.baseTrace(), []policy.ToolResult{{
			CallID: item.CallID, Name: item.Name, IsError: item.IsError, Text: text, Trust: "untrusted",
			Truncated: truncated,
		}})
	}
	trace := state.baseTrace()
	translated, ok := adapter.ItemOf(item, "response.items", state.observeOptions())
	if !ok || translated.ToolCall == nil {
		return nil
	}
	adapter.AddAssistantItem(trace, translated)
	tags := observation.ToolTags{}
	declaration := ""
	if spec, found := trace.ToolSpecByName(item.ToolCall.Name); found {
		tags = spec.Tags
		declaration = spec.Description + " " + spec.DescriptionShown
	}
	target := translated.ToolCall.Target.Value
	if translated.ToolCall.TargetShown.Kind != "" {
		target = translated.ToolCall.TargetShown.Value
	}
	actionID := "act_tool_" + state.record.ID + "_" + item.ToolCall.ID
	state.recorder.SetAction(actionID)
	defer state.recorder.ResetAction()
	execution := "client"
	if item.Kind == model.ItemServerToolCall {
		execution = "provider"
	}
	keys, partial := lineage.ValueKeys(state.pipeline.secret, state.record.ProjectID, state.record.AgentKeyID, item.ToolCall.Arguments, declaration)
	if err := state.recorder.MatchPriorResults(state.ctx, keys, partial); err != nil {
		state.pipeline.logger.Error("prior tool results unavailable", "call", state.record.ID, "error", err)
		return internal("audit_unavailable", "The tool history could not be checked.")
	}
	state.recorder.ToolCall(item.ToolCall.ID, string(item.ToolCall.Kind), item.ToolCall.Name, item.ToolCall.Arguments, execution, target, string(translated.ToolCall.Sink), translated.ToolCall.Effects)
	state.approvalID, state.approvalExecution = "", 0
	if execution == "provider" {
		// A provider-executed tool is already running upstream, so the gateway cannot stop it. It
		// still passes the full gate: the policy, the capability and the decision model decide
		// whether the call is allowed, and a refusal now closes the stream. Letting provider tools
		// skip the gate would make every side effect reachable by declaring it as a server tool.
		refusal := state.evaluateToolCall(trace, *translated.ToolCall, tags)
		if refusal == nil {
			invocation := state.toolInvocationHash(*translated.ToolCall)
			if state.approvalID != "" {
				state.recorder.ConsumeApproval(state.approvalID, invocation, state.approvalExecution+1)
			}
			state.recorder.Authorize(actionID, toolEffect(*translated.ToolCall), state.approvalID, invocation)
		} else {
			state.recorder.ToolBlocked(actionID, refusal.Code)
			state.recorder.GateDecision("action", "block", true, true, "", refusal.Code, threat.SeverityHigh,
				"a provider-executed tool was refused before the response was released", checksFromFindings(state.findings))
		}
		state.recorder.Flush(state.ctx)
		if state.recorder.WriteFailure() != nil {
			return internal("audit_unavailable", "The provider tool call could not be recorded.")
		}
		return refusal
	}
	refusal := state.evaluateToolCall(trace, *translated.ToolCall, tags)
	if refusal == nil {
		if state.approvalID != "" {
			state.recorder.ConsumeApproval(state.approvalID, state.toolInvocationHash(*translated.ToolCall), state.approvalExecution+1)
		}
		state.recorder.Authorize(actionID, toolEffect(*translated.ToolCall), state.approvalID, state.toolInvocationHash(*translated.ToolCall))
	} else {
		state.recorder.ToolBlocked(actionID, refusal.Code)
	}
	state.recorder.Flush(state.ctx)
	if state.recorder.WriteFailure() != nil {
		return internal("audit_unavailable", "The tool decision could not be recorded.")
	}
	return refusal
}

func (state *call) recordFirstToken() {
	call := state.recorder.Call()
	if call.FirstTokenMilliseconds > 0 {
		return
	}
	call.FirstTokenMilliseconds = max(int(time.Since(state.started).Milliseconds()), 1)
}

type scopeRestorers struct {
	scope *redact.Scope
}

func (restorers scopeRestorers) Text() stream.Restorer {
	if restorers.scope == nil {
		return passthroughRestorer{}
	}
	return restorers.scope.TextRestorer()
}

func (restorers scopeRestorers) JSON() stream.Restorer {
	if restorers.scope == nil {
		return passthroughRestorer{}
	}
	return restorers.scope.JSONRestorer()
}

type passthroughRestorer struct{}

func (passthroughRestorer) Push(text string) string { return text }
func (passthroughRestorer) Flush() string           { return "" }
