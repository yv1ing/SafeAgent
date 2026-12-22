package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"
	"github.com/yv1ing/SafeAgent/internal/authority"
	"github.com/yv1ing/SafeAgent/internal/evidence"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/platform/signing"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

func (store *Store) appendTaskInTx(ctx context.Context, tx bun.Tx, batch ledger.Batch) (AppendResult, error) {
	if len(batch.TaskEvents) == 0 {
		return AppendResult{}, nil
	}
	if batch.ProjectID == "" || batch.TaskID == "" {
		return AppendResult{}, errors.New("a task authority batch needs a project and a task")
	}
	var taskState string
	if err := tx.NewRaw(`SELECT state FROM tasks WHERE id = ? AND project_id = ? FOR UPDATE`, batch.TaskID, batch.ProjectID).Scan(ctx, &taskState); err != nil {
		return AppendResult{}, fmt.Errorf("task %s: %w", batch.TaskID, err)
	}
	if taskState != "open" {
		return AppendResult{}, ErrTaskNotOpen
	}
	var last struct {
		ID   string `bun:"id"`
		Seq  int64  `bun:"seq"`
		Hash string `bun:"hash"`
	}
	err := tx.NewRaw(`SELECT id, seq, hash FROM task_events WHERE task_id = ? ORDER BY seq DESC LIMIT 1`, batch.TaskID).Scan(ctx, &last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return AppendResult{}, err
	}
	current, err := loadAuthorityState(ctx, tx, batch.TaskID, batch.ProjectID)
	if err != nil {
		return AppendResult{}, err
	}
	if last.Seq == 0 {
		if current.Version != 0 || current.HeadEvent != "" {
			return AppendResult{}, errors.New("the task authority state is ahead of its event log; rebuild the task")
		}
	} else if current.Version != last.Seq || current.HeadEvent != last.ID {
		return AppendResult{}, errors.New("the task authority state does not match its event log; rebuild the task")
	}
	previous := last.Hash
	signed := make([]ledger.Event, 0, len(batch.TaskEvents))
	for _, draft := range batch.TaskEvents {
		if !ledger.Known(draft.Kind) {
			return AppendResult{}, fmt.Errorf("%s is not a registered event kind", draft.Kind)
		}
		if !taskAuthorityKinds[draft.Kind] {
			return AppendResult{}, fmt.Errorf("%s does not belong to the task authority chain", draft.Kind)
		}
		if err := validateTaskDraftActor(draft); err != nil {
			return AppendResult{}, err
		}
		event, err := draftTaskEvent(batch, draft, last.Seq+int64(len(signed))+1, previous)
		if err != nil {
			return AppendResult{}, err
		}
		if _, err := tx.NewInsert().Model(toEntityTaskEvent(event)).Exec(ctx); err != nil {
			return AppendResult{}, err
		}
		next, err := authority.Reduce(current, &event)
		if err != nil {
			return AppendResult{}, err
		}
		current = next
		if err := projectAuthorityEvent(ctx, tx, &event); err != nil {
			return AppendResult{}, err
		}
		previous = event.Hash
		signed = append(signed, event)
	}
	if err := saveAuthorityState(ctx, tx, current); err != nil {
		return AppendResult{}, err
	}
	checkpoint, err := saveTaskCheckpoint(ctx, tx, batch.ProjectID, batch.TaskID, signed, store.Signer, false)
	if err != nil {
		return AppendResult{}, err
	}
	return AppendResult{TaskEvents: len(signed), TaskCheckpoint: checkpoint}, nil
}

func loadAuthorityState(ctx context.Context, tx bun.Tx, taskID, projectID string) (*authority.State, error) {
	row := new(entity.TaskAuthorityStateRow)
	err := tx.NewSelect().Model(row).Where("task_id = ?", taskID).Scan(ctx)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		return authority.New(taskID, projectID), nil
	}
	current := authority.New(taskID, projectID)
	if len(row.State) > 0 {
		if err := json.Unmarshal(row.State, current); err != nil {
			return nil, err
		}
	}
	hash, err := authority.Hash(current)
	if err != nil {
		return nil, err
	}
	if row.StateHash == "" || hash != row.StateHash || (row.HeadEvent != "" && row.HeadEvent != current.HeadEvent) {
		return nil, errors.New("the stored task authority state does not match its hash")
	}
	return current, nil
}

