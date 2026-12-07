package ledger

import (
	"encoding/json"
	"time"

	"github.com/yv1ing/SafeAgent/internal/classify"
)

type TaskStarted struct {
	ProjectID  string        `json:"project_id"`
	AgentKeyID string        `json:"agent_key_id"`
	Kind       string        `json:"kind"`
	Goal       string        `json:"goal,omitempty"`
	StartedAt  time.Time     `json:"started_at"`
	Lane       classify.Lane `json:"lane,omitempty"`
}

type TaskEnded struct {
	Outcome string `json:"outcome"`
	Reason  string `json:"reason,omitempty"`
}

type TurnStarted struct {
	TaskID    string    `json:"task_id"`
	TurnID    string    `json:"turn_id"`
	Ordinal   int64     `json:"ordinal"`
	Goal      string    `json:"goal,omitempty"`
	StartedAt time.Time `json:"started_at"`
}

type TurnEnded struct {
	Outcome string `json:"outcome,omitempty"`
}

type InstanceStarted struct {
	TaskID           string `json:"task_id"`
	TurnID           string `json:"turn_id"`
	DefinitionID     string `json:"definition_id"`
	Kind             string `json:"kind"`
	ParentInstanceID string `json:"parent_instance_id,omitempty"`
	DelegationCallID string `json:"delegation_call_id,omitempty"`
	Origin           string `json:"origin"`
}

type InstanceEnded struct {
	Outcome string `json:"outcome,omitempty"`
}

type LineageReason struct {
	Code   string  `json:"code"`
	Detail string  `json:"detail,omitempty"`
	Weight float64 `json:"weight,omitempty"`
}

type LineageCandidate struct {
	CallID     string          `json:"call_id"`
	TaskID     string          `json:"task_id,omitempty"`
	TurnID     string          `json:"turn_id,omitempty"`
	InstanceID string          `json:"agent_instance_id,omitempty"`
	Score      float64         `json:"score"`
	Lead       float64         `json:"lead,omitempty"`
	Reasons    []LineageReason `json:"reasons,omitempty"`
}

type LineageResolved struct {
	CallID           string          `json:"call_id"`
	TaskID           string          `json:"task_id"`
	TurnID           string          `json:"turn_id"`
	InstanceID       string          `json:"agent_instance_id"`
	ParentInstanceID string          `json:"parent_instance_id,omitempty"`
	ParentCallID     string          `json:"parent_call_id,omitempty"`
	Origin           string          `json:"origin"`
	Score            float64         `json:"score"`
	Delegation       bool            `json:"delegation,omitempty"`
	Rejoined         bool            `json:"rejoined,omitempty"`
	Reasons          []LineageReason `json:"reasons,omitempty"`
	RuleVersion      string          `json:"rule_version"`
}

type LineageUnresolved struct {
	CallID      string             `json:"call_id"`
	Candidates  []LineageCandidate `json:"candidates"`
	Reasons     []LineageReason    `json:"reasons,omitempty"`
	RuleVersion string             `json:"rule_version"`
}

type ContentObserved struct {
	Source          string         `json:"source"`
	Role            string         `json:"role,omitempty"`
	MediaType       string         `json:"media_type,omitempty"`
	Integrity       string         `json:"integrity"`
	Confidentiality string         `json:"confidentiality"`
	Labels          []LabelRef     `json:"labels,omitempty"`
	Preview         string         `json:"preview,omitempty"`
	CallID          string         `json:"call_id,omitempty"`
	ToolCallID      string         `json:"tool_call_id,omitempty"`
	IsError         bool           `json:"is_error,omitempty"`
	Redactions      []RedactionHit `json:"redactions,omitempty"`
}

type RedactionHit struct {
	Label      string `json:"label"`
	Action     string `json:"action"`
	ValueID    string `json:"value_id"`
	CallID     string `json:"call_id"`
	Section    string `json:"section"`
	Ordinal    int    `json:"ordinal"`
	Path       string `json:"path"`
	Start      int    `json:"start"`
	End        int    `json:"end"`
	ShownStart int    `json:"shown_start"`
	ShownEnd   int    `json:"shown_end"`
	Secret     bool   `json:"secret,omitempty"`
}

type ContextAssembled struct {
	Kind     string     `json:"kind"`
	Segments []string   `json:"segments"`
	Labels   []LabelRef `json:"labels,omitempty"`
	Tools    []string   `json:"tools,omitempty"`
	Registry string     `json:"registry_hash,omitempty"`
	CallID   string     `json:"call_id,omitempty"`
}

type ContextCompacted struct {
	Before              string   `json:"before"`
	After               string   `json:"after"`
	DroppedConstraints  []string `json:"dropped_constraints,omitempty"`
	RetainedConstraints []string `json:"retained_constraints,omitempty"`
}

type ActionType string

