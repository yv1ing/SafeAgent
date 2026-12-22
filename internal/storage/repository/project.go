package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"
	"github.com/yv1ing/SafeAgent/internal/platform/secure"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

const (
	pruneBatch         = 1000
	quotaRetentionDays = 7
	expiredTaskWhere   = `t.state <> 'open' AND t.last_event_at < now() - make_interval(days => CASE WHEN t.kind = 'auxiliary' AND p.auxiliary_retention_days > 0 THEN p.auxiliary_retention_days ELSE p.retention_days::int END)`
)

func (store *Store) VisibleProjects(ctx context.Context, userID string, administrator bool) ([]entity.Project, error) {
	projects := []entity.Project{}
	query := store.DB.NewSelect().Model(&projects).Order("name")
	if !administrator {
		query = query.Where("id IN (SELECT project_id FROM project_members WHERE user_id = ?)", userID)
	}
	if err := query.Scan(ctx); err != nil {
		return nil, err
	}
	return projects, nil
}

func (store *Store) CreateProject(ctx context.Context, project *entity.Project, rules []entity.Rule, policy *entity.PolicyVersion) (*entity.Project, error) {
	project.ID = secure.Random(12)
	project.Version = 1
	project.CreatedAt = time.Now().UTC()
	if len(rules) > 0 {
		project.RulesVersion = 1
	}
	err := store.DB.RunInTx(ctx, nil, func(ctx context.Context, transaction bun.Tx) error {
		if _, err := transaction.NewInsert().Model(project).Exec(ctx); err != nil {
			return err
		}
		for index := range rules {
			rules[index].ProjectID = project.ID
		}
		if len(rules) > 0 {
			if _, err := transaction.NewInsert().Model(&rules).Exec(ctx); err != nil {
				return err
			}
		}
		if policy == nil {
			return nil
		}
		policy.ProjectID, policy.Version = project.ID, 1
		_, err := transaction.NewInsert().Model(policy).Exec(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	return project, nil
}

func (store *Store) Project(ctx context.Context, id string) (*entity.Project, error) {
	project := new(entity.Project)
	if err := store.DB.NewSelect().Model(project).Where("id = ?", id).Scan(ctx); err != nil {
		return nil, missing(err)
	}
	return project, nil
}

func (store *Store) UpdateProject(ctx context.Context, id string, project entity.Project, version int64) (*entity.Project, error) {
	result, err := store.DB.NewUpdate().Model((*entity.Project)(nil)).
		Set("name = ?, retention_days = ?, auxiliary_retention_days = ?, default_route_id = ?, requests_per_minute = ?, concurrency = ?, daily_token_quota = ?, default_max_output_tokens = ?, stream_review_bytes = ?, stream_review_timeout_ms = ?, coverage_threshold = ?, version = version + 1",
			project.Name, project.RetentionDays, project.AuxiliaryRetentionDays, project.DefaultRouteID,
			project.RequestsPerMinute, project.Concurrency, project.DailyTokenQuota,
			project.DefaultMaxOutputTokens, project.StreamReviewBytes, project.StreamReviewTimeoutMS, project.CoverageThreshold).
		Where("id = ? AND version = ?", id, version).Exec(ctx)
	if err != nil {
		return nil, err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return nil, ErrVersionConflict
	}
	return store.Project(ctx, id)
}

func (store *Store) DeleteProject(ctx context.Context, id string) error {
	var found bool
	err := store.DB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.NewRaw(`SELECT id FROM tasks WHERE project_id = ? FOR UPDATE`, id).Exec(ctx); err != nil {
			return err
		}
		for _, statement := range []string{
			`DELETE FROM findings WHERE project_id = ?`,
			`DELETE FROM lineage_edges WHERE project_id = ?`,
			`DELETE FROM content_refs WHERE project_id = ?`,
			`DELETE FROM task_events WHERE project_id = ?`,
			`DELETE FROM task_authority_states WHERE project_id = ?`,
			`DELETE FROM task_checkpoints WHERE project_id = ?`,
			`DELETE FROM capability_grants WHERE project_id = ?`,
			`DELETE FROM delegations WHERE project_id = ?`,
			`DELETE FROM agent_events WHERE project_id = ?`,
			`DELETE FROM instance_checkpoints WHERE project_id = ?`,
			`DELETE FROM agent_instance_states WHERE project_id = ?`,
			`DELETE FROM model_calls WHERE project_id = ?`,
			`DELETE FROM tool_calls WHERE project_id = ?`,
			`DELETE FROM tool_results WHERE project_id = ?`,
			`DELETE FROM decisions WHERE project_id = ?`,
			`DELETE FROM approvals WHERE project_id = ?`,
			`DELETE FROM secrets WHERE project_id = ?`,
			`DELETE FROM lineage_assignments WHERE project_id = ?`,
			`DELETE FROM annotations WHERE project_id = ?`,
			`DELETE FROM call_fingerprints WHERE project_id = ?`,
			`DELETE FROM append_receipts WHERE project_id = ?`,
			`DELETE FROM agent_instances WHERE project_id = ?`,
			`DELETE FROM turns WHERE project_id = ?`,
			`DELETE FROM tasks WHERE project_id = ?`,
		} {
			if _, err := tx.NewRaw(statement, id).Exec(ctx); err != nil {
				return err
			}
		}
		if _, err := tx.NewRaw(`DELETE FROM content_objects WHERE project_id = ? AND NOT EXISTS (
			SELECT 1 FROM content_refs r WHERE r.project_id = content_objects.project_id AND r.object_hash = content_objects.hash)`, id).Exec(ctx); err != nil {
			return err
		}
		result, err := tx.NewDelete().Model((*entity.Project)(nil)).Where("id = ?", id).Exec(ctx)
		if err != nil {
			return err
		}
		affected, _ := result.RowsAffected()
		found = affected > 0
		return nil
	})
	if err != nil {
		return err
	}
	if !found {
		return ErrNotFound
	}
	return nil
}

func (store *Store) Membership(ctx context.Context, projectID, userID string) (string, bool, error) {
	member := new(entity.Member)
	err := store.DB.NewSelect().Model(member).
		Where("project_id = ? AND user_id = ?", projectID, userID).Scan(ctx)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, nil
		}
		return "", false, err
	}
	return member.Role, true, nil
}

