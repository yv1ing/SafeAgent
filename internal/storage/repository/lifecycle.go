package repository

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"time"

	"github.com/uptrace/bun"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

// CloseTask ends every open instance of a task and appends the terminal event to the root chain.
// It refuses while a model call is still running so a close cannot race a live action into a
// half-recorded call.
func (store *Store) CloseTask(ctx context.Context, projectID, taskID, principal string) error {
	return store.DB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		task := new(entity.Task)
		if err := tx.NewSelect().Model(task).Where("id = ? AND project_id = ?", taskID, projectID).For("UPDATE").Scan(ctx); err != nil {
			return missing(err)
		}
		if task.State != "open" {
			return ErrTaskNotOpen
		}
		var running int64
		if err := tx.NewRaw(`SELECT count(*) FROM model_calls WHERE project_id = ? AND task_id = ? AND state = 'running'`, projectID, taskID).Scan(ctx, &running); err != nil {
			return err
		}
		if running > 0 {
			return ErrTaskBusy
		}
		instances := []entity.AgentInstance{}
		if err := tx.NewSelect().Model(&instances).Where("task_id = ?", taskID).Order("created_at ASC", "id ASC").Scan(ctx); err != nil {
			return err
		}
		for _, instance := range instances {
			if instance.State != "open" {
				continue
			}
			current, err := store.closingState(ctx, tx, projectID, instance)
			if err != nil {
				return err
			}
			drafts := closingDrafts(current, instance, principal, ledger.ActorHuman, "console", "console", "task_closed", time.Now().UTC())
			drafts = append(drafts, ledger.Draft{
				Kind: ledger.KindInstanceEnded, Boundary: ledger.BoundaryRoot,
				Actor: ledger.ActorHuman, Principal: principal, At: time.Now().UTC(),
				Payload: ledger.InstanceEnded{Outcome: "ended"},
				Capture: ledger.Capture{Recorder: "console", Placement: "console"},
			})
			if _, err := store.appendInTx(ctx, tx, ledger.Batch{
				InstanceID: instance.ID, ProjectID: projectID, TaskID: task.ID, TurnID: instance.TurnID,
				Events: drafts,
			}); err != nil && !errors.Is(err, ErrInstanceNotOpen) {
				return err
			}
		}
		_, err := store.appendInTx(ctx, tx, ledger.Batch{
			InstanceID: task.RootInstanceID, ProjectID: projectID, TaskID: task.ID,
			Events: []ledger.Draft{{
				Kind: ledger.KindTaskEnded, Boundary: ledger.BoundaryRoot,
				Actor: ledger.ActorHuman, Principal: principal, At: time.Now().UTC(),
				Payload: ledger.TaskEnded{Outcome: "closed", Reason: "closed_by_operator"},
				Capture: ledger.Capture{Recorder: "console", Placement: "console"},
			}},
		})
		return err
	})
}

func (store *Store) closingState(ctx context.Context, tx bun.Tx, projectID string, instance entity.AgentInstance) (*state.State, error) {
	current, err := store.instanceState(ctx, tx, projectID, instance.ID)
	if errors.Is(err, ErrNotFound) {
		return state.New(instance.ID, instance.TaskID, projectID), nil
	}
	return current, err
}

// closingDrafts records what a closing instance can still say about itself: a subagent returns the
// capabilities delegated to it, and every tool action that never became observed is a named capture
// gap rather than a silently open interval.
func closingDrafts(current *state.State, instance entity.AgentInstance, principal string, actor ledger.Actor, recorder, placement, reason string, at time.Time) []ledger.Draft {
	drafts := []ledger.Draft{}
	capture := ledger.Capture{Recorder: recorder, Placement: placement}
	if instance.Kind == "subagent" {
		consumed := make([]string, 0)
		for _, capability := range current.Capabilities {
			if capability.Delegated && capability.ChildInstance == instance.ID {
				consumed = append(consumed, capability.ID)
			}
		}
		sort.Strings(consumed)
		drafts = append(drafts, ledger.Draft{
			Kind: ledger.KindDelegationReturn, Boundary: ledger.BoundaryLineage,
			Actor: actor, Principal: principal, At: at, Capture: capture,
			Payload: ledger.DelegationReturn{
				ChildInstance: instance.ID, ParentInstance: instance.ParentInstanceID,
				TaskID: instance.TaskID, Consumed: consumed,
			},
		})
	}
	actionIDs := make([]string, 0)
	for id, action := range current.Actions {
		if action.Type != ledger.ActionTool || action.Observed || action.Status == "blocked" {
			continue
		}
		actionIDs = append(actionIDs, id)
	}
	sort.Strings(actionIDs)
	for _, id := range actionIDs {
		action := current.Actions[id]
		drafts = append(drafts, ledger.Draft{
			Kind: ledger.KindToolCallUnobserved, Boundary: ledger.BoundaryAction,
			Actor: actor, Principal: principal, At: at, CallID: action.CallID, ActionID: id, Capture: capture,
			Payload: ledger.ToolUnobserved{ActionID: id, CallID: action.CallID, Reason: reason},
		})
	}
	return drafts
}