func saveAuthorityState(ctx context.Context, tx bun.Tx, current *authority.State) error {
	payload, err := json.Marshal(current)
	if err != nil {
		return err
	}
	hash, err := authority.Hash(current)
	if err != nil {
		return err
	}
	row := &entity.TaskAuthorityStateRow{
		TaskID: current.TaskID, ProjectID: current.ProjectID, Version: current.Version,
		StateHash: hash, HeadEvent: current.HeadEvent, State: payload, UpdatedAt: current.UpdatedAt,
	}
	_, err = tx.NewInsert().Model(row).On("CONFLICT (task_id) DO UPDATE").
		Set("project_id = EXCLUDED.project_id").Set("version = EXCLUDED.version").
		Set("state_hash = EXCLUDED.state_hash").Set("head_event = EXCLUDED.head_event").
		Set("state = EXCLUDED.state").Set("updated_at = EXCLUDED.updated_at").Exec(ctx)
	return err
}

func draftTaskEvent(batch ledger.Batch, draft ledger.Draft, seq int64, previous string) (ledger.Event, error) {
	at := draft.At
	if at.IsZero() {
		at = time.Now().UTC()
	}
	id := draft.ID
	if id == "" {
		id = ledger.NewID("evt")
	}
	event := ledger.Event{
		ID: id, TaskID: batch.TaskID, ProjectID: batch.ProjectID, InstanceID: batch.InstanceID,
		Seq: seq, Kind: draft.Kind, Boundary: draft.Boundary, Actor: draft.Actor,
		Principal: draft.Principal, CallID: draft.CallID, ActionID: draft.ActionID, At: at,
		Checks: draft.Checks, Payload: nil, PrevHash: previous,
	}
	payload, err := ledger.Marshal(draft.Payload)
	if err != nil {
		return ledger.Event{}, err
	}
	event.Payload = payload
	if event.Kind == "" || event.Boundary == "" || event.Actor == "" {
		return ledger.Event{}, errors.New("a task authority event is missing kind, boundary or actor")
	}
	event.Schema = ledger.SchemaVersion
	if err := ledger.Seal(&event); err != nil {
		return ledger.Event{}, err
	}
	return event, nil
}

var taskAuthorityKinds = map[ledger.Kind]bool{
	ledger.KindApprovalRequested:  true,
	ledger.KindApprovalGranted:    true,
	ledger.KindApprovalDenied:     true,
	ledger.KindApprovalConsumed:   true,
	ledger.KindCapabilityGranted:  true,
	ledger.KindCapabilityConsumed: true,
	ledger.KindDelegationGranted:  true,
}

var taskProtectedActors = map[ledger.Kind]map[ledger.Actor]bool{
	ledger.KindApprovalRequested:  {ledger.ActorGateway: true},
	ledger.KindApprovalGranted:    {ledger.ActorHuman: true},
	ledger.KindApprovalDenied:     {ledger.ActorHuman: true},
	ledger.KindApprovalConsumed:   {ledger.ActorGateway: true},
	ledger.KindCapabilityGranted:  {ledger.ActorGateway: true},
	ledger.KindCapabilityConsumed: {ledger.ActorGateway: true},
	ledger.KindDelegationGranted:  {ledger.ActorGateway: true},
}

// ValidateTaskDraft exposes the actor rule to the in-memory test store, which keeps the same
// authority transitions as production.
func ValidateTaskDraft(_ ledger.Batch, draft ledger.Draft) error {
	if draft.Boundary == "" || draft.Actor == "" {
		return fmt.Errorf("a task authority event is missing kind, boundary or actor")
	}
	return validateTaskDraftActor(draft)
}