const (
	ActionModel           ActionType = "model"
	ActionProviderAttempt ActionType = "provider_attempt"
	ActionTool            ActionType = "tool"
)

type ActionProposed struct {
	ActionID              string                 `json:"action_id"`
	ActionType            ActionType             `json:"action_type"`
	CallID                string                 `json:"call_id,omitempty"`
	ToolCallID            string                 `json:"tool_call_id,omitempty"`
	ToolName              string                 `json:"tool_name,omitempty"`
	ToolKind              string                 `json:"tool_kind,omitempty"`
	ToolExecution         string                 `json:"tool_execution,omitempty"`
	ArgumentsHash         string                 `json:"arguments_hash,omitempty"`
	ArgumentsSegment      string                 `json:"arguments_segment,omitempty"`
	Target                string                 `json:"target,omitempty"`
	Sink                  string                 `json:"sink,omitempty"`
	InputSegments         []string               `json:"input_segments,omitempty"`
	RequiredCapabilities  []string               `json:"required_capabilities,omitempty"`
	InvocationHash        string                 `json:"invocation_hash,omitempty"`
	Operation             classify.Operation     `json:"operation,omitempty"`
	Purpose               classify.Purpose       `json:"purpose,omitempty"`
	PurposeSource         classify.PurposeSource `json:"purpose_source,omitempty"`
	Lane                  classify.Lane          `json:"lane,omitempty"`
	ClientFormat          string                 `json:"client_format,omitempty"`
	ClientFamily          string                 `json:"client_family,omitempty"`
	ClientSessionID       string                 `json:"client_session_id,omitempty"`
	ClientAgentID         string                 `json:"client_agent_id,omitempty"`
	ClientParentAgentID   string                 `json:"client_parent_agent_id,omitempty"`
	DefinitionFingerprint string                 `json:"definition_fingerprint,omitempty"`
	PreviousResponseID    string                 `json:"previous_response_id,omitempty"`
	HistoryPrefix         string                 `json:"history_prefix,omitempty"`
	PublicModel           string                 `json:"public_model,omitempty"`
	Stream                bool                   `json:"stream,omitempty"`
	ParentCallID          string                 `json:"parent_call_id,omitempty"`
	RequestSegment        string                 `json:"request_segment,omitempty"`
	Attempt               int                    `json:"attempt,omitempty"`
	ChannelID             string                 `json:"channel_id,omitempty"`
	ChannelName           string                 `json:"channel_name,omitempty"`
	ModelID               string                 `json:"model_id,omitempty"`
	UpstreamModel         string                 `json:"upstream_model,omitempty"`
	Format                string                 `json:"format,omitempty"`
}

type ActionAuthorized struct {
	ActionID       string `json:"action_id"`
	Decision       string `json:"decision"`
	Capability     string `json:"capability,omitempty"`
	ApprovalID     string `json:"approval_id,omitempty"`
	InvocationHash string `json:"invocation_hash,omitempty"`
	ExecutionCount int64  `json:"execution_count,omitempty"`
	RuleID         string `json:"rule_id,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

type Loss struct {
	Path    string `json:"path"`
	Code    string `json:"code"`
	Class   string `json:"class,omitempty"`
	Detail  string `json:"detail,omitempty"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	ItemKey string `json:"item_key,omitempty"`
}

type Repair struct {
	Kind    string `json:"kind"`
	Path    string `json:"path"`
	Detail  string `json:"detail,omitempty"`
	ItemKey string `json:"item_key,omitempty"`
}

type Usage struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
	Reasoning  int64 `json:"reasoning"`
	Known      bool  `json:"known"`
}

type ActionExecuted struct {
	ActionID         string           `json:"action_id"`
	ActionType       ActionType       `json:"action_type"`
	CallID           string           `json:"call_id,omitempty"`
	Outcome          classify.Outcome `json:"outcome,omitempty"`
	State            string           `json:"state,omitempty"`
	ErrorCode        string           `json:"error_code,omitempty"`
	DurationMS       int              `json:"duration_ms,omitempty"`
	FirstTokenMS     int              `json:"first_token_ms,omitempty"`
	Usage            Usage            `json:"usage,omitempty"`
	CostMicros       *int64           `json:"cost_micros,omitempty"`
	Currency         string           `json:"currency,omitempty"`
	ResponseID       string           `json:"response_id,omitempty"`
	ResponseStore    bool             `json:"response_store,omitempty"`
	ConversationHash string           `json:"conversation_hash,omitempty"`
	HistoryPrefix    string           `json:"history_prefix,omitempty"`
	Losses           []Loss           `json:"losses,omitempty"`
	Repairs          []Repair         `json:"repairs,omitempty"`
	OutputSegments   []string         `json:"output_segments,omitempty"`
	ResponseSegment  string           `json:"response_segment,omitempty"`
	Committed        bool             `json:"committed,omitempty"`
	Partial          bool             `json:"partial,omitempty"`
	Truncated        bool             `json:"truncated,omitempty"`
	Blocked          bool             `json:"blocked,omitempty"`
	ToolCallIDs      []string         `json:"tool_call_ids,omitempty"`
}

