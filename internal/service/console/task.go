package console

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/yv1ing/SafeAgent/internal/authority"
	"github.com/yv1ing/SafeAgent/internal/evidence"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/service/access"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
)

type TaskService struct {
	store *repository.Store
}

func NewTaskService(store *repository.Store) *TaskService { return &TaskService{store: store} }

type TaskFilter struct {
	State       string
	AgentKeyID  string
	Kind        string
	MinSeverity string
}

// TaskSummary is one row of the task list. Counts are computed over the corrected view, so a
// reassigned call is counted once, in the task view that displays it.
type TaskSummary struct {
	Task       entity.Task
	Agents     int64
	Calls      int64
	Tools      int64
	Corrected  bool
	PositionAt time.Time
	PositionID string
}

func (service *TaskService) List(ctx context.Context, actor access.Actor, projectID string, filter TaskFilter, cursor Cursor) (Page[TaskSummary], error) {
	if err := actor.RequireProject(ctx, service.store, projectID); err != nil {
		return Page[TaskSummary]{}, err
	}
	kind := filter.Kind
	if kind == "" {
		kind = "main"
	}
	state, unresolved := filter.State, false
	if state == "unresolved" {
		state, unresolved = "", true
	}
	rows, err := service.store.Tasks(ctx, projectID, repository.TaskFilter{
		State: state, Unresolved: unresolved, AgentKeyID: filter.AgentKeyID, Kind: kind,
		MinSeverity: filter.MinSeverity, Before: cursor.Before, BeforeID: cursor.BeforeID, Limit: cursor.Fetch(),
	})
	if err != nil {
		return Page[TaskSummary]{}, err
	}
	annotations, err := service.store.ProjectAnnotations(ctx, projectID, 5000)
	if err != nil {
		return Page[TaskSummary]{}, err
	}
	items := make([]TaskSummary, 0, len(rows))
	for _, row := range rows {
		summary := TaskSummary{Task: row, PositionAt: row.LastEventAt, PositionID: row.ID}
		if len(annotations) > 0 && touchesCorrection(row.ID, annotations) {
			detail, err := service.correctedDetail(ctx, projectID, row.ID, annotations, false)
			if err != nil {
				return Page[TaskSummary]{}, err
			}
			summary.Task = *detail.Task
			summary.Agents = int64(len(detail.Instances))
			summary.Calls = int64(len(detail.Calls))
			summary.Tools = int64(len(detail.ToolCalls))
			summary.Corrected = true
		} else {
			summary.Agents, err = service.store.CountTaskRows(ctx, projectID, row.ID, "agent_instances")
			if err != nil {
				return Page[TaskSummary]{}, err
			}
			summary.Calls, err = service.store.CountTaskRows(ctx, projectID, row.ID, "model_calls")
			if err != nil {
				return Page[TaskSummary]{}, err
			}
			summary.Tools, err = service.store.CountTaskRows(ctx, projectID, row.ID, "tool_calls")
			if err != nil {
				return Page[TaskSummary]{}, err
			}
		}
		items = append(items, summary)
	}
	return Paginate(items, cursor, func(item TaskSummary) Position {
		return Position{At: item.PositionAt, ID: item.PositionID}
	}), nil
}

func touchesCorrection(taskID string, annotations []entity.Annotation) bool {
	view := newCorrection(taskID, annotations)
	for _, annotation := range annotations {
		if view.relevant(annotation) {
			return true
		}
	}
	return false
}

type InstanceIntegrity struct {
	InstanceID string
	Report     ledger.ChainReport
}

type TaskDetail struct {
	Task        *entity.Task
	Turns       []entity.Turn
	Instances   []entity.AgentInstance
	Calls       []entity.Call
	Events      []ledger.Event
	Findings    []entity.Finding
	Content     []entity.ContentRef
	Edges       []ledger.Edge
	ToolCalls   []entity.ToolCall
	ToolResults []entity.ToolResult
	Decisions   []entity.Decision
	Approvals   []entity.Approval
	Assignments []entity.LineageAssignment
	Annotations []entity.Annotation
	Corrected   bool
	Integrity   []InstanceIntegrity
	Authority   ledger.ChainReport
}

