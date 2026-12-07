package pipeline

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/lineage"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
	"github.com/yv1ing/SafeAgent/internal/redact"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

// auxiliaryCall is the event stream of one auxiliary endpoint call. It is a standalone auxiliary task:
// it never joins a session and ends with the call.
type auxiliaryCall struct {
	recorder        *Recorder
	project         *entity.Project
	rules           []redact.Rule
	scope           *redact.Scope
	started         time.Time
	responseSegment string
}

func (pipeline *Pipeline) beginAuxiliary(ctx context.Context, identity *Identity, operation classify.Operation, input Request, publicModel string) (*auxiliaryCall, *model.Error) {
	if !operation.Valid() {
		return nil, internal("unsupported_operation", "The auxiliary operation is not recognized.")
	}
	classification := classify.Classify(operation, classify.Hints{Header: input.Header})
	callID := pipeline.ids()
	now := time.Now().UTC()
	record := &entity.Call{
		ID: callID, ProjectID: identity.Project.ID, AgentKeyID: identity.AgentKey.ID,
		ClientFormat: string(input.Kind), Operation: classification.Operation,
		Purpose: classification.Purpose, PurposeSource: classification.PurposeSource, Lane: classification.Lane,
		PublicModel: publicModel, State: "running", CreatedAt: now, UpdatedAt: now,
	}
	resolution := lineage.Resolution{
		NewTask: true, NewTurn: true, NewInstance: true, Origin: lineage.OriginNone,
		Auxiliary: true, RuleVersion: lineage.RuleVersion,
		CallID: callID, DurationMicros: time.Since(now).Microseconds(),
	}
	fingerprint := lineage.DefinitionFingerprint(pipeline.secret, string(operation), nil, "gateway")
	assignment, err := pipeline.repository.EnsureAssignment(ctx, identity.Project.ID, identity.AgentKey.ID, resolution, definitionRow(identity.Project.ID, fingerprint, "gateway", true), string(operation))
	if err != nil {
		pipeline.logger.Error("auxiliary task could not be opened", "operation", operation, "error", err)
		return nil, internal("audit_unavailable", "The call could not be recorded.")
	}
	recorder := NewRecorder(pipeline.repository, pipeline.logger, record, assignment, identity.AgentKey.ID)
	recorder.EndOnFinish = true
	recorder.CoverageThreshold = identity.Project.CoverageThreshold
	if err := recorder.Open(ctx); err != nil {
		pipeline.logger.Error("auxiliary call could not be recorded", "operation", operation, "error", err)
		return nil, internal("audit_unavailable", "The call could not be recorded.")
	}
	engine, rules, err := pipeline.redactionEngine(ctx, identity.Project)
	if err != nil {
		failure := internal("rules_unavailable", "The redaction rules are unavailable.")
		if audit := pipeline.endAuxiliary(ctx, &auxiliaryCall{recorder: recorder, project: identity.Project, started: now}, failure); audit != nil {
			return nil, audit
		}
		return nil, failure
	}
	policy, version, err := pipeline.compiledPolicy(ctx, identity.Project.ID)
	if err == nil {
		rulesJSON, _ := json.Marshal(rules)
		recorder.SetPolicy(version, policy.Hash(), identity.Project.RulesVersion, ledger.ContentHash(rulesJSON), rules)
	} else {
		// The auxiliary call is not gated, so it continues; the missing policy version stays visible
		// in the warning rather than being silently replaced by a zero version.
		pipeline.logger.Warn("auxiliary policy could not be compiled", "project", identity.Project.ID, "error", err)
	}
	return &auxiliaryCall{
		recorder: recorder, project: identity.Project, rules: rules, scope: engine.NewScope(),
		started: now,
	}, nil
}

func (auxiliary *auxiliaryCall) recordRequest(items []model.Item, params model.Request, body []byte, hits []ledger.RedactionHit) {
	eventID := ledger.NewID("evt")
	var payload []byte
	mediaType := "application/json"
	if len(body) > 0 {
		payload = body
	} else {
		payload, _ = json.Marshal(params)
	}
	segment := auxiliary.recorder.Segment(eventID, payload, mediaType, ledger.IntegrityTrusted, ledger.ConfidentialityPrivate)
	inputs := []ledger.Ref{}
	if segment != "" {
		inputs = append(inputs, ledger.Ref{Segment: segment, Role: "request"})
	}
	auxiliary.recorder.Propose(eventID, segment, inputs)
	auxiliary.recorder.ObserveRequest(items, 0, hits)
	auxiliary.recorder.AssembleTools(params.Tools)
}

func (pipeline *Pipeline) beginLifecycle(ctx context.Context, identity *Identity, operation classify.Operation, responseID string) (*auxiliaryCall, *model.Error) {
	auxiliary, failure := pipeline.beginAuxiliary(ctx, identity, operation, Request{Kind: model.Responses, Operation: operation}, "")
	if failure != nil {
		return nil, failure
	}
	body := model.Marshal(map[string]string{"response_id": responseID})
	auxiliary.recordRequest(nil, model.Request{Source: model.Responses}, body, nil)
	return auxiliary, nil
}

// recordResponse stores the auxiliary response body as a segment so the projection has a terminal
// content reference instead of only a request.
func (auxiliary *auxiliaryCall) recordResponse(content []byte) {
	if len(content) == 0 {
		return
	}
	auxiliary.responseSegment = auxiliary.recorder.Segment(ledger.NewID("evt"), content, "application/json", ledger.IntegrityTrusted, ledger.ConfidentialityPrivate)
}

func (pipeline *Pipeline) endAuxiliary(ctx context.Context, auxiliary *auxiliaryCall, failure *model.Error) *model.Error {
	if auxiliary == nil {
		return failure
	}
	record := auxiliary.recorder.Call()
	settled := settlementFor(failure, classify.LaneAuxiliary)
	record.Outcome = settled.outcome
	record.State = settled.state
	record.DurationMilliseconds = int(time.Since(auxiliary.started).Milliseconds())
	code := ""
	if failure != nil {
		code = failure.Code
		record.ErrorCode = code
	}
	err := auxiliary.recorder.Finish(ctx, settled.state, string(settled.outcome), code, nil, nil, "", record.DurationMilliseconds, 0, nil, nil, nil, false, false, false, failure != nil && failure.Class == model.ClassPolicy, auxiliary.responseSegment)
	if err != nil {
		pipeline.logger.Error("auxiliary call could not be recorded", "call", record.ID, "error", err)
		return internal("audit_unavailable", "The auxiliary call could not be recorded.")
	}
	return failure
}

func (pipeline *Pipeline) recordAuxiliary(ctx context.Context, identity *Identity, operation classify.Operation, input Request, items []model.Item, modelName string, body []byte, failure *model.Error) *model.Error {
	auxiliary, auditFailure := pipeline.beginAuxiliary(ctx, identity, operation, input, modelName)
	if auditFailure != nil {
		return auditFailure
	}
	auxiliary.recordRequest(items, model.Request{Source: input.Kind, Model: modelName}, body, nil)
	return pipeline.endAuxiliary(ctx, auxiliary, failure)
}

func rejectAuxiliary(code, message string) *model.Error {
	return failure("unsupported", model.ClassInvalid, code, message, http.StatusUnprocessableEntity)
}

func responseNotFound() *model.Error {
	return failure("invalid_request", model.ClassInvalid, "response_not_found", "The response is unknown or has expired.", http.StatusNotFound)
}
