package pipeline

import (
	"net/http"
	"time"

	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/llm/codec"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
	"github.com/yv1ing/SafeAgent/internal/platform/metrics"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/threat"
)

// finish ends a call for which no response exists: nothing was attempted, or every attempt failed
// before the client saw a byte.
func (state *call) finish(failure *model.Error) *model.Error {
	state.applyLossHeaders(nil)
	if err := state.settle(failure, nil, nil); err != nil {
		state.pipeline.logger.Error("call could not be settled", "call", state.recorder.Call().ID, "error", err)
		failure = internal("audit_unavailable", "The call could not be recorded.")
	}
	state.reply(failure)
	return failure
}

func (state *call) reply(failure *model.Error) {
	writeError(state.writer, state.pipeline.codecs, state.kind, failure)
}

// guardSettlement is the last line of defence for the call projection. A panic, or a refusal after
// the row was already opened, must not leave a call that looks alive forever. FailCall only touches a
// row still in the running state, so a call that settled normally is untouched; the pointer check
// skips the write entirely in that case.
func (state *call) guardSettlement() {
	if state.recorder == nil || state.pipeline.repository == nil {
		return
	}
	record := state.recorder.Call()
	if record.ID == "" || record.State != "running" {
		return
	}
	ctx, cancel := persistenceContext()
	defer cancel()
	if err := state.pipeline.repository.FailCall(ctx, record.ID, "unsettled_request"); err != nil {
		state.pipeline.logger.Error("unsettled call could not be marked failed", "call", record.ID, "error", err)
	}
}

// refuse answers a call turned away before any upstream was tried and, when it was already
// recorded, settles it as rejected.
func (pipeline *Pipeline) refuse(state *call, kind model.Format, writer Writer, failure *model.Error) {
	if state != nil {
		defer state.release()
		if state.opened {
			if err := state.settle(failure, nil, nil); err != nil {
				state.pipeline.logger.Error("refused call could not be settled", "call", state.recorder.Call().ID, "error", err)
				failure = internal("audit_unavailable", "The call could not be recorded.")
			}
		}
	}
	writeError(writer, pipeline.codecs, kind, failure)
}

// settle records the terminal call state and the one model action execution. A main task stays
// open until it is closed; an auxiliary task ends with its call.
func (state *call) settle(failure *model.Error, usage *model.Usage, modelEntry *entity.Model) error {
	record := state.recorder.Call()
	settled := settlementFor(failure, state.lane)
	if settled.outcome == classify.OutcomeBlocked {
		metrics.Blocked.Inc()
	}
	record.Outcome = settled.outcome
	record.Attempts = state.attempts
	record.DurationMilliseconds = int(time.Since(state.started).Milliseconds())
	record.State = settled.state
	if modelEntry != nil {
		record.Currency = modelEntry.Currency
		record.CostMicros = cost(modelEntry, usage)
	}
	if usage != nil {
		record.InputTokens, record.OutputTokens = usage.Input, usage.Output
		record.CacheReadTokens, record.CacheWriteTokens, record.ReasoningTokens = usage.CacheRead, usage.CacheWrite, usage.Reasoning
		record.UsageKnown = true
	}
	if state.reserved {
		state.reserved = false
		ctx, cancel := persistenceContext()
		settleErr := state.pipeline.repository.SettleTokens(ctx, state.identity.Project.ID, state.day, state.estimate, tokens(usage))
		if settleErr != nil {
			state.pipeline.logger.Error("quota settlement failed after retries", "call", record.ID, "error", settleErr)
			state.recorder.GateDecision("release", "record", false, false, "quota_failed", "usage_settle_failed", threat.SeverityInfo, "usage settlement failed", nil)
		}
		cancel()
	}
	code := ""
	if failure != nil {
		code = failure.Code
	}
	record.ErrorCode = code
	// The attempt's terminal event belongs to the same append batch as the call settlement; a
	// separate batch could be lost after the recorder seals, leaving an attempt running forever.
	state.closeAttempt(settled.outcome, code)
	ctx, cancel := persistenceContext()
	defer cancel()
	losses := mergeLosses(state.failureLedger.Losses, nil)
	repairs := mergeRepairs(state.failureLedger.Repairs, nil)
	err := state.recorder.Finish(ctx, settled.state, string(settled.outcome), code, usage, record.CostMicros, record.Currency,
		record.DurationMilliseconds, record.FirstTokenMilliseconds, losses, repairs, record.ToolCallIDs,
		state.streamCommitted, failure != nil && state.streamCommitted, state.streamTruncated,
		failure != nil && failure.Class == model.ClassPolicy, state.responseContent)
	if err != nil {
		metrics.AuditFailures.Inc()
		state.pipeline.logger.Error("ledger could not be appended", "call", record.ID, "state", settled.state, "error", err)
		// The call row is only a projection of the ledger, so it cannot be settled from events that
		// never became durable. Marking it explicitly is the one write that keeps a failed append from
		// leaving a call that looks alive forever; the code names the audit trail as the cause.
		closeCtx, close := persistenceContext()
		defer close()
		if markErr := state.pipeline.repository.FailCall(closeCtx, record.ID, "audit_unavailable"); markErr != nil {
			state.pipeline.logger.Error("unauditable call could not be marked failed", "call", record.ID, "error", markErr)
		}
		return err
	}
	return nil
}

func writeError(writer Writer, codecs codec.Registry, kind model.Format, failure *model.Error) {
	status := failure.Status
	body := model.Marshal(map[string]any{"error": map[string]any{"message": failure.Message}})
	if coder, found := codecs.Get(kind); found {
		status, body = coder.EncodeError(failure, false)
	}
	if status == 0 {
		status = http.StatusInternalServerError
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_, _ = writer.Write(body)
}

func (pipeline *Pipeline) WriteError(writer Writer, kind model.Format, failure *model.Error) {
	writeError(writer, pipeline.codecs, kind, failure)
}