func (store *Store) Members(ctx context.Context, projectID string) ([]entity.ProjectMember, error) {
	members := []entity.ProjectMember{}
	err := store.DB.NewRaw(`SELECT m.user_id, m.role, u.username, u.administrator, u.disabled
		FROM project_members m JOIN users u ON u.id = m.user_id
		WHERE m.project_id = ? ORDER BY u.username`, projectID).Scan(ctx, &members)
	if err != nil {
		return nil, err
	}
	return members, nil
}

func (store *Store) AddMember(ctx context.Context, projectID, userID, role string) error {
	member := &entity.Member{ProjectID: projectID, UserID: userID, Role: role}
	_, err := store.DB.NewInsert().Model(member).
		On("CONFLICT (project_id, user_id) DO NOTHING").Exec(ctx)
	return err
}

func lockProjectMembers(ctx context.Context, tx bun.Tx, projectID string) error {
	_, err := tx.NewRaw(`SELECT pg_advisory_xact_lock(hashtext(?))`, "project-members:"+projectID).Exec(ctx)
	return err
}

func projectMemberRole(ctx context.Context, tx bun.Tx, projectID, userID string) (string, error) {
	var role string
	err := tx.NewRaw(`SELECT role FROM project_members WHERE project_id = ? AND user_id = ?`, projectID, userID).Scan(ctx, &role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return role, err
}

func requireAnotherActiveAdmin(ctx context.Context, tx bun.Tx, projectID, excludedUserID string) error {
	var exists bool
	err := tx.NewRaw(`SELECT EXISTS (
		SELECT 1 FROM project_members m JOIN users u ON u.id = m.user_id
		WHERE m.project_id = ? AND m.user_id <> ? AND m.role = 'admin' AND NOT u.disabled
	)`, projectID, excludedUserID).Scan(ctx, &exists)
	if err != nil {
		return err
	}
	if !exists {
		return ErrLastProjectAdmin
	}
	return nil
}

func (store *Store) UpdateMemberRole(ctx context.Context, projectID, userID, role string) error {
	return store.DB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockProjectMembers(ctx, tx, projectID); err != nil {
			return err
		}
		current, err := projectMemberRole(ctx, tx, projectID, userID)
		if err != nil {
			return err
		}
		if current == "admin" && role != "admin" {
			if err := requireAnotherActiveAdmin(ctx, tx, projectID, userID); err != nil {
				return err
			}
		}
		if _, err := tx.NewUpdate().Model((*entity.Member)(nil)).
			Set("role = ?", role).
			Where("project_id = ? AND user_id = ?", projectID, userID).Exec(ctx); err != nil {
			return err
		}
		return nil
	})
}

func (store *Store) RemoveMember(ctx context.Context, projectID, userID string) error {
	return store.DB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := lockProjectMembers(ctx, tx, projectID); err != nil {
			return err
		}
		current, err := projectMemberRole(ctx, tx, projectID, userID)
		if err != nil {
			return err
		}
		if current == "admin" {
			if err := requireAnotherActiveAdmin(ctx, tx, projectID, userID); err != nil {
				return err
			}
		}
		result, err := tx.NewDelete().Model((*entity.Member)(nil)).Where("project_id = ? AND user_id = ?", projectID, userID).Exec(ctx)
		if err != nil {
			return err
		}
		if affected, _ := result.RowsAffected(); affected == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// Prune removes expired rows in bounded batches and returns when nothing is left to remove.
func (store *Store) Prune(ctx context.Context, operationLogDays int) error {
	return store.DB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		return store.pruneInTx(ctx, tx, operationLogDays)
	})
}