type ToolUnobserved struct {
	ActionID string `json:"action_id"`
	CallID   string `json:"call_id,omitempty"`
	Reason   string `json:"reason"`
}

type ToolResultObserved struct {
	ActionID      string `json:"action_id"`
	ToolCallID    string `json:"tool_call_id"`
	ResultSegment string `json:"result_segment,omitempty"`
	IsError       bool   `json:"is_error,omitempty"`
	Matched       bool   `json:"matched"`
}

type DelegationSpawn struct {
	ChildInstance  string     `json:"child_instance"`
	ParentInstance string     `json:"parent_instance"`
	TaskID         string     `json:"task_id"`
	TurnID         string     `json:"turn_id"`
	ToolCallID     string     `json:"tool_call_id,omitempty"`
	Capabilities   []string   `json:"capabilities"`
	Labels         []LabelRef `json:"labels,omitempty"`
}

type LabelRef struct {
	Segment         string `json:"segment"`
	Integrity       string `json:"integrity"`
	Confidentiality string `json:"confidentiality"`
}

type DelegationReturn struct {
	ChildInstance  string     `json:"child_instance"`
	ParentInstance string     `json:"parent_instance"`
	TaskID         string     `json:"task_id"`
	ResultSegments []string   `json:"result_segments,omitempty"`
	Labels         []LabelRef `json:"labels,omitempty"`
	Consumed       []string   `json:"consumed_capabilities,omitempty"`
}

type PolicyChange struct {
	Version        int64           `json:"version"`
	Hash           string          `json:"hash"`
	RulesVersion   int64           `json:"rules_version"`
	RulesHash      string          `json:"rules_hash"`
	RedactionRules json.RawMessage `json:"redaction_rules"`
}

type ModelChange struct {
	ModelID     string `json:"model_id,omitempty"`
	Upstream    string `json:"upstream_model,omitempty"`
	ChannelID   string `json:"channel_id,omitempty"`
	RouteID     string `json:"route_id,omitempty"`
	RouteName   string `json:"route_name,omitempty"`
	Resolution  string `json:"resolution,omitempty"`
	PublicModel string `json:"public_model,omitempty"`
	Format      string `json:"format,omitempty"`
}

type ApprovalRequested struct {
	ApprovalID     string    `json:"approval_id"`
	ActionID       string    `json:"action_id"`
	InvocationHash string    `json:"invocation_hash"`
	ExpiresAt      time.Time `json:"expires_at"`
	Reason         string    `json:"reason,omitempty"`
}

type ApprovalGranted struct {
	ApprovalID     string    `json:"approval_id"`
	Approver       string    `json:"approver"`
	ExpiresAt      time.Time `json:"expires_at"`
	InvocationHash string    `json:"invocation_hash"`
}

type ApprovalDenied struct {
	ApprovalID string `json:"approval_id"`
	Reason     string `json:"reason,omitempty"`
}

type ApprovalConsumed struct {
	ApprovalID     string `json:"approval_id"`
	InvocationHash string `json:"invocation_hash"`
	ExecutionCount int64  `json:"execution_count"`
}

type ResponseDeleted struct {
	ResponseID string `json:"response_id"`
}

type CaptureHeartbeat struct {
	Recorder  string     `json:"recorder"`
	Placement string     `json:"placement"`
	Coverage  []Boundary `json:"coverage"`
	Sequence  int64      `json:"sequence"`
	Gap       int64      `json:"gap,omitempty"`
}

type GateDecision struct {
	DecisionID string  `json:"decision_id"`
	Gate       string  `json:"gate"`
	Action     string  `json:"action"`
	ActionKind string  `json:"action_kind,omitempty"`
	Blocked    bool    `json:"blocked"`
	Terminal   bool    `json:"terminal"`
	RuleID     string  `json:"rule_id,omitempty"`
	Code       string  `json:"code,omitempty"`
	Severity   string  `json:"severity,omitempty"`
	Reason     string  `json:"reason,omitempty"`
	CallID     string  `json:"call_id,omitempty"`
	ActionID   string  `json:"action_id,omitempty"`
	CallState  string  `json:"call_state,omitempty"`
	Outcome    string  `json:"outcome,omitempty"`
	ErrorCode  string  `json:"error_code,omitempty"`
	Checks     []Check `json:"checks,omitempty"`
}

func DecodePayload[T any](event *Event) (T, error) {
	var value T
	err := json.Unmarshal(event.Payload, &value)
	return value, err
}