func (service *TaskService) verifyAuthorities(ctx context.Context, projectID string, taskIDs ...string) ledger.ChainReport {
	report := ledger.ChainReport{Status: ledger.StatusVerified}
	seen := map[string]bool{}
	for _, taskID := range taskIDs {
		if taskID == "" || seen[taskID] {
			continue
		}
		seen[taskID] = true
		current, err := service.store.VerifyAuthority(ctx, projectID, taskID)
		if err != nil {
			report.Status = ledger.StatusUnavailable
			report.Error = err.Error()
			return report
		}
		report.Events += current.Events
		if current.Head != "" {
			report.Head = current.Head
		}
		if current.Status == ledger.StatusBroken || current.Status == ledger.StatusIncomplete || current.Status == ledger.StatusUnavailable {
			report.Status = current.Status
			report.BrokenAt = current.BrokenAt
			report.Error = current.Error
			return report
		}
		if current.Status == ledger.StatusInProgress {
			report.Status = ledger.StatusInProgress
		}
	}
	return report
}

func (service *TaskService) Get(ctx context.Context, actor access.Actor, projectID, taskID string) (*TaskDetail, error) {
	if err := actor.RequireProject(ctx, service.store, projectID); err != nil {
		return nil, err
	}
	annotations, err := service.store.ProjectAnnotations(ctx, projectID, 5000)
	if err != nil {
		return nil, err
	}
	if len(annotations) > 0 && touchesCorrection(taskID, annotations) {
		return service.correctedDetail(ctx, projectID, taskID, annotations, true)
	}
	task, err := service.store.Task(ctx, projectID, taskID)
	if err != nil {
		return nil, access.Translate(err)
	}
	turns, err := service.store.TurnsOfTask(ctx, projectID, taskID)
	if err != nil {
		return nil, err
	}
	instances, err := service.store.InstancesOfTask(ctx, projectID, taskID)
	if err != nil {
		return nil, err
	}
	calls, err := service.store.CallsOfTask(ctx, projectID, taskID)
	if err != nil {
		return nil, err
	}
	events, err := service.store.TaskEvents(ctx, projectID, taskID)
	if err != nil {
		return nil, err
	}
	findings, err := service.store.FindingsOfTask(ctx, projectID, taskID)
	if err != nil {
		return nil, err
	}
	content, err := service.store.ContentRefsOfTask(ctx, projectID, taskID)
	if err != nil {
		return nil, err
	}
	edges, err := service.store.LineageEdgesOfTask(ctx, projectID, taskID)
	if err != nil {
		return nil, err
	}
	toolCalls, err := service.store.ToolCallsOfTask(ctx, projectID, taskID)
	if err != nil {
		return nil, err
	}
	toolResults, err := service.store.ToolResultsOfTask(ctx, projectID, taskID)
	if err != nil {
		return nil, err
	}
	decisions, err := service.store.DecisionsOfTask(ctx, projectID, taskID)
	if err != nil {
		return nil, err
	}
	approvals, err := service.store.ApprovalsOfTask(ctx, projectID, taskID)
	if err != nil {
		return nil, err
	}
	callIDs := make([]string, 0, len(calls))
	for _, call := range calls {
		callIDs = append(callIDs, call.ID)
	}
	assignments, err := service.store.AssignmentsOfCalls(ctx, projectID, callIDs)
	if err != nil {
		return nil, err
	}
	integrity := make([]InstanceIntegrity, 0, len(instances))
	for _, instance := range instances {
		report, err := service.store.VerifyInstance(ctx, projectID, instance.ID)
		if err != nil {
			report = ledger.ChainReport{Status: ledger.StatusUnavailable, Error: err.Error()}
		}
		integrity = append(integrity, InstanceIntegrity{InstanceID: instance.ID, Report: report})
	}
	authority := service.verifyAuthorities(ctx, projectID, taskID)
	return &TaskDetail{
		Task: task, Turns: turns, Instances: instances, Calls: calls, Events: events,
		Findings: findings, Content: content, Edges: edges, ToolCalls: toolCalls,
		ToolResults: toolResults, Decisions: decisions, Approvals: approvals,
		Assignments: assignments, Integrity: integrity, Authority: authority,
	}, nil
}

