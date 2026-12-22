package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/uptrace/bun"
	"github.com/yv1ing/SafeAgent/internal/authority"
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
	events, err := instanceEventsOfTask(ctx, store.DB, projectID, taskID)
	if err != nil {
		return nil, err
	}
	authority, err := authorityEvents(ctx, store.DB, projectID, taskID)
	if err != nil {
		return nil, err
	}
	events = append(events, authority...)
	sort.SliceStable(events, func(left, right int) bool {
		if events[left].At.Equal(events[right].At) {
			return events[left].ID < events[right].ID
		}
		return events[left].At.Before(events[right].At)
	})
	return events, nil
}

func instanceEventsOfTask(ctx context.Context, db bun.IDB, projectID, taskID string) ([]ledger.Event, error) {
	rows := []entity.AgentEvent{}
	if err := db.NewSelect().Model(&rows).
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

func (store *Store) ContentRefsByIDs(ctx context.Context, projectID string, ids []string) ([]entity.ContentRef, error) {
	if len(ids) == 0 {
		return []entity.ContentRef{}, nil
	}
	rows := []entity.ContentRef{}
	if err := store.DB.NewSelect().Model(&rows).Where("project_id = ? AND id IN (?)", projectID, bun.In(ids)).
		Order("created_at ASC", "id ASC").Scan(ctx); err != nil {
		return nil, err
	}
	return rows, nil
}

func (store *Store) ContentRefsOfTask(ctx context.Context, projectID, taskID string) ([]entity.ContentRef, error) {
	rows := []entity.ContentRef{}
	if err := store.DB.NewSelect().Model(&rows).Where("project_id = ? AND task_id = ?", projectID, taskID).
		Order("created_at ASC", "id ASC").Scan(ctx); err != nil {
		return nil, err
	}
	return rows, nil
}

func (store *Store) ContentRef(ctx context.Context, projectID, contentID string) (*entity.ContentRef, []byte, error) {
	row := new(entity.ContentRef)
	if err := store.DB.NewSelect().Model(row).Where("project_id = ? AND id = ?", projectID, contentID).Scan(ctx); err != nil {
		return nil, nil, missing(err)
	}
	if row.Assurance == "opaque" {
		return row, nil, nil
	}
	content, _, err := store.ContentText(ctx, projectID, contentID)
	if err != nil {
		return nil, nil, err
	}
	return row, content, nil
}

func (store *Store) ContentText(ctx context.Context, projectID, contentID string) ([]byte, string, error) {
	return store.contentText(ctx, store.DB, projectID, contentID)
}

func (store *Store) contentText(ctx context.Context, db bun.IDB, projectID, contentID string) ([]byte, string, error) {
	row := new(entity.ContentRef)
	if err := db.NewSelect().Model(row).Where("project_id = ? AND id = ?", projectID, contentID).Scan(ctx); err != nil {
		return nil, "", missing(err)
	}
	if row.Assurance == "opaque" {
		return nil, row.MediaType, nil
	}
	object := new(entity.ContentObject)
	if err := db.NewSelect().Model(object).Where("project_id = ? AND hash = ?", projectID, row.ObjectHash).Scan(ctx); err != nil {
		return nil, "", missing(err)
	}
	content := object.Bytes
	if object.Encrypted {
		plain, err := secure.OpenContext(store.EncryptionKey, string(object.Bytes), []byte("content-object:"+projectID+":"+row.ObjectHash))
		if err != nil {
			return nil, "", err
		}
		content = plain
	}
	return content, row.MediaType, nil
}

// ContentTexts decrypts the requested project references in one query. Missing or unreadable
// references are absent from the map; callers decide whether that is a gap or a failure.
func (store *Store) ContentTexts(ctx context.Context, projectID string, contentIDs []string) (map[string][]byte, error) {
	contents := make(map[string][]byte, len(contentIDs))
	if len(contentIDs) == 0 {
		return contents, nil
	}
	rows := []struct {
		ID         string `bun:"id"`
		ObjectHash string `bun:"object_hash"`
		Bytes      []byte `bun:"bytes"`
		Encrypted  bool   `bun:"encrypted"`
	}{}
	decrypted := map[string][]byte{}
	if err := store.DB.NewRaw(`SELECT r.id, r.object_hash, o.bytes, o.encrypted
		FROM content_refs r JOIN content_objects o ON o.project_id = r.project_id AND o.hash = r.object_hash
		WHERE r.project_id = ? AND r.id IN (?)`, projectID, bun.In(contentIDs)).Scan(ctx, &rows); err != nil {
		return nil, err
	}
	for _, row := range rows {
		content, found := decrypted[row.ObjectHash]
		if !found {
			content = row.Bytes
			if row.Encrypted {
				plain, err := secure.OpenContext(store.EncryptionKey, string(row.Bytes), []byte("content-object:"+projectID+":"+row.ObjectHash))
				if err != nil {
					return nil, err
				}
				content = plain
			}
			decrypted[row.ObjectHash] = content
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
		Order("created_at ASC", "relation ASC", "from_node ASC", "to_node ASC").Scan(ctx); err != nil {
		return nil, err
	}
	edges := make([]ledger.Edge, 0, len(rows))
	for _, row := range rows {
		edges = append(edges, ledger.Edge{
			ProjectID: row.ProjectID, TaskID: row.TaskID, From: row.From, To: row.To,
			SourceTaskID: row.SourceTaskID, SourceEventID: row.SourceEventID,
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
	if chain := ledger.VerifyChain(events); chain.Status != ledger.StatusVerified {
		return ledger.ChainReport{Status: ledger.StatusBroken, Events: int64(len(events)), Error: "chain:" + chain.Error}, nil
	}
	checkpoints, err := checkpointsOfInstance(ctx, db, instanceID)
	if err != nil {
		return ledger.ChainReport{Status: ledger.StatusUnavailable, Events: int64(len(events)), Error: "checkpoints_unavailable"}, err
	}
	if len(checkpoints) == 0 {
		return ledger.ChainReport{Status: ledger.StatusIncomplete, Events: int64(len(events)), Error: "checkpoint_missing"}, nil
	}
	verification := evidence.VerifyCheckpoints(events, evidenceCheckpoints(checkpoints), store.Signer.Public())
	if !verification.Valid {
		return ledger.ChainReport{Status: ledger.StatusBroken, Events: int64(len(events)), Error: verification.Failures[0]}, nil
	}
	var taskState string
	if err := db.NewRaw(`SELECT state FROM tasks WHERE id = ? AND project_id = ?`, instance.TaskID, projectID).Scan(ctx, &taskState); err != nil {
		return ledger.ChainReport{Status: ledger.StatusUnavailable, Events: int64(len(events)), Error: "task_unavailable"}, missing(err)
	}
	if taskState == "ended" {
		last := checkpoints[len(checkpoints)-1]
		if !last.Final || last.ToSeq != int64(len(events)) {
			return ledger.ChainReport{Status: ledger.StatusBroken, Events: int64(len(events)), Error: "checkpoint_not_final"}, nil
		}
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
			ID: checkpoint.ID, ProjectID: checkpoint.ProjectID, Scope: evidence.ScopeInstance,
			TaskID: checkpoint.TaskID, InstanceID: checkpoint.InstanceID,
			FromSeq: checkpoint.FromSeq, ToSeq: checkpoint.ToSeq, EventCount: checkpoint.EventCount,
			HeadHash: checkpoint.HeadHash, MerkleRoot: checkpoint.MerkleRoot,
			MerkleAlgorithm: checkpoint.MerkleAlgorithm, PrevCheckpointHash: checkpoint.PrevCheckpointHash,
			KeyID: checkpoint.KeyID, Algorithm: checkpoint.Algorithm,
			Signature: checkpoint.Signature, Final: checkpoint.Final, CreatedAt: checkpoint.CreatedAt,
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
		if err := rebuildAuthorityProjections(ctx, tx, projectID, taskID); err != nil {
			return err
		}
		approvalRows := []entity.Approval{}
		if err := tx.NewSelect().Model(&approvalRows).Where("project_id = ? AND task_id = ?", projectID, taskID).Scan(ctx); err != nil {
			return err
		}
		authorityApprovals := make([]authority.Approval, 0, len(approvalRows))
		for _, row := range approvalRows {
			approval := authority.Approval{
				ID: row.ID, ActionID: row.ActionID, InstanceID: row.AgentInstanceID,
				InvocationHash: row.InvocationHash, State: row.State, Approver: row.Approver,
				ExecutionCount: row.ExecutionCount,
			}
			if row.ExpiresAt != nil {
				approval.ExpiresAt = *row.ExpiresAt
			}
			authorityApprovals = append(authorityApprovals, approval)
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
				findings = append(findings, threat.EvaluateInvariants(before, after, &events[index], authorityApprovals, task.CoverageThreshold)...)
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
				if err := saveEdges(ctx, tx, projection.Edges(events[index])); err != nil {
					return err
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
		if err := rebuildTurns(ctx, tx, projectID, taskID); err != nil {
			return err
		}
		if err := pruneFingerprints(ctx, tx, projectID); err != nil {
			return err
		}
		return updateTask(ctx, tx, taskID)
	})
}

// rebuildTurns recomputes the turn projection from the event log. A rebuild must reproduce the same
// ordinals, duplicate counts and closed states an incremental append produced, otherwise a repaired
// task would disagree with a task that was never rebuilt. Turn rows are replaced wholesale: the event
// log is the only source, and no other table references a turn by id.
func rebuildTurns(ctx context.Context, tx bun.Tx, projectID, taskID string) error {
	rows := []struct {
		TurnID     string          `bun:"turn_id"`
		InstanceID string          `bun:"instance_id"`
		OccurredAt time.Time       `bun:"occurred_at"`
		Kind       string          `bun:"kind"`
		Payload    json.RawMessage `bun:"payload"`
	}{}
	if err := tx.NewRaw(`SELECT turn_id, instance_id, occurred_at, kind, payload
		FROM agent_events WHERE project_id = ? AND task_id = ? AND turn_id <> ''
		ORDER BY occurred_at ASC, seq ASC`, projectID, taskID).Scan(ctx, &rows); err != nil {
		return err
	}
	type turnRow struct {
		ordinal    int64
		startedAt  time.Time
		endedAt    *time.Time
		goal       string
		instanceID string
		duplicates int64
		open       bool
	}
	turns := map[string]*turnRow{}
	order := []string{}
	for _, row := range rows {
		entry, found := turns[row.TurnID]
		if !found {
			entry = &turnRow{startedAt: row.OccurredAt, instanceID: row.InstanceID, open: true}
			turns[row.TurnID] = entry
			order = append(order, row.TurnID)
		}
		switch ledger.Kind(row.Kind) {
		case ledger.KindTurnStarted:
			var payload ledger.TurnStarted
			if err := json.Unmarshal(row.Payload, &payload); err != nil {
				return err
			}
			entry.goal, entry.ordinal = payload.Goal, payload.Ordinal
			if !payload.StartedAt.IsZero() {
				entry.startedAt = payload.StartedAt
			}
		case ledger.KindTurnEnded, ledger.KindTaskEnded:
			at := row.OccurredAt
			entry.endedAt, entry.open = &at, false
		case ledger.KindLineageResolved:
			var payload ledger.LineageResolved
			if err := json.Unmarshal(row.Payload, &payload); err != nil {
				return err
			}
			if payload.Duplicate {
				entry.duplicates++
			}
		}
	}
	maxOrdinal := int64(0)
	for _, id := range order {
		if turns[id].ordinal > maxOrdinal {
			maxOrdinal = turns[id].ordinal
		}
	}
	used := map[int64]bool{}
	for _, id := range order {
		entry := turns[id]
		if entry.ordinal <= 0 || used[entry.ordinal] {
			maxOrdinal++
			entry.ordinal = maxOrdinal
		}
		used[entry.ordinal] = true
		if entry.ordinal > maxOrdinal {
			maxOrdinal = entry.ordinal
		}
	}
	if _, err := tx.NewDelete().Model((*entity.Turn)(nil)).Where("project_id = ? AND task_id = ?", projectID, taskID).Exec(ctx); err != nil {
		return err
	}
	for _, id := range order {
		entry := turns[id]
		stateValue := "open"
		if !entry.open {
			stateValue = "ended"
		}
		turn := &entity.Turn{
			ID: id, TaskID: taskID, ProjectID: projectID, InstanceID: entry.instanceID,
			Ordinal: entry.ordinal, State: stateValue, Goal: entry.goal, DuplicateCount: entry.duplicates,
			StartedAt: entry.startedAt, EndedAt: entry.endedAt,
		}
		if _, err := tx.NewInsert().Model(turn).Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

// pruneFingerprints removes content-index rows whose call no longer exists. The fingerprints are
// keyed digests of request items, which the ledger does not retain as text, so a rebuild cannot
// recompute them; it guarantees only that an orphan row cannot survive and shadow a real candidate.
func pruneFingerprints(ctx context.Context, tx bun.Tx, projectID string) error {
	_, err := tx.NewDelete().Model((*entity.CallFingerprint)(nil)).
		Where("project_id = ? AND call_id NOT IN (SELECT id FROM model_calls WHERE project_id = ?)",
			projectID, projectID).
		Exec(ctx)
	return err
}

func (store *Store) EvidenceBundle(ctx context.Context, projectID, taskID string) (evidence.Bundle, error) {
	if _, err := store.Task(ctx, projectID, taskID); err != nil {
		return evidence.Bundle{}, err
	}
	var bundle evidence.Bundle
	err := store.DB.RunInTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, func(ctx context.Context, tx bun.Tx) error {
		instances, err := instancesOfTask(ctx, tx, projectID, taskID)
		if err != nil {
			return err
		}
		allEvents := []ledger.Event{}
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
		allContent, err := store.evidenceContent(ctx, tx, projectID, taskID, allEvents)
		if err != nil {
			return err
		}
		edges, err := store.lineageEdgesOfTask(ctx, tx, projectID, taskID)
		if err != nil {
			return err
		}
		sort.Slice(allCheckpoints, func(left, right int) bool { return allCheckpoints[left].ToSeq < allCheckpoints[right].ToSeq })
		states := make([]*state.State, 0, len(instances))
		instanceIDs := make([]string, 0, len(instances))
		for _, instance := range instances {
			value, err := store.instanceState(ctx, tx, projectID, instance.ID)
			if err != nil {
				return err
			}
			states = append(states, value)
			instanceIDs = append(instanceIDs, instance.ID)
		}
		taskEvents, err := authorityEvents(ctx, tx, projectID, taskID)
		if err != nil {
			return err
		}
		taskCheckpointRows, err := taskCheckpointsOfTask(ctx, tx, taskID)
		if err != nil {
			return err
		}
		var taskAuthority *authority.State
		if len(taskEvents) > 0 {
			taskAuthority, err = taskAuthorityState(ctx, tx, projectID, taskID)
			if err != nil {
				return err
			}
		}
		policy := evidence.Policy{}
		if active, err := activePolicy(ctx, tx, projectID); err != nil {
			return err
		} else if active != nil {
			policy = evidence.Policy{Version: active.Version, Hash: active.Hash, Rules: active.Document}
		}
		bundle, err = evidence.Build(evidence.Bundle{
			TaskID: taskID, ProjectID: projectID, InstanceIDs: instanceIDs,
			Events: allEvents, Content: allContent, Edges: edges, States: states,
			Checkpoints: allCheckpoints, TaskEvents: taskEvents,
			TaskCheckpoints: evidenceTaskCheckpoints(taskCheckpointRows),
			Authority:       taskAuthority, Policy: policy,
		}, store.Signer)
		return err
	})
	return bundle, err
}

// evidenceContent decrypts every content reference the bundle needs in one query. Sealing is bound
// to the object, so several references to the same bytes decrypt once and are then copied.
func (store *Store) evidenceContent(ctx context.Context, db bun.IDB, projectID, taskID string, events []ledger.Event) ([]evidence.ContentRef, error) {
	rows := []entity.ContentRef{}
	query := db.NewSelect().Model(&rows).Order("created_at ASC", "id ASC")
	if referenced := evidence.ReferencedContent(events); len(referenced) > 0 {
		query = query.Where("project_id = ? AND (task_id = ? OR id IN (?))", projectID, taskID, bun.In(referenced))
	} else {
		query = query.Where("project_id = ? AND task_id = ?", projectID, taskID)
	}
	if err := query.Scan(ctx); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.Assurance != "opaque" {
			ids = append(ids, row.ID)
		}
	}
	texts, err := store.ContentTexts(ctx, projectID, ids)
	if err != nil {
		return nil, err
	}
	content := make([]evidence.ContentRef, 0, len(rows))
	for _, row := range rows {
		reference := evidence.ContentRef{
			ID: row.ID, ObjectHash: row.ObjectHash, MediaType: row.MediaType,
			Integrity: row.Integrity, Confidentiality: row.Confidentiality,
			Provenance: row.Provenance, Taint: row.Taint,
			Assurance: row.Assurance,
		}
		if row.Assurance != "opaque" {
			bytes, found := texts[row.ID]
			if !found || bytes == nil {
				return nil, fmt.Errorf("content reference %s has no stored bytes", row.ID)
			}
			reference.Content = bytes
		}
		content = append(content, reference)
	}
	return content, nil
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
	if _, err := store.Task(ctx, projectID, taskID); err != nil {
		return err
	}
	_, err := store.Append(ctx, ledger.Batch{
		ProjectID: projectID, TaskID: taskID,
		TaskEvents: []ledger.Draft{{
			Kind: ledger.Kind(kind), Boundary: ledger.BoundaryAction, Actor: ledger.ActorHuman,
			Principal: actor, At: time.Now().UTC(), Payload: payload,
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
		if authorityReport, err := store.VerifyAuthority(ctx, task.ProjectID, task.ID); err != nil {
			report = ledger.ChainReport{Status: ledger.StatusUnavailable, Error: err.Error()}
		} else {
			report.Events += authorityReport.Events
			if authorityReport.Head != "" {
				report.Head = authorityReport.Head
			}
			if authorityReport.Status == ledger.StatusBroken || authorityReport.Status == ledger.StatusIncomplete || authorityReport.Status == ledger.StatusUnavailable {
				report = authorityReport
			} else if authorityReport.Status == ledger.StatusInProgress {
				report.Status = ledger.StatusInProgress
			}
		}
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

// LineageAnchor resolves only the starting node. Ordinary graph queries need no
// content bytes, signature checks or full task reconstruction.
func (store *Store) LineageAnchor(ctx context.Context, projectID, taskID, id string, backward bool) (string, error) {
	var anchor string
	if backward {
		err := store.DB.NewRaw(`SELECT coalesce(nullif(action_id,''),id) FROM agent_events
			WHERE project_id = ? AND task_id = ? AND id = ?
			UNION ALL SELECT coalesce(nullif(action_id,''),id) FROM task_events
			WHERE project_id = ? AND task_id = ? AND id = ?`, projectID, taskID, id, projectID, taskID, id).Scan(ctx, &anchor)
		return anchor, missing(err)
	}
	err := store.DB.NewRaw(`SELECT id FROM content_refs WHERE project_id = ? AND task_id = ? AND id = ?`, projectID, taskID, id).Scan(ctx, &anchor)
	return anchor, missing(err)
}
