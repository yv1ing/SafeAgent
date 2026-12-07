package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/uptrace/bun"
	"github.com/yv1ing/SafeAgent/internal/evidence"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

func saveCheckpoint(ctx context.Context, tx bun.Tx, instanceID string, events []ledger.Event, secret []byte) (*entity.Checkpoint, error) {
	if len(events) == 0 {
		return nil, nil
	}
	previous := new(entity.Checkpoint)
	err := tx.NewSelect().Model(previous).Where("instance_id = ?", instanceID).Order("to_seq DESC").Limit(1).Scan(ctx)
	var prior *evidence.Checkpoint
	if err == nil {
		prior = &evidence.Checkpoint{ID: previous.ID, InstanceID: previous.InstanceID, FromSeq: previous.FromSeq, ToSeq: previous.ToSeq, MerkleRoot: previous.MerkleRoot, Signature: previous.Signature, PrevHash: previous.PrevHash, CreatedAt: previous.CreatedAt}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	checkpoint := evidence.NewCheckpoint(instanceID, events, secret, prior)
	row := &entity.Checkpoint{
		ID: checkpoint.ID, ProjectID: events[0].ProjectID, InstanceID: checkpoint.InstanceID,
		FromSeq: checkpoint.FromSeq, ToSeq: checkpoint.ToSeq,
		MerkleRoot: checkpoint.MerkleRoot, Signature: checkpoint.Signature, PrevHash: checkpoint.PrevHash,
		CreatedAt: checkpoint.CreatedAt,
	}
	if _, err := tx.NewInsert().Model(row).Exec(ctx); err != nil {
		return nil, err
	}
	return row, nil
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
		Payload: payload, PrevHash: row.PrevHash, Hash: row.Hash,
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