func validateTaskDraftActor(draft ledger.Draft) error {
	if !taskAuthorityKinds[draft.Kind] {
		return fmt.Errorf("%s is not a task authority event", draft.Kind)
	}
	allowed, protected := taskProtectedActors[draft.Kind]
	if protected && !allowed[draft.Actor] {
		return fmt.Errorf("%s events must be appended by one of the owning actors, not %s", draft.Kind, draft.Actor)
	}
	return nil
}

func projectAuthorityEvent(ctx context.Context, tx bun.Tx, event *ledger.Event) error {
	switch event.Kind {
	case ledger.KindApprovalRequested:
		payload, err := ledger.DecodePayload[ledger.ApprovalRequested](event)
		if err != nil {
			return err
		}
		row := &entity.Approval{
			ID: payload.ApprovalID, ProjectID: event.ProjectID, TaskID: event.TaskID,
			AgentInstanceID: event.InstanceID, ActionID: payload.ActionID,
			InvocationHash: payload.InvocationHash, State: "pending",
			RequestedBy: event.Principal, CreatedAt: event.At, UpdatedAt: event.At,
		}
		if !payload.ExpiresAt.IsZero() {
			expires := payload.ExpiresAt
			row.ExpiresAt = &expires
		}
		_, err = tx.NewInsert().Model(row).Exec(ctx)
		return err
	case ledger.KindApprovalGranted:
		payload, err := ledger.DecodePayload[ledger.ApprovalGranted](event)
		if err != nil {
			return err
		}
		query := tx.NewUpdate().Model((*entity.Approval)(nil)).
			Where("id = ? AND project_id = ? AND task_id = ?", payload.ApprovalID, event.ProjectID, event.TaskID).
			Set("state = 'granted'").Set("approver = ?", payload.Approver).Set("updated_at = ?", event.At)
		if !payload.ExpiresAt.IsZero() {
			query = query.Set("expires_at = ?", payload.ExpiresAt)
		}
		_, err = query.Exec(ctx)
		return err
	case ledger.KindApprovalDenied:
		payload, err := ledger.DecodePayload[ledger.ApprovalDenied](event)
		if err != nil {
			return err
		}
		_, err = tx.NewUpdate().Model((*entity.Approval)(nil)).
			Where("id = ? AND project_id = ? AND task_id = ?", payload.ApprovalID, event.ProjectID, event.TaskID).
			Set("state = 'denied'").Set("updated_at = ?", event.At).Exec(ctx)
		return err
	case ledger.KindApprovalConsumed:
		payload, err := ledger.DecodePayload[ledger.ApprovalConsumed](event)
		if err != nil {
			return err
		}
		_, err = tx.NewUpdate().Model((*entity.Approval)(nil)).
			Where("id = ? AND project_id = ? AND task_id = ?", payload.ApprovalID, event.ProjectID, event.TaskID).
			Set("state = 'consumed'").Set("execution_count = ?", payload.ExecutionCount).
			Set("updated_at = ?", event.At).Exec(ctx)
		return err
	case ledger.KindCapabilityGranted:
		payload, err := ledger.DecodePayload[ledger.CapabilityGranted](event)
		if err != nil {
			return err
		}
		binding := capabilityBinding{ProjectID: event.ProjectID, TaskID: event.TaskID, InstanceID: payload.InstanceID,
			ParentInstanceID: payload.ParentInstance, Source: payload.Source, CreatedAt: event.At}
		row, err := binding.row(event.ID, payload)
		if err != nil {
			return err
		}
		_, err = tx.NewInsert().Model(row).Exec(ctx)
		return err
	case ledger.KindCapabilityConsumed:
		payload, err := ledger.DecodePayload[ledger.CapabilityConsumed](event)
		if err != nil {
			return err
		}
		result, err := tx.NewUpdate().Model((*entity.CapabilityGrant)(nil)).
			Where("id = ? AND project_id = ? AND task_id = ?", payload.TokenID, event.ProjectID, event.TaskID).
			Set("used = ?", payload.Uses).Exec(ctx)
		if err != nil {
			return err
		}
		if affected, _ := result.RowsAffected(); affected == 0 {
			return fmt.Errorf("capability token %s is not projected", payload.TokenID)
		}
		return nil
	case ledger.KindDelegationGranted:
		payload, err := ledger.DecodePayload[ledger.DelegationGranted](event)
		if err != nil {
			return err
		}
		capabilities, err := json.Marshal(payload.Capabilities)
		if err != nil {
			return err
		}
		row := &entity.Delegation{
			TaskID: event.TaskID, ChildInstance: payload.ChildInstance, ProjectID: event.ProjectID,
			ParentInstance: payload.ParentInstance, ToolCallID: payload.ToolCallID,
			Capabilities: capabilities, CreatedAt: event.At,
		}
		_, err = tx.NewInsert().Model(row).On("CONFLICT (task_id, child_instance) DO UPDATE").
			Set("capabilities = EXCLUDED.capabilities").Exec(ctx)
		return err
	}
	return nil
}

