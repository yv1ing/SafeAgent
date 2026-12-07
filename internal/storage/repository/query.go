package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/uptrace/bun"
	"github.com/yv1ing/SafeAgent/internal/evidence"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/platform/secure"
	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/projection"
	"github.com/yv1ing/SafeAgent/internal/threat"
)

type TaskFilter struct {
	State       string
	Unresolved  bool
	AgentKeyID  string
	Kind        string
	MinSeverity string
	Before      time.Time
	BeforeID    string
	Limit       int
}

func (store *Store) Task(ctx context.Context, projectID, taskID string) (*entity.Task, error) {
	task := new(entity.Task)
	if err := store.DB.NewSelect().Model(task).Where("id = ? AND project_id = ?", taskID, projectID).Scan(ctx); err != nil {
		return nil, missing(err)
	}
	return task, nil
}

func (store *Store) Tasks(ctx context.Context, projectID string, filter TaskFilter) ([]entity.Task, error) {
	if filter.Limit <= 0 || filter.Limit > 200 {
		filter.Limit = 50
	}
	query := store.DB.NewSelect().Model((*entity.Task)(nil)).Where("project_id = ?", projectID)
	if filter.State != "" {
		query = query.Where("state = ?", filter.State)
	}
	if filter.Unresolved {
		query = query.Where("unresolved")
	}
	if filter.Kind != "" {
		query = query.Where("kind = ?", filter.Kind)
	}
	if filter.AgentKeyID != "" {
		query = query.Where("agent_key_id = ?", filter.AgentKeyID)
	}
	if filter.MinSeverity != "" {
		query = query.Where("(CASE max_severity WHEN 'high' THEN 3 WHEN 'medium' THEN 2 WHEN 'info' THEN 1 ELSE 0 END) >= ?", threat.SeverityRank(filter.MinSeverity))
	}
	if !filter.Before.IsZero() {
		if filter.BeforeID == "" {
			query = query.Where("last_event_at < ?", filter.Before)
		} else {
			query = query.Where("(last_event_at, id) < (?, ?)", filter.Before, filter.BeforeID)
		}
	}
	rows := []entity.Task{}
	if err := query.Order("last_event_at DESC", "id DESC").Limit(filter.Limit).Scan(ctx, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func (store *Store) TurnsOfTask(ctx context.Context, projectID, taskID string) ([]entity.Turn, error) {
	rows := []entity.Turn{}
	if err := store.DB.NewSelect().Model(&rows).
		Where("project_id = ? AND task_id = ?", projectID, taskID).
		Order("ordinal ASC", "started_at ASC").Scan(ctx); err != nil {
		return nil, err
	}
	return rows, nil
}

func (store *Store) InstancesOfTask(ctx context.Context, projectID, taskID string) ([]entity.AgentInstance, error) {
	return instancesOfTask(ctx, store.DB, projectID, taskID)
}

func instancesOfTask(ctx context.Context, db bun.IDB, projectID, taskID string) ([]entity.AgentInstance, error) {
	rows := []entity.AgentInstance{}
	if err := db.NewSelect().Model(&rows).
		Where("project_id = ? AND task_id = ?", projectID, taskID).
		Order("first_event_at ASC", "id ASC").Scan(ctx); err != nil {
		return nil, err
	}
	return rows, nil
}

func (store *Store) AgentInstances(ctx context.Context, projectID string, definitionID string, limit int) ([]entity.AgentInstance, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	query := store.DB.NewSelect().Model((*entity.AgentInstance)(nil)).Where("project_id = ?", projectID)
	if definitionID != "" {
		query = query.Where("definition_id = ?", definitionID)
	}
	rows := []entity.AgentInstance{}
	if err := query.Order("last_event_at DESC", "id DESC").Limit(limit).Scan(ctx, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func (store *Store) AgentDefinitions(ctx context.Context, projectID string, limit int) ([]entity.AgentDefinition, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows := []entity.AgentDefinition{}
	if err := store.DB.NewSelect().Model(&rows).Where("project_id = ?", projectID).
		Order("last_seen_at DESC", "id DESC").Limit(limit).Scan(ctx); err != nil {
		return nil, err
	}
	return rows, nil
}

func (store *Store) InstanceEvents(ctx context.Context, projectID, instanceID string) ([]ledger.Event, error) {
	return instanceEvents(ctx, store.DB, projectID, instanceID)
}

func instanceEvents(ctx context.Context, db bun.IDB, projectID, instanceID string) ([]ledger.Event, error) {
	rows := []entity.AgentEvent{}
	if err := db.NewSelect().Model(&rows).
		Where("instance_id = ? AND project_id = ?", instanceID, projectID).
		Order("seq ASC").Scan(ctx); err != nil {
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

func (store *Store) TaskEvents(ctx context.Context, projectID, taskID string) ([]ledger.Event, error) {
	rows := []entity.AgentEvent{}
	if err := store.DB.NewSelect().Model(&rows).
		Where("project_id = ? AND task_id = ?", projectID, taskID).
		Order("occurred_at ASC", "instance_id ASC", "seq ASC").Scan(ctx); err != nil {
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

func (store *Store) InstanceState(ctx context.Context, projectID, instanceID string) (*state.State, error) {
	return store.instanceState(ctx, store.DB, projectID, instanceID)
}

func (store *Store) instanceState(ctx context.Context, db bun.IDB, projectID, instanceID string) (*state.State, error) {
	row := new(entity.InstanceStateRow)
	if err := db.NewSelect().Model(row).Where("instance_id = ? AND project_id = ?", instanceID, projectID).Scan(ctx); err != nil {
		return nil, missing(err)
	}
	current := state.New(instanceID, row.TaskID, projectID)
	if err := json.Unmarshal(row.State, current); err != nil {
		return nil, err
	}
	if err := verifyStoredState(row, current); err != nil {
		return nil, err
	}
	return current, nil
}

func (store *Store) SegmentsOfTask(ctx context.Context, projectID, taskID string) ([]entity.Segment, error) {
	rows := []entity.Segment{}
	if err := store.DB.NewSelect().Model(&rows).Where("project_id = ? AND task_id = ?", projectID, taskID).
		Order("created_at ASC", "id ASC").Scan(ctx); err != nil {
		return nil, err
	}
	return rows, nil
}

func (store *Store) Segment(ctx context.Context, projectID, segmentID string) (*entity.Segment, []byte, error) {
	row := new(entity.Segment)
	if err := store.DB.NewSelect().Model(row).Where("project_id = ? AND id = ?", projectID, segmentID).Scan(ctx); err != nil {
		return nil, nil, missing(err)
	}
	content, _, err := store.SegmentContent(ctx, projectID, segmentID)
	if err != nil {
		return nil, nil, err
	}
	return row, content, nil
}

func (store *Store) SegmentContent(ctx context.Context, projectID, segmentID string) ([]byte, string, error) {
	return store.segmentContent(ctx, store.DB, projectID, segmentID)
}

func (store *Store) segmentContent(ctx context.Context, db bun.IDB, projectID, segmentID string) ([]byte, string, error) {
	row := new(entity.Segment)
	if err := db.NewSelect().Model(row).Where("project_id = ? AND id = ?", projectID, segmentID).Scan(ctx); err != nil {
		return nil, "", missing(err)
	}
	blob := new(entity.Blob)
	if err := db.NewSelect().Model(blob).Where("hash = ?", row.BytesRef).Scan(ctx); err != nil {
		return nil, "", missing(err)
	}
	content := blob.Bytes
	if blob.Encrypted {
		plain, err := secure.Open(store.Secret, string(blob.Bytes))
		if err != nil {
			return nil, "", err
		}
		content = plain
	}
	return content, row.MediaType, nil
}

// SegmentContents decrypts the requested project segments in one query. Missing or unreadable
// segments are absent from the map; callers decide whether that is a gap or a failure.
func (store *Store) SegmentContents(ctx context.Context, projectID string, segmentIDs []string) (map[string][]byte, error) {
	contents := make(map[string][]byte, len(segmentIDs))
	if len(segmentIDs) == 0 {
		return contents, nil
	}
	rows := []struct {
		ID        string `bun:"id"`
		Bytes     []byte `bun:"bytes"`
		Encrypted bool   `bun:"encrypted"`
	}{}
	if err := store.DB.NewRaw(`SELECT s.id, b.bytes, b.encrypted
		FROM segments s JOIN blobs b ON b.hash = s.bytes_ref
		WHERE s.project_id = ? AND s.id IN (?)`, projectID, bun.In(segmentIDs)).Scan(ctx, &rows); err != nil {
		return nil, err
	}
	for _, row := range rows {
		content := row.Bytes
		if row.Encrypted {
			plain, err := secure.Open(store.Secret, string(row.Bytes))
			if err != nil {
				return nil, err
			}
			content = plain
		}
		contents[row.ID] = content
	}
	return contents, nil
}

func (store *Store) LineageEdgesOfTask(ctx context.Context, projectID, taskID string) ([]ledger.Edge, error) {
	return store.lineageEdgesOfTask(ctx, store.DB, projectID, taskID)
}

func (store *Store) lineageEdgesOfTask(ctx context.Context, db bun.IDB, projectID, taskID string) ([]ledger.Edge, error) {
	rows := []entity.Edge{}
	if err := db.NewSelect().Model(&rows).Where("project_id = ? AND task_id = ?", projectID, taskID).
		Order("created_at ASC", "relation ASC").Scan(ctx); err != nil {
		return nil, err
	}
	edges := make([]ledger.Edge, 0, len(rows))
	for _, row := range rows {
		edges = append(edges, ledger.Edge{
			ProjectID: row.ProjectID, TaskID: row.TaskID, From: row.From, To: row.To,
			Relation: row.Relation, Origin: row.Origin, EventID: row.EventID,
			Confidence: row.Confidence, RuleVersion: row.RuleVersion, CreatedAt: row.CreatedAt,
		})
	}
	return edges, nil
}

func (store *Store) FindingsOfTask(ctx context.Context, projectID, taskID string) ([]entity.Finding, error) {
	rows := []entity.Finding{}
	if err := store.DB.NewSelect().Model(&rows).Where("project_id = ? AND task_id = ?", projectID, taskID).
		Order("created_at ASC").Scan(ctx); err != nil {
		return nil, err
	}
	return rows, nil
}

func (store *Store) ToolCallsOfTask(ctx context.Context, projectID, taskID string) ([]entity.ToolCall, error) {
	rows := []entity.ToolCall{}
	if err := store.DB.NewSelect().Model(&rows).Where("project_id = ? AND task_id = ?", projectID, taskID).
		Order("created_at ASC", "id ASC").Scan(ctx); err != nil {
		return nil, err
	}
	return rows, nil
}

func (store *Store) ToolResultsOfTask(ctx context.Context, projectID, taskID string) ([]entity.ToolResult, error) {
	rows := []entity.ToolResult{}
	if err := store.DB.NewSelect().Model(&rows).Where("project_id = ? AND task_id = ?", projectID, taskID).
		Order("created_at ASC", "id ASC").Scan(ctx); err != nil {
		return nil, err
	}
	return rows, nil
}

func (store *Store) DecisionsOfTask(ctx context.Context, projectID, taskID string) ([]entity.Decision, error) {
	rows := []entity.Decision{}
	if err := store.DB.NewSelect().Model(&rows).Where("project_id = ? AND task_id = ?", projectID, taskID).
		Order("created_at ASC", "id ASC").Scan(ctx); err != nil {
		return nil, err
	}
	return rows, nil
}

func (store *Store) ApprovalsOfTask(ctx context.Context, projectID, taskID string) ([]entity.Approval, error) {
	rows := []entity.Approval{}
	if err := store.DB.NewSelect().Model(&rows).Where("project_id = ? AND task_id = ?", projectID, taskID).
		Order("created_at ASC", "id ASC").Scan(ctx); err != nil {
		return nil, err
	}
	return rows, nil
}

func (store *Store) CheckpointsOfInstance(ctx context.Context, instanceID string) ([]entity.Checkpoint, error) {
	return checkpointsOfInstance(ctx, store.DB, instanceID)
}

func checkpointsOfInstance(ctx context.Context, db bun.IDB, instanceID string) ([]entity.Checkpoint, error) {
	rows := []entity.Checkpoint{}
	if err := db.NewSelect().Model(&rows).Where("instance_id = ?", instanceID).Order("to_seq ASC").Scan(ctx); err != nil {
		return nil, err
	}
	return rows, nil
}

func (store *Store) VerifyInstance(ctx context.Context, projectID, instanceID string) (ledger.ChainReport, error) {
	var report ledger.ChainReport
	err := store.DB.RunInTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, func(ctx context.Context, tx bun.Tx) error {
		var verifyErr error
		report, verifyErr = store.verifyInstance(ctx, tx, projectID, instanceID)
		return verifyErr
	})
	return report, err
}

func (store *Store) verifyInstance(ctx context.Context, db bun.IDB, projectID, instanceID string) (ledger.ChainReport, error) {
	instance := new(entity.AgentInstance)
	if err := db.NewSelect().Model(instance).Where("id = ? AND project_id = ?", instanceID, projectID).Scan(ctx); err != nil {
		return ledger.ChainReport{Status: ledger.StatusUnavailable, Error: "instance_unavailable"}, missing(err)
	}
	events, err := instanceEvents(ctx, db, projectID, instanceID)
	if err != nil {
		return ledger.ChainReport{Status: ledger.StatusUnavailable, Error: "events_unavailable"}, err
	}
	if len(events) == 0 {
		return ledger.ChainReport{Status: ledger.StatusIncomplete, Error: "events_missing"}, nil
	}
	if events[0].Seq != 1 {
		return ledger.ChainReport{Status: ledger.StatusIncomplete, Events: int64(len(events)), Error: "pruned_range"}, nil
	}
	checkpoints, err := checkpointsOfInstance(ctx, db, instanceID)
	if err != nil {
		return ledger.ChainReport{Status: ledger.StatusUnavailable, Events: int64(len(events)), Error: "checkpoints_unavailable"}, err
	}
	if len(checkpoints) == 0 {
		return ledger.ChainReport{Status: ledger.StatusIncomplete, Events: int64(len(events)), Error: "checkpoint_missing"}, nil
	}
	verification := evidence.VerifyCheckpoints(events, evidenceCheckpoints(checkpoints), store.Secret)
	if !verification.Valid {
		return ledger.ChainReport{Status: ledger.StatusBroken, Events: int64(len(events)), Error: verification.Failures[0]}, nil
	}
	report := ledger.ChainReport{Status: ledger.StatusVerified, Events: int64(len(events)), Head: events[len(events)-1].Hash}
	if instance.State == "open" {
		report.Status = ledger.StatusInProgress
	}
	return report, nil
}

func evidenceCheckpoints(checkpoints []entity.Checkpoint) []evidence.Checkpoint {
	converted := make([]evidence.Checkpoint, 0, len(checkpoints))
	for _, checkpoint := range checkpoints {
		converted = append(converted, evidence.Checkpoint{
			ID: checkpoint.ID, InstanceID: checkpoint.InstanceID, FromSeq: checkpoint.FromSeq,
			ToSeq: checkpoint.ToSeq, MerkleRoot: checkpoint.MerkleRoot, Signature: checkpoint.Signature,
			PrevHash: checkpoint.PrevHash, CreatedAt: checkpoint.CreatedAt,
		})
	}
	return converted
}

func (store *Store) RebuildTask(ctx context.Context, projectID, taskID string) error {
	return store.DB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		task := new(entity.Task)
		if err := tx.NewSelect().Model(task).Where("id = ? AND project_id = ?", taskID, projectID).For("UPDATE").Scan(ctx); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrTaskNotFound
			}
			return err
		}
		instances := []entity.AgentInstance{}
		if err := tx.NewSelect().Model(&instances).Where("project_id = ? AND task_id = ?", projectID, taskID).
			Order("created_at ASC", "id ASC").Scan(ctx); err != nil {
			return err
		}
		if _, err := tx.NewDelete().Model((*entity.Finding)(nil)).Where("project_id = ? AND task_id = ?", projectID, taskID).Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.NewDelete().Model((*entity.Edge)(nil)).Where("project_id = ? AND task_id = ?", projectID, taskID).Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.NewRaw(`DELETE FROM model_attempts WHERE call_id IN (
			SELECT id FROM model_calls WHERE project_id = ? AND task_id = ?)`, projectID, taskID).Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.NewDelete().Model((*entity.Call)(nil)).Where("project_id = ? AND task_id = ?", projectID, taskID).Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.NewDelete().Model((*entity.ToolCall)(nil)).Where("project_id = ? AND task_id = ?", projectID, taskID).Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.NewDelete().Model((*entity.ToolResult)(nil)).Where("project_id = ? AND task_id = ?", projectID, taskID).Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.NewDelete().Model((*entity.Decision)(nil)).Where("project_id = ? AND task_id = ?", projectID, taskID).Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.NewDelete().Model((*entity.InstanceStateRow)(nil)).Where("project_id = ? AND task_id = ?", projectID, taskID).Exec(ctx); err != nil {
			return err
		}
		for _, instance := range instances {
			events, err := instanceEvents(ctx, tx, projectID, instance.ID)
			if err != nil {
				return err
			}
			current := state.New(instance.ID, instance.TaskID, projectID)
			findings := []threat.Finding{}
			calls := map[string]*entity.Call{}
			for index := range events {
				before := current
				after, err := state.Reduce(current, &events[index])
				if err != nil {
					return err
				}
				current = after
				findings = append(findings, threat.EvaluateInvariants(before, after, &events[index])...)
				findings = append(findings, projection.GateFindings(&events[index])...)
				if err := projectEvent(ctx, tx, calls, &events[index], after); err != nil {
					return err
				}
				if err := projectToolEvent(ctx, tx, &events[index]); err != nil {
					return err
				}
				if err := projectDecisionEvent(ctx, tx, &events[index]); err != nil {
					return err
				}
				if err := projectAttemptEvent(ctx, tx, &events[index]); err != nil {
					return err
				}
				for _, edge := range projection.Edges(events[index]) {
					if _, err := tx.NewInsert().Model(&entity.Edge{
						ProjectID: edge.ProjectID, TaskID: edge.TaskID, From: edge.From, To: edge.To,
						Relation: edge.Relation, Origin: edge.Origin, EventID: edge.EventID,
						Confidence: edge.Confidence, RuleVersion: edge.RuleVersion, CreatedAt: edge.CreatedAt,
					}).On("CONFLICT DO NOTHING").Exec(ctx); err != nil {
						return err
					}
				}
			}
			if err := saveState(ctx, tx, current); err != nil {
				return err
			}
			if err := saveCalls(ctx, tx, calls); err != nil {
				return err
			}
			if err := saveFindings(ctx, tx, projectID, events, findings); err != nil {
				return err
			}
			if len(findings) > 0 {
				if err := refreshCallFindings(ctx, tx, eventCallIDs(events)); err != nil {
					return err
				}
			}
			if err := updateInstance(ctx, tx, &instance, current); err != nil {
				return err
			}
		}
		return updateTask(ctx, tx, taskID)
	})
}

func (store *Store) EvidenceBundle(ctx context.Context, projectID, taskID string) (evidence.Bundle, error) {
	var bundle evidence.Bundle
	err := store.DB.RunInTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, func(ctx context.Context, tx bun.Tx) error {
		instances, err := instancesOfTask(ctx, tx, projectID, taskID)
		if err != nil {
			return err
		}
		allEvents := []ledger.Event{}
		allSegments := []evidence.Segment{}
		allCheckpoints := []evidence.Checkpoint{}
		for _, instance := range instances {
			events, err := instanceEvents(ctx, tx, projectID, instance.ID)
			if err != nil {
				return err
			}
			allEvents = append(allEvents, events...)
			checkpoints, err := checkpointsOfInstance(ctx, tx, instance.ID)
			if err != nil {
				return err
			}
			allCheckpoints = append(allCheckpoints, evidenceCheckpoints(checkpoints)...)
		}
		rows := []entity.Segment{}
		segmentsQuery := tx.NewSelect().Model(&rows).Order("created_at ASC", "id ASC")
		if referenced := evidence.ReferencedSegments(allEvents); len(referenced) > 0 {
			segmentsQuery = segmentsQuery.Where("project_id = ? AND (task_id = ? OR id IN (?))", projectID, taskID, bun.In(referenced))
		} else {
			segmentsQuery = segmentsQuery.Where("project_id = ? AND task_id = ?", projectID, taskID)
		}
		if err := segmentsQuery.Scan(ctx); err != nil {
			return err
		}
		for _, segment := range rows {
			content, _, err := store.segmentContent(ctx, tx, projectID, segment.ID)
			if err != nil {
				return err
			}
			allSegments = append(allSegments, evidence.Segment{ID: segment.ID, MediaType: segment.MediaType, Content: content, Integrity: segment.Integrity, Confidentiality: segment.Confidentiality})
		}
		edges, err := store.lineageEdgesOfTask(ctx, tx, projectID, taskID)
		if err != nil {
			return err
		}
		sort.Slice(allCheckpoints, func(left, right int) bool { return allCheckpoints[left].ToSeq < allCheckpoints[right].ToSeq })
		states := make([]*state.State, 0, len(instances))
		for _, instance := range instances {
			value, err := store.instanceState(ctx, tx, projectID, instance.ID)
			if err != nil {
				return err
			}
			states = append(states, value)
		}
		instanceIDs := make([]string, 0, len(instances))
		for _, instance := range instances {
			instanceIDs = append(instanceIDs, instance.ID)
		}
		approvalRows := []entity.Approval{}
		if err := tx.NewSelect().Model(&approvalRows).Where("project_id = ? AND task_id = ?", projectID, taskID).
			Order("created_at ASC", "id ASC").Scan(ctx); err != nil {
			return err
		}
		approvals := make([]evidence.Approval, 0, len(approvalRows))
		for _, row := range approvalRows {
			expires := time.Time{}
			if row.ExpiresAt != nil {
				expires = *row.ExpiresAt
			}
			approvals = append(approvals, evidence.Approval{
				ID: row.ID, InvocationHash: row.InvocationHash, Approver: row.Approver,
				State: row.State, ExpiresAt: expires, ExecutionCount: row.ExecutionCount,
			})
		}
		policy := evidence.Policy{}
		if active, err := activePolicy(ctx, tx, projectID); err != nil {
			return err
		} else if active != nil {
			policy = evidence.Policy{Version: active.Version, Hash: active.Hash, Rules: active.Document}
		}
		bundle = evidence.Build(taskID, instanceIDs, allEvents, allSegments, edges, states, allCheckpoints, approvals, policy, store.Secret)
		return nil
	})
	return bundle, err
}

func (store *Store) Approval(ctx context.Context, projectID, taskID, approvalID string) (entity.Approval, bool, error) {
	row := new(entity.Approval)
	if err := store.DB.NewSelect().Model(row).
		Where("id = ? AND project_id = ? AND task_id = ?", approvalID, projectID, taskID).Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return entity.Approval{}, false, nil
		}
		return entity.Approval{}, false, err
	}
	return *row, true, nil
}

