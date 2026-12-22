package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/lineage"
	"github.com/yv1ing/SafeAgent/internal/llm/codec"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
	"github.com/yv1ing/SafeAgent/internal/observation"
	"github.com/yv1ing/SafeAgent/internal/platform/limit"
	"github.com/yv1ing/SafeAgent/internal/platform/metrics"
	"github.com/yv1ing/SafeAgent/internal/platform/routing"
	"github.com/yv1ing/SafeAgent/internal/platform/secure"
	"github.com/yv1ing/SafeAgent/internal/policy"
	"github.com/yv1ing/SafeAgent/internal/redact"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
	"github.com/yv1ing/SafeAgent/internal/threat"
)

// call carries everything one client call needs from admission to its terminal state.
type call struct {
	ctx           context.Context
	record        *entity.Call
	pipeline      *Pipeline
	kind          model.Format
	coder         codec.Codec
	peer          codec.Peer
	salt          string
	writer        Writer
	request       *model.Request
	identity      *Identity
	lane          classify.Lane
	endpoints     map[string]endpoint
	available     channels
	candidates    []routing.Candidate
	recorder      *Recorder
	scope         *redact.Scope
	compiled      *policy.Compiled
	policyVersion int64
	estimate      int64
	day           time.Time
	started       time.Time
	stickyKey     string
	release       func()
	callHits      []ledger.RedactionHit
	// redactedOccurrences counts every redaction applied to the forwarded request, including the
	// ones relocated to ancestor items. Raw pass-through is only safe when it is zero.
	redactedOccurrences int
	origins             []observation.Locator
	attempts            int
	// attemptAction names the provider attempt still in flight. Settlement closes it in the same
	// append batch as the call, so an attempt never outlives the call that owns it.
	attemptAction  string
	attemptNumber  int
	parent         *entity.Call
	historyMatches []entity.Call
	offset         int
	// client is the request as the client sent it; findings and fingerprints are taken from it,
	// never from the redacted copy that goes upstream.
	client                *model.Request
	clientHeader          http.Header
	body                  []byte
	stream                bool
	historyExpanded       bool
	streamCommitted       bool
	streamTruncated       bool
	hasSignatures         bool
	reviewBytes           int
	reviewTimeout         time.Duration
	reviewBlocked         bool
	policyTruncated       bool
	policyTruncationShown bool
	toolKinds             map[string]model.ToolKind
	failureLedger         model.Ledger
	findings              []threat.Finding
	redactionRules        []redact.Rule
	assignment            *repository.Assignment
	principal             string
	requestContent        string
	responseContent       string
	reserved              bool
	opened                bool
	approvalID            string
	approvalExecution     int64
	tokenIssuer           Issuer
	taskID                string
	turnID                string
	instanceID            string
	definitionFingerprint string
	definitionStable      bool
	historyPrefix         string
	clientFamily          string
	nativeHints           lineage.NativeHints
}

func requestHasSignature(request *model.Request) bool {
	for index := range request.System {
		if itemHasSignature(&request.System[index]) {
			return true
		}
	}
	for index := range request.Items {
		if itemHasSignature(&request.Items[index]) {
			return true
		}
	}
	return false
}

func itemHasSignature(item *model.Item) bool {
	if item.Reasoning != nil && item.Reasoning.Signature != nil {
		return true
	}
	return item.ToolCall != nil && item.ToolCall.Signature != nil
}