func toEntityTaskEvent(event ledger.Event) *entity.TaskEvent {
	checks, _ := json.Marshal(event.Checks)
	return &entity.TaskEvent{
		ID: event.ID, ProjectID: event.ProjectID, TaskID: event.TaskID, InstanceID: event.InstanceID,
		Seq: event.Seq, Kind: string(event.Kind), Boundary: string(event.Boundary), Actor: string(event.Actor),
		Principal: event.Principal, CallID: event.CallID, ActionID: event.ActionID,
		OccurredAt: event.At, Checks: checks, Payload: event.Payload, PrevHash: event.PrevHash, Hash: event.Hash,
		SchemaVersion: event.Schema,
	}
}

func fromEntityTaskEvent(row *entity.TaskEvent) (ledger.Event, error) {
	payload, err := ledger.Canonicalize(row.Payload)
	if err != nil {
		return ledger.Event{}, err
	}
	event := ledger.Event{
		ID: row.ID, ProjectID: row.ProjectID, TaskID: row.TaskID, InstanceID: row.InstanceID, Seq: row.Seq,
		Kind: ledger.Kind(row.Kind), Boundary: ledger.Boundary(row.Boundary), Actor: ledger.Actor(row.Actor),
		Principal: row.Principal, CallID: row.CallID, ActionID: row.ActionID, At: row.OccurredAt,
		Payload: payload, PrevHash: row.PrevHash, Hash: row.Hash, Schema: row.SchemaVersion,
	}
	if len(row.Checks) > 0 {
		if err := json.Unmarshal(row.Checks, &event.Checks); err != nil {
			return ledger.Event{}, err
		}
	}
	return event, nil
}

