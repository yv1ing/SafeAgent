package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/uptrace/bun"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/platform/secure"
	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/projection"
	"github.com/yv1ing/SafeAgent/internal/threat"
)

type AppendResult struct {
	Instance   entity.AgentInstance
	Events     int
	Checkpoint *entity.Checkpoint
}

// Append signs and appends a batch inside one transaction, then applies the projections. An error
// means no event became durable, so a gate can fail closed before releasing an action.
func (store *Store) Append(ctx context.Context, batch ledger.Batch) (AppendResult, error) {
	var result AppendResult
	err := store.DB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		appended, err := store.appendInTx(ctx, tx, batch)
		result = appended
		return err
	})
	return result, err
}

func (store *Store) appendInTx(ctx context.Context, tx bun.Tx, batch ledger.Batch) (AppendResult, error) {
	if len(batch.Events) == 0 {
		return AppendResult{}, nil
	}
	if batch.InstanceID == "" || batch.ProjectID == "" {
		return AppendResult{}, errors.New("an event batch needs an agent instance and a project")
	}
	instance := new(entity.AgentInstance)
	if err := tx.NewSelect().Model(instance).Where("id = ?", batch.InstanceID).Scan(ctx); err != nil {
		return AppendResult{}, fmt.Errorf("agent instance %s: %w", batch.InstanceID, err)
	}
	if instance.ProjectID != batch.ProjectID {
		return AppendResult{}, errors.New("the agent instance belongs to another project")
	}
	// Lock the task, turn and instance in the same order as assignment so two calls touching one
	// task cannot deadlock.
	if instance.TaskID != "" {
		if _, err := tx.NewRaw(`SELECT id FROM tasks WHERE id = ? FOR UPDATE`, instance.TaskID).Exec(ctx); err != nil {
			return AppendResult{}, fmt.Errorf("task %s: %w", instance.TaskID, err)
		}
	}
	if instance.TurnID != "" {
		if _, err := tx.NewRaw(`SELECT id FROM turns WHERE id = ? FOR UPDATE`, instance.TurnID).Exec(ctx); err != nil {
			return AppendResult{}, fmt.Errorf("turn %s: %w", instance.TurnID, err)
		}
	}
	if err := tx.NewSelect().Model(instance).Where("id = ?", batch.InstanceID).For("UPDATE").Scan(ctx); err != nil {
		return AppendResult{}, fmt.Errorf("agent instance %s: %w", batch.InstanceID, err)
	}
	var last struct {
		ID   string `bun:"id"`
		Seq  int64  `bun:"seq"`
		Hash string `bun:"hash"`
	}
	err := tx.NewRaw(`SELECT id, seq, hash FROM agent_events WHERE instance_id = ? ORDER BY seq DESC LIMIT 1`, batch.InstanceID).Scan(ctx, &last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return AppendResult{}, err
	}
	previousHash := last.Hash
	if err := store.putContent(ctx, tx, batch); err != nil {
		return AppendResult{}, err
	}
	if err := insertFingerprints(ctx, tx, batch.Fingerprints); err != nil {
		return AppendResult{}, err
	}
	current, err := loadInstanceState(ctx, tx, batch.InstanceID, batch.TaskID, instance.ProjectID)
	if err != nil {
		return AppendResult{}, err
	}
	if last.Seq == 0 {
		if current.Version != 0 || current.HeadEvent != "" {
			return AppendResult{}, errors.New("the instance state is ahead of its event log; rebuild the instance")
		}
	} else if current.Version != last.Seq || current.HeadEvent != last.ID {
		return AppendResult{}, errors.New("the instance state does not match its event log; rebuild the instance")
	}
	if !current.Open && !responseDeletionBatch(batch) && !taskEndBatch(batch) {
		return AppendResult{}, ErrInstanceNotOpen
	}
	calls := map[string]*entity.Call{}
	findings := make([]threat.Finding, 0)
	edges := make([]ledger.Edge, 0)
	signed := make([]ledger.Event, 0, len(batch.Events))
	for _, draft := range batch.Events {
		if err := validateDraftActor(draft); err != nil {
			return AppendResult{}, err
		}
		event, err := draftEvent(batch, draft, instance.TaskID, last.Seq+int64(len(signed))+1, previousHash, store.Secret)
		if err != nil {
			return AppendResult{}, err
		}
		if _, err := tx.NewInsert().Model(toEntityEvent(event)).Exec(ctx); err != nil {
			return AppendResult{}, err
		}
		if err := checkApprovalTransition(current, &event); err != nil {
			return AppendResult{}, err
		}
		before := current
		after, err := state.Reduce(current, &event)
		if err != nil {
			return AppendResult{}, fmt.Errorf("reduce %s: %w", event.Kind, err)
		}
		current = after
		findings = append(findings, threat.EvaluateInvariants(before, after, &event)...)
		findings = append(findings, projection.GateFindings(&event)...)
		if err := projectEvent(ctx, tx, calls, &event, after); err != nil {
			return AppendResult{}, err
		}
		if err := projectToolEvent(ctx, tx, &event); err != nil {
			return AppendResult{}, err
		}
		if err := projectDecisionEvent(ctx, tx, &event); err != nil {
			return AppendResult{}, err
		}
		if err := projectAttemptEvent(ctx, tx, &event); err != nil {
			return AppendResult{}, err
		}
		edges = append(edges, projection.Edges(event)...)
		previousHash = event.Hash
		signed = append(signed, event)
	}
	if err := saveState(ctx, tx, current); err != nil {
		return AppendResult{}, err
	}
	if err := saveCalls(ctx, tx, calls); err != nil {
		return AppendResult{}, err
	}
	if err := saveFindings(ctx, tx, instance.ProjectID, signed, findings); err != nil {
		return AppendResult{}, err
	}
	if err := saveEdges(ctx, tx, edges); err != nil {
		return AppendResult{}, err
	}
	if len(findings) > 0 {
		if err := refreshCallFindings(ctx, tx, eventCallIDs(signed)); err != nil {
			return AppendResult{}, err
		}
	}
	if err := updateInstance(ctx, tx, instance, current); err != nil {
		return AppendResult{}, err
	}
	if !attemptOnly(signed) {
		if err := updateTurn(ctx, tx, instance.TaskID, instance.TurnID, current); err != nil {
			return AppendResult{}, err
		}
		if err := updateTask(ctx, tx, instance.TaskID); err != nil {
			return AppendResult{}, err
		}
	}
	checkpoint, err := saveCheckpoint(ctx, tx, batch.InstanceID, signed, store.Secret)
	if err != nil {
		return AppendResult{}, err
	}
	return AppendResult{Instance: *instance, Events: len(signed), Checkpoint: checkpoint}, nil
}

