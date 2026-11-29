package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

// CloseTrajectory appends the terminal event of an explicit session. It refuses while a call is
// still running so a close cannot race a live action into a half-recorded call.
func (store *Store) CloseTrajectory(ctx context.Context, projectID, trajectoryID, principal string) error {
	return store.DB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		summary := new(entity.TrajectorySummary)
		if err := tx.NewSelect().Model(summary).Where("id = ?", trajectoryID).For("UPDATE").Scan(ctx); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrTrajectoryNotFound
			}
			return err
		}
		if summary.ProjectID != projectID {
			return ErrTrajectoryNotFound
		}
		if summary.State != "open" {
			return ErrTrajectoryNotOpen
		}
		var running int64
		if err := tx.NewRaw(`SELECT count(*) FROM calls WHERE project_id = ? AND trajectory_id = ? AND state = 'running'`, projectID, trajectoryID).Scan(ctx, &running); err != nil {
			return err
		}
		if running > 0 {
			return ErrTrajectoryBusy
		}
		_, err := store.appendInTx(ctx, tx, trajectory.Batch{
			TrajectoryID: trajectoryID, ProjectID: projectID,
			Events: []trajectory.Draft{{
				Kind: trajectory.KindTrajectoryEnd, Boundary: trajectory.BoundaryRoot,
				Actor: trajectory.ActorHuman, Principal: principal, At: time.Now().UTC(),
				Capture: trajectory.Capture{Recorder: "console", Placement: "console"},
				Payload: trajectory.TrajectoryEnd{Outcome: "closed", Reason: "closed_by_operator"},
			}},
		})
		return err
	})
}

// responseDeletionBatch is the one control event allowed after trajectory.end: deleting a stored
// response must remain auditable on the trajectory that produced it.
func responseDeletionBatch(batch trajectory.Batch) bool {
	if len(batch.Events) == 0 {
		return false
	}
	for _, draft := range batch.Events {
		if draft.Kind != trajectory.KindResponseDeleted {
			return false
		}
	}
	return true
}

// AppendHarnessEvents appends the harness-owned state-transfer events of one trajectory.
func (store *Store) AppendHarnessEvents(ctx context.Context, batch trajectory.Batch) error {
	for _, draft := range batch.Events {
		if draft.Actor != trajectory.ActorHarness {
			return errors.New("harness events must be attributed to the harness")
		}
		if !harnessKinds[draft.Kind] {
			return fmt.Errorf("the harness may not append %s events", draft.Kind)
		}
	}
	return store.DB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if hasTrajectoryEnd(batch) {
			// The console close path refuses while a call is running; a harness end must honour the
			// same precondition, otherwise the in-flight settlement could never append again.
			summary := new(entity.TrajectorySummary)
			if err := tx.NewSelect().Model(summary).Where("id = ? AND project_id = ?", batch.TrajectoryID, batch.ProjectID).For("UPDATE").Scan(ctx); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return ErrTrajectoryNotFound
				}
				return err
			}
			var running int64
			if err := tx.NewRaw(`SELECT count(*) FROM calls WHERE project_id = ? AND trajectory_id = ? AND state = 'running'`, batch.ProjectID, batch.TrajectoryID).Scan(ctx, &running); err != nil {
				return err
			}
			if running > 0 {
				return ErrTrajectoryBusy
			}
		}
		_, err := store.appendInTx(ctx, tx, batch)
		return err
	})
}

func hasTrajectoryEnd(batch trajectory.Batch) bool {
	for _, draft := range batch.Events {
		if draft.Kind == trajectory.KindTrajectoryEnd {
			return true
		}
	}
	return false
}

// protectedActors restricts event kinds that grant authority or decide an action. AppendHarnessEvents
// already filters its family; this check also protects direct repository writers.
var protectedActors = map[trajectory.Kind]map[trajectory.Actor]bool{
	trajectory.KindTrajectoryStart:   {trajectory.ActorGateway: true},
	trajectory.KindTrajectoryEnd:     {trajectory.ActorGateway: true, trajectory.ActorHuman: true, trajectory.ActorHarness: true},
	trajectory.KindActionProposed:    {trajectory.ActorGateway: true, trajectory.ActorModel: true},
	trajectory.KindActionExecuted:    {trajectory.ActorGateway: true, trajectory.ActorModel: true, trajectory.ActorTool: true},
	trajectory.KindActionAuthorized:  {trajectory.ActorGateway: true},
	trajectory.KindGateDecision:      {trajectory.ActorGateway: true},
	trajectory.KindApprovalRequested: {trajectory.ActorGateway: true},
	trajectory.KindApprovalGranted:   {trajectory.ActorHuman: true},
	trajectory.KindApprovalDenied:    {trajectory.ActorHuman: true},
	trajectory.KindApprovalConsumed:  {trajectory.ActorGateway: true},
	trajectory.KindPolicyChange:      {trajectory.ActorGateway: true},
	trajectory.KindModelChange:       {trajectory.ActorGateway: true},
	trajectory.KindResponseDeleted:   {trajectory.ActorGateway: true},
	trajectory.KindExternalEffect:    {trajectory.ActorTool: true, trajectory.ActorGateway: true, trajectory.ActorHarness: true},
}

func validateDraftActor(draft trajectory.Draft) error {
	allowed, protected := protectedActors[draft.Kind]
	if !protected {
		return nil
	}
	if !allowed[draft.Actor] {
		return fmt.Errorf("%s events must be appended by one of the owning actors, not %s", draft.Kind, draft.Actor)
	}
	return nil
}