func authorityEvents(ctx context.Context, db bun.IDB, projectID, taskID string) ([]ledger.Event, error) {
	rows := []entity.TaskEvent{}
	if err := db.NewSelect().Model(&rows).Where("project_id = ? AND task_id = ?", projectID, taskID).
		Order("seq ASC").Scan(ctx); err != nil {
		return nil, err
	}
	events := make([]ledger.Event, 0, len(rows))
	for index := range rows {
		event, err := fromEntityTaskEvent(&rows[index])
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, nil
}

func taskCheckpointsOfTask(ctx context.Context, db bun.IDB, taskID string) ([]entity.TaskCheckpoint, error) {
	rows := []entity.TaskCheckpoint{}
	if err := db.NewSelect().Model(&rows).Where("task_id = ?", taskID).Order("to_seq ASC").Scan(ctx); err != nil {
		return nil, err
	}
	return rows, nil
}

func taskAuthorityState(ctx context.Context, db bun.IDB, projectID, taskID string) (*authority.State, error) {
	row := new(entity.TaskAuthorityStateRow)
	if err := db.NewSelect().Model(row).Where("task_id = ? AND project_id = ?", taskID, projectID).Scan(ctx); err != nil {
		return nil, missing(err)
	}
	current := authority.New(taskID, projectID)
	if err := json.Unmarshal(row.State, current); err != nil {
		return nil, err
	}
	hash, err := authority.Hash(current)
	if err != nil {
		return nil, err
	}
	if row.StateHash == "" || hash != row.StateHash || (row.HeadEvent != "" && row.HeadEvent != current.HeadEvent) {
		return nil, errors.New("the stored task authority state does not match its hash")
	}
	return current, nil
}

func evidenceTaskCheckpoints(checkpoints []entity.TaskCheckpoint) []evidence.Checkpoint {
	converted := make([]evidence.Checkpoint, 0, len(checkpoints))
	for _, checkpoint := range checkpoints {
		converted = append(converted, evidence.Checkpoint{
			ID: checkpoint.ID, ProjectID: checkpoint.ProjectID, Scope: evidence.ScopeTask,
			TaskID: checkpoint.TaskID, FromSeq: checkpoint.FromSeq, ToSeq: checkpoint.ToSeq,
			EventCount: checkpoint.EventCount, HeadHash: checkpoint.HeadHash,
			MerkleRoot: checkpoint.MerkleRoot, MerkleAlgorithm: checkpoint.MerkleAlgorithm,
			PrevCheckpointHash: checkpoint.PrevCheckpointHash, KeyID: checkpoint.KeyID,
			Algorithm: checkpoint.Algorithm, Signature: checkpoint.Signature,
			Final: checkpoint.Final, CreatedAt: checkpoint.CreatedAt,
		})
	}
	return converted
}

// closeTaskChain writes the final checkpoint for a task whose execution just ended. The task chain
// may have received no event in this batch, so the closure either attests the unattested tail or
// re-signs its last range with the final flag. Without a final checkpoint an exporter could drop
// trailing approvals or capability events together with their checkpoints and still produce a bundle
// the verifier accepts.
func closeTaskChain(ctx context.Context, tx bun.Tx, projectID, taskID string, keys *signing.KeySet) error {
	if keys == nil || taskID == "" {
		return nil
	}
	events, err := authorityEvents(ctx, tx, projectID, taskID)
	if err != nil || len(events) == 0 {
		return err
	}
	existing, err := latestCheckpoint(ctx, tx, "task_checkpoints", "task_id", taskID)
	if err != nil {
		return err
	}
	if existing == nil {
		_, err := saveTaskCheckpoint(ctx, tx, projectID, taskID, events, keys, true)
		return err
	}
	if existing.Final && existing.ToSeq == int64(len(events)) {
		return nil
	}
	if existing.FromSeq < 1 || existing.FromSeq > int64(len(events)) || existing.ToSeq > int64(len(events)) {
		return errors.New("the task checkpoint does not match the chain it covers")
	}
	if existing.ToSeq < int64(len(events)) {
		_, err := saveTaskCheckpoint(ctx, tx, projectID, taskID, events[existing.ToSeq:], keys, true)
		return err
	}
	finalized, err := evidence.NewCheckpoint(projectID, evidence.ScopeTask, taskID, "", events[existing.FromSeq-1:], keys,
		&evidence.Checkpoint{Signature: existing.PrevCheckpointHash}, true)
	if err != nil {
		return err
	}
	row := &entity.TaskCheckpoint{
		ID: finalized.ID, ProjectID: finalized.ProjectID, TaskID: finalized.TaskID,
		FromSeq: finalized.FromSeq, ToSeq: finalized.ToSeq, EventCount: finalized.EventCount,
		HeadHash: finalized.HeadHash, MerkleRoot: finalized.MerkleRoot,
		MerkleAlgorithm: finalized.MerkleAlgorithm, PrevCheckpointHash: finalized.PrevCheckpointHash,
		KeyID: finalized.KeyID, Algorithm: finalized.Algorithm, Signature: finalized.Signature,
		Final: finalized.Final, CreatedAt: finalized.CreatedAt,
	}
	if _, err := tx.NewInsert().Model(row).Exec(ctx); err != nil {
		return err
	}
	_, err = tx.NewDelete().Model((*entity.TaskCheckpoint)(nil)).Where("id = ?", existing.ID).Exec(ctx)
	return err
}

// VerifyAuthority verifies the task authority chain, its checkpoints, token signatures and reduced
// state from one repeatable-read snapshot. When the task has ended, the last checkpoint must be
// final and cover the chain head.
func (store *Store) VerifyAuthority(ctx context.Context, projectID, taskID string) (ledger.ChainReport, error) {
	var report ledger.ChainReport
	err := store.DB.RunInTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, func(ctx context.Context, tx bun.Tx) error {
		var verifyErr error
		report, verifyErr = store.verifyAuthority(ctx, tx, projectID, taskID)
		return verifyErr
	})
	return report, err
}

