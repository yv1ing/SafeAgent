package repository

import (
	"context"
	"encoding/json"
	"time"

	"github.com/uptrace/bun"
	"github.com/yv1ing/SafeAgent/internal/lineage"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

// Assignment is the task, turn, definition and agent instance a call belongs to.
type Assignment struct {
	Task       entity.Task
	Turn       entity.Turn
	Definition entity.AgentDefinition
	Instance   entity.AgentInstance
	Resolution lineage.Resolution
}

// EnsureAssignment materialises a lineage resolution. Existing ids are loaded; empty ids create the
// node. One transaction keeps a call from being attached to half a task.
func (store *Store) EnsureAssignment(ctx context.Context, projectID, agentKeyID string, resolution lineage.Resolution, definition entity.AgentDefinition, goal string) (*Assignment, error) {
	now := time.Now().UTC()
	var result Assignment
	err := store.DB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		storedDefinition, err := ensureDefinition(ctx, tx, projectID, definition, now)
		if err != nil {
			return err
		}
		definition = *storedDefinition
		if resolution.TaskID != "" {
			var taskState string
			if err := tx.NewRaw(`SELECT state FROM tasks WHERE id = ? AND project_id = ?`, resolution.TaskID, projectID).Scan(ctx, &taskState); err != nil {
				return err
			}
			if taskState != "open" {
				// A continuation cannot append to a closed task. Keep the parent call as lineage
				// evidence, but start a fresh task so the authority chain stays writable.
				resolution.TaskID, resolution.TurnID, resolution.InstanceID = "", "", ""
				resolution.ParentInstanceID, resolution.Delegation, resolution.DelegationToolCallID = "", false, ""
				resolution.NewTask, resolution.NewTurn, resolution.NewInstance = true, true, true
			}
		}
		task, err := ensureTask(ctx, tx, projectID, agentKeyID, resolution, goal, now)
		if err != nil {
			return err
		}
		resolution.TaskID = task.ID
		turn, createdTurn, err := ensureTurn(ctx, tx, task, resolution, goal, now)
		if err != nil {
			return err
		}
		resolution.TurnID = turn.ID
		if createdTurn {
			resolution.NewTurn = true
		}
		instance, createdInstance, err := ensureInstance(ctx, tx, task, turn, &definition, resolution, now)
		if err != nil {
			return err
		}
		resolution.InstanceID = instance.ID
		if createdInstance {
			resolution.NewInstance = true
		}
		if turn.InstanceID == "" {
			turn.InstanceID = instance.ID
			if _, err := tx.NewUpdate().Model(turn).WherePK().Set("instance_id = ?", turn.InstanceID).Exec(ctx); err != nil {
				return err
			}
		}
		if resolution.CallID != "" {
			if err := insertAssignment(ctx, tx, projectID, agentKeyID, resolution, task.ID, turn.ID, instance.ID, now); err != nil {
				return err
			}
		}
		result = Assignment{Task: *task, Turn: *turn, Definition: definition, Instance: *instance, Resolution: resolution}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

type assignmentReasonJSON struct {
	Code   string  `json:"code"`
	Detail string  `json:"detail"`
	Weight float64 `json:"weight"`
}

type assignmentCandidateJSON struct {
	CallID     string                 `json:"call_id"`
	TaskID     string                 `json:"task_id,omitempty"`
	InstanceID string                 `json:"agent_instance_id,omitempty"`
	Score      float64                `json:"score"`
	Lead       float64                `json:"lead"`
	Delegation bool                   `json:"delegation"`
	Reasons    []assignmentReasonJSON `json:"reasons,omitempty"`
}

func assignmentJSON(resolution lineage.Resolution) ([]byte, []byte) {
	reasons := make([]assignmentReasonJSON, 0, len(resolution.Reasons))
	for _, reason := range resolution.Reasons {
		reasons = append(reasons, assignmentReasonJSON{Code: reason.Code, Detail: reason.Detail, Weight: reason.Weight})
	}
	candidates := make([]assignmentCandidateJSON, 0, len(resolution.Candidates))
	for _, candidate := range resolution.Candidates {
		item := assignmentCandidateJSON{
			CallID: candidate.Record.CallID, TaskID: candidate.Record.TaskID,
			InstanceID: candidate.Record.InstanceID, Score: candidate.Score,
			Lead: candidate.Lead, Delegation: candidate.Delegation,
		}
		for _, reason := range candidate.Reasons {
			item.Reasons = append(item.Reasons, assignmentReasonJSON{Code: reason.Code, Detail: reason.Detail, Weight: reason.Weight})
		}
		candidates = append(candidates, item)
	}
	reasonPayload, _ := json.Marshal(reasons)
	candidatePayload, _ := json.Marshal(candidates)
	return candidatePayload, reasonPayload
}

func insertAssignment(ctx context.Context, tx bun.Tx, projectID, agentKeyID string, resolution lineage.Resolution, taskID, turnID, instanceID string, now time.Time) error {
	candidates, reasons := assignmentJSON(resolution)
	origin := string(resolution.Origin)
	if origin == "" {
		origin = string(lineage.OriginNone)
	}
	parentSource := ""
	if resolution.ParentCallID != "" {
		parentSource = "lineage"
		for _, reason := range resolution.Reasons {
			if reason.Code == "exact_previous_response" {
				parentSource = "provider"
				break
			}
		}
	}
	row := &entity.LineageAssignment{
		ID: lineage.NewID("las"), ProjectID: projectID, AgentKeyID: agentKeyID, CallID: resolution.CallID,
		TaskID: taskID, TurnID: turnID, AgentInstanceID: instanceID,
		ParentInstanceID: resolution.ParentInstanceID, ParentCallID: resolution.ParentCallID, ParentSource: parentSource,
		Origin: origin, Score: resolution.Score, Unresolved: resolution.Unresolved,
		Delegation: resolution.Delegation, DurationMicros: resolution.DurationMicros,
		Candidates: candidates, Reasons: reasons,
		RuleVersion: resolution.RuleVersion, CreatedAt: now,
	}
	_, err := tx.NewInsert().Model(row).Exec(ctx)
	return err
}

// AssignmentsOfCalls returns the recorded online basis for the given calls.
func (store *Store) AssignmentsOfCalls(ctx context.Context, projectID string, callIDs []string) ([]entity.LineageAssignment, error) {
	if len(callIDs) == 0 {
		return []entity.LineageAssignment{}, nil
	}
	rows := []entity.LineageAssignment{}
	if err := store.DB.NewSelect().Model(&rows).
		Where("project_id = ? AND call_id IN (?)", projectID, bun.In(callIDs)).
		Order("created_at ASC", "id ASC").Scan(ctx); err != nil {
		return nil, err
	}
	return rows, nil
}

func ensureTask(ctx context.Context, tx bun.Tx, projectID, agentKeyID string, resolution lineage.Resolution, goal string, now time.Time) (*entity.Task, error) {
	if resolution.TaskID != "" {
		task := new(entity.Task)
		if err := tx.NewSelect().Model(task).Where("id = ? AND project_id = ?", resolution.TaskID, projectID).For("UPDATE").Scan(ctx); err != nil {
			return nil, missing(err)
		}
		return task, nil
	}
	kind := "main"
	if resolution.Auxiliary {
		kind = "auxiliary"
	}
	project := struct {
		CoverageThreshold float64 `bun:"coverage_threshold"`
	}{}
	if err := tx.NewRaw(`SELECT coverage_threshold FROM projects WHERE id = ?`, projectID).Scan(ctx, &project); err != nil {
		return nil, err
	}
	threshold := project.CoverageThreshold
	if threshold <= 0 {
		threshold = 0.9
	}
	task := &entity.Task{
		ID: lineage.NewID("tsk"), ProjectID: projectID, AgentKeyID: agentKeyID, Kind: kind,
		State: "open", Unresolved: resolution.Unresolved, Goal: goal,
		Verdict: "unknown", Coverage: 1, CoverageThreshold: threshold,
		FirstEventAt: now, LastEventAt: now, CreatedAt: now,
	}
	if _, err := tx.NewInsert().Model(task).Exec(ctx); err != nil {
		return nil, err
	}
	return task, nil
}

func ensureDefinition(ctx context.Context, db bun.IDB, projectID string, definition entity.AgentDefinition, now time.Time) (*entity.AgentDefinition, error) {
	row := entity.AgentDefinition{
		ID: lineage.NewID("agd"), ProjectID: projectID, Fingerprint: definition.Fingerprint,
		ClientFamily: definition.ClientFamily, Stable: definition.Stable,
		FirstSeenAt: now, LastSeenAt: now,
	}
	if err := db.NewRaw(`INSERT INTO agent_definitions
		(id, project_id, fingerprint, client_family, stable, first_seen_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (project_id, fingerprint) DO UPDATE
		SET last_seen_at = EXCLUDED.last_seen_at,
			stable = agent_definitions.stable AND EXCLUDED.stable
		RETURNING *`,
		row.ID, row.ProjectID, row.Fingerprint, row.ClientFamily,
		row.Stable, row.FirstSeenAt, row.LastSeenAt).Scan(ctx, &row); err != nil {
		return nil, err
	}
	return &row, nil
}

func ensureTurn(ctx context.Context, tx bun.Tx, task *entity.Task, resolution lineage.Resolution, goal string, now time.Time) (*entity.Turn, bool, error) {
	if resolution.TurnID != "" {
		turn := new(entity.Turn)
		if err := tx.NewSelect().Model(turn).Where("id = ? AND task_id = ?", resolution.TurnID, task.ID).For("UPDATE").Scan(ctx); err != nil {
			return nil, false, missing(err)
		}
		if resolution.Duplicate {
			turn.DuplicateCount++
			if _, err := tx.NewUpdate().Model(turn).Set("duplicate_count = ?", turn.DuplicateCount).WherePK().Exec(ctx); err != nil {
				return nil, false, err
			}
		}
		return turn, false, nil
	}
	if _, err := tx.NewRaw(`SELECT id FROM tasks WHERE id = ? FOR UPDATE`, task.ID).Exec(ctx); err != nil {
		return nil, false, err
	}
	var ordinal int64
	if err := tx.NewRaw(`SELECT COALESCE(max(ordinal), 0) + 1 FROM turns WHERE task_id = ?`, task.ID).Scan(ctx, &ordinal); err != nil {
		return nil, false, err
	}
	turn := &entity.Turn{
		ID: lineage.NewID("trn"), TaskID: task.ID, ProjectID: task.ProjectID,
		Ordinal: ordinal, State: "open", Goal: goal, StartedAt: now,
	}
	if _, err := tx.NewInsert().Model(turn).Exec(ctx); err != nil {
		return nil, false, err
	}
	return turn, true, nil
}

func ensureInstance(ctx context.Context, tx bun.Tx, task *entity.Task, turn *entity.Turn, definition *entity.AgentDefinition, resolution lineage.Resolution, now time.Time) (*entity.AgentInstance, bool, error) {
	var previous *entity.AgentInstance
	if resolution.InstanceID != "" {
		instance := new(entity.AgentInstance)
		if err := tx.NewSelect().Model(instance).Where("id = ? AND task_id = ?", resolution.InstanceID, task.ID).For("UPDATE").Scan(ctx); err != nil {
			return nil, false, missing(err)
		}
		if instance.State == "open" {
			if _, err := tx.NewRaw(`UPDATE agent_instances SET last_event_at = ? WHERE id = ?`, now, instance.ID).Exec(ctx); err != nil {
				return nil, false, err
			}
			instance.LastEventAt = now
			return instance, false, nil
		}
		previous = instance
	}
	kind := string(lineage.InstanceKindMain)
	parentInstanceID, delegationCallID := resolution.ParentInstanceID, ""
	if resolution.Delegation {
		kind = string(lineage.InstanceKindSubagent)
		delegationCallID = resolution.ParentCallID
		if resolution.DelegationToolCallID != "" {
			delegationCallID = resolution.DelegationToolCallID
		}
	} else if previous != nil && previous.Kind != "" {
		// A closed instance that continues is the same kind of agent, not a new main agent. This
		// keeps a resumed subagent a subagent after an idle close.
		kind = previous.Kind
		if previous.Kind != string(lineage.InstanceKindMain) {
			parentInstanceID, delegationCallID = previous.ParentInstanceID, previous.DelegationCallID
		}
	} else if task.Kind == "auxiliary" {
		kind = string(lineage.InstanceKindAuxiliary)
	}
	origin := string(resolution.Origin)
	if origin == "" {
		origin = string(lineage.OriginNone)
	}
	instance := &entity.AgentInstance{
		ID: lineage.NewID("agi"), ProjectID: task.ProjectID, TaskID: task.ID, TurnID: turn.ID,
		DefinitionID: definition.ID, ParentInstanceID: parentInstanceID,
		DelegationCallID: delegationCallID, Kind: kind, Origin: origin, State: "open",
		Coverage: 1, Verdict: "unknown", FirstEventAt: now, LastEventAt: now, CreatedAt: now,
	}
	if _, err := tx.NewInsert().Model(instance).Exec(ctx); err != nil {
		return nil, false, err
	}
	if task.RootInstanceID == "" {
		task.RootInstanceID = instance.ID
		if _, err := tx.NewUpdate().Model(task).WherePK().Set("root_instance_id = ?", task.RootInstanceID).Exec(ctx); err != nil {
			return nil, false, err
		}
	}
	if turn.InstanceID == "" {
		turn.InstanceID = instance.ID
		if _, err := tx.NewUpdate().Model(turn).WherePK().Set("instance_id = ?", turn.InstanceID).Exec(ctx); err != nil {
			return nil, false, err
		}
	}
	return instance, true, nil
}