func (store *Store) AppendApproval(ctx context.Context, projectID, taskID, actor, kind string, payload any) error {
	task, err := store.Task(ctx, projectID, taskID)
	if err != nil {
		return err
	}
	_, err = store.Append(ctx, ledger.Batch{
		InstanceID: task.RootInstanceID, ProjectID: projectID, TaskID: taskID,
		Events: []ledger.Draft{{
			Kind: ledger.Kind(kind), Boundary: ledger.BoundaryAction, Actor: ledger.ActorHuman,
			Principal: actor, At: time.Now().UTC(), Payload: payload,
			Capture: ledger.Capture{Recorder: "console", Placement: "console"},
		}},
	})
	return err
}

func (store *Store) CountTaskRows(ctx context.Context, projectID, taskID, table string) (int64, error) {
	switch table {
	case "agent_instances", "model_calls", "tool_calls":
	default:
		return 0, ErrNotFound
	}
	var count int64
	if err := store.DB.NewRaw(`SELECT count(*) FROM `+table+` WHERE project_id = ? AND task_id = ?`, projectID, taskID).Scan(ctx, &count); err != nil {
		return 0, err
	}
	return count, nil
}

func (store *Store) LineageHealth(ctx context.Context, projectID string) (serviceLineageHealth, error) {
	row := struct {
		Tasks                 int64   `bun:"tasks"`
		Unresolved            int64   `bun:"unresolved"`
		OpenTasks             int64   `bun:"open_tasks"`
		AgentCount            int64   `bun:"agent_count"`
		Assignments           int64   `bun:"assignments"`
		UnresolvedAssignments int64   `bun:"unresolved_assignments"`
		Annotations           int64   `bun:"annotations"`
		AverageResolutionUS   float64 `bun:"average_resolution_us"`
		P95ResolutionUS       float64 `bun:"p95_resolution_us"`
	}{}
	if err := store.DB.NewRaw(`SELECT
			(SELECT count(*) FROM tasks WHERE project_id = ?) AS tasks,
			(SELECT count(*) FROM tasks WHERE project_id = ? AND unresolved) AS unresolved,
			(SELECT count(*) FROM tasks WHERE project_id = ? AND state = 'open') AS open_tasks,
			(SELECT count(*) FROM agent_instances WHERE project_id = ?) AS agent_count,
			(SELECT count(*) FROM lineage_assignments WHERE project_id = ?) AS assignments,
			(SELECT count(*) FROM lineage_assignments WHERE project_id = ? AND unresolved) AS unresolved_assignments,
			(SELECT count(*) FROM annotations WHERE project_id = ?) AS annotations,
			(SELECT coalesce(avg(la.duration_micros), 0) FROM lineage_assignments la JOIN tasks t ON t.id = la.task_id WHERE la.project_id = ? AND t.kind = 'main') AS average_resolution_us,
			(SELECT coalesce(percentile_cont(0.95) WITHIN GROUP (ORDER BY la.duration_micros), 0) FROM lineage_assignments la JOIN tasks t ON t.id = la.task_id WHERE la.project_id = ? AND t.kind = 'main') AS p95_resolution_us`,
		projectID, projectID, projectID, projectID, projectID, projectID, projectID, projectID, projectID).Scan(ctx, &row); err != nil {
		return serviceLineageHealth{}, err
	}
	return serviceLineageHealth{
		Tasks: row.Tasks, Unresolved: row.Unresolved, OpenTasks: row.OpenTasks, AgentCount: row.AgentCount,
		Assignments: row.Assignments, UnresolvedAssignments: row.UnresolvedAssignments,
		Annotations: row.Annotations, AverageResolutionUS: row.AverageResolutionUS,
		P95ResolutionUS: row.P95ResolutionUS,
	}, nil
}

