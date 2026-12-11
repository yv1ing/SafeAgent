package console

import (
	"github.com/gin-gonic/gin"
	service "github.com/yv1ing/SafeAgent/internal/service/console"
)

type ApprovalQueueItemView struct {
	ID             string `json:"id" required:"true"`
	TaskID         string `json:"task_id" required:"true"`
	Kind           string `json:"kind" required:"true" enum:"task.action,policy.change"`
	State          string `json:"state" required:"true" enum:"pending,granted,denied,consumed,expired"`
	RequestedBy    string `json:"requested_by" required:"true"`
	InvocationHash string `json:"invocation_hash" required:"true"`
	Approver       string `json:"approver" required:"true"`
	ExpiresAt      string `json:"expires_at" required:"true"`
	PolicyVersion  int64  `json:"policy_version"`
	CreatedAt      string `json:"created_at" required:"true"`
}

type projectApprovalPath struct {
	ProjectID  string `path:"project_id" json:"-" required:"true"`
	ApprovalID string `path:"approval_id" json:"-" required:"true"`
}

func approvalQueueItemView(value *service.ApprovalItem) ApprovalQueueItemView {
	return ApprovalQueueItemView{
		ID: value.Approval.ID, TaskID: value.Approval.TaskID, Kind: value.Kind,
		State: value.Approval.State, RequestedBy: value.RequestedBy,
		InvocationHash: value.Approval.InvocationHash, Approver: value.Approval.Approver,
		ExpiresAt: stampOptional(value.Approval.ExpiresAt), PolicyVersion: value.PolicyVersion,
		CreatedAt: stamp(value.Approval.CreatedAt),
	}
}

func (console *Console) registerApprovals() {
	console.add("GET", "/projects/{project_id}/approvals", "listApprovals", projectPath{}, []ApprovalQueueItemView{}, func(ctx *gin.Context, identity *Identity) (any, error) {
		items, err := console.Approval.List(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"))
		if err != nil {
			return nil, err
		}
		return viewAll(items, approvalQueueItemView), nil
	})
	console.add("POST", "/projects/{project_id}/approvals/{approval_id}/grant", "grantProjectApproval", projectApprovalPath{}, nil, func(ctx *gin.Context, identity *Identity) (any, error) {
		return nil, console.Approval.Decide(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"), ctx.Param("approval_id"), true)
	})
	console.add("POST", "/projects/{project_id}/approvals/{approval_id}/deny", "denyProjectApproval", projectApprovalPath{}, nil, func(ctx *gin.Context, identity *Identity) (any, error) {
		return nil, console.Approval.Decide(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"), ctx.Param("approval_id"), false)
	})
}
