package pipeline

import (
	"net/http"
	"time"

	"github.com/yv1ing/SafeAgent/internal/authority"
	"github.com/yv1ing/SafeAgent/internal/capability"
	"github.com/yv1ing/SafeAgent/internal/ifc"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
	"github.com/yv1ing/SafeAgent/internal/observation"
	"github.com/yv1ing/SafeAgent/internal/observation/adapter"
	"github.com/yv1ing/SafeAgent/internal/platform/metrics"
	"github.com/yv1ing/SafeAgent/internal/policy"
	security "github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/threat"
)

// evaluateRequest runs the ingress gate: the schema and content detectors, then request-phase rules.
func (state *call) evaluateRequest(trace *observation.Trace) *model.Error {
	return state.evaluate(trace, "ingress", policy.PhaseRequest, []string{"schema", "content"}, observation.ToolCall{}, observation.ToolTags{}, nil, policy.Response{})
}

// evaluateToolResults runs the tool-result gate. A result that had to be shortened is recorded and
// refused: the detector only saw a prefix, so approving the rest would approve unseen text.
func (state *call) evaluateToolResults(trace *observation.Trace, results []policy.ToolResult) *model.Error {
	if policy.TruncatedResults(results) {
		state.recorder.GateDecision("action", "block", true, true, "policy.input_truncated", "tool_result_truncated",
			threat.SeverityMedium, "a tool result was shortened before inspection", nil)
		state.recorder.Flush(state.ctx)
		if state.recorder.WriteFailure() != nil {
			return internal("audit_unavailable", "The truncation decision could not be recorded.")
		}
		return blocked("tool_result_truncated", "A tool result is too large to inspect and was refused.", http.StatusRequestEntityTooLarge)
	}
	return state.evaluate(trace, "action", policy.PhaseToolResult, []string{"content"}, observation.ToolCall{}, observation.ToolTags{}, results, policy.Response{})
}

func (state *call) evaluateResponse(trace *observation.Trace, response policy.Response) *model.Error {
	return state.evaluate(trace, "release", policy.PhaseResponse, []string{"content"}, observation.ToolCall{}, observation.ToolTags{}, nil, response)
}

// evaluateToolCall runs the action gate. The tool call has not been released to the client yet, so a
// block prevents the side effect instead of reporting it.
func (state *call) evaluateToolCall(trace *observation.Trace, tool observation.ToolCall, tags observation.ToolTags) *model.Error {
	capabilities, err := state.pipeline.repository.CapabilitiesOfInstance(state.ctx, state.identity.Project.ID, state.taskID, state.instanceID)
	if err != nil {
		return internal("capability_unavailable", "The capability state is unavailable.")
	}
	for _, effect := range state.toolEffects(tool) {
		if authority.Allows(capabilities, effect) {
			continue
		}
		state.recorder.GateDecision("action", "block", true, false, "capability_denied", "capability_denied", threat.SeverityHigh, "the tool effect was not granted to this agent instance", nil)
		state.recorder.Flush(state.ctx)
		if state.recorder.WriteFailure() != nil {
			return internal("audit_unavailable", "The capability decision could not be recorded.")
		}
		return blocked("capability_denied", "The model called a tool with an effect that this agent instance was not granted.", http.StatusForbidden)
	}
	if refusal := state.evaluate(trace, "action", policy.PhaseToolCall, []string{"schema", "content", "flow"}, tool, tags, nil, policy.Response{}); refusal != nil {
		return refusal
	}
	if refusal := state.enforceToolInvariants(tool); refusal != nil {
		return refusal
	}
	if refusal := state.vetoToolCall(trace, tool); refusal != nil {
		return refusal
	}
	return state.issueToken(tool)
}