type TaskAudit struct {
	ProjectID string
	TaskID    string
	Report    ledger.ChainReport
}

func (store *Store) VerifyTasks(ctx context.Context, projectID, taskID string, limit int) ([]TaskAudit, error) {
	tasks := []entity.Task{}
	query := store.DB.NewSelect().Model(&tasks).Order("last_event_at DESC")
	if projectID != "" {
		query = query.Where("project_id = ?", projectID)
	}
	if taskID != "" {
		query = query.Where("id = ?", taskID)
	}
	if limit > 0 {
		query = query.Limit(limit)
	}
	if err := query.Scan(ctx); err != nil {
		return nil, err
	}
	reports := make([]TaskAudit, 0, len(tasks))
	for _, task := range tasks {
		instances, err := store.InstancesOfTask(ctx, task.ProjectID, task.ID)
		if err != nil {
			return nil, err
		}
		report := ledger.ChainReport{Status: ledger.StatusVerified}
		for _, instance := range instances {
			current, err := store.VerifyInstance(ctx, task.ProjectID, instance.ID)
			if err != nil {
				report = ledger.ChainReport{Status: ledger.StatusUnavailable, Error: err.Error()}
				break
			}
			report.Events += current.Events
			report.Head = current.Head
			if current.Status == ledger.StatusBroken || current.Status == ledger.StatusIncomplete || current.Status == ledger.StatusUnavailable {
				report.Status = current.Status
				report.BrokenAt = current.BrokenAt
				report.Error = current.Error
				break
			}
			if current.Status == ledger.StatusInProgress {
				report.Status = ledger.StatusInProgress
			}
		}
		reports = append(reports, TaskAudit{ProjectID: task.ProjectID, TaskID: task.ID, Report: report})
	}
	return reports, nil
}