func (service *TaskService) Trajectory(ctx context.Context, actor access.Actor, projectID, taskID string) ([]entity.TrajectoryLink, bool, error) {
	if err := actor.RequireProject(ctx, service.store, projectID); err != nil {
		return nil, false, err
	}
	links, truncated, err := service.store.Trajectory(ctx, projectID, taskID)
	if err != nil {
		return nil, false, access.Translate(err)
	}
	return links, truncated, nil
}

func (service *TaskService) Why(ctx context.Context, actor access.Actor, projectID, taskID, eventID string) ([]ledger.Edge, error) {
	return service.slice(ctx, actor, projectID, taskID, eventID, true)
}

func (service *TaskService) Blast(ctx context.Context, actor access.Actor, projectID, taskID, contentID string) ([]ledger.Edge, error) {
	return service.slice(ctx, actor, projectID, taskID, contentID, false)
}

func (service *TaskService) slice(ctx context.Context, actor access.Actor, projectID, taskID, id string, backward bool) ([]ledger.Edge, error) {
	if err := actor.RequireProject(ctx, service.store, projectID); err != nil {
		return nil, err
	}
	annotations, err := service.store.ProjectAnnotations(ctx, projectID, 5000)
	if err != nil {
		return nil, err
	}
	if touchesCorrection(taskID, annotations) {
		detail, err := service.correctedDetail(ctx, projectID, taskID, annotations, false)
		if err != nil {
			return nil, err
		}
		if backward {
			for _, event := range detail.Events {
				if event.ID == id {
					return ledger.Slice(detail.Edges, cmp.Or(event.ActionID, id), true), nil
				}
			}
		} else {
			for _, ref := range detail.Content {
				if ref.ID == id {
					return ledger.Slice(detail.Edges, id, false), nil
				}
			}
		}
		return nil, access.NotFound()
	}
	anchor, err := service.store.LineageAnchor(ctx, projectID, taskID, id, backward)
	if err != nil {
		return nil, access.Translate(err)
	}
	edges, err := service.store.LineageEdgesOfTask(ctx, projectID, taskID)
	if err != nil {
		return nil, err
	}
	return ledger.Slice(edges, anchor, backward), nil
}

func (service *TaskService) Content(ctx context.Context, actor access.Actor, projectID, contentID string) (*entity.ContentRef, []byte, error) {
	if err := actor.RequireProjectRole(ctx, service.store, projectID, access.Admin); err != nil {
		return nil, nil, err
	}
	reference, content, err := service.store.ContentRef(ctx, projectID, contentID)
	if err != nil {
		return nil, nil, access.Translate(err)
	}
	return reference, content, nil
}

func (service *TaskService) Bundle(ctx context.Context, actor access.Actor, projectID, taskID string) (evidence.Bundle, error) {
	if err := actor.RequireProjectRole(ctx, service.store, projectID, access.Admin); err != nil {
		return evidence.Bundle{}, err
	}
	bundle, err := service.store.EvidenceBundle(ctx, projectID, taskID)
	if err != nil {
		return evidence.Bundle{}, access.Translate(err)
	}
	detail, _ := json.Marshal(map[string]string{"task_id": taskID})
	if err := service.store.RecordOperation(ctx, &entity.OperationLog{
		ID: ledger.NewID("op"), UserID: actor.UserID, Action: "task.export_bundle",
		ProjectID: projectID, Detail: detail, CreatedAt: time.Now().UTC(),
	}); err != nil {
		return evidence.Bundle{}, access.Translate(err)
	}
	return bundle, nil
}