func (store *Store) pruneInTx(ctx context.Context, tx bun.Tx, operationLogDays int) error {
	now := time.Now().UTC()
	statements := []struct {
		query string
		args  []any
	}{
		{`DELETE FROM operation_logs WHERE id IN (SELECT id FROM operation_logs WHERE created_at < ? LIMIT ?)`, []any{now.AddDate(0, 0, -operationLogDays), pruneBatch}},
		{`DELETE FROM append_receipts WHERE idempotency_key IN (SELECT idempotency_key FROM append_receipts WHERE created_at < ? LIMIT ?)`, []any{now.AddDate(0, 0, -operationLogDays), pruneBatch}},
		{`DELETE FROM sessions WHERE id IN (SELECT id FROM sessions WHERE expires_at < ? LIMIT ?)`, []any{now, pruneBatch}},
		{`DELETE FROM quota_usage WHERE ctid IN (SELECT ctid FROM quota_usage WHERE day < ? LIMIT ?)`, []any{now.AddDate(0, 0, -quotaRetentionDays).Format("2006-01-02"), pruneBatch}},
		{`DELETE FROM decision_model_usage WHERE ctid IN (SELECT ctid FROM decision_model_usage WHERE day < ? LIMIT ?)`, []any{now.AddDate(0, 0, -quotaRetentionDays).Format("2006-01-02"), pruneBatch}},
		{`DELETE FROM traffic_rollups WHERE ctid IN (
			SELECT t.ctid FROM traffic_rollups t JOIN projects p ON p.id = t.project_id
			WHERE t.bucket_start < now() - make_interval(days => p.retention_days::int) - interval '1 day' LIMIT ?)`, []any{pruneBatch}},
		{`DELETE FROM call_fingerprints WHERE ctid IN (
			SELECT f.ctid FROM call_fingerprints f JOIN projects p ON p.id = f.project_id
			WHERE f.created_at < now() - make_interval(days => p.retention_days::int) LIMIT ?)`, []any{pruneBatch}},
		{`DELETE FROM annotations WHERE id IN (
			SELECT a.id FROM annotations a JOIN projects p ON p.id = a.project_id
			WHERE a.target_id <> '' AND NOT EXISTS (SELECT 1 FROM tasks t WHERE t.id = a.target_id)
				AND a.created_at < now() - make_interval(days => p.retention_days::int) LIMIT ?)`, []any{pruneBatch}},
		{`DELETE FROM tasks WHERE id IN (
			SELECT t.id FROM tasks t JOIN projects p ON p.id = t.project_id
			WHERE t.state = 'open'
				AND NOT EXISTS (SELECT 1 FROM model_calls c WHERE c.task_id = t.id)
				AND NOT EXISTS (SELECT 1 FROM agent_events e WHERE e.task_id = t.id)
				AND t.created_at < now() - interval '1 hour' LIMIT ?)`, []any{pruneBatch}},
		{fmt.Sprintf(`DELETE FROM instance_checkpoints WHERE instance_id IN (
			SELECT i.id FROM agent_instances i JOIN tasks t ON t.id = i.task_id JOIN projects p ON p.id = t.project_id
			WHERE %s LIMIT ?)`, expiredTaskWhere), []any{pruneBatch}},
	}
	childTables := []string{
		"findings", "lineage_edges", "agent_events", "content_refs",
		"task_events", "task_authority_states", "task_checkpoints", "capability_grants", "delegations",
		"agent_instance_states", "model_calls", "tool_calls", "tool_results", "decisions",
		"approvals", "lineage_assignments", "annotations", "agent_instances", "turns",
	}
	for _, table := range childTables {
		statements = append(statements, struct {
			query string
			args  []any
		}{fmt.Sprintf(`DELETE FROM `+table+` WHERE task_id IN (
			SELECT t.id FROM tasks t JOIN projects p ON p.id = t.project_id
			WHERE %s LIMIT ?)`, expiredTaskWhere), []any{pruneBatch}})
	}
	statements = append(statements, struct {
		query string
		args  []any
	}{fmt.Sprintf(`DELETE FROM tasks WHERE id IN (
		SELECT t.id FROM tasks t JOIN projects p ON p.id = t.project_id
		WHERE %s LIMIT ?)`, expiredTaskWhere), []any{pruneBatch}})
	statements = append(statements, struct {
		query string
		args  []any
	}{`DELETE FROM content_objects o WHERE ctid IN (
		SELECT c.ctid FROM content_objects c WHERE NOT EXISTS (
			SELECT 1 FROM content_refs r WHERE r.project_id = c.project_id AND r.object_hash = c.hash
		) LIMIT ?)`, []any{pruneBatch}})
	for _, statement := range statements {
		for {
			result, err := tx.NewRaw(statement.query, statement.args...).Exec(ctx)
			if err != nil {
				return err
			}
			if affected, _ := result.RowsAffected(); affected < pruneBatch {
				break
			}
		}
	}
	return nil
}
