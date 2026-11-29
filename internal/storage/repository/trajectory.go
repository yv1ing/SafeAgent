package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

var ErrTrajectoryNotFound = errors.New("the trajectory does not exist")

var ErrApprovalNotPending = errors.New("the approval is not pending")

var ErrApprovalConsumed = errors.New("the approval was already consumed")

type AppendResult struct {
	Summary    entity.TrajectorySummary
	Events     int
	Checkpoint *entity.Checkpoint
}

// EnsureTrajectory returns the open trajectory of a session or creates one. An empty session
// always creates a fresh trajectory.
func (store *Store) EnsureTrajectory(ctx context.Context, projectID, agentKeyID, sessionID, goal string) (*entity.TrajectorySummary, error) {
	if sessionID != "" {
		existing := new(entity.TrajectorySummary)
		err := store.DB.NewSelect().Model(existing).Where(
			"project_id = ? AND agent_key_id = ? AND session_id = ? AND state = 'open'",
			projectID, agentKeyID, sessionID,
		).Scan(ctx)
		if err == nil {
			return existing, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	now := time.Now().UTC()
	summary := &entity.TrajectorySummary{
		ID: trajectory.NewID("trj"), ProjectID: projectID, AgentKeyID: agentKeyID,
		SessionID: sessionID, Goal: goal, State: "open", Coverage: 1,
		FirstEventAt: now, LastEventAt: now, CreatedAt: now,
	}
	if _, err := store.DB.NewInsert().Model(summary).On("CONFLICT DO NOTHING").Exec(ctx); err != nil {
		return nil, err
	}
	if sessionID == "" {
		return summary, nil
	}
	// The insert may have lost to a concurrent open session for the same key, so read back the
	// row that actually owns the session.
	existing := new(entity.TrajectorySummary)
	if err := store.DB.NewSelect().Model(existing).Where(
		"project_id = ? AND agent_key_id = ? AND session_id = ? AND state = 'open'",
		projectID, agentKeyID, sessionID,
	).Scan(ctx); err != nil {
		return nil, err
	}
	return existing, nil
}