func taskEndBatch(batch ledger.Batch) bool {
	if len(batch.Events) == 0 {
		return false
	}
	for _, draft := range batch.Events {
		if draft.Kind != ledger.KindTaskEnded {
			return false
		}
	}
	return true
}

func responseDeletionBatch(batch ledger.Batch) bool {
	if len(batch.Events) == 0 {
		return false
	}
	for _, draft := range batch.Events {
		if draft.Kind != ledger.KindResponseDeleted {
			return false
		}
	}
	return true
}

// CloseIdleTasks ends main tasks whose instances have no running model call and whose last event
// is older than the idle window. Later calls can refer back to the closed task but cannot reopen it.
func (store *Store) CloseIdleTasks(ctx context.Context, idle time.Duration) (int64, error) {
	if idle <= 0 {
		return 0, nil
	}
	cutoff := time.Now().UTC().Add(-idle)
	rows := []struct {
		ID        string `bun:"id"`
		ProjectID string `bun:"project_id"`
	}{}
	if err := store.DB.NewRaw(`SELECT t.id, t.project_id FROM tasks t
		WHERE t.state = 'open' AND t.kind = 'main' AND t.last_event_at < ?
			AND NOT EXISTS (SELECT 1 FROM model_calls c WHERE c.task_id = t.id AND c.state = 'running')
		ORDER BY t.last_event_at ASC
		LIMIT 100`, cutoff).Scan(ctx, &rows); err != nil {
		return 0, err
	}
	var closed int64
	for _, row := range rows {
		closedTask, err := store.closeIdleTask(ctx, row.ProjectID, row.ID, cutoff)
		if err != nil {
			return closed, err
		}
		if closedTask {
			closed++
		}
	}
	return closed, nil
}

// closeIdleTask revalidates one candidate under the task lock so a call that was assigned after the
// candidate query keeps its instance. The assignment touches the instance, so recent activity wins.
func (store *Store) closeIdleTask(ctx context.Context, projectID, taskID string, cutoff time.Time) (bool, error) {
	var closed bool
	err := store.DB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		task := new(entity.Task)
		if err := tx.NewSelect().Model(task).Where("id = ? AND project_id = ? AND kind = 'main'", taskID, projectID).For("UPDATE").Scan(ctx); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		if task.State != "open" || !task.LastEventAt.Before(cutoff) {
			return nil
		}
		var running int64
		if err := tx.NewRaw(`SELECT count(*) FROM model_calls WHERE task_id = ? AND state = 'running'`, taskID).Scan(ctx, &running); err != nil {
			return err
		}
		if running > 0 {
			return nil
		}
		instances := []entity.AgentInstance{}
		if err := tx.NewSelect().Model(&instances).Where("task_id = ?", taskID).Order("created_at ASC", "id ASC").Scan(ctx); err != nil {
			return err
		}
		for _, instance := range instances {
			if instance.LastEventAt.After(cutoff) {
				return nil
			}
		}
		for _, instance := range instances {
			if instance.State != "open" {
				continue
			}
			current, err := store.closingState(ctx, tx, projectID, instance)
			if err != nil {
				return err
			}
			drafts := closingDrafts(current, instance, "maintenance", ledger.ActorGateway, "maintenance", "gateway", "task_idle", time.Now().UTC())
			drafts = append(drafts, ledger.Draft{
				Kind: ledger.KindInstanceEnded, Boundary: ledger.BoundaryRoot,
				Actor: ledger.ActorGateway, Principal: "maintenance", At: time.Now().UTC(),
				Payload: ledger.InstanceEnded{Outcome: "ended"},
				Capture: ledger.Capture{Recorder: "maintenance", Placement: "gateway"},
			})
			_, err = store.appendInTx(ctx, tx, ledger.Batch{
				InstanceID: instance.ID, ProjectID: projectID, TaskID: taskID, TurnID: instance.TurnID,
				Events: drafts,
			})
			if err != nil && !errors.Is(err, ErrInstanceNotOpen) {
				return err
			}
		}
		if task.RootInstanceID == "" {
			return nil
		}
		_, err := store.appendInTx(ctx, tx, ledger.Batch{
			InstanceID: task.RootInstanceID, ProjectID: projectID, TaskID: taskID,
			Events: []ledger.Draft{{
				Kind: ledger.KindTaskEnded, Boundary: ledger.BoundaryRoot,
				Actor: ledger.ActorGateway, At: time.Now().UTC(),
				Payload: ledger.TaskEnded{Outcome: "ended", Reason: "idle"},
				Capture: ledger.Capture{Recorder: "maintenance", Placement: "gateway"},
			}},
		})
		if err != nil && !errors.Is(err, ErrInstanceNotOpen) {
			return err
		}
		closed = err == nil
		return nil
	})
	return closed, err
}
