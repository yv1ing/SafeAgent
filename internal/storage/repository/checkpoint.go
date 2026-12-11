package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/uptrace/bun"
	"github.com/yv1ing/SafeAgent/internal/evidence"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/platform/signing"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

// saveCheckpoint signs one instance range and stores it. The final flag marks the last checkpoint of
// a closed chain: a verifier treats a final checkpoint that does not reach the chain head as
// evidence that the tail was removed.
func saveCheckpoint(ctx context.Context, tx bun.Tx, instanceID string, events []ledger.Event, keys *signing.KeySet, final bool) (*entity.Checkpoint, error) {
	if len(events) == 0 || keys == nil {
		return nil, nil
	}
	var prior *evidence.Checkpoint
	previous, err := latestCheckpoint(ctx, tx, "instance_checkpoints", "instance_id", instanceID)
	if err != nil {
		return nil, err
	}
	if previous != nil {
		prior = previous
	}
	checkpoint, err := evidence.NewCheckpoint(events[0].ProjectID, evidence.ScopeInstance, events[0].TaskID, instanceID, events, keys, prior, final)
	if err != nil {
		return nil, err
	}
	row := &entity.Checkpoint{
		ID: checkpoint.ID, ProjectID: checkpoint.ProjectID, InstanceID: checkpoint.InstanceID,
		TaskID: checkpoint.TaskID, FromSeq: checkpoint.FromSeq, ToSeq: checkpoint.ToSeq,
		EventCount: checkpoint.EventCount, HeadHash: checkpoint.HeadHash,
		MerkleRoot: checkpoint.MerkleRoot, MerkleAlgorithm: checkpoint.MerkleAlgorithm,
		PrevCheckpointHash: checkpoint.PrevCheckpointHash,
		KeyID:              checkpoint.KeyID, Algorithm: checkpoint.Algorithm,
		Signature: checkpoint.Signature, Final: checkpoint.Final, CreatedAt: checkpoint.CreatedAt,
	}
	if _, err := tx.NewInsert().Model(row).Exec(ctx); err != nil {
		return nil, err
	}
	return row, nil
}

func saveTaskCheckpoint(ctx context.Context, tx bun.Tx, projectID, taskID string, events []ledger.Event, keys *signing.KeySet, final bool) (*entity.TaskCheckpoint, error) {
	if len(events) == 0 || keys == nil {
		return nil, nil
	}
	var prior *evidence.Checkpoint
	previous, err := latestCheckpoint(ctx, tx, "task_checkpoints", "task_id", taskID)
	if err != nil {
		return nil, err
	}
	if previous != nil {
		prior = previous
	}
	checkpoint, err := evidence.NewCheckpoint(projectID, evidence.ScopeTask, taskID, "", events, keys, prior, final)
	if err != nil {
		return nil, err
	}
	row := &entity.TaskCheckpoint{
		ID: checkpoint.ID, ProjectID: checkpoint.ProjectID, TaskID: taskID,
		FromSeq: checkpoint.FromSeq, ToSeq: checkpoint.ToSeq,
		EventCount: checkpoint.EventCount, HeadHash: checkpoint.HeadHash,
		MerkleRoot: checkpoint.MerkleRoot, MerkleAlgorithm: checkpoint.MerkleAlgorithm,
		PrevCheckpointHash: checkpoint.PrevCheckpointHash,
		KeyID:              checkpoint.KeyID, Algorithm: checkpoint.Algorithm,
		Signature: checkpoint.Signature, Final: checkpoint.Final, CreatedAt: checkpoint.CreatedAt,
	}
	if _, err := tx.NewInsert().Model(row).Exec(ctx); err != nil {
		return nil, err
	}
	return row, nil
}

