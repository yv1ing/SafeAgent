package repository

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/uptrace/bun"
	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/threat"
	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

type CallFilter struct {
	State            string
	SessionID        string
	AgentKeyID       string
	Model            string
	Minimum          string
	IncludeAuxiliary bool
	Lanes            []classify.Lane
	Operations       []classify.Operation
	Purposes         []classify.Purpose
	Outcomes         []classify.Outcome
	Before           time.Time
	BeforeID         string
	Limit            int
}

func (store *Store) Call(ctx context.Context, projectID, callID string) (*entity.Call, error) {
	call := new(entity.Call)
	if err := store.DB.NewSelect().Model(call).Where("project_id = ? AND id = ?", projectID, callID).Scan(ctx); err != nil {
		return nil, missing(err)
	}
	return call, nil
}

func (store *Store) Calls(ctx context.Context, projectID string, filter CallFilter) ([]entity.Call, error) {
	if filter.Limit <= 0 || filter.Limit > 500 {
		filter.Limit = 100
	}
	query := store.DB.NewSelect().Model((*entity.Call)(nil)).Where("project_id = ?", projectID)
	if filter.State != "" {
		query = query.Where("state = ?", filter.State)
	}
	if filter.SessionID != "" {
		query = query.Where("session_id = ?", filter.SessionID)
	}
	if filter.AgentKeyID != "" {
		query = query.Where("agent_key_id = ?", filter.AgentKeyID)
	}
	if filter.Model != "" {
		query = query.Where("(public_model = ? OR upstream_model = ?)", filter.Model, filter.Model)
	}
	if filter.Minimum != "" {
		query = query.Where("(CASE max_severity WHEN 'high' THEN 3 WHEN 'medium' THEN 2 WHEN 'info' THEN 1 ELSE 0 END) >= ?", threat.SeverityRank(filter.Minimum))
	}
	if len(filter.Lanes) > 0 {
		query = query.Where("lane IN (?)", bun.In(filter.Lanes))
	} else if !filter.IncludeAuxiliary {
		query = query.Where("lane <> 'auxiliary'")
	}
	if len(filter.Operations) > 0 {
		query = query.Where("operation IN (?)", bun.In(filter.Operations))
	}
	if len(filter.Purposes) > 0 {
		query = query.Where("purpose IN (?)", bun.In(filter.Purposes))
	}
	if len(filter.Outcomes) > 0 {
		query = query.Where("outcome IN (?)", bun.In(filter.Outcomes))
	}
	if !filter.Before.IsZero() {
		if filter.BeforeID == "" {
			query = query.Where("created_at < ?", filter.Before)
		} else {
			query = query.Where("(created_at, id) < (?, ?)", filter.Before, filter.BeforeID)
		}
	}
	rows := []entity.Call{}
	if err := query.Order("created_at DESC", "id DESC").Limit(filter.Limit).Scan(ctx, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func (store *Store) CallByResponseID(ctx context.Context, agentKeyID, responseID string) (*entity.Call, error) {
	call := new(entity.Call)
	if err := store.DB.NewSelect().Model(call).Where("agent_key_id = ? AND response_id = ? AND response_deleted_at IS NULL", agentKeyID, responseID).Order("created_at DESC").Limit(1).Scan(ctx); err != nil {
		return nil, missing(err)
	}
	return call, nil
}

func (store *Store) CallByToolCall(ctx context.Context, projectID, agentKeyID, toolCallID string) (*entity.Call, error) {
	call := new(entity.Call)
	if err := store.DB.NewSelect().Model(call).Where("project_id = ? AND agent_key_id = ? AND jsonb_exists(tool_call_ids, ?)", projectID, agentKeyID, toolCallID).Order("created_at DESC").Limit(1).Scan(ctx); err != nil {
		return nil, missing(err)
	}
	return call, nil
}

func (store *Store) CallByConversationHash(ctx context.Context, agentKeyID, hash string) (*entity.Call, error) {
	call := new(entity.Call)
	if err := store.DB.NewSelect().Model(call).Where("agent_key_id = ? AND conversation_hash = ?", agentKeyID, hash).Order("created_at DESC").Limit(1).Scan(ctx); err != nil {
		return nil, missing(err)
	}
	return call, nil
}

func (store *Store) CallChain(ctx context.Context, callID string) ([]entity.Call, error) {
	rows := []entity.Call{}
	if err := store.DB.NewRaw(`WITH RECURSIVE chain AS (
			SELECT * FROM calls WHERE id = ?
			UNION ALL
			SELECT c.* FROM calls c JOIN chain p ON c.id = p.parent_call_id
		) SELECT * FROM chain ORDER BY created_at ASC`, callID).Scan(ctx, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func (store *Store) CallsOfTrajectory(ctx context.Context, projectID, trajectoryID string) ([]entity.Call, error) {
	rows := []entity.Call{}
	if err := store.DB.NewSelect().Model(&rows).
		Where("project_id = ? AND trajectory_id = ?", projectID, trajectoryID).
		Order("call_seq ASC", "created_at ASC").Scan(ctx); err != nil {
		return nil, err
	}
	return rows, nil
}

func (store *Store) DeleteResponse(ctx context.Context, agentKeyID, responseID string) error {
	call, err := store.CallByResponseID(ctx, agentKeyID, responseID)
	if err != nil {
		return err
	}
	_, err = store.Append(ctx, trajectory.Batch{
		TrajectoryID: call.TrajectoryID, ProjectID: call.ProjectID,
		Events: []trajectory.Draft{{
			Kind: trajectory.KindResponseDeleted, Boundary: trajectory.BoundaryControl,
			Actor: trajectory.ActorGateway, Principal: agentKeyID, CallID: call.ID,
			At: time.Now().UTC(), Payload: trajectory.ResponseDeleted{ResponseID: responseID},
		}},
	})
	return err
}

func (store *Store) EventsOfCalls(ctx context.Context, projectID string, callIDs []string) ([]trajectory.Event, error) {
	if len(callIDs) == 0 {
		return []trajectory.Event{}, nil
	}
	rows := []entity.TrajectoryEvent{}
	if err := store.DB.NewSelect().Model(&rows).Where("project_id = ? AND call_id IN (?)", projectID, bun.In(callIDs)).Order("seq ASC").Scan(ctx); err != nil {
		return nil, err
	}
	events := make([]trajectory.Event, 0, len(rows))
	for index := range rows {
		event, err := fromEntityEvent(&rows[index])
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, nil
}

func (store *Store) FindingsOfCalls(ctx context.Context, projectID string, callIDs []string) ([]entity.Finding, error) {
	if len(callIDs) == 0 {
		return []entity.Finding{}, nil
	}
	rows := []entity.Finding{}
	if err := store.DB.NewSelect().Model(&rows).Where("project_id = ? AND call_id IN (?)", projectID, bun.In(callIDs)).Order("created_at ASC").Scan(ctx); err != nil {
		return nil, err
	}
	return rows, nil
}

func (store *Store) HighRiskCalls(ctx context.Context, projectIDs []string, since time.Time, limit int) ([]entity.Call, error) {
	if len(projectIDs) == 0 {
		return []entity.Call{}, nil
	}
	if limit <= 0 {
		limit = 20
	}
	rows := []entity.Call{}
	if err := store.DB.NewSelect().Model(&rows).
		Where("project_id IN (?) AND created_at >= ? AND max_severity = 'high'", bun.In(projectIDs), since).
		Order("created_at DESC").Limit(limit).Scan(ctx); err != nil {
		return nil, err
	}
	return rows, nil
}

// InterruptRunning closes the trajectories and calls a previous process left running. It appends a
// terminal event for every open action and a trajectory.end event, so the interruption is part of
// the log and the projections rebuild from it.
func (store *Store) InterruptRunning(ctx context.Context) (int64, error) {
	var running int64
	if err := store.DB.NewRaw(`SELECT count(*) FROM calls WHERE state = 'running'`).Scan(ctx, &running); err != nil {
		return 0, err
	}
	rows := []struct {
		TrajectoryID string `bun:"trajectory_id"`
		ProjectID    string `bun:"project_id"`
	}{}
	if err := store.DB.NewRaw(`SELECT DISTINCT trajectory_id, project_id FROM calls WHERE state = 'running'`).Scan(ctx, &rows); err != nil {
		return 0, err
	}
	for _, row := range rows {
		if row.TrajectoryID == "" {
			continue
		}
		current, err := store.TrajectoryState(ctx, row.ProjectID, row.TrajectoryID)
		if err != nil {
			return 0, err
		}
		runningRows := []struct {
			ID string `bun:"id"`
		}{}
		if err := store.DB.NewRaw(`SELECT id FROM calls WHERE trajectory_id = ? AND state = 'running'`, row.TrajectoryID).Scan(ctx, &runningRows); err != nil {
			return 0, err
		}
		runningCalls := make(map[string]bool, len(runningRows))
		for _, running := range runningRows {
			runningCalls[running.ID] = true
		}
		ids := make([]string, 0, len(current.Actions))
		for id := range current.Actions {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		events := make([]trajectory.Draft, 0, len(ids)+1)
		for _, id := range ids {
			action := current.Actions[id]
			if !runningCalls[action.CallID] || action.Status == "executed" || action.Status == "blocked" {
				continue
			}
			if action.Type == trajectory.ActionModel {
				events = append(events, trajectory.Draft{
					Kind: trajectory.KindActionExecuted, Boundary: trajectory.BoundaryAction,
					Actor: trajectory.ActorGateway, CallID: action.CallID, ActionID: action.ID,
					At: time.Now().UTC(), Payload: trajectory.ActionExecuted{
						ActionID: action.ID, ActionType: trajectory.ActionModel, CallID: action.CallID,
						State: "interrupted", Outcome: classify.OutcomeCancelled, ErrorCode: "process_interrupted",
					},
				})
				continue
			}
			events = append(events, trajectory.Draft{
				Kind: trajectory.KindGateDecision, Boundary: trajectory.BoundaryAction,
				Actor: trajectory.ActorGateway, CallID: action.CallID, ActionID: action.ID,
				At: time.Now().UTC(), Payload: trajectory.GateDecision{
					DecisionID: trajectory.NewID("dec"), Gate: "action", Action: "block", Blocked: true,
					Terminal: true, Code: "process_interrupted", CallID: action.CallID, ActionID: action.ID,
					CallState: "interrupted", Outcome: string(classify.OutcomeCancelled), ErrorCode: "process_interrupted",
				},
			})
		}
		events = append(events, trajectory.Draft{
			Kind: trajectory.KindTrajectoryEnd, Boundary: trajectory.BoundaryRoot,
			Actor: trajectory.ActorGateway, At: time.Now().UTC(),
			Capture: trajectory.Capture{Recorder: "startup", Placement: "gateway"},
			Payload: trajectory.TrajectoryEnd{Outcome: "interrupted", Reason: "process_interrupted"},
		})
		if _, err := store.Append(ctx, trajectory.Batch{TrajectoryID: row.TrajectoryID, ProjectID: row.ProjectID, Events: events}); err != nil {
			if errors.Is(err, ErrTrajectoryNotOpen) {
				continue
			}
			return 0, err
		}
	}
	return running, nil
}