func (store *Store) verifyAuthority(ctx context.Context, db bun.IDB, projectID, taskID string) (ledger.ChainReport, error) {
	var taskState string
	if err := db.NewRaw(`SELECT state FROM tasks WHERE id = ? AND project_id = ?`, taskID, projectID).Scan(ctx, &taskState); err != nil {
		return ledger.ChainReport{Status: ledger.StatusUnavailable, Error: "task_unavailable"}, missing(err)
	}
	events, err := authorityEvents(ctx, db, projectID, taskID)
	if err != nil {
		return ledger.ChainReport{Status: ledger.StatusUnavailable, Error: "authority_unavailable"}, err
	}
	rows, err := taskCheckpointsOfTask(ctx, db, taskID)
	if err != nil {
		return ledger.ChainReport{Status: ledger.StatusUnavailable, Error: "checkpoints_unavailable"}, err
	}
	if len(events) == 0 {
		if len(rows) > 0 {
			return ledger.ChainReport{Status: ledger.StatusBroken, Error: "task_checkpoints_unexpected"}, nil
		}
		stored, err := taskAuthorityState(ctx, db, projectID, taskID)
		if err == nil {
			derivedHash, hashErr := authority.Hash(authority.New(taskID, projectID))
			if hashErr != nil {
				return ledger.ChainReport{Status: ledger.StatusUnavailable, Error: "authority_hash_unavailable"}, hashErr
			}
			storedHash, hashErr := authority.Hash(stored)
			if hashErr != nil {
				return ledger.ChainReport{Status: ledger.StatusUnavailable, Error: "authority_hash_unavailable"}, hashErr
			}
			if derivedHash != storedHash {
				return ledger.ChainReport{Status: ledger.StatusBroken, Error: "authority_state_mismatch"}, nil
			}
		} else if !errors.Is(err, ErrNotFound) {
			return ledger.ChainReport{Status: ledger.StatusUnavailable, Error: "authority_state_unavailable"}, err
		}
		status := ledger.StatusVerified
		if taskState == "open" {
			status = ledger.StatusInProgress
		}
		return ledger.ChainReport{Status: status}, nil
	}
	if events[0].Seq != 1 {
		return ledger.ChainReport{Status: ledger.StatusIncomplete, Events: int64(len(events)), Error: "pruned_range"}, nil
	}
	if chain := ledger.VerifyChain(events); chain.Status != ledger.StatusVerified {
		return ledger.ChainReport{Status: ledger.StatusBroken, Events: int64(len(events)), Error: "chain:" + chain.Error}, nil
	}
	verification := evidence.VerifyTaskCheckpoints(events, evidenceTaskCheckpoints(rows), store.Signer.Public())
	if !verification.Valid {
		return ledger.ChainReport{Status: ledger.StatusBroken, Events: int64(len(events)), Error: verification.Failures[0]}, nil
	}
	if taskState == "ended" {
		last := rows[len(rows)-1]
		if !last.Final || last.ToSeq != int64(len(events)) {
			return ledger.ChainReport{Status: ledger.StatusBroken, Events: int64(len(events)), Error: "task_checkpoint_not_final"}, nil
		}
	}
	if err := authority.VerifyTokens(events, store.Signer.Public()); err != nil {
		return ledger.ChainReport{Status: ledger.StatusBroken, Events: int64(len(events)), Error: "capability_signature"}, nil
	}
	derived := authority.New(taskID, projectID)
	for index := range events {
		next, err := authority.Reduce(derived, &events[index])
		if err != nil {
			return ledger.ChainReport{Status: ledger.StatusBroken, Events: int64(len(events)), Error: "authority_reduce"}, nil
		}
		derived = next
	}
	stored, err := taskAuthorityState(ctx, db, projectID, taskID)
	if err != nil {
		return ledger.ChainReport{Status: ledger.StatusUnavailable, Error: "authority_state_unavailable"}, err
	}
	derivedHash, err := authority.Hash(derived)
	if err != nil {
		return ledger.ChainReport{Status: ledger.StatusUnavailable, Error: "authority_hash_unavailable"}, err
	}
	storedHash, err := authority.Hash(stored)
	if err != nil {
		return ledger.ChainReport{Status: ledger.StatusUnavailable, Error: "authority_hash_unavailable"}, err
	}
	if derivedHash != storedHash {
		return ledger.ChainReport{Status: ledger.StatusBroken, Events: int64(len(events)), Error: "authority_state_mismatch"}, nil
	}
	status := ledger.StatusVerified
	if taskState == "open" {
		status = ledger.StatusInProgress
	}
	return ledger.ChainReport{Status: status, Events: int64(len(events)), Head: events[len(events)-1].Hash}, nil
}

