package console

import (
	"encoding/json"
	"sort"

	"github.com/gin-gonic/gin"
	"github.com/yv1ing/SafeAgent/internal/evidence"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	service "github.com/yv1ing/SafeAgent/internal/service/console"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

type TaskSummaryView struct {
	ID                string  `json:"id" required:"true"`
	ProjectID         string  `json:"project_id" required:"true"`
	AgentKeyID        string  `json:"agent_key_id" required:"true"`
	Kind              string  `json:"kind" required:"true" enum:"main,auxiliary"`
	State             string  `json:"state" required:"true" enum:"open,ended"`
	Unresolved        bool    `json:"unresolved" required:"true"`
	Goal              string  `json:"goal" required:"true"`
	Verdict           string  `json:"verdict" required:"true" enum:"safe,unsafe,unknown"`
	Coverage          float64 `json:"coverage" required:"true"`
	CoverageThreshold float64 `json:"coverage_threshold" required:"true"`
	Risk              float64 `json:"risk" required:"true"`
	MaxSeverity       string  `json:"max_severity" required:"true"`
	AgentCount        int64   `json:"agent_count" required:"true"`
	CallCount         int64   `json:"call_count" required:"true"`
	ToolCallCount     int64   `json:"tool_call_count" required:"true"`
	FirstEventAt      string  `json:"first_event_at" required:"true"`
	LastEventAt       string  `json:"last_event_at" required:"true"`
	EndedAt           string  `json:"ended_at" required:"true"`
	Corrected         bool    `json:"corrected" required:"true"`
}

type TaskPage struct {
	Items []TaskSummaryView `json:"items" required:"true"`
	Next  *CursorView       `json:"next,omitempty"`
}

type TurnView struct {
	ID             string `json:"id" required:"true"`
	TaskID         string `json:"task_id" required:"true"`
	InstanceID     string `json:"agent_instance_id" required:"true"`
	Ordinal        int64  `json:"ordinal" required:"true"`
	State          string `json:"state" required:"true" enum:"open,ended"`
	Goal           string `json:"goal" required:"true"`
	DuplicateCount int64  `json:"duplicate_count" required:"true"`
	StartedAt      string `json:"started_at" required:"true"`
	EndedAt        string `json:"ended_at" required:"true"`
}

type AgentDefinitionView struct {
	ID           string `json:"id" required:"true"`
	ProjectID    string `json:"project_id" required:"true"`
	Fingerprint  string `json:"fingerprint" required:"true"`
	ClientFamily string `json:"client_family" required:"true"`
	Stable       bool   `json:"stable" required:"true"`
	FirstSeenAt  string `json:"first_seen_at" required:"true"`
	LastSeenAt   string `json:"last_seen_at" required:"true"`
}

type AgentDefinitionPage struct {
	Items []AgentDefinitionView `json:"items" required:"true"`
}

type AgentInstanceView struct {
	ID               string  `json:"id" required:"true"`
	ProjectID        string  `json:"project_id" required:"true"`
	TaskID           string  `json:"task_id" required:"true"`
	TurnID           string  `json:"turn_id" required:"true"`
	DefinitionID     string  `json:"definition_id" required:"true"`
	ParentInstanceID string  `json:"parent_instance_id" required:"true"`
	DelegationCallID string  `json:"delegation_call_id" required:"true"`
	Kind             string  `json:"kind" required:"true" enum:"main,subagent,auxiliary"`
	Origin           string  `json:"origin" required:"true" enum:"exact,native,content,none"`
	State            string  `json:"state" required:"true" enum:"open,ended,interrupted"`
	Coverage         float64 `json:"coverage" required:"true"`
	Risk             float64 `json:"risk" required:"true"`
	Verdict          string  `json:"verdict" required:"true" enum:"safe,unsafe,unknown"`
	MaxSeverity      string  `json:"max_severity" required:"true"`
	EventCount       int64   `json:"event_count" required:"true"`
	FirstEventAt     string  `json:"first_event_at" required:"true"`
	LastEventAt      string  `json:"last_event_at" required:"true"`
	EndedAt          string  `json:"ended_at" required:"true"`
}

type AgentInstancePage struct {
	Items []AgentInstanceView `json:"items" required:"true"`
}

type ToolCallView struct {
	ID                   string   `json:"id" required:"true"`
	TaskID               string   `json:"task_id" required:"true"`
	TurnID               string   `json:"turn_id" required:"true"`
	AgentInstanceID      string   `json:"agent_instance_id" required:"true"`
	ModelCallID          string   `json:"model_call_id" required:"true"`
	ToolCallID           string   `json:"tool_call_id" required:"true"`
	Name                 string   `json:"name" required:"true"`
	Kind                 string   `json:"kind" required:"true"`
	Execution            string   `json:"execution" required:"true" enum:"client,server,provider"`
	ArgumentsContent     string   `json:"arguments_content" required:"true"`
	ArgumentsHash        string   `json:"arguments_hash" required:"true"`
	Target               string   `json:"target" required:"true"`
	Sink                 string   `json:"sink" required:"true"`
	Lifecycle            string   `json:"lifecycle" required:"true"`
	ErrorCode            string   `json:"error_code" required:"true"`
	ResultID             string   `json:"result_id" required:"true"`
	ParentToolCallID     string   `json:"parent_tool_call_id" required:"true"`
	DelegationInstanceID string   `json:"delegation_instance_id" required:"true"`
	Capabilities         []string `json:"required_capabilities" required:"true"`
	CreatedAt            string   `json:"created_at" required:"true"`
	UpdatedAt            string   `json:"updated_at" required:"true"`
	EndedAt              string   `json:"ended_at" required:"true"`
}

type ToolResultView struct {
	ID                string `json:"id" required:"true"`
	TaskID            string `json:"task_id" required:"true"`
	TurnID            string `json:"turn_id" required:"true"`
	AgentInstanceID   string `json:"agent_instance_id" required:"true"`
	ModelCallID       string `json:"model_call_id" required:"true"`
	ToolCallID        string `json:"tool_call_id" required:"true"`
	ResultContent     string `json:"result_content" required:"true"`
	IsError           bool   `json:"is_error" required:"true"`
	MatchedToolCallID string `json:"matched_tool_call_id" required:"true"`
	Status            string `json:"status" required:"true" enum:"matched,unmatched,duplicate"`
	CreatedAt         string `json:"created_at" required:"true"`
}

type DecisionView struct {
	ID              string          `json:"id" required:"true"`
	TaskID          string          `json:"task_id" required:"true"`
	TurnID          string          `json:"turn_id" required:"true"`
	AgentInstanceID string          `json:"agent_instance_id" required:"true"`
	ActionID        string          `json:"action_id" required:"true"`
	ActionKind      string          `json:"action_kind" required:"true"`
	Gate            string          `json:"gate" required:"true"`
	Blocked         bool            `json:"blocked" required:"true"`
	Terminal        bool            `json:"terminal" required:"true"`
	Code            string          `json:"code" required:"true"`
	Severity        string          `json:"severity" required:"true"`
	Reason          string          `json:"reason" required:"true"`
	CallID          string          `json:"call_id" required:"true"`
	Checks          json.RawMessage `json:"checks" required:"true"`
	CreatedAt       string          `json:"created_at" required:"true"`
}

type ApprovalView struct {
	ID              string `json:"id" required:"true"`
	TaskID          string `json:"task_id" required:"true"`
	AgentInstanceID string `json:"agent_instance_id" required:"true"`
	ActionID        string `json:"action_id" required:"true"`
	InvocationHash  string `json:"invocation_hash" required:"true"`
	State           string `json:"state" required:"true" enum:"pending,granted,denied,consumed,expired"`
	Approver        string `json:"approver" required:"true"`
	ExpiresAt       string `json:"expires_at" required:"true"`
	ExecutionCount  int64  `json:"execution_count" required:"true"`
	CreatedAt       string `json:"created_at" required:"true"`
}

type TaskEventView struct {
	ValueIndexPartial bool            `json:"value_index_partial,omitempty"`
	ResultOverflow    bool            `json:"result_overflow,omitempty"`
	MatchReason       string          `json:"match_reason,omitempty"`
	ID                string          `json:"id" required:"true"`
	TaskID            string          `json:"task_id" required:"true"`
	TurnID            string          `json:"turn_id" required:"true"`
	InstanceID        string          `json:"agent_instance_id" required:"true"`
	Seq               int64           `json:"seq" required:"true"`
	Kind              string          `json:"kind" required:"true"`
	Boundary          string          `json:"boundary" required:"true"`
	Actor             string          `json:"actor" required:"true"`
	Principal         string          `json:"principal" required:"true"`
	CallID            string          `json:"call_id" required:"true"`
	ActionID          string          `json:"action_id" required:"true"`
	OccurredAt        string          `json:"occurred_at" required:"true"`
	Inputs            []string        `json:"inputs" required:"true"`
	Outputs           []string        `json:"outputs" required:"true"`
	Checks            []ledger.Check  `json:"checks" required:"true"`
	Payload           json.RawMessage `json:"payload,omitempty"`
	PrevHash          string          `json:"prev_hash" required:"true"`
	Hash              string          `json:"hash" required:"true"`
}

type TaskContentRefView struct {
	ID              string `json:"id" required:"true"`
	ObjectHash      string `json:"object_hash" required:"true"`
	TaskID          string `json:"task_id" required:"true"`
	InstanceID      string `json:"agent_instance_id" required:"true"`
	EventID         string `json:"event_id" required:"true"`
	Role            string `json:"role" required:"true"`
	MediaType       string `json:"media_type" required:"true"`
	Size            int64  `json:"size" required:"true"`
	Integrity       string `json:"integrity" required:"true"`
	Confidentiality string `json:"confidentiality" required:"true"`
	Assurance       string `json:"assurance" required:"true"`
}

type TaskContentRefContentView struct {
	ID              string `json:"id" required:"true"`
	MediaType       string `json:"media_type" required:"true"`
	Integrity       string `json:"integrity" required:"true"`
	Confidentiality string `json:"confidentiality" required:"true"`
	Content         string `json:"content" required:"true"`
	Opaque          bool   `json:"opaque"`
}

type TrajectoryLinkView struct {
	SourceTaskID  string `json:"source_task_id" required:"true"`
	TaskID        string `json:"task_id" required:"true"`
	SourceEventID string `json:"source_event_id,omitempty"`
	EventID       string `json:"event_id" required:"true"`
	SourceID      string `json:"source_id" required:"true"`
	TargetID      string `json:"target_id" required:"true"`
	Relation      string `json:"relation" required:"true"`
	Origin        string `json:"origin" required:"true"`
	SourceTool    string `json:"source_tool,omitempty"`
	TargetTool    string `json:"target_tool,omitempty"`
	Lifecycle     string `json:"lifecycle,omitempty"`
	CreatedAt     string `json:"created_at" required:"true"`
}

type TrajectoryView struct {
	Items     []TrajectoryLinkView `json:"items" required:"true"`
	Truncated bool                 `json:"truncated" required:"true"`
}

type TaskEdgeView struct {
	SourceTaskID  string  `json:"source_task_id,omitempty"`
	SourceEventID string  `json:"source_event_id,omitempty"`
	TaskID        string  `json:"task_id" required:"true"`
	From          string  `json:"src" required:"true"`
	To            string  `json:"dst" required:"true"`
	Relation      string  `json:"relation" required:"true"`
	Origin        string  `json:"origin" required:"true"`
	EventID       string  `json:"event_id" required:"true"`
	Confidence    float64 `json:"confidence" required:"true"`
	RuleVersion   string  `json:"rule_version" required:"true"`
}

type InstanceIntegrityView struct {
	InstanceID string `json:"agent_instance_id" required:"true"`
	Status     string `json:"status" required:"true"`
	Events     int64  `json:"events" required:"true"`
	Head       string `json:"head" required:"true"`
	BrokenAt   int64  `json:"broken_at,omitempty"`
	Error      string `json:"error,omitempty"`
}

type LineageAssignmentView struct {
	ID               string          `json:"id" required:"true"`
	CallID           string          `json:"call_id" required:"true"`
	TaskID           string          `json:"task_id" required:"true"`
	TurnID           string          `json:"turn_id" required:"true"`
	AgentInstanceID  string          `json:"agent_instance_id" required:"true"`
	ParentInstanceID string          `json:"parent_instance_id" required:"true"`
	ParentCallID     string          `json:"parent_call_id" required:"true"`
	ParentSource     string          `json:"parent_source" required:"true"`
	Origin           string          `json:"origin" required:"true"`
	Score            float64         `json:"score" required:"true"`
	Unresolved       bool            `json:"unresolved" required:"true"`
	Delegation       bool            `json:"delegation" required:"true"`
	DurationMicros   int64           `json:"duration_micros" required:"true"`
	Candidates       json.RawMessage `json:"candidates" required:"true"`
	Reasons          json.RawMessage `json:"reasons" required:"true"`
	RuleVersion      string          `json:"rule_version" required:"true"`
	CreatedAt        string          `json:"created_at" required:"true"`
}

type AnnotationView struct {
	ID          string `json:"id" required:"true"`
	TaskID      string `json:"task_id" required:"true"`
	ActorUserID string `json:"actor_user_id" required:"true"`
	Kind        string `json:"kind" required:"true" enum:"merge,split,reassign"`
	SubjectType string `json:"subject_type" required:"true" enum:"task,turn,call,agent_instance"`
	SubjectID   string `json:"subject_id" required:"true"`
	TargetID    string `json:"target_id" required:"true"`
	Reason      string `json:"reason" required:"true"`
	CreatedAt   string `json:"created_at" required:"true"`
}

type TaskDetailView struct {
	Summary     TaskSummaryView         `json:"summary" required:"true"`
	Turns       []TurnView              `json:"turns" required:"true"`
	Agents      []AgentInstanceView     `json:"agents" required:"true"`
	Calls       []CallView              `json:"calls" required:"true"`
	Events      []TaskEventView         `json:"events" required:"true"`
	Findings    []FindingView           `json:"findings" required:"true"`
	Content     []TaskContentRefView    `json:"content" required:"true"`
	Edges       []TaskEdgeView          `json:"edges" required:"true"`
	ToolCalls   []ToolCallView          `json:"tool_calls" required:"true"`
	ToolResults []ToolResultView        `json:"tool_results" required:"true"`
	Decisions   []DecisionView          `json:"decisions" required:"true"`
	Approvals   []ApprovalView          `json:"approvals" required:"true"`
	Assignments []LineageAssignmentView `json:"assignments" required:"true"`
	Annotations []AnnotationView        `json:"annotations" required:"true"`
	Corrected   bool                    `json:"corrected" required:"true"`
	Integrity   []InstanceIntegrityView `json:"integrity" required:"true"`
	Authority   IntegrityView           `json:"authority" required:"true"`
}

type LineageHealthView struct {
	Tasks                 int64   `json:"tasks" required:"true"`
	Unresolved            int64   `json:"unresolved" required:"true"`
	OpenTasks             int64   `json:"open_tasks" required:"true"`
	AgentCount            int64   `json:"agent_instances" required:"true"`
	Assignments           int64   `json:"assignments" required:"true"`
	UnresolvedAssignments int64   `json:"unresolved_assignments" required:"true"`
	Annotations           int64   `json:"annotations" required:"true"`
	AverageResolutionUS   float64 `json:"average_resolution_micros" required:"true"`
	P95ResolutionUS       float64 `json:"p95_resolution_micros" required:"true"`
}

type taskListInput struct {
	projectPath
	pageQuery
	State       string `query:"state" json:"-"`
	AgentKeyID  string `query:"agent_key_id" json:"-"`
	Kind        string `query:"kind" json:"-"`
	MinSeverity string `query:"min_severity" json:"-"`
}

type taskPath struct {
	ProjectID string `path:"project_id" json:"-" required:"true"`
	TaskID    string `path:"task_id" json:"-" required:"true"`
}

type annotationInput struct {
	taskPath
	Kind        string `json:"kind" required:"true" enum:"merge,split,reassign"`
	SubjectType string `json:"subject_type" required:"true" enum:"task,turn,call,agent_instance"`
	SubjectID   string `json:"subject_id" required:"true"`
	TargetID    string `json:"target_id" required:"true"`
	Reason      string `json:"reason" required:"true"`
}

type taskEventPath struct {
	taskPath
	EventID string `path:"event_id" json:"-" required:"true"`
}

type taskContentPath struct {
	taskPath
	ContentID string `path:"content_id" json:"-" required:"true"`
}

type approvalPath struct {
	taskPath
	ApprovalID string `path:"approval_id" json:"-" required:"true"`
}

type denyApprovalPath struct {
	approvalPath
	Reason string `query:"reason" json:"-"`
}

type edgePage struct {
	Items []TaskEdgeView `json:"items" required:"true"`
}

type agentListInput struct {
	projectPath
}

type agentInstanceListInput struct {
	projectPath
	DefinitionID string `query:"definition_id" json:"-"`
}

func taskSummaryView(value entity.Task, agents, calls, tools int64) TaskSummaryView {
	return TaskSummaryView{
		ID: value.ID, ProjectID: value.ProjectID, AgentKeyID: value.AgentKeyID, Kind: value.Kind,
		State: value.State, Unresolved: value.Unresolved, Goal: value.Goal,
		Verdict: value.Verdict, Coverage: value.Coverage, CoverageThreshold: value.CoverageThreshold,
		Risk: value.Risk, MaxSeverity: value.MaxSeverity,
		AgentCount: agents, CallCount: calls, ToolCallCount: tools,
		FirstEventAt: stamp(value.FirstEventAt), LastEventAt: stamp(value.LastEventAt), EndedAt: stampOptional(value.EndedAt),
	}
}

func turnView(value entity.Turn) TurnView {
	return TurnView{
		ID: value.ID, TaskID: value.TaskID, InstanceID: value.InstanceID,
		Ordinal: value.Ordinal, State: value.State, Goal: value.Goal,
		DuplicateCount: value.DuplicateCount, StartedAt: stamp(value.StartedAt), EndedAt: stampOptional(value.EndedAt),
	}
}

func agentDefinitionView(value entity.AgentDefinition) AgentDefinitionView {
	return AgentDefinitionView{
		ID: value.ID, ProjectID: value.ProjectID, Fingerprint: value.Fingerprint, ClientFamily: value.ClientFamily,
		Stable: value.Stable, FirstSeenAt: stamp(value.FirstSeenAt), LastSeenAt: stamp(value.LastSeenAt),
	}
}

func agentInstanceView(value entity.AgentInstance) AgentInstanceView {
	return AgentInstanceView{
		ID: value.ID, ProjectID: value.ProjectID, TaskID: value.TaskID, TurnID: value.TurnID,
		DefinitionID: value.DefinitionID, ParentInstanceID: value.ParentInstanceID,
		DelegationCallID: value.DelegationCallID, Kind: value.Kind, Origin: value.Origin, State: value.State,
		Coverage: value.Coverage, Risk: value.Risk, Verdict: value.Verdict, MaxSeverity: value.MaxSeverity,
		EventCount: value.EventCount, FirstEventAt: stamp(value.FirstEventAt), LastEventAt: stamp(value.LastEventAt),
		EndedAt: stampOptional(value.EndedAt),
	}
}

func toolCallView(value entity.ToolCall) ToolCallView {
	return ToolCallView{
		ID: value.ID, TaskID: value.TaskID, TurnID: value.TurnID, AgentInstanceID: value.AgentInstanceID,
		ModelCallID: value.ModelCallID, ToolCallID: value.ToolCallID, Name: value.Name, Kind: value.Kind,
		Execution: value.Execution, ArgumentsContent: value.ArgumentsContent, ArgumentsHash: value.ArgumentsHash,
		Target: value.Target, Sink: value.Sink, Lifecycle: value.Lifecycle, ErrorCode: value.ErrorCode,
		ResultID: value.ResultID, ParentToolCallID: value.ParentToolCallID, DelegationInstanceID: value.DelegationInstanceID,
		Capabilities: nonNil(value.RequiredCapabilities), CreatedAt: stamp(value.CreatedAt), UpdatedAt: stamp(value.UpdatedAt),
		EndedAt: stampOptional(value.EndedAt),
	}
}

func toolResultView(value entity.ToolResult) ToolResultView {
	return ToolResultView{
		ID: value.ID, TaskID: value.TaskID, TurnID: value.TurnID, AgentInstanceID: value.AgentInstanceID,
		ModelCallID: value.ModelCallID, ToolCallID: value.ToolCallID, ResultContent: value.ResultContent,
		IsError: value.IsError, MatchedToolCallID: value.MatchedToolCallID, Status: value.Status,
		CreatedAt: stamp(value.CreatedAt),
	}
}

func decisionView(value entity.Decision) DecisionView {
	return DecisionView{
		ID: value.ID, TaskID: value.TaskID, TurnID: value.TurnID, AgentInstanceID: value.AgentInstanceID,
		ActionID: value.ActionID, ActionKind: value.ActionKind, Gate: value.Gate, Blocked: value.Blocked,
		Terminal: value.Terminal, Code: value.Code, Severity: value.Severity, Reason: value.Reason,
		CallID: value.CallID, Checks: value.Checks, CreatedAt: stamp(value.CreatedAt),
	}
}

func approvalView(value entity.Approval) ApprovalView {
	return ApprovalView{
		ID: value.ID, TaskID: value.TaskID, AgentInstanceID: value.AgentInstanceID, ActionID: value.ActionID,
		InvocationHash: value.InvocationHash, State: value.State, Approver: value.Approver,
		ExpiresAt: stampOptional(value.ExpiresAt), ExecutionCount: value.ExecutionCount, CreatedAt: stamp(value.CreatedAt),
	}
}

func taskEventView(event ledger.Event, administrator bool) TaskEventView {
	view := TaskEventView{
		ID: event.ID, TaskID: event.TaskID, TurnID: event.TurnID, InstanceID: event.InstanceID,
		Seq: event.Seq, Kind: string(event.Kind), Boundary: string(event.Boundary), Actor: string(event.Actor),
		Principal: event.Principal, CallID: event.CallID, ActionID: event.ActionID, OccurredAt: stamp(event.At),
		Inputs: refIDs(event.Inputs), Outputs: refIDs(event.Outputs), Checks: nonNil(event.Checks),
		PrevHash: event.PrevHash, Hash: event.Hash,
	}
	switch event.Kind {
	case ledger.KindToolCallProposed:
		if payload, err := ledger.DecodePayload[ledger.ActionProposed](&event); err == nil {
			view.ValueIndexPartial, view.ResultOverflow = payload.ValueIndexPartial, payload.ResultOverflow
		}
	case ledger.KindToolResultObserved:
		if payload, err := ledger.DecodePayload[ledger.ToolResultObserved](&event); err == nil {
			view.ValueIndexPartial, view.MatchReason = payload.ValueIndexPartial, payload.MatchReason
		}
	}
	if administrator {
		view.Payload = event.Payload
	}
	return view
}

func taskContentRefView(value entity.ContentRef) TaskContentRefView {
	return TaskContentRefView{
		ID: value.ID, ObjectHash: value.ObjectHash, TaskID: value.TaskID, InstanceID: value.InstanceID,
		EventID: value.EventID, Role: value.Role, MediaType: value.MediaType, Size: value.Size,
		Integrity: value.Integrity, Confidentiality: value.Confidentiality, Assurance: value.Assurance,
	}
}

func taskEdgeView(value ledger.Edge) TaskEdgeView {
	return TaskEdgeView{
		SourceTaskID: value.SourceTaskID, SourceEventID: value.SourceEventID,
		TaskID: value.TaskID, From: value.From, To: value.To, Relation: value.Relation, Origin: value.Origin,
		EventID: value.EventID, Confidence: value.Confidence, RuleVersion: value.RuleVersion,
	}
}

func (console *Console) registerTasks() {
	console.add("GET", "/projects/{project_id}/tasks", "listTasks", taskListInput{}, TaskPage{}, func(ctx *gin.Context, identity *Identity) (any, error) {
		position, err := cursor(ctx)
		if err != nil {
			return nil, err
		}
		page, err := console.Task.List(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"), service.TaskFilter{
			State: ctx.Query("state"), AgentKeyID: ctx.Query("agent_key_id"), Kind: ctx.Query("kind"), MinSeverity: ctx.Query("min_severity"),
		}, position)
		if err != nil {
			return nil, err
		}
		items := make([]TaskSummaryView, 0, len(page.Items))
		for _, summary := range page.Items {
			view := taskSummaryView(summary.Task, summary.Agents, summary.Calls, summary.Tools)
			view.Corrected = summary.Corrected
			items = append(items, view)
		}
		return TaskPage{Items: items, Next: cursorView(page.Next)}, nil
	})
	console.add("GET", "/projects/{project_id}/tasks/{task_id}", "getTask", taskPath{}, TaskDetailView{}, func(ctx *gin.Context, identity *Identity) (any, error) {
		detail, err := console.Task.Get(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"), ctx.Param("task_id"))
		if err != nil {
			return nil, err
		}
		return taskDetailView(detail, identity.User.Administrator), nil
	})
	console.add("GET", "/projects/{project_id}/tasks/{task_id}/events", "getTaskEvents", taskPath{}, []TaskEventView{}, func(ctx *gin.Context, identity *Identity) (any, error) {
		detail, err := console.Task.Get(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"), ctx.Param("task_id"))
		if err != nil {
			return nil, err
		}
		return viewAll(detail.Events, func(event *ledger.Event) TaskEventView {
			return taskEventView(*event, identity.User.Administrator)
		}), nil
	})
	console.add("GET", "/projects/{project_id}/tasks/{task_id}/coverage", "getTaskCoverage", taskPath{}, []InstanceIntegrityView{}, func(ctx *gin.Context, identity *Identity) (any, error) {
		detail, err := console.Task.Get(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"), ctx.Param("task_id"))
		if err != nil {
			return nil, err
		}
		return viewAll(detail.Integrity, func(value *service.InstanceIntegrity) InstanceIntegrityView {
			return InstanceIntegrityView{InstanceID: value.InstanceID, Status: value.Report.Status, Events: value.Report.Events, Head: value.Report.Head, BrokenAt: value.Report.BrokenAt, Error: value.Report.Error}
		}), nil
	})
	console.add("GET", "/projects/{project_id}/tasks/{task_id}/trajectory", "getTaskTrajectory", taskPath{}, TrajectoryView{}, func(ctx *gin.Context, identity *Identity) (any, error) {
		links, truncated, err := console.Task.Trajectory(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"), ctx.Param("task_id"))
		if err != nil {
			return nil, err
		}
		return TrajectoryView{Truncated: truncated, Items: viewAll(links, func(link *entity.TrajectoryLink) TrajectoryLinkView {
			return TrajectoryLinkView{
				SourceTaskID: link.SourceTaskID, TaskID: link.TaskID, SourceEventID: link.SourceEventID, EventID: link.EventID,
				SourceID: link.SourceID, TargetID: link.TargetID, Relation: link.Relation, Origin: link.Origin,
				SourceTool: link.SourceTool, TargetTool: link.TargetTool, Lifecycle: link.Lifecycle, CreatedAt: stamp(link.CreatedAt),
			}
		})}, nil
	})
	console.add("GET", "/projects/{project_id}/tasks/{task_id}/why/{event_id}", "getTaskWhy", taskEventPath{}, edgePage{}, func(ctx *gin.Context, identity *Identity) (any, error) {
		edges, err := console.Task.Why(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"), ctx.Param("task_id"), ctx.Param("event_id"))
		if err != nil {
			return nil, err
		}
		return edgePage{Items: viewAll(edges, func(edge *ledger.Edge) TaskEdgeView { return taskEdgeView(*edge) })}, nil
	})
	console.add("GET", "/projects/{project_id}/tasks/{task_id}/blast/{content_id}", "getTaskBlast", taskContentPath{}, edgePage{}, func(ctx *gin.Context, identity *Identity) (any, error) {
		edges, err := console.Task.Blast(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"), ctx.Param("task_id"), ctx.Param("content_id"))
		if err != nil {
			return nil, err
		}
		return edgePage{Items: viewAll(edges, func(edge *ledger.Edge) TaskEdgeView { return taskEdgeView(*edge) })}, nil
	})
	console.add("GET", "/projects/{project_id}/tasks/{task_id}/content/{content_id}", "getTaskContent", taskContentPath{}, TaskContentRefContentView{}, func(ctx *gin.Context, identity *Identity) (any, error) {
		reference, content, err := console.Task.Content(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"), ctx.Param("content_id"))
		if err != nil {
			return nil, err
		}
		console.recordOperation(ctx, "readTaskContent", identity)
		view := TaskContentRefContentView{
			ID: reference.ID, MediaType: reference.MediaType, Integrity: reference.Integrity,
			Confidentiality: reference.Confidentiality, Content: string(content),
		}
		if reference.Assurance == "opaque" {
			view.Opaque = true
		}
		return view, nil
	})
	console.add("GET", "/projects/{project_id}/tasks/{task_id}/bundle", "getTaskBundle", taskPath{}, evidence.Bundle{}, func(ctx *gin.Context, identity *Identity) (any, error) {
		return console.Task.Bundle(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"), ctx.Param("task_id"))
	})
	console.add("POST", "/projects/{project_id}/tasks/{task_id}/approvals/{approval_id}/grant", "grantApproval", approvalPath{}, nil, func(ctx *gin.Context, identity *Identity) (any, error) {
		if err := console.Task.Approve(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"), ctx.Param("task_id"), ctx.Param("approval_id")); err != nil {
			return nil, err
		}
		return nil, nil
	})
	console.add("POST", "/projects/{project_id}/tasks/{task_id}/approvals/{approval_id}/deny", "denyApproval", denyApprovalPath{}, nil, func(ctx *gin.Context, identity *Identity) (any, error) {
		if err := console.Task.Deny(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"), ctx.Param("task_id"), ctx.Param("approval_id"), ctx.Query("reason")); err != nil {
			return nil, err
		}
		return nil, nil
	})
	console.add("POST", "/projects/{project_id}/tasks/{task_id}/close", "closeTask", taskPath{}, nil, func(ctx *gin.Context, identity *Identity) (any, error) {
		if err := console.Task.Close(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"), ctx.Param("task_id")); err != nil {
			return nil, err
		}
		return nil, nil
	})
	console.add("POST", "/projects/{project_id}/tasks/{task_id}/rebuild", "rebuildTask", taskPath{}, nil, func(ctx *gin.Context, identity *Identity) (any, error) {
		if err := console.Task.Rebuild(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"), ctx.Param("task_id")); err != nil {
			return nil, err
		}
		return nil, nil
	})
	console.add("GET", "/projects/{project_id}/tasks/{task_id}/annotations", "listTaskAnnotations", taskPath{}, []AnnotationView{}, func(ctx *gin.Context, identity *Identity) (any, error) {
		values, err := console.Task.Annotations(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"), ctx.Param("task_id"))
		if err != nil {
			return nil, err
		}
		return viewAll(values, func(value *entity.Annotation) AnnotationView { return annotationView(*value) }), nil
	})
	console.add("POST", "/projects/{project_id}/tasks/{task_id}/annotations", "createTaskAnnotation", annotationInput{}, AnnotationView{}, func(ctx *gin.Context, identity *Identity) (any, error) {
		var input annotationInput
		if err := decode(ctx, &input); err != nil {
			return nil, err
		}
		value, err := console.Task.Annotate(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"), ctx.Param("task_id"), service.AnnotationInput{
			Kind: input.Kind, SubjectType: input.SubjectType, SubjectID: input.SubjectID,
			TargetID: input.TargetID, Reason: input.Reason,
		})
		if err != nil {
			return nil, err
		}
		return annotationView(*value), nil
	})
	console.add("GET", "/projects/{project_id}/agents", "listAgents", agentListInput{}, AgentDefinitionPage{}, func(ctx *gin.Context, identity *Identity) (any, error) {
		values, err := console.Agent.Definitions(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"))
		if err != nil {
			return nil, err
		}
		return AgentDefinitionPage{Items: viewAll(values, func(value *entity.AgentDefinition) AgentDefinitionView { return agentDefinitionView(*value) })}, nil
	})
	console.add("GET", "/projects/{project_id}/agent-instances", "listAgentInstances", agentInstanceListInput{}, AgentInstancePage{}, func(ctx *gin.Context, identity *Identity) (any, error) {
		values, err := console.Agent.Instances(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"), ctx.Query("definition_id"))
		if err != nil {
			return nil, err
		}
		return AgentInstancePage{Items: viewAll(values, func(value *entity.AgentInstance) AgentInstanceView { return agentInstanceView(*value) })}, nil
	})
	console.add("GET", "/projects/{project_id}/lineage/health", "getLineageHealth", agentListInput{}, LineageHealthView{}, func(ctx *gin.Context, identity *Identity) (any, error) {
		health, err := console.Task.Health(ctx.Request.Context(), identity.actor(), ctx.Param("project_id"))
		if err != nil {
			return nil, err
		}
		return LineageHealthView{
			Tasks: health.Tasks, Unresolved: health.Unresolved, OpenTasks: health.OpenTasks,
			AgentCount: health.AgentCount, Assignments: health.Assignments,
			UnresolvedAssignments: health.UnresolvedAssignments, Annotations: health.Annotations,
			AverageResolutionUS: health.AverageResolutionUS, P95ResolutionUS: health.P95ResolutionUS,
		}, nil
	})
}

func taskDetailView(detail *service.TaskDetail, administrator bool) TaskDetailView {
	agents, calls, tools := int64(len(detail.Instances)), int64(len(detail.Calls)), int64(len(detail.ToolCalls))
	integrity := make([]InstanceIntegrityView, 0, len(detail.Integrity))
	for _, value := range detail.Integrity {
		integrity = append(integrity, InstanceIntegrityView{InstanceID: value.InstanceID, Status: value.Report.Status, Events: value.Report.Events, Head: value.Report.Head, BrokenAt: value.Report.BrokenAt, Error: value.Report.Error})
	}
	edges := make([]TaskEdgeView, 0, len(detail.Edges))
	for _, edge := range detail.Edges {
		edges = append(edges, taskEdgeView(edge))
	}
	sort.SliceStable(edges, func(left, right int) bool { return edges[left].Relation < edges[right].Relation })
	summary := taskSummaryView(*detail.Task, agents, calls, tools)
	summary.Corrected = detail.Corrected
	return TaskDetailView{
		Summary:     summary,
		Turns:       viewAll(detail.Turns, func(value *entity.Turn) TurnView { return turnView(*value) }),
		Agents:      viewAll(detail.Instances, func(value *entity.AgentInstance) AgentInstanceView { return agentInstanceView(*value) }),
		Calls:       viewAll(detail.Calls, func(call *entity.Call) CallView { return callView(*call) }),
		Events:      viewAll(detail.Events, func(event *ledger.Event) TaskEventView { return taskEventView(*event, administrator) }),
		Findings:    viewAll(detail.Findings, func(finding *entity.Finding) FindingView { return storedFindingView(*finding) }),
		Content:     viewAll(detail.Content, func(reference *entity.ContentRef) TaskContentRefView { return taskContentRefView(*reference) }),
		Edges:       edges,
		ToolCalls:   viewAll(detail.ToolCalls, func(value *entity.ToolCall) ToolCallView { return toolCallView(*value) }),
		ToolResults: viewAll(detail.ToolResults, func(value *entity.ToolResult) ToolResultView { return toolResultView(*value) }),
		Decisions:   viewAll(detail.Decisions, func(value *entity.Decision) DecisionView { return decisionView(*value) }),
		Approvals:   viewAll(detail.Approvals, func(value *entity.Approval) ApprovalView { return approvalView(*value) }),
		Assignments: viewAll(detail.Assignments, func(value *entity.LineageAssignment) LineageAssignmentView { return lineageAssignmentView(*value) }),
		Annotations: viewAll(detail.Annotations, func(value *entity.Annotation) AnnotationView { return annotationView(*value) }),
		Corrected:   detail.Corrected,
		Integrity:   integrity,
		Authority: IntegrityView{
			Status: detail.Authority.Status, Events: detail.Authority.Events, Head: detail.Authority.Head,
			BrokenAt: detail.Authority.BrokenAt, Error: detail.Authority.Error,
		},
	}
}

func lineageAssignmentView(value entity.LineageAssignment) LineageAssignmentView {
	candidates := value.Candidates
	if len(candidates) == 0 {
		candidates = json.RawMessage(`[]`)
	}
	reasons := value.Reasons
	if len(reasons) == 0 {
		reasons = json.RawMessage(`[]`)
	}
	return LineageAssignmentView{
		ID: value.ID, CallID: value.CallID, TaskID: value.TaskID, TurnID: value.TurnID,
		AgentInstanceID: value.AgentInstanceID, ParentInstanceID: value.ParentInstanceID,
		ParentCallID: value.ParentCallID, ParentSource: value.ParentSource, Origin: value.Origin, Score: value.Score,
		Unresolved: value.Unresolved, Delegation: value.Delegation,
		DurationMicros: value.DurationMicros,
		Candidates:     candidates, Reasons: reasons, RuleVersion: value.RuleVersion,
		CreatedAt: stamp(value.CreatedAt),
	}
}

func annotationView(value entity.Annotation) AnnotationView {
	return AnnotationView{
		ID: value.ID, TaskID: value.TaskID, ActorUserID: value.ActorUserID, Kind: value.Kind,
		SubjectType: value.SubjectType, SubjectID: value.SubjectID, TargetID: value.TargetID,
		Reason: value.Reason, CreatedAt: stamp(value.CreatedAt),
	}
}