// admit authenticates, decodes, classifies, redacts, analyzes, routes, rate-limits and records the
// call. A non-nil state with a refusal means the call was already recorded as rejected.
func (pipeline *Pipeline) admit(ctx context.Context, input Request, writer Writer) (*call, *model.Error) {
	started := time.Now()
	identity, denied := pipeline.Authenticate(ctx, BearerToken(input.Header, input.QueryKey))
	if denied != nil {
		return nil, denied
	}
	coder, found := pipeline.codecs.Get(input.Kind)
	if !found {
		return nil, internal("unsupported_format", "The protocol is not supported.")
	}
	callID := pipeline.ids()
	salt := callID
	peer := codec.Peer{Side: codec.Client, Vendor: input.Kind.DefaultVendor(), Envelope: Envelope{Secret: pipeline.secret, Binding: identity.AgentKey.ID}, Salt: salt}
	request, decodeLosses, err := coder.DecodeRequest(input.Body, input.Header, peer)
	if err != nil {
		var failure *model.Error
		if errors.As(err, &failure) {
			return nil, failure
		}
		return nil, invalid("invalid_request", "The request is invalid: "+sentence(err.Error()))
	}
	unsealLosses := unsealRequest(peer, request)
	losses := append(decodeLosses, unsealLosses...)
	if input.Model != "" {
		request.Model = input.Model
	}
	if request.Model == "" {
		return nil, invalid("model_required", "The model field is required.")
	}
	if refusal := model.RejectUpstreamState(request); refusal != nil {
		return nil, refusal
	}
	if input.ForceStream {
		request.Stream = true
	}
	peer.IncludeUsage = request.StreamOptions != nil && request.StreamOptions.IncludeUsage

	operation := input.Operation
	if !operation.Valid() {
		operation = classify.Generation
	}
	classification := classify.Classify(operation, requestHints(input.Header, request))
	family := clientFamily(input.Header)
	hints := nativeHints(input.Header)
	state := &call{
		ctx: ctx, pipeline: pipeline, kind: input.Kind, coder: coder, peer: peer, salt: salt, writer: writer,
		request: request, identity: identity, started: started, release: func() {}, clientHeader: input.Header,
		body: input.Body, stream: request.Stream, hasSignatures: len(unsealLosses) > 0 || requestHasSignature(request),
		reviewBytes:      identity.Project.StreamReviewBytes,
		reviewTimeout:    time.Duration(identity.Project.StreamReviewTimeoutMS) * time.Millisecond,
		lane:             classification.Lane,
		definitionStable: true, clientFamily: family, nativeHints: hints,
	}
	state.tokenIssuer = pipeline.issuer
	compiled, version, err := pipeline.compiledPolicy(ctx, identity.Project.ID)
	if err != nil {
		pipeline.logger.Error("project policy could not be compiled", "project", identity.Project.ID, "error", err)
		return nil, internal("policy_unavailable", "The project policy is unavailable.")
	}
	state.compiled, state.policyVersion = compiled, version
	record := &entity.Call{
		ID: callID, ProjectID: identity.Project.ID, AgentKeyID: identity.AgentKey.ID,
		ClientFormat: string(input.Kind), ClientFamily: family, ClientSessionID: hints.SessionID,
		HistoryPrefix: state.historyPrefix,
		Operation:     classification.Operation, Purpose: classification.Purpose,
		PurposeSource: classification.PurposeSource, Lane: classification.Lane,
		PublicModel: request.Model, State: "running", Stream: request.Stream,
		CreatedAt: started, UpdatedAt: started,
	}
	state.record = record
	state.principal = identity.AgentKey.ID
	state.origins = nil

	release, err := pipeline.limiter.Acquire(
		limit.Scoped{Scope: "project:" + identity.Project.ID, Limit: limit.Limit{RequestsPerMinute: identity.Project.RequestsPerMinute, Concurrency: identity.Project.Concurrency}},
		limit.Scoped{Scope: "key:" + identity.AgentKey.ID, Limit: limit.Limit{RequestsPerMinute: identity.AgentKey.RequestsPerMinute, Concurrency: identity.AgentKey.Concurrency}},
	)
	if err != nil {
		return nil, failure("rate_limited", model.ClassRateLimit, "rate_limited", "The request rate or concurrency limit has been exceeded.", http.StatusTooManyRequests)
	}
	state.release = release

	// offset counts the leading items the parent conversation already holds; those are not
	// stored again.
	offset := 0
	var parent *entity.Call
	if classification.Lane.Conversational() && request.PreviousResponseID != "" {
		var origins []observation.Locator
		var refusal *model.Error
		if parent, offset, origins, refusal = pipeline.attachHistory(ctx, identity.AgentKey.ID, request); refusal != nil {
			release()
			return nil, refusal
		}
		state.historyExpanded = true
		state.origins = origins
	}
	state.parent, state.offset = parent, offset
	state.historyPrefix = model.HistoryPrefix(pipeline.secret, request.Items)
	if parent == nil && classification.Lane.Conversational() {
		if err := state.linkHistory(); err != nil {
			pipeline.logger.Error("conversation history unavailable", "call", record.ID, "error", err)
			release()
			return nil, internal("audit_unavailable", "The call history could not be read.")
		}
	}
	record.HistoryPrefix = state.historyPrefix
	state.definitionFingerprint = definitionFingerprint(pipeline.secret, request, family)
	record.DefinitionFingerprint = state.definitionFingerprint

	if refusal := state.assign(); refusal != nil {
		return state, refusal
	}
	if refusal := state.screen(losses); refusal != nil {
		return state, refusal
	}
	return state, nil
}

