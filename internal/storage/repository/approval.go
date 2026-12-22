package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

func (store *Store) PendingApprovals(ctx context.Context, projectID string) ([]entity.Approval, error) {
	approvals := []entity.Approval{}
	if err := store.DB.NewSelect().Model(&approvals).
		Where("project_id = ? AND state = 'pending'", projectID).
		Order("created_at ASC", "id ASC").Scan(ctx); err != nil {
		return nil, err
	}
	return approvals, nil
}

func (store *Store) ProjectApproval(ctx context.Context, projectID, approvalID string) (entity.Approval, bool, error) {
	approval := new(entity.Approval)
	err := store.DB.NewSelect().Model(approval).
		Where("id = ? AND project_id = ? AND task_id = ''", approvalID, projectID).Scan(ctx)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return entity.Approval{}, false, nil
		}
		return entity.Approval{}, false, err
	}
	return *approval, true, nil
}

func (store *Store) PolicyVersionOfApproval(ctx context.Context, projectID, approvalID string) (*entity.PolicyVersion, error) {
	version := new(entity.PolicyVersion)
	if err := store.DB.NewSelect().Model(version).
		Where("project_id = ? AND approval_id = ?", projectID, approvalID).Scan(ctx); err != nil {
		return nil, missing(err)
	}
	return version, nil
}

// SavePendingPolicy records an approval request and the policy version it would activate in one
// transaction, so a pending version never exists without its decision record.
func (store *Store) SavePendingPolicy(ctx context.Context, approval *entity.Approval, version *entity.PolicyVersion) (int64, error) {
	var number int64
	err := store.DB.RunInTx(ctx, nil, func(ctx context.Context, transaction bun.Tx) error {
		if _, err := transaction.NewInsert().Model(approval).Exec(ctx); err != nil {
			return err
		}
		if _, err := transaction.NewRaw(`SELECT pg_advisory_xact_lock(hashtext(?))`, version.ProjectID).Exec(ctx); err != nil {
			return err
		}
		if err := transaction.NewRaw(`SELECT COALESCE(max(version), 0) + 1 FROM policy_versions WHERE project_id = ?`, version.ProjectID).Scan(ctx, &number); err != nil {
			return err
		}
		version.Version = number
		_, err := transaction.NewInsert().Model(version).Exec(ctx)
		return err
	})
	return number, err
}

// DecidePolicyApproval closes a pending policy approval and flips the linked version in one
// transaction.
func (store *Store) DecidePolicyApproval(ctx context.Context, projectID, approvalID, approver string, approved bool) error {
	approvalState, versionState := "denied", "rejected"
	if approved {
		approvalState, versionState = "granted", "active"
	}
	return store.DB.RunInTx(ctx, nil, func(ctx context.Context, transaction bun.Tx) error {
		if _, err := transaction.NewRaw(`SELECT pg_advisory_xact_lock(hashtext(?))`, projectID).Exec(ctx); err != nil {
			return err
		}
		approval := new(entity.Approval)
		if err := transaction.NewSelect().Model(approval).
			Where("id = ? AND project_id = ? AND task_id = ''", approvalID, projectID).For("UPDATE").Scan(ctx); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if approval.State != "pending" {
			return ErrApprovalNotPending
		}
		now := time.Now().UTC()
		if approved {
			if _, err := transaction.NewUpdate().Model((*entity.PolicyVersion)(nil)).
				Set("state = ?", entity.PolicyStateSuperseded).
				Where("project_id = ? AND state = ? AND approval_id <> ?", projectID, entity.PolicyStateActive, approvalID).
				Exec(ctx); err != nil {
				return err
			}
		}
		if _, err := transaction.NewUpdate().Model((*entity.Approval)(nil)).
			Set("state = ?, approver = ?, updated_at = ?", approvalState, approver, now).
			Where("id = ? AND project_id = ?", approvalID, projectID).Exec(ctx); err != nil {
			return err
		}
		result, err := transaction.NewUpdate().Model((*entity.PolicyVersion)(nil)).
			Set("state = ?", versionState).
			Where("project_id = ? AND approval_id = ? AND state = 'pending'", projectID, approvalID).Exec(ctx)
		if err != nil {
			return err
		}
		if affected, _ := result.RowsAffected(); affected == 0 {
			return ErrNotFound
		}
		return nil
	})
}
