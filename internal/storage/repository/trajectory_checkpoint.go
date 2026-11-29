package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/uptrace/bun"
	"github.com/yv1ing/SafeAgent/internal/evidence"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

func saveCheckpoint(ctx context.Context, tx bun.Tx, trajectoryID string, events []trajectory.Event, secret []byte) (*entity.Checkpoint, error) {
	if len(events) == 0 {
		return nil, nil
	}
	previous := new(entity.Checkpoint)
	err := tx.NewSelect().Model(previous).Where("trajectory_id = ?", trajectoryID).Order("to_seq DESC").Limit(1).Scan(ctx)
	var prior *evidence.Checkpoint
	if err == nil {
		prior = &evidence.Checkpoint{ID: previous.ID, TrajectoryID: previous.TrajectoryID, FromSeq: previous.FromSeq, ToSeq: previous.ToSeq, MerkleRoot: previous.MerkleRoot, Signature: previous.Signature, PrevHash: previous.PrevHash, CreatedAt: previous.CreatedAt}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	checkpoint := evidence.NewCheckpoint(trajectoryID, events, secret, prior)
	row := &entity.Checkpoint{
		ID: checkpoint.ID, TrajectoryID: checkpoint.TrajectoryID, FromSeq: checkpoint.FromSeq, ToSeq: checkpoint.ToSeq,
		MerkleRoot: checkpoint.MerkleRoot, Signature: checkpoint.Signature, PrevHash: checkpoint.PrevHash,
		CreatedAt: checkpoint.CreatedAt,
	}
	if _, err := tx.NewInsert().Model(row).Exec(ctx); err != nil {
		return nil, err
	}
	return row, nil
}

func toEntityEvent(event trajectory.Event) *entity.TrajectoryEvent {
	inputs, _ := json.Marshal(event.Inputs)
	outputs, _ := json.Marshal(event.Outputs)
	checks, _ := json.Marshal(event.Checks)
	capture, _ := json.Marshal(event.Capture)
	return &entity.TrajectoryEvent{
		ID: event.ID, TrajectoryID: event.TrajectoryID, ProjectID: event.ProjectID, Seq: event.Seq,
		Kind: string(event.Kind), Boundary: string(event.Boundary), Actor: string(event.Actor),
		Principal: event.Principal, CallID: event.CallID, ActionID: event.ActionID, OccurredAt: event.At,
		Inputs: inputs, Outputs: outputs, Checks: checks,
		Capture: capture, Payload: event.Payload, PrevHash: event.PrevHash, Hash: event.Hash,
	}
}

func fromEntityEvent(row *entity.TrajectoryEvent) (trajectory.Event, error) {
	payload, err := trajectory.Canonicalize(row.Payload)
	if err != nil {
		return trajectory.Event{}, err
	}
	event := trajectory.Event{
		ID: row.ID, TrajectoryID: row.TrajectoryID, ProjectID: row.ProjectID, Seq: row.Seq,
		Kind: trajectory.Kind(row.Kind), Boundary: trajectory.Boundary(row.Boundary), Actor: trajectory.Actor(row.Actor),
		Principal: row.Principal, CallID: row.CallID, ActionID: row.ActionID, At: row.OccurredAt,
		Payload: payload, PrevHash: row.PrevHash, Hash: row.Hash,
	}
	if err := json.Unmarshal(row.Inputs, &event.Inputs); err != nil {
		return trajectory.Event{}, err
	}
	if err := json.Unmarshal(row.Outputs, &event.Outputs); err != nil {
		return trajectory.Event{}, err
	}
	if err := json.Unmarshal(row.Checks, &event.Checks); err != nil {
		return trajectory.Event{}, err
	}
	if len(row.Capture) > 0 {
		_ = json.Unmarshal(row.Capture, &event.Capture)
	}
	return event, nil
}