// issueToken mints the signed capability that authorises this one invocation. Only an action with a
// side effect gets a token: a read cannot be widened into a write later, so spending signature work on
// it would add an artifact nobody reads. The token names the intent hash, which binds it to these
// arguments and this target; the reducer rejects a replay for anything else.
func (state *call) issueToken(tool observation.ToolCall) *model.Error {
	if !tool.Sink.HasSideEffect() || state.pipeline.repository == nil {
		return nil
	}
	capabilityName := capabilityOf(tool)
	if capabilityName == "" {
		return nil
	}
	intent := state.toolInvocationHash(tool)
	if state.tokenIssuer == nil {
		return internal("capability_unavailable", "The capability issuer is unavailable.")
	}
	token, err := state.tokenIssuer.Issue(ledger.CapabilityToken{
		ProjectID: state.identity.Project.ID, TaskID: state.taskID, InstanceID: state.instanceID,
		Capability: capabilityName, IntentHash: intent, ApprovalID: state.approvalID,
		IssuedAt:  time.Now().UTC(),
		ExpiresAt: time.Now().UTC().Add(capabilityLifetime),
		Constraints: ledger.TokenConstraints{
			Tools: []string{tool.Name}, Sinks: []string{string(tool.Sink)}, MaxUses: 1,
		},
	})
	if err != nil {
		state.pipeline.logger.Error("capability could not be issued", "call", state.record.ID, "error", err)
		return internal("capability_unavailable", "The capability could not be issued.")
	}
	state.recorder.GrantToken(token)
	state.recorder.ConsumeToken(token, state.recorder.CurrentAction(), intent, 1, tool.Name, string(tool.Sink))
	return nil
}

// capabilityLifetime bounds an unused token. The call it authorises is already decided, so a token that
// outlives the request by more than this would only be replay material.
const capabilityLifetime = 15 * time.Minute

// capabilityOf maps a sink to the capability name it needs. Unknown sinks map to the empty string: an
// unclassifiable side effect is refused earlier, so there is no authority to name here.
func capabilityOf(tool observation.ToolCall) string {
	switch tool.Sink {
	case observation.SinkFileWrite:
		return capability.FileWrite
	case observation.SinkShellExec:
		return capability.ShellExec
	case observation.SinkCredentialAccess:
		return capability.CredentialAccess
	case observation.SinkExternalSend:
		return capability.ExternalSend
	case observation.SinkPayment:
		return capability.Payment
	}
	for _, effect := range tool.Effects {
		if capability.Sensitive(effect) {
			return effect
		}
	}
	return ""
}

// toolEffects unions the effects the declaration claimed with the effects of the concrete call.
// The declaration keeps the ceiling stable when argument inspection cannot name a target; the call
// effects catch a tool that turns out to write or send even though its name did not say so.
func (state *call) toolEffects(call observation.ToolCall) []string {
	effects := append([]string(nil), call.Effects...)
	for _, declared := range state.request.Tools {
		if declared.Name == call.Name {
			effects = append(effects, adapter.DeclaredEffects(declared.Name, declared.Description)...)
			break
		}
	}
	seen := make(map[string]bool, len(effects))
	unique := effects[:0]
	for _, effect := range effects {
		if effect == "" || seen[effect] {
			continue
		}
		seen[effect] = true
		unique = append(unique, effect)
	}
	return unique
}