func (service *TaskService) Approve(ctx context.Context, actor access.Actor, projectID, taskID, approvalID string) error {
	if err := actor.RequireProjectRole(ctx, service.store, projectID, access.Approver); err != nil {
		return err
	}
	approval, found, err := service.store.Approval(ctx, projectID, taskID, approvalID)
	if err != nil {
		return access.Translate(err)
	}
	if !found {
		return access.Translate(repository.ErrNotFound)
	}
	if err := actor.RequireDecider(approval.RequestedBy); err != nil {
		return err
	}
	if approval.State != "pending" {
		return access.Conflict("approval_not_pending")
	}
	if approval.ExpiresAt == nil {
		return access.Conflict("approval_expired")
	}
	if !approval.ExpiresAt.After(time.Now().UTC()) {
		return access.Conflict("approval_expired")
	}
	payload := ledger.ApprovalGranted{
		ApprovalID: approvalID, Approver: actor.UserID, ExpiresAt: *approval.ExpiresAt,
		InvocationHash: approval.InvocationHash,
	}
	err = service.store.AppendApproval(ctx, projectID, taskID, actor.UserID, string(ledger.KindApprovalGranted), payload)
	if errors.Is(err, authority.ErrNotPending) || errors.Is(err, authority.ErrConsumed) {
		return access.Conflict("approval_not_pending")
	}
	if errors.Is(err, repository.ErrTaskNotOpen) {
		return access.Conflict("task_not_open")
	}
	return access.Translate(err)
}

func (service *TaskService) Deny(ctx context.Context, actor access.Actor, projectID, taskID, approvalID, reason string) error {
	if err := actor.RequireProjectRole(ctx, service.store, projectID, access.Approver); err != nil {
		return err
	}
	approval, found, err := service.store.Approval(ctx, projectID, taskID, approvalID)
	if err != nil {
		return access.Translate(err)
	}
	if !found {
		return access.Translate(repository.ErrNotFound)
	}
	if err := actor.RequireDecider(approval.RequestedBy); err != nil {
		return err
	}
	if approval.State != "pending" {
		return access.Conflict("approval_not_pending")
	}
	err = service.store.AppendApproval(ctx, projectID, taskID, actor.UserID, string(ledger.KindApprovalDenied), ledger.ApprovalDenied{ApprovalID: approvalID, Reason: reason})
	if errors.Is(err, authority.ErrNotPending) || errors.Is(err, authority.ErrConsumed) {
		return access.Conflict("approval_not_pending")
	}
	if errors.Is(err, repository.ErrTaskNotOpen) {
		return access.Conflict("task_not_open")
	}
	return access.Translate(err)
}

func (service *TaskService) Close(ctx context.Context, actor access.Actor, projectID, taskID string) error {
	if err := actor.RequireProjectRole(ctx, service.store, projectID, access.Admin); err != nil {
		return err
	}
	err := service.store.CloseTask(ctx, projectID, taskID, actor.UserID)
	switch {
	case errors.Is(err, repository.ErrTaskNotOpen):
		return access.Conflict("task_not_open")
	case errors.Is(err, repository.ErrTaskBusy):
		return access.Conflict("task_busy")
	}
	return access.Translate(err)
}

func (service *TaskService) Rebuild(ctx context.Context, actor access.Actor, projectID, taskID string) error {
	if err := actor.RequireProjectRole(ctx, service.store, projectID, access.Admin); err != nil {
		return err
	}
	return access.Translate(service.store.RebuildTask(ctx, projectID, taskID))
}

type AgentService struct {
	store *repository.Store
}

func NewAgentService(store *repository.Store) *AgentService { return &AgentService{store: store} }

func (service *AgentService) Definitions(ctx context.Context, actor access.Actor, projectID string) ([]entity.AgentDefinition, error) {
	if err := actor.RequireProject(ctx, service.store, projectID); err != nil {
		return nil, err
	}
	return service.store.AgentDefinitions(ctx, projectID, 200)
}

func (service *AgentService) Instances(ctx context.Context, actor access.Actor, projectID, definitionID string) ([]entity.AgentInstance, error) {
	if err := actor.RequireProject(ctx, service.store, projectID); err != nil {
		return nil, err
	}
	return service.store.AgentInstances(ctx, projectID, definitionID, 200)
}

type LineageHealth struct {
	Tasks                 int64
	Unresolved            int64
	OpenTasks             int64
	AgentCount            int64
	Assignments           int64
	UnresolvedAssignments int64
	Annotations           int64
	AverageResolutionUS   float64
	P95ResolutionUS       float64
}

func (service *TaskService) Health(ctx context.Context, actor access.Actor, projectID string) (LineageHealth, error) {
	if err := actor.RequireProject(ctx, service.store, projectID); err != nil {
		return LineageHealth{}, err
	}
	return service.store.LineageHealth(ctx, projectID)
}