func insertFingerprints(ctx context.Context, tx bun.Tx, fingerprints []ledger.Fingerprint) error {
	for _, fingerprint := range fingerprints {
		rows := make([]entity.CallFingerprint, 0, len(fingerprint.Values))
		seen := make(map[string]bool, len(fingerprint.Values))
		for _, value := range fingerprint.Values {
			if value == "" || seen[value] {
				continue
			}
			seen[value] = true
			rows = append(rows, entity.CallFingerprint{
				ProjectID: fingerprint.ProjectID, AgentKeyID: fingerprint.AgentKeyID,
				CallID: fingerprint.CallID, Section: fingerprint.Section,
				Fingerprint: value, CreatedAt: fingerprint.CreatedAt,
			})
		}
		if len(rows) == 0 {
			continue
		}
		if _, err := tx.NewInsert().Model(&rows).On("CONFLICT DO NOTHING").Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

func attemptOnly(events []ledger.Event) bool {
	if len(events) == 0 {
		return false
	}
	for _, event := range events {
		if event.Kind != ledger.KindModelAttempt {
			return false
		}
	}
	return true
}

func eventCallIDs(events []ledger.Event) []string {
	seen := map[string]bool{}
	ids := make([]string, 0, len(events))
	for _, event := range events {
		if event.CallID == "" || seen[event.CallID] {
			continue
		}
		seen[event.CallID] = true
		ids = append(ids, event.CallID)
	}
	return ids
}

func (store *Store) putContent(ctx context.Context, tx bun.Tx, batch ledger.Batch) error {
	// Two appends of the same conversation share content. Inserting in key order makes them take
	// the speculative-insertion locks in one order instead of deadlocking on each other's rows.
	segments := append([]ledger.Segment(nil), batch.Segments...)
	sort.Slice(segments, func(left, right int) bool { return segments[left].ID < segments[right].ID })
	for _, segment := range segments {
		if segment.ProjectID == "" {
			segment.ProjectID = batch.ProjectID
		}
		if segment.TaskID == "" {
			segment.TaskID = batch.TaskID
		}
		if segment.InstanceID == "" {
			segment.InstanceID = batch.InstanceID
		}
		row := &entity.Segment{
			ProjectID: segment.ProjectID, ID: segment.ID, TaskID: segment.TaskID, InstanceID: segment.InstanceID,
			MediaType: segment.MediaType, BytesRef: segment.BytesRef, Size: segment.Size,
			Integrity: segment.Integrity, Confidentiality: segment.Confidentiality,
			SourceEvent: segment.SourceEvent, CreatedAt: segment.CreatedAt,
		}
		if _, err := tx.NewInsert().Model(row).On("CONFLICT (project_id, id) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		// Labels only move in one direction. Updating unconditionally would lock every shared
		// content row on every append, so the upgrade is conditional and mostly a no-op.
		if _, err := tx.NewRaw(`UPDATE segments SET
				integrity = CASE WHEN ? = 'untrusted' OR integrity = 'untrusted' THEN 'untrusted'
					WHEN ? = 'unknown' OR integrity = 'unknown' THEN 'unknown' ELSE 'trusted' END,
				confidentiality = CASE WHEN ? = 'user_identity' OR confidentiality = 'user_identity' THEN 'user_identity'
					WHEN ? = 'private' OR confidentiality = 'private' THEN 'private' ELSE 'public' END
			WHERE project_id = ? AND id = ?
				AND ((? = 'untrusted' AND integrity <> 'untrusted')
					OR (? = 'unknown' AND integrity = 'trusted')
					OR (? = 'user_identity' AND confidentiality <> 'user_identity')
					OR (? = 'private' AND confidentiality = 'public'))`,
			row.Integrity, row.Integrity, row.Confidentiality, row.Confidentiality,
			row.ProjectID, row.ID,
			row.Integrity, row.Integrity, row.Confidentiality, row.Confidentiality).Exec(ctx); err != nil {
			return err
		}
	}
	blobs := append([]ledger.Blob(nil), batch.Blobs...)
	sort.Slice(blobs, func(left, right int) bool { return blobs[left].Hash < blobs[right].Hash })
	for _, blob := range blobs {
		if len(blob.Bytes) == 0 {
			continue
		}
		encrypted := false
		payload := blob.Bytes
		if store.Secret != nil {
			sealed, err := secure.Seal(store.Secret, blob.Bytes)
			if err != nil {
				return err
			}
			payload, encrypted = []byte(sealed), true
		}
		row := &entity.Blob{Hash: blob.Hash, Bytes: payload, MediaType: blob.MediaType, Encrypted: encrypted, CreatedAt: blob.CreatedAt}
		if _, err := tx.NewInsert().Model(row).On("CONFLICT DO NOTHING").Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

func draftEvent(batch ledger.Batch, draft ledger.Draft, taskID string, seq int64, previous string, secret []byte) (ledger.Event, error) {
	at := draft.At
	if at.IsZero() {
		at = time.Now().UTC()
	}
	id := draft.ID
	if id == "" {
		id = ledger.NewID("evt")
	}
	event := ledger.Event{
		ID: id, TaskID: draft.TaskID, TurnID: draft.TurnID, InstanceID: batch.InstanceID, ProjectID: batch.ProjectID,
		Seq: seq, Kind: draft.Kind, Boundary: draft.Boundary, Actor: draft.Actor,
		Principal: draft.Principal, CallID: draft.CallID, ActionID: draft.ActionID, At: at,
		Inputs: draft.Inputs, Outputs: draft.Outputs, Checks: draft.Checks,
		Capture:  draft.Capture,
		PrevHash: previous,
	}
	if event.TaskID == "" {
		event.TaskID = taskID
	}
	if event.TurnID == "" {
		event.TurnID = batch.TurnID
	}
	payload, err := ledger.Marshal(draft.Payload)
	if err != nil {
		return ledger.Event{}, err
	}
	event.Payload = payload
	if event.Kind == "" || event.Boundary == "" || event.Actor == "" {
		return ledger.Event{}, errors.New("ledger event is missing kind, boundary or actor")
	}
	if event.Capture.Recorder == "" {
		event.Capture = ledger.Capture{Recorder: "gateway", Placement: "gateway", Coverage: []ledger.Boundary{event.Boundary}}
	}
	if err := ledger.Sign(&event, secret); err != nil {
		return ledger.Event{}, err
	}
	return event, nil
}

// protectedActors restricts event kinds that grant authority or decide an action.
var protectedActors = map[ledger.Kind]map[ledger.Actor]bool{
	ledger.KindTaskStarted:        {ledger.ActorGateway: true},
	ledger.KindTaskEnded:          {ledger.ActorGateway: true, ledger.ActorHuman: true},
	ledger.KindModelCallProposed:  {ledger.ActorGateway: true},
	ledger.KindModelCallExecuted:  {ledger.ActorGateway: true, ledger.ActorModel: true},
	ledger.KindToolCallProposed:   {ledger.ActorModel: true},
	ledger.KindToolCallExecuted:   {ledger.ActorTool: true},
	ledger.KindToolCallAuthorized: {ledger.ActorGateway: true},
	ledger.KindGateDecision:       {ledger.ActorGateway: true},
	ledger.KindApprovalRequested:  {ledger.ActorGateway: true},
	ledger.KindApprovalGranted:    {ledger.ActorHuman: true},
	ledger.KindApprovalDenied:     {ledger.ActorHuman: true},
	ledger.KindApprovalConsumed:   {ledger.ActorGateway: true},
	ledger.KindPolicyChange:       {ledger.ActorGateway: true},
	ledger.KindModelChange:        {ledger.ActorGateway: true},
	ledger.KindResponseDeleted:    {ledger.ActorGateway: true},
}

func validateDraftActor(draft ledger.Draft) error {
	allowed, protected := protectedActors[draft.Kind]
	if !protected {
		return nil
	}
	if !allowed[draft.Actor] {
		return fmt.Errorf("%s events must be appended by one of the owning actors, not %s", draft.Kind, draft.Actor)
	}
	return nil
}

func projectToolEvent(ctx context.Context, tx bun.Tx, event *ledger.Event) error {
	switch event.Kind {
	case ledger.KindDelegationSpawn:
		payload, err := ledger.DecodePayload[ledger.DelegationSpawn](event)
		if err != nil {
			return err
		}
		if payload.ToolCallID == "" || payload.ChildInstance == "" {
			return nil
		}
		_, err = tx.NewUpdate().Model((*entity.ToolCall)(nil)).
			Where("project_id = ? AND task_id = ? AND tool_call_id = ?", event.ProjectID, event.TaskID, payload.ToolCallID).
			Set("delegation_instance_id = ?", payload.ChildInstance).Set("updated_at = ?", event.At).Exec(ctx)
		return err
	case ledger.KindToolCallProposed:
		payload, err := ledger.DecodePayload[ledger.ActionProposed](event)
		if err != nil {
			return err
		}
		execution := payload.ToolExecution
		if execution == "" {
			execution = "client"
		}
		row := &entity.ToolCall{
			ID: payload.ActionID, ProjectID: event.ProjectID, TaskID: event.TaskID, TurnID: event.TurnID,
			AgentInstanceID: event.InstanceID, ModelCallID: payload.CallID, ToolCallID: payload.ToolCallID,
			Name: payload.ToolName, Kind: payload.ToolKind, Execution: execution,
			ArgumentsSegment: payload.ArgumentsSegment, ArgumentsHash: payload.ArgumentsHash,
			Target: payload.Target, Sink: payload.Sink, InvocationHash: payload.InvocationHash,
			Lifecycle: "proposed", RequiredCapabilities: payload.RequiredCapabilities,
			CreatedAt: event.At, UpdatedAt: event.At,
		}
		if _, err := tx.NewInsert().Model(row).On("CONFLICT (id) DO UPDATE").
			Set("lifecycle = EXCLUDED.lifecycle").Set("updated_at = EXCLUDED.updated_at").Exec(ctx); err != nil {
			return err
		}
	case ledger.KindToolCallAuthorized:
		payload, err := ledger.DecodePayload[ledger.ActionAuthorized](event)
		if err != nil {
			return err
		}
		lifecycle := "authorized"
		if payload.Decision == "block" {
			lifecycle = "blocked"
		} else if payload.Decision == "require_approval" {
			lifecycle = "awaiting_approval"
		}
		query := tx.NewUpdate().Model((*entity.ToolCall)(nil)).Where("id = ?", payload.ActionID).
			Set("lifecycle = ?", lifecycle).Set("updated_at = ?", event.At)
		if lifecycle == "blocked" {
			query = query.Set("ended_at = ?", event.At)
		}
		if _, err := query.Exec(ctx); err != nil {
			return err
		}
	case ledger.KindToolCallExecuted:
		payload, err := ledger.DecodePayload[ledger.ActionExecuted](event)
		if err != nil {
			return err
		}
		lifecycle := "executed"
		if payload.Blocked {
			lifecycle = "blocked"
		} else if payload.ErrorCode != "" {
			lifecycle = "failed"
		}
		if _, err := tx.NewUpdate().Model((*entity.ToolCall)(nil)).Where("id = ?", payload.ActionID).
			Set("lifecycle = ?", lifecycle).Set("error_code = ?", payload.ErrorCode).
			Set("updated_at = ?", event.At).Set("ended_at = ?", event.At).Exec(ctx); err != nil {
			return err
		}
	case ledger.KindToolCallUnobserved:
		payload, err := ledger.DecodePayload[ledger.ToolUnobserved](event)
		if err != nil {
			return err
		}
		if _, err := tx.NewUpdate().Model((*entity.ToolCall)(nil)).Where("id = ?", payload.ActionID).
			Set("lifecycle = 'unobserved'").Set("error_code = ?", payload.Reason).
			Set("updated_at = ?", event.At).Set("ended_at = ?", event.At).Exec(ctx); err != nil {
			return err
		}
	case ledger.KindToolResultObserved:
		payload, err := ledger.DecodePayload[ledger.ToolResultObserved](event)
		if err != nil {
			return err
		}
		status := "matched"
		if !payload.Matched {
			status = "unmatched"
		}
		row := &entity.ToolResult{
			ID: event.ID, ProjectID: event.ProjectID, TaskID: event.TaskID, TurnID: event.TurnID,
			AgentInstanceID: event.InstanceID, ModelCallID: event.CallID, ToolCallID: payload.ToolCallID,
			ResultSegment: payload.ResultSegment, IsError: payload.IsError,
			MatchedToolCallID: payload.ActionID, Status: status, CreatedAt: event.At,
		}
		if _, err := tx.NewInsert().Model(row).On("CONFLICT DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		if payload.Matched && payload.ActionID != "" {
			if _, err := tx.NewUpdate().Model((*entity.ToolCall)(nil)).Where("id = ?", payload.ActionID).
				Set("result_id = ?", event.ID).Set("lifecycle = 'executed'").Set("updated_at = ?", event.At).
				Set("ended_at = ?", event.At).Exec(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

func projectDecisionEvent(ctx context.Context, tx bun.Tx, event *ledger.Event) error {
	switch event.Kind {
	case ledger.KindGateDecision:
		payload, err := ledger.DecodePayload[ledger.GateDecision](event)
		if err != nil {
			return err
		}
		checks, _ := json.Marshal(payload.Checks)
		row := &entity.Decision{
			ID: payload.DecisionID, ProjectID: event.ProjectID, TaskID: event.TaskID, TurnID: event.TurnID,
			AgentInstanceID: event.InstanceID, ActionID: payload.ActionID, ActionKind: payload.ActionKind,
			Gate: payload.Gate, Phase: payload.Gate, Blocked: payload.Blocked, Terminal: payload.Terminal,
			Code: payload.Code, Severity: payload.Severity, Reason: payload.Reason, CallID: payload.CallID,
			Checks: checks, CreatedAt: event.At,
		}
		if row.ID == "" {
			row.ID = event.ID
		}
		if _, err := tx.NewInsert().Model(row).On("CONFLICT DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		if payload.ActionKind == "tool_call" && payload.ActionID != "" {
			lifecycle := "authorized"
			if payload.Blocked {
				lifecycle = "blocked"
			}
			query := tx.NewUpdate().Model((*entity.ToolCall)(nil)).Where("id = ?", payload.ActionID).
				Set("lifecycle = ?", lifecycle).Set("error_code = ?", payload.Code).
				Set("updated_at = ?", event.At)
			if payload.Blocked || payload.Terminal {
				query = query.Set("ended_at = ?", event.At)
			}
			if _, err := query.Exec(ctx); err != nil {
				return err
			}
		}
	case ledger.KindApprovalRequested:
		payload, err := ledger.DecodePayload[ledger.ApprovalRequested](event)
		if err != nil {
			return err
		}
		row := &entity.Approval{
			ID: payload.ApprovalID, ProjectID: event.ProjectID, TaskID: event.TaskID,
			AgentInstanceID: event.InstanceID, ActionID: payload.ActionID,
			InvocationHash: payload.InvocationHash, State: "pending", ExpiresAt: &payload.ExpiresAt,
			CreatedAt: event.At, UpdatedAt: event.At,
		}
		if _, err := tx.NewInsert().Model(row).On("CONFLICT DO NOTHING").Exec(ctx); err != nil {
			return err
		}
	case ledger.KindApprovalGranted:
		payload, err := ledger.DecodePayload[ledger.ApprovalGranted](event)
		if err != nil {
			return err
		}
		if _, err := tx.NewUpdate().Model((*entity.Approval)(nil)).Where("id = ?", payload.ApprovalID).
			Set("state = 'granted'").Set("approver = ?", payload.Approver).
			Set("expires_at = ?", payload.ExpiresAt).Set("updated_at = ?", event.At).Exec(ctx); err != nil {
			return err
		}
	case ledger.KindApprovalDenied:
		payload, err := ledger.DecodePayload[ledger.ApprovalDenied](event)
		if err != nil {
			return err
		}
		if _, err := tx.NewUpdate().Model((*entity.Approval)(nil)).Where("id = ?", payload.ApprovalID).
			Set("state = 'denied'").Set("updated_at = ?", event.At).Exec(ctx); err != nil {
			return err
		}
	case ledger.KindApprovalConsumed:
		payload, err := ledger.DecodePayload[ledger.ApprovalConsumed](event)
		if err != nil {
			return err
		}
		if _, err := tx.NewUpdate().Model((*entity.Approval)(nil)).Where("id = ?", payload.ApprovalID).
			Set("state = 'consumed'").Set("execution_count = ?", payload.ExecutionCount).
			Set("updated_at = ?", event.At).Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

// Unused import guard: lineage ids are used by the assignment path.
func projectAttemptEvent(ctx context.Context, tx bun.Tx, event *ledger.Event) error {
	if event.Kind != ledger.KindModelAttempt {
		return nil
	}
	var proposed ledger.ActionProposed
	if err := json.Unmarshal(event.Payload, &proposed); err == nil && proposed.ActionType == ledger.ActionProviderAttempt && proposed.Attempt > 0 {
		row := &entity.ModelAttempt{
			CallID: proposed.CallID, Attempt: proposed.Attempt, ChannelID: proposed.ChannelID,
			ChannelName: proposed.ChannelName, ModelID: proposed.ModelID, UpstreamModel: proposed.UpstreamModel,
			Format: proposed.Format, Result: "running", CreatedAt: event.At,
		}
		if _, err := tx.NewInsert().Model(row).On("CONFLICT DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.NewRaw(`UPDATE model_calls SET
				attempts = (SELECT count(*) FROM model_attempts WHERE call_id = ?),
				channel_id = ?, model_id = ?, upstream_model = ?, upstream_format = ?
			WHERE id = ?`, proposed.CallID, proposed.ChannelID, proposed.ModelID, proposed.UpstreamModel, proposed.Format, proposed.CallID).Exec(ctx); err != nil {
			return err
		}
		return nil
	}
	var executed ledger.ActionExecuted
	if err := json.Unmarshal(event.Payload, &executed); err != nil || executed.ActionType != ledger.ActionProviderAttempt {
		return nil
	}
	result, code := "succeeded", executed.ErrorCode
	if code != "" {
		result = "failed"
	}
	if _, err := tx.NewUpdate().Model((*entity.ModelAttempt)(nil)).Where("call_id = ? AND attempt = (SELECT max(attempt) FROM model_attempts WHERE call_id = ?)", executed.CallID, executed.CallID).
		Set("result = ?", result).Set("error_code = ?", code).Set("duration_milliseconds = ?", executed.DurationMS).Exec(ctx); err != nil {
		return err
	}
	return nil
}