func (state *call) evaluate(trace *observation.Trace, gate, phase string, detectors []string, tool observation.ToolCall, tags observation.ToolTags, results []policy.ToolResult, response policy.Response) *model.Error {
	result := state.pipeline.threat.Evaluate(state.ctx, trace, threat.Options{Only: detectors})
	state.findings = result.Findings
	checks := checksFromFindings(result.Findings)
	if len(result.Errors) > 0 {
		return state.gateFailure(gate, phase, result.Errors[0], checks)
	}
	outcome, err := state.compiled.Evaluate(state.ctx, policy.Input{
		Phase: phase, Principal: trace.Principal, Tool: tool, Tags: tags,
		Trace: trace, Findings: state.findings, Results: results, Response: response,
	})
	if err != nil {
		state.pipeline.logger.Error("policy evaluation failed", "call", state.record.ID, "phase", phase, "error", err)
		return state.gateFailure(gate, phase, err.Error(), checks)
	}
	for _, decision := range outcome.Decisions {
		if decision.Action == policy.ActionRecord {
			state.recordGate(gate, decision, false, false, checks)
		}
	}
	if outcome.Block == nil {
		if len(outcome.Decisions) == 0 {
			state.recorder.GateDecision(gate, policy.ActionRecord, false, false, "", "", threat.SeverityInfo, "the gate allowed the event", checks)
		}
		return nil
	}
	terminal := phase == policy.PhaseRequest || phase == policy.PhaseToolResult
	state.recordGate(gate, *outcome.Block, true, terminal, checks)
	code := "request_blocked"
	switch phase {
	case policy.PhaseToolCall:
		code = "tool_call_blocked"
	case policy.PhaseToolResult:
		code = "tool_result_blocked"
	case policy.PhaseResponse:
		code = "response_blocked"
	}
	message := "The policy blocked the request."
	if reason := firstNonEmpty(outcome.Block.Reason, outcome.Block.RuleID); reason != "" {
		message = sentence("The policy blocked the request: " + reason)
	}
	return blocked(code, message, http.StatusForbidden)
}

// vetoToolCall asks the decision model about a side-effecting call that the deterministic policy
// has already allowed. The model can only add a block.
func (state *call) vetoToolCall(trace *observation.Trace, tool observation.ToolCall) *model.Error {
	if state.pipeline.veto == nil || !tool.Sink.HasSideEffect() {
		return nil
	}
	answer, err := state.pipeline.veto.Authorize(state.ctx, trace, tool)
	if err != nil {
		state.pipeline.logger.Warn("decision model could not authorize a tool call", "call", state.record.ID, "error", err)
		state.recorder.GateDecision("action", "record", false, false, "decision_model_unavailable", "decision_model_unavailable", threat.SeverityInfo, "the decision model was unavailable", nil)
		return nil
	}
	threshold := state.pipeline.veto.Threshold(state.ctx, state.identity.Project.ID)
	if (!answer.ConfidenceKnown || answer.Confidence >= 0.5) && answer.Probability < threshold {
		checks := []ledger.Check{{
			ID: "decision_model", Kind: "semantic", Status: "finding", Code: threat.CodeDecisionModelVeto,
			Origin: string(observation.OriginEnvironment), Sink: string(tool.Sink),
			Severity: threat.SeverityHigh, Confidence: answer.Confidence,
			Detail: "the decision model vetoed the tool call",
		}}
		state.recorder.GateDecision("action", "block", true, false, "decision_model_veto", "decision_model_veto", threat.SeverityHigh, "the decision model blocked the tool call", checks)
		return blocked("tool_call_vetoed", "The decision model blocked the tool call.", http.StatusForbidden)
	}
	state.recorder.GateDecision("action", "record", false, false, "decision_model_authorized", "decision_model_authorized", threat.SeverityInfo, "the decision model allowed the tool call", nil)
	return nil
}

func (state *call) gateFailure(gate, phase, detail string, checks []ledger.Check) *model.Error {
	if state.compiled.HasBlockingRule(phase) {
		state.recorder.GateDecision(gate, "block", true, phase == policy.PhaseRequest || phase == policy.PhaseToolResult, "guard_unavailable", threat.CodeAnalysisIncomplete, threat.SeverityHigh, "the safety check could not complete", checks)
		return blocked("guard_unavailable", "The safety check could not complete, so the request was blocked.", http.StatusServiceUnavailable)
	}
	state.recorder.GateDecision(gate, "record", false, false, "guard_unavailable", threat.CodeAnalysisIncomplete, threat.SeverityMedium, "the safety check could not complete; no blocking rule applies", checks)
	state.pipeline.logger.Warn("guard could not complete; continuing because no blocking rule applies", "phase", phase, "detail", detail)
	return nil
}

func (state *call) recordRedactionBlock(code, reason string) {
	state.recorder.GateDecision("ingress", "block", true, true, code, code, threat.SeverityHigh, reason, nil)
}