// requestHints gathers the request facts the classifier may read. The prompt is the leading
// system or user text, lowercased and bounded so the inference stays cheap.
func requestHints(header http.Header, request *model.Request) classify.Hints {
	return classify.Hints{
		Header:          header,
		ToolCount:       len(request.Tools),
		MaxOutputTokens: request.MaxOutputTokens,
		Prompt:          promptHint(request),
	}
}

const promptHintBytes = 512

func promptHint(request *model.Request) string {
	text := model.SystemText(request.System)
	if text == "" {
		text = request.User
	}
	if text == "" {
		text = firstConversationText(request.Items)
	}
	return strings.ToLower(truncateBytes(text, promptHintBytes))
}

// truncateBytes clips a hint at a UTF-8 boundary so lower-casing cannot see an invalid sequence.
func truncateBytes(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

func firstConversationText(items []model.Item) string {
	for _, item := range items {
		if item.Kind != model.ItemMessage {
			continue
		}
		if item.Role != model.RoleSystem && item.Role != model.RoleDeveloper && item.Role != model.RoleUser {
			continue
		}
		for _, part := range item.Parts {
			if part.Text != "" {
				return part.Text
			}
		}
	}
	return ""
}

// turnRootText is the text this call adds, not the root prompt the parent history already contains.
func turnRootText(request *model.Request, offset int) string {
	facts := requestItemFacts(request.Items)
	items := facts
	if offset > 0 && offset < len(facts) {
		items = facts[offset:]
	}
	text := lineage.FirstUserText(items)
	if text == "" {
		text = lineage.FirstUserText(facts)
	}
	return firstNonEmpty(text, model.SystemText(request.System))
}

// displayGoal stores the redacted display view, never the client text. A rule failure or a blocking
// match leaves the goal empty rather than leaking the original prompt into a projection.
func (state *call) displayGoal(raw string) string {
	if raw == "" {
		return ""
	}
	engine, _, err := state.pipeline.redactionEngine(state.ctx, state.identity.Project)
	if err != nil {
		return ""
	}
	probe := &model.Request{User: raw}
	scope := engine.NewScope()
	result, err := scope.ApplyRequest(probe)
	if err != nil || result.Blocked {
		return ""
	}
	return truncateBytes(probe.User, 160)
}

func (state *call) assign() *model.Error {
	record := state.record
	if state.parent != nil {
		record.ParentCallID = state.parent.ID
	}
	if state.kind == model.Responses && state.lane.Conversational() {
		record.ResponseID = model.ResponseID(state.kind, record.ID, "")
	}
	record.DefinitionFingerprint = state.definitionFingerprint
	record.ClientFamily = state.clientFamily
	record.ClientSessionID = state.nativeHints.SessionID
	record.ClientAgentID = state.nativeHints.AgentID
	record.ClientParentAgentID = state.nativeHints.ParentAgentID

	child := lineage.CallRecord{
		CallID: record.ID, ProjectID: record.ProjectID, AgentKeyID: record.AgentKeyID,
		DefinitionFingerprint: state.definitionFingerprint, ClientFamily: state.clientFamily,
		RequestItems: requestItemFacts(state.request.Items), RequestOffset: state.offset,
		PreviousResponseID: state.request.PreviousResponseID, HistoryPrefix: state.historyPrefix, Native: state.nativeHints,
	}
	resolutionStarted := time.Now()
	if state.parent != nil {
		child.VerifiedParentID = state.parent.ID
	}
	candidates, err := state.lineageCandidates(child)
	if err != nil {
		state.pipeline.logger.Error("lineage candidates could not be read", "call", record.ID, "error", err)
		return internal("audit_unavailable", "The call could not be attributed.")
	}
	recentDefinitions := make([]string, 0, lineageWindow+1)
	for _, candidate := range candidates {
		if candidate.ClientFamily != state.clientFamily || candidate.DefinitionFingerprint == "" {
			continue
		}
		recentDefinitions = append(recentDefinitions, candidate.DefinitionFingerprint)
		if len(recentDefinitions) == lineageWindow {
			break
		}
	}
	recentDefinitions = append(recentDefinitions, state.definitionFingerprint)
	if !lineage.DefinitionStable(recentDefinitions) {
		state.definitionFingerprint = lineage.FallbackDefinitionFingerprint(state.pipeline.secret, toolFacts(state.request.Tools), state.clientFamily)
		state.definitionStable = false
	}
	record.DefinitionFingerprint = state.definitionFingerprint
	child.DefinitionFingerprint = state.definitionFingerprint
	resolution := lineage.NewScorer(state.pipeline.secret).Resolve(lineage.ResolveInput{
		Call: child, Candidates: candidates,
	})
	resolution.CallID = record.ID
	resolution.DurationMicros = time.Since(resolutionStarted).Microseconds()
	metrics.LineageAssignments.Inc()
	metrics.LineageResolutionNanos.Add(time.Since(resolutionStarted).Nanoseconds())
	if resolution.Unresolved {
		metrics.LineageUnresolved.Inc()
	} else {
		metrics.LineageResolved.Inc()
	}
	goal := state.displayGoal(turnRootText(state.request, state.offset))
	definition := definitionRow(record.ProjectID, state.definitionFingerprint, state.clientFamily, state.definitionStable)
	assignment, err := state.pipeline.repository.EnsureAssignment(
		state.ctx, record.ProjectID, record.AgentKeyID, resolution, definition, goal,
	)
	if err != nil {
		state.pipeline.logger.Error("call could not be attributed", "call", record.ID, "error", err)
		return internal("audit_unavailable", "The call could not be recorded.")
	}
	state.assignment = assignment
	state.taskID, state.turnID, state.instanceID = assignment.Task.ID, assignment.Turn.ID, assignment.Instance.ID
	state.record.TaskID, state.record.TurnID, state.record.AgentInstanceID = state.taskID, state.turnID, state.instanceID
	state.stickyKey = firstNonEmpty(state.nativeHints.SessionID, state.taskID)
	state.recorder = NewRecorder(state.pipeline.repository, state.pipeline.logger, record, assignment, state.principal)
	state.recorder.declaredCapabilities = declaredToolCapabilities(state.request.Tools)
	state.recorder.EndOnFinish = assignment.Task.Kind == "auxiliary"
	state.recorder.IndexFingerprints("request", requestFingerprints(state.pipeline.secret, state.historyPrefix, state.request.Items), time.Now().UTC())
	if err := state.recorder.Open(state.ctx); err != nil {
		state.pipeline.logger.Error("call could not be recorded", "call", record.ID, "error", err)
		return internal("audit_unavailable", "The call could not be recorded.")
	}
	state.opened = true
	return nil
}

// screen redacts, evaluates the online policy, resolves the route and reserves quota. A refusal
// here is recorded as a rejected call so the audit trail shows what was turned away and why.
func (state *call) screen(unsealLosses []model.Loss) *model.Error {
	pipeline, identity, request := state.pipeline, state.identity, state.request
	state.failureLedger.Losses = append(state.failureLedger.Losses, unsealLosses...)
	original := model.CloneRequest(request)
	state.client = original
	state.toolKinds = map[string]model.ToolKind{}
	for _, tool := range original.Tools {
		state.toolKinds[tool.Name] = tool.Kind
	}
	engine, rules, err := pipeline.redactionEngine(state.ctx, identity.Project)
	if err != nil {
		state.recordRequest(original)
		return internal("rules_unavailable", "The redaction rules are unavailable.")
	}
	state.scope = engine.NewScope()
	state.redactionRules = rules
	rulesJSON, _ := json.Marshal(rules)
	state.recorder.SetPolicy(state.policyVersion, state.compiled.Hash(), identity.Project.RulesVersion, secure.Digest(string(rulesJSON)), rules)
	result, err := state.scope.ApplyRequest(request)
	if result != nil {
		state.failureLedger.Losses = append(state.failureLedger.Losses, result.Losses...)
		state.callHits = state.storedHits(result)
		state.redactedOccurrences = replacedHits(result.Hits)
		applyRedactionSummary(state.recorder.Call(), state.callHits)
	} else {
		state.callHits = nil
		state.redactedOccurrences = 0
		applyRedactionSummary(state.recorder.Call(), nil)
	}
	if err != nil {
		state.recordRequest(original)
		state.recordRedactionBlock("redaction_immutable", "Sensitive content appears in a position that cannot be rewritten safely.")
		return blocked("redaction_immutable", "Sensitive content appears in a position that cannot be redacted safely.", http.StatusUnprocessableEntity)
	}
	if result.Blocked {
		state.recordRequest(original)
		reason := "The request matches a blocking redaction rule."
		for _, hit := range result.Hits {
			if hit.Action == redact.ActionBlock {
				reason = "The request matches the blocking redaction rule " + hit.Label + "."
				break
			}
		}
		state.recordRedactionBlock("sensitive_content_blocked", reason)
		return blocked("sensitive_content_blocked", reason, http.StatusForbidden)
	}

	state.recordRequest(original)
	state.recordRequestToolResults()
	if refusal := state.evaluateRequest(state.baseTrace()); refusal != nil {
		return refusal
	}
	if results := state.newToolResults(); len(results) > 0 {
		if refusal := state.evaluateToolResults(state.baseTrace(), results); refusal != nil {
			return refusal
		}
	}

	plan, failure := pipeline.routeFor(state.ctx, identity.Project.ID, request.Model, state.lane, state.clientHeader, state.kind, entity.ModelGeneration)
	if plan.resolution.Route.ID != "" {
		pipeline.recordRouting(state.recorder, plan, request.Model)
		state.endpoints, state.available = plan.endpoints, plan.available
	}
	if failure != nil {
		return failure
	}
	if request.ChoiceCount > 1 && (!state.stream || state.redactedOccurrences > 0 || state.historyExpanded || !state.hasSameFormat(plan.targets)) {
		return model.UnsupportedFeature("unsupported_multi_choice", "Multiple candidates are available only through a same-format channel without redaction or history expansion.")
	}
	state.candidates = pipeline.selector.Plan(plan.targets, plan.available.keys, state.stickyKey, string(state.kind))
	if len(state.candidates) == 0 {
		return unavailableChannel()
	}

	state.estimate = estimateTokens(request)
	allowed, day, err := pipeline.repository.ReserveTokens(state.ctx, identity.Project.ID, state.estimate, identity.Project.DailyTokenQuota)
	if err != nil {
		return internal("quota_unavailable", "The token quota is unavailable.")
	}
	if !allowed {
		return quotaExceeded()
	}
	state.day = day
	state.reserved = true
	return nil
}

// hasSameFormat reports whether every candidate can pass the client body through unchanged. A
// multi-choice request is safe only when no target would be re-encoded or converted.
func (state *call) hasSameFormat(targets []routing.Target) bool {
	for _, target := range targets {
		if target.Format != string(state.kind) {
			return false
		}
	}
	return len(targets) > 0
}

// observeOptions builds the adapter configuration shared by every online evaluation. The redactor
// uses the same scope as the request walker, so placeholders in the shown view match what the
// upstream received. The call id is the identity of every item this call adds; Origins carries the
// call and ordinal of the history prefix an expanded request already holds.
func estimateTokens(request *model.Request) int64 {
	output := int64(defaultMaxOutputTokens)
	if request.MaxOutputTokens != nil {
		output = min(max(*request.MaxOutputTokens, 1), maximumOutputEstimate)
	}
	return localTokenEstimate(request) + output
}

// localTokenEstimate is the input half of the quota estimate. count_tokens reports it on its own, so
// both paths measure the same request the same way.
func localTokenEstimate(request *model.Request) int64 {
	return int64(len(model.Marshal(request)) / 4)
}

const (
	defaultMaxOutputTokens = 4096
	maximumOutputEstimate  = 1 << 30
)

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
