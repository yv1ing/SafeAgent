package console

import (
	"context"
	"errors"

	"github.com/yv1ing/SafeAgent/internal/service/access"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
)

type ApprovalService struct {
	store *repository.Store
}

func NewApprovalService(store *repository.Store) *ApprovalService {
	return &ApprovalService{store: store}
}

// ApprovalItem is one pending request. A policy change links to the version it would activate.
type ApprovalItem struct {
	Approval      entity.Approval
	Kind          string
	RequestedBy   string
	PolicyVersion int64
}

const (
	ApprovalKindAction = "task.action"
	ApprovalKindPolicy = "policy.change"
)

func (service *ApprovalService) List(ctx context.Context, actor access.Actor, projectID string) ([]ApprovalItem, error) {
	if err := actor.RequireProjectRole(ctx, service.store, projectID, access.Approver); err != nil {
		return nil, err
	}
	rows, err := service.store.PendingApprovals(ctx, projectID)
	if err != nil {
		return nil, err
	}
	items := make([]ApprovalItem, 0, len(rows))
	for _, row := range rows {
		item := ApprovalItem{Approval: row, Kind: ApprovalKindAction, RequestedBy: row.RequestedBy}
		if row.TaskID == "" {
			version, err := service.store.PolicyVersionOfApproval(ctx, projectID, row.ID)
			if err == nil {
				item.Kind, item.RequestedBy, item.PolicyVersion = ApprovalKindPolicy, version.CreatedBy, version.Version
			}
		}
		items = append(items, item)
	}
	return items, nil
}

// Decide closes a project-level approval. Task action approvals are decided through the task
// endpoints; this path exists for requests that are not attached to a task, such as policy changes.
func (service *ApprovalService) Decide(ctx context.Context, actor access.Actor, projectID, approvalID string, approved bool) error {
	if err := actor.RequireProjectRole(ctx, service.store, projectID, access.Approver); err != nil {
		return err
	}
	approval, found, err := service.store.ProjectApproval(ctx, projectID, approvalID)
	if err != nil {
		return access.Translate(err)
	}
	if !found {
		return access.NotFound()
	}
	if approval.State != "pending" {
		return access.Conflict("approval_not_pending")
	}
	version, err := service.store.PolicyVersionOfApproval(ctx, projectID, approvalID)
	if err != nil {
		return access.Translate(err)
	}
	if version.Hash != approval.InvocationHash {
		return access.Conflict("approval_hash_mismatch")
	}
	if err := actor.RequireDecider(version.CreatedBy); err != nil {
		return err
	}
	if err := service.store.DecidePolicyApproval(ctx, projectID, approvalID, actor.UserID, approved); err != nil {
		if errors.Is(err, repository.ErrApprovalNotPending) {
			return access.Conflict("approval_not_pending")
		}
		return access.Translate(err)
	}
	return nil
}