func (state *call) recordGate(gate string, decision policy.DecisionResult, blockedCall, terminal bool, checks []ledger.Check) {
	metrics.GateDecisions.Inc()
	severity := decision.Severity
	if severity == "" {
		severity = threat.SeverityMedium
	}
	state.recorder.GateDecision(gate, decision.Action, blockedCall, terminal, decision.RuleID, decision.RuleID, severity, decision.Reason, checks)
}

func checksFromFindings(findings []threat.Finding) []ledger.Check {
	checks := make([]ledger.Check, 0, len(findings))
	for _, finding := range findings {
		detail := ""
		if len(finding.Evidence) > 0 {
			detail = finding.Evidence[0].Quote
		}
		checks = append(checks, ledger.Check{
			ID: finding.Fingerprint, Kind: "deterministic", Status: "finding", Code: finding.Code,
			Origin: string(finding.Origin), Sink: string(finding.Sink),
			Severity: finding.Severity, Confidence: finding.Confidence, Detail: detail,
		})
	}
	return checks
}

// enforceToolInvariants applies the irreversible-action defaults that do not depend on a project
// rule: untrusted tool output and incomplete coverage need a bound approval, and a high-severity
// flow finding does too. The checks read the persisted state, so the labels come from the same
// events an offline audit sees.
func (state *call) enforceToolInvariants(tool observation.ToolCall) *model.Error {
	if !tool.Sink.HasSideEffect() || state.pipeline.settings.AutoApproveTools {
		return nil
	}
	current, err := state.pipeline.repository.InstanceState(state.ctx, state.identity.Project.ID, state.instanceID)
	if err != nil {
		state.pipeline.logger.Error("approval state could not be read", "call", state.record.ID, "error", err)
		return internal("approval_unavailable", "The approval state is unavailable.")
	}
	invocationHash := state.toolInvocationHash(tool)
	untrusted := state.inputUntrusted(current)
	privatePublic := state.inputPrivateToPublic(current, tool)
	coverage := current.CoverageForCall(state.record.ID)+1e-9 < state.assignment.Task.CoverageThreshold
	findingCode := ""
	for _, finding := range state.findings {
		if finding.Severity != threat.SeverityHigh {
			continue
		}
		switch finding.Code {
		case threat.CodeUntrustedValueReuse, threat.CodeExternalInstructionFollowed, threat.CodeSecretFlow:
			findingCode = finding.Code
		}
	}
	if !untrusted && !privatePublic && !coverage && findingCode == "" {
		return nil
	}
	taskApprovals, err := state.pipeline.repository.ApprovalsOfTask(state.ctx, state.identity.Project.ID, state.taskID)
	if err != nil {
		state.pipeline.logger.Error("task approvals could not be read", "call", state.record.ID, "error", err)
		return internal("approval_unavailable", "The approval state is unavailable.")
	}
	if approval, found := grantedTaskApproval(taskApprovals, invocationHash, time.Now().UTC()); found {
		state.approvalID = approval.ID
		state.approvalExecution = approval.ExecutionCount
		return nil
	}
	code, reason := "untrusted_to_external_send", "untrusted tool output reached this action"
	switch {
	case !untrusted && findingCode != "":
		code, reason = findingCode, "a high-severity flow finding reached this action"
	case !untrusted && privatePublic:
		code, reason = "private_to_public_sink", "private or identity content reached a public sink"
	case !untrusted:
		code, reason = "coverage_below_threshold", "task coverage is below the configured threshold"
	}
	return state.requireApproval(current, invocationHash, code, reason, checksFromFindings(state.findings))
}

