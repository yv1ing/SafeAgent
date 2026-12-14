package repository

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/threat"
)

type CallFilter struct {
	State            string
	TaskID           string
	AgentInstanceID  string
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
	if filter.TaskID != "" {
		query = query.Where("task_id = ?", filter.TaskID)
	}
	if filter.AgentInstanceID != "" {
		query = query.Where("agent_instance_id = ?", filter.AgentInstanceID)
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

func (store *Store) OpenToolCallByToolCall(ctx context.Context, projectID, taskID, toolCallID string) (*entity.ToolCall, error) {
	if toolCallID == "" {
		return nil, ErrNotFound
	}
	var rows []entity.ToolCall
	if err := store.DB.NewSelect().Model(&rows).
		Where("project_id = ? AND task_id = ? AND tool_call_id = ?", projectID, taskID, toolCallID).
		Where("lifecycle IN ('proposed', 'authorized')").
		Limit(2).Scan(ctx); err != nil {
		return nil, err
	}
	switch len(rows) {
	case 0:
		return nil, ErrNotFound
	case 1:
		return &rows[0], nil
	default:
		return nil, ErrAmbiguousToolCall
	}
}

// HistoryCandidates retains competing owners. A repeated transcript or a
// recycled protocol id must not select the last writer by accident.
func (store *Store) HistoryCandidates(ctx context.Context, projectID, agentKeyID, prefix string, toolIDs []string, before time.Time, limit int) ([]entity.Call, error) {
	const selectCalls = `SELECT c.*,t.state AS task_state FROM model_calls c
        JOIN tasks t ON t.id=c.task_id AND t.project_id=c.project_id
        WHERE c.project_id=? AND c.agent_key_id=? AND c.created_at<? AND `
	const order = " ORDER BY c.created_at DESC,c.id LIMIT ?"
	var calls []entity.Call
	if prefix != "" {
		err := store.DB.NewRaw(selectCalls+"c.conversation_hash=?"+order, projectID, agentKeyID, before, prefix, limit).Scan(ctx, &calls)
		if err != nil || len(calls) > 0 {
			return calls, err
		}
	}
	if len(toolIDs) > 0 {
		err := store.DB.NewRaw(selectCalls+`c.id IN (SELECT model_call_id FROM tool_calls WHERE project_id=? AND tool_call_id IN (?))`+order, projectID, agentKeyID, before, projectID, bun.In(toolIDs), limit).Scan(ctx, &calls)
		return calls, err
	}
	return calls, nil
}

// RecentCalls returns the newest calls for one project and key. CandidateCalls uses it as the
// fallback window when a request shares no indexed content with an earlier call.
func (store *Store) RecentCalls(ctx context.Context, projectID, agentKeyID string, before time.Time, limit int) ([]entity.Call, error) {
	if limit <= 0 || limit > 256 {
		limit = 64
	}
	query := `SELECT c.*, COALESCE(t.state, '') AS task_state FROM model_calls c
		LEFT JOIN tasks t ON t.id = c.task_id
		WHERE c.project_id = ? AND c.agent_key_id = ?`
	args := []any{projectID, agentKeyID}
	if !before.IsZero() {
		query += ` AND c.created_at < ?`
		args = append(args, before)
	}
	query += ` ORDER BY c.created_at DESC LIMIT ?`
	args = append(args, limit)
	rows := []entity.Call{}
	if err := store.DB.NewRaw(query, args...).Scan(ctx, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func (store *Store) CallChain(ctx context.Context, callID string) ([]entity.Call, error) {
	rows := []entity.Call{}
	if err := store.DB.NewRaw(`WITH RECURSIVE chain AS (
			SELECT id,parent_call_id,project_id,agent_key_id,1 AS depth FROM model_calls WHERE id = ?
			UNION ALL
			SELECT c.id,c.parent_call_id,c.project_id,c.agent_key_id,p.depth+1
			FROM model_calls c JOIN chain p ON c.id = p.parent_call_id
			AND c.project_id=p.project_id AND c.agent_key_id=p.agent_key_id WHERE p.depth<200
		) SELECT c.* FROM chain JOIN model_calls c ON c.id=chain.id ORDER BY chain.depth DESC`, callID).Scan(ctx, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func (store *Store) CallsOfTask(ctx context.Context, projectID, taskID string) ([]entity.Call, error) {
	rows := []entity.Call{}
	if err := store.DB.NewSelect().Model(&rows).
		Where("project_id = ? AND task_id = ?", projectID, taskID).
		Order("created_at ASC", "id ASC").Scan(ctx); err != nil {
		return nil, err
	}
	return rows, nil
}

func (store *Store) DeleteResponse(ctx context.Context, agentKeyID, responseID string) error {
	call, err := store.CallByResponseID(ctx, agentKeyID, responseID)
	if err != nil {
		return err
	}
	_, err = store.Append(ctx, ledger.Batch{
		InstanceID: call.AgentInstanceID, ProjectID: call.ProjectID, TaskID: call.TaskID, TurnID: call.TurnID,
		Events: []ledger.Draft{{
			Kind: ledger.KindResponseDeleted, Boundary: ledger.BoundaryControl,
			Actor: ledger.ActorGateway, Principal: agentKeyID, CallID: call.ID,
			At: time.Now().UTC(), Payload: ledger.ResponseDeleted{ResponseID: responseID},
		}},
	})
	return err
}

func (store *Store) EventsOfCalls(ctx context.Context, projectID string, callIDs []string) ([]ledger.Event, error) {
	if len(callIDs) == 0 {
		return []ledger.Event{}, nil
	}
	rows := []entity.AgentEvent{}
	if err := store.DB.NewSelect().Model(&rows).Where("project_id = ? AND call_id IN (?)", projectID, bun.In(callIDs)).Order("occurred_at ASC", "seq ASC").Scan(ctx); err != nil {
		return nil, err
	}
	events := make([]ledger.Event, 0, len(rows))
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
		Order("created_at DESC").Limit(limit).Scan(ctx, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// InterruptRunning closes the instances and calls a previous process left running.
func (store *Store) InterruptRunning(ctx context.Context) (int64, error) {
	var running int64
	if err := store.DB.NewRaw(`SELECT count(*) FROM model_calls WHERE state = 'running'`).Scan(ctx, &running); err != nil {
		return 0, err
	}
	rows := []struct {
		InstanceID string `bun:"agent_instance_id"`
		TaskID     string `bun:"task_id"`
		TurnID     string `bun:"turn_id"`
		ProjectID  string `bun:"project_id"`
	}{}
	if err := store.DB.NewRaw(`SELECT DISTINCT agent_instance_id, task_id, turn_id, project_id FROM model_calls WHERE state = 'running'`).Scan(ctx, &rows); err != nil {
		return 0, err
	}
	for _, row := range rows {
		if row.InstanceID == "" {
			continue
		}
		current, err := store.InstanceState(ctx, row.ProjectID, row.InstanceID)
		if err != nil {
			return 0, err
		}
		runningRows := []struct {
			ID string `bun:"id"`
		}{}
		if err := store.DB.NewRaw(`SELECT id FROM model_calls WHERE agent_instance_id = ? AND state = 'running'`, row.InstanceID).Scan(ctx, &runningRows); err != nil {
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
		events := make([]ledger.Draft, 0, len(ids)+1)
		for _, id := range ids {
			action := current.Actions[id]
			if !runningCalls[action.CallID] || action.Status == "executed" || action.Status == "blocked" {
				continue
			}
			if action.Type == ledger.ActionModel {
				events = append(events, ledger.Draft{
					Kind: ledger.KindModelCallExecuted, Boundary: ledger.BoundaryAction,
					Actor: ledger.ActorGateway, CallID: action.CallID, ActionID: action.ID,
					At: time.Now().UTC(), Payload: ledger.ActionExecuted{
						ActionID: action.ID, ActionType: ledger.ActionModel, CallID: action.CallID,
						State: "interrupted", Outcome: classify.OutcomeCancelled, ErrorCode: "process_interrupted",
					},
				})
				continue
			}
			events = append(events, ledger.Draft{
				Kind: ledger.KindGateDecision, Boundary: ledger.BoundaryAction,
				Actor: ledger.ActorGateway, CallID: action.CallID, ActionID: action.ID,
				At: time.Now().UTC(), Payload: ledger.GateDecision{
					DecisionID: ledger.NewID("dec"), Gate: "action", Action: "block", ActionKind: "tool_call",
					Blocked: true, Terminal: true, Code: "process_interrupted", CallID: action.CallID, ActionID: action.ID,
					CallState: "interrupted", Outcome: string(classify.OutcomeCancelled), ErrorCode: "process_interrupted",
				},
			})
		}
		events = append(events, ledger.Draft{
			Kind: ledger.KindInstanceEnded, Boundary: ledger.BoundaryRoot,
			Actor: ledger.ActorGateway, At: time.Now().UTC(),
			Capture: ledger.Capture{Recorder: "startup", Placement: "gateway"},
			Payload: ledger.InstanceEnded{Outcome: "interrupted"},
		})
		if _, err := store.Append(ctx, ledger.Batch{InstanceID: row.InstanceID, ProjectID: row.ProjectID, TaskID: row.TaskID, TurnID: row.TurnID, Events: events}); err != nil {
			if errors.Is(err, ErrInstanceNotOpen) {
				continue
			}
			return 0, err
		}
	}
	return running, nil
}

func (store *Store) ToolCallByToolCall(ctx context.Context, projectID, taskID, toolCallID string) (*entity.ToolCall, error) {
	if toolCallID == "" {
		return nil, ErrNotFound
	}
	row := new(entity.ToolCall)
	if err := store.DB.NewSelect().Model(row).
		Where("project_id = ? AND task_id = ? AND tool_call_id = ?", projectID, taskID, toolCallID).
		Order("created_at DESC").Limit(1).Scan(ctx); err != nil {
		return nil, missing(err)
	}
	return row, nil
}

// FailCall marks one call as unauditable after the ledger refused its events. This is the single
// direct write to a projection that the ledger is supposed to own; it is only reachable when the
// ledger is unavailable, and its purpose is to stop a call from looking alive forever. The row says
// explicitly that the audit trail is missing, so a reader never mistakes it for a completed call.
func (store *Store) FailCall(ctx context.Context, callID, code string) error {
	if callID == "" {
		return nil
	}
	now := time.Now().UTC()
	_, err := store.DB.NewUpdate().Model((*entity.Call)(nil)).
		Where("id = ? AND state = 'running'", callID).
		Set("state = 'failed'").Set("outcome = ?", classify.OutcomeInternalError).
		Set("error_code = ?", code).Set("updated_at = ?", now).Set("terminated_at = ?", now).
		Exec(ctx)
	return err
}

// ReconcileRunningCalls closes calls that a previous process left in the running state long enough
// that no in-flight request can still own them. Startup already interrupts every running call; this
// catches the ones a crash left behind while the lease was still held by a drained process.
func (store *Store) ReconcileRunningCalls(ctx context.Context, olderThan time.Time) (int64, error) {
	result, err := store.DB.NewUpdate().Model((*entity.Call)(nil)).
		Where("state = 'running' AND created_at < ?", olderThan).
		Set("state = 'interrupted'").Set("outcome = 'cancelled'").
		Set("error_code = 'process_restarted'").Set("updated_at = ?", time.Now().UTC()).
		Set("terminated_at = ?", time.Now().UTC()).
		Exec(ctx)
	if err != nil {
		return 0, err
	}
	affected, err := result.RowsAffected()
	return affected, err
}

// PriorToolResults uses the same key boundary as the online lineage resolver.
// Never substitute a newer row when several sources share the same value.
func (store *Store) PriorToolResults(ctx context.Context, projectID, agentKeyID, callID string, keys []string, before time.Time, limit int) ([]ledger.ResultMatch, error) {
	var matches []ledger.ResultMatch
	err := store.DB.NewRaw(`SELECT r.task_id,r.matched_tool_call_id AS action_id,r.id AS event_id,r.result_content AS content_id
		FROM tool_results r JOIN tasks t ON t.project_id=r.project_id AND t.id=r.task_id
		WHERE r.project_id=? AND t.agent_key_id=? AND r.status='matched' AND (r.created_at < ? OR r.model_call_id=?)
		AND r.result_content<>'' AND r.value_keys && ?::text[]
		ORDER BY r.created_at DESC,r.id LIMIT ?`, projectID, agentKeyID, before, callID, pgdialect.Array(keys), limit).Scan(ctx, &matches)
	return matches, err
}