// latestCheckpoint reads the newest checkpoint of one chain so the next one can link to it. The
// table and column names come from callers in this package, never from input.
func latestCheckpoint(ctx context.Context, tx bun.Tx, table, column, id string) (*evidence.Checkpoint, error) {
	var row struct {
		ID                 string    `bun:"id"`
		ProjectID          string    `bun:"project_id"`
		TaskID             string    `bun:"task_id"`
		InstanceID         string    `bun:"instance_id"`
		FromSeq            int64     `bun:"from_seq"`
		ToSeq              int64     `bun:"to_seq"`
		EventCount         int64     `bun:"event_count"`
		HeadHash           string    `bun:"head_hash"`
		MerkleRoot         string    `bun:"merkle_root"`
		MerkleAlgorithm    string    `bun:"merkle_algorithm"`
		PrevCheckpointHash string    `bun:"prev_checkpoint_hash"`
		KeyID              string    `bun:"key_id"`
		Algorithm          string    `bun:"algorithm"`
		Signature          string    `bun:"signature"`
		Final              bool      `bun:"final"`
		CreatedAt          time.Time `bun:"created_at"`
	}
	query := "SELECT id, project_id, " + checkpointScopeColumn(table) + ", from_seq, to_seq, event_count, head_hash, merkle_root, merkle_algorithm, prev_checkpoint_hash, key_id, algorithm, signature, final, created_at FROM " + table + " WHERE " + column + " = ? ORDER BY to_seq DESC LIMIT 1"
	err := tx.NewRaw(query, id).Scan(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	scope := evidence.ScopeInstance
	checkpoint := &evidence.Checkpoint{
		ID: row.ID, ProjectID: row.ProjectID, FromSeq: row.FromSeq, ToSeq: row.ToSeq,
		EventCount: row.EventCount, HeadHash: row.HeadHash, MerkleRoot: row.MerkleRoot,
		MerkleAlgorithm: row.MerkleAlgorithm, PrevCheckpointHash: row.PrevCheckpointHash,
		KeyID: row.KeyID, Algorithm: row.Algorithm, Signature: row.Signature,
		Final: row.Final, CreatedAt: row.CreatedAt, Scope: scope,
	}
	if table == "task_checkpoints" {
		checkpoint.Scope, checkpoint.TaskID = evidence.ScopeTask, row.TaskID
	} else {
		checkpoint.InstanceID = row.InstanceID
	}
	return checkpoint, nil
}

func checkpointScopeColumn(table string) string {
	if table == "task_checkpoints" {
		return "task_id"
	}
	return "instance_id"
}

func toEntityEvent(event ledger.Event) *entity.AgentEvent {
	inputs, _ := json.Marshal(event.Inputs)
	outputs, _ := json.Marshal(event.Outputs)
	checks, _ := json.Marshal(event.Checks)
	capture, _ := json.Marshal(event.Capture)
	return &entity.AgentEvent{
		ID: event.ID, ProjectID: event.ProjectID, TaskID: event.TaskID, TurnID: event.TurnID,
		InstanceID: event.InstanceID, Seq: event.Seq,
		Kind: string(event.Kind), Boundary: string(event.Boundary), Actor: string(event.Actor),
		Principal: event.Principal, CallID: event.CallID, ActionID: event.ActionID, OccurredAt: event.At,
		Inputs: inputs, Outputs: outputs, Checks: checks,
		Capture: capture, Payload: event.Payload, PrevHash: event.PrevHash, Hash: event.Hash,
		SchemaVersion: event.Schema,
	}
}

func fromEntityEvent(row *entity.AgentEvent) (ledger.Event, error) {
	payload, err := ledger.Canonicalize(row.Payload)
	if err != nil {
		return ledger.Event{}, err
	}
	event := ledger.Event{
		ID: row.ID, ProjectID: row.ProjectID, TaskID: row.TaskID, TurnID: row.TurnID,
		InstanceID: row.InstanceID, Seq: row.Seq,
		Kind: ledger.Kind(row.Kind), Boundary: ledger.Boundary(row.Boundary), Actor: ledger.Actor(row.Actor),
		Principal: row.Principal, CallID: row.CallID, ActionID: row.ActionID, At: row.OccurredAt,
		Payload: payload, PrevHash: row.PrevHash, Hash: row.Hash, Schema: row.SchemaVersion,
	}
	if err := json.Unmarshal(row.Inputs, &event.Inputs); err != nil {
		return ledger.Event{}, err
	}
	if err := json.Unmarshal(row.Outputs, &event.Outputs); err != nil {
		return ledger.Event{}, err
	}
	if err := json.Unmarshal(row.Checks, &event.Checks); err != nil {
		return ledger.Event{}, err
	}
	if len(row.Capture) > 0 {
		_ = json.Unmarshal(row.Capture, &event.Capture)
	}
	return event, nil
}