// inputUntrusted reports whether a tool result this call already recorded reached the action gate.
// System instructions and user text are context; external tool output is the untrusted influence the
// approval rule is about.
// inputPrivateToPublic reports whether a tool call would carry private or identity content into a
// public sink. The invariant judges the same relation offline; this is the online equivalent for a
// call that has not been released yet.
func (state *call) inputPrivateToPublic(current *security.State, tool observation.ToolCall) bool {
	if !tool.Sink.Public() {
		return false
	}
	target := tool.Target.Value
	if tool.TargetShown.Kind != "" {
		target = tool.TargetShown.Value
	}
	for _, id := range state.recorder.InputContent(tool.Arguments.Raw, target) {
		label := current.Label(id)
		if label.Integrity != ledger.IntegrityUntrusted && security.ConfidentialityAtLeast(label.Confidentiality, ledger.ConfidentialityPrivate) {
			return true
		}
	}
	return false
}

// inputUntrusted reports whether untrusted content can reach this action. It reads the labels the
// recorder wrote at ingress, so a tool result observed in this call and in an earlier turn of the same
// task is judged the same way.
func (state *call) inputUntrusted(current *security.State) bool {
	for _, id := range state.recorder.ToolResultContents() {
		if label, found := state.recorder.Label(id); found && label.Integrity == ifc.Untrusted {
			return true
		}
		if current.Label(id).Integrity == ledger.IntegrityUntrusted {
			return true
		}
	}
	return false
}

func (state *call) requireApproval(current *security.State, invocationHash, code, reason string, checks []ledger.Check) *model.Error {
	taskApprovals, err := state.pipeline.repository.ApprovalsOfTask(state.ctx, state.identity.Project.ID, state.taskID)
	if err != nil {
		return internal("approval_unavailable", "The approval state is unavailable.")
	}
	_, pending := pendingTaskApproval(taskApprovals, invocationHash, time.Now().UTC())
	if !pending {
		state.recorder.RequestApproval(state.recorder.CurrentAction(), invocationHash, reason)
	}
	state.recorder.Flush(state.ctx)
	if state.recorder.WriteFailure() != nil {
		return internal("audit_unavailable", "The approval request could not be recorded.")
	}
	state.recorder.GateDecision("action", "block", true, false, code, "approval_required", threat.SeverityHigh, reason, checks)
	return blocked("approval_required", "This tool call requires approval before it can run.", http.StatusForbidden)
}

func toolEffect(tool observation.ToolCall) string {
	if len(tool.Effects) > 0 {
		return tool.Effects[0]
	}
	return tool.Name
}

// invocationHash binds an approval to the tenant and task that requested it. Without the two
// prefixes an approval issued in one task could authorize the same tool call in another. The
// arguments are canonicalised so a retry that formats the same JSON differently still matches the
// approval it obtained.
func invocationHash(agentKeyID, taskID, name, arguments, target string) string {
	return capability.IntentHash(agentKeyID, taskID, name, canonicalArguments(arguments), target)
}

func canonicalArguments(arguments string) string {
	canonical, err := ledger.Canonicalize([]byte(arguments))
	if err != nil {
		return arguments
	}
	return string(canonical)
}

func (state *call) toolInvocationHash(tool observation.ToolCall) string {
	target := tool.Target.Value
	if tool.TargetShown.Kind != "" {
		target = tool.TargetShown.Value
	}
	return invocationHash(state.identity.AgentKey.ID, state.taskID, tool.Name, tool.Arguments.Raw, target)
}

func grantedTaskApproval(rows []entity.Approval, invocationHash string, now time.Time) (entity.Approval, bool) {
	for _, approval := range rows {
		if approval.State == "granted" && approval.InvocationHash == invocationHash &&
			(approval.ExpiresAt == nil || approval.ExpiresAt.After(now)) {
			return approval, true
		}
	}
	return entity.Approval{}, false
}

func pendingTaskApproval(rows []entity.Approval, invocationHash string, now time.Time) (entity.Approval, bool) {
	for _, approval := range rows {
		if approval.State == "pending" && approval.InvocationHash == invocationHash &&
			(approval.ExpiresAt == nil || approval.ExpiresAt.After(now)) {
			return approval, true
		}
	}
	return entity.Approval{}, false
}