func (store *Store) CapabilitiesOfInstance(ctx context.Context, projectID, taskID, instanceID string) ([]string, error) {
	capabilities := []string{}
	if err := store.DB.NewRaw(`SELECT DISTINCT capability FROM capability_grants
		WHERE project_id = ? AND task_id = ? AND instance_id = ? AND source <> 'action_authorized'
		ORDER BY capability`, projectID, taskID, instanceID).Scan(ctx, &capabilities); err != nil {
		return nil, err
	}
	return capabilities, nil
}

func rebuildAuthorityProjections(ctx context.Context, tx bun.Tx, projectID, taskID string) error {
	events, err := authorityEvents(ctx, tx, projectID, taskID)
	if err != nil {
		return err
	}
	for _, table := range []string{"approvals", "capability_grants", "delegations"} {
		if _, err := tx.NewRaw(`DELETE FROM `+table+` WHERE task_id = ?`, taskID).Exec(ctx); err != nil {
			return err
		}
	}
	current := authority.New(taskID, projectID)
	for index := range events {
		if err := projectAuthorityEvent(ctx, tx, &events[index]); err != nil {
			return err
		}
		next, err := authority.Reduce(current, &events[index])
		if err != nil {
			return err
		}
		current = next
	}
	if len(events) > 0 {
		return saveAuthorityState(ctx, tx, current)
	}
	if _, err := tx.NewDelete().Model((*entity.TaskAuthorityStateRow)(nil)).Where("task_id = ?", taskID).Exec(ctx); err != nil {
		return err
	}
	return nil
}

type capabilityBinding struct {
	ProjectID        string
	TaskID           string
	InstanceID       string
	ParentInstanceID string
	Source           string
	CreatedAt        time.Time
}

// row converts a grant event into its projection row. A declaration grant carries no token, because
// it states which effects an instance may perform rather than authorising one invocation; a per-call
// grant carries the signed token and its constraints.
func (binding capabilityBinding) row(eventID string, payload ledger.CapabilityGranted) (*entity.CapabilityGrant, error) {
	row := &entity.CapabilityGrant{
		ID: eventID, ProjectID: binding.ProjectID, TaskID: binding.TaskID,
		InstanceID: binding.InstanceID, ParentInstanceID: binding.ParentInstanceID,
		Capability: payload.Capability, Source: payload.Source,
		Constraints: []byte("{}"), Token: []byte("{}"),
		IssuedAt: binding.CreatedAt, ExpiresAt: binding.CreatedAt, CreatedAt: binding.CreatedAt,
	}
	if payload.Token == nil {
		return row, nil
	}
	token := *payload.Token
	row.ID = token.ID
	constraints, err := json.Marshal(token.Constraints)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(token)
	if err != nil {
		return nil, err
	}
	row.ParentToken, row.ApprovalID = token.ParentToken, token.ApprovalID
	row.IntentHash, row.Token, row.KeyID = token.IntentHash, encoded, token.KeyID
	row.Constraints, row.IssuedAt, row.ExpiresAt = constraints, token.IssuedAt, token.ExpiresAt
	return row, nil
}
