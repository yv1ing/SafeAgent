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
	TaskID           string   `json:"task_id"`
	TurnID           string   `json:"turn_id"`
	DefinitionID     string   `json:"definition_id"`
	Kind             string   `json:"kind"`
	ParentInstanceID string   `json:"parent_instance_id,omitempty"`
	DelegationCallID string   `json:"delegation_call_id,omitempty"`
	Origin           string   `json:"origin"`
	Capabilities     []string `json:"capabilities,omitempty"`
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
	ParentTaskID     string          `json:"parent_task_id,omitempty"`
	CallID           string          `json:"call_id"`
	TaskID           string          `json:"task_id"`
	TurnID           string          `json:"turn_id"`
	InstanceID       string          `json:"agent_instance_id"`
	ParentInstanceID string          `json:"parent_instance_id,omitempty"`
	ParentCallID     string          `json:"parent_call_id,omitempty"`
	Origin           string          `json:"origin"`
	Score            float64         `json:"score"`
	Delegation       bool            `json:"delegation,omitempty"`
	Duplicate        bool            `json:"duplicate,omitempty"`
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
	Source          string           `json:"source"`
	Role            string           `json:"role,omitempty"`
	MediaType       string           `json:"media_type,omitempty"`
	Integrity       string           `json:"integrity"`
	Confidentiality string           `json:"confidentiality"`
	Provenance      *LabelProvenance `json:"provenance,omitempty"`
	Taint           []string         `json:"taint,omitempty"`
	Labels          []LabelRef       `json:"labels,omitempty"`
	Preview         string           `json:"preview,omitempty"`
	CallID          string           `json:"call_id,omitempty"`
	ToolCallID      string           `json:"tool_call_id,omitempty"`
	IsError         bool             `json:"is_error,omitempty"`
	Redactions      []RedactionHit   `json:"redactions,omitempty"`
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
	Content  []string   `json:"content"`
	Labels   []LabelRef `json:"labels,omitempty"`
	Tools    []string   `json:"tools,omitempty"`
	Registry string     `json:"registry_hash,omitempty"`
	CallID   string     `json:"call_id,omitempty"`
}

type ActionType string

const (
	ActionModel           ActionType = "model"
	ActionProviderAttempt ActionType = "provider_attempt"
	ActionTool            ActionType = "tool"
)

// ResultMatch identifies a prior reported output without copying its content
// or extending the authorization scope of the current task.
type ResultMatch struct {
	TaskID    string `json:"task_id"`
	ActionID  string `json:"action_id"`
	EventID   string `json:"event_id"`
	ContentID string `json:"content_id"`
}

type ActionProposed struct {
	ValueIndexPartial     bool                   `json:"value_index_partial,omitempty"`
	PriorResults          []ResultMatch          `json:"prior_results,omitempty"`
	ResultOverflow        bool                   `json:"result_overflow,omitempty"`
	ActionID              string                 `json:"action_id"`
	ActionType            ActionType             `json:"action_type"`
	CallID                string                 `json:"call_id,omitempty"`
	ToolCallID            string                 `json:"tool_call_id,omitempty"`
	ToolName              string                 `json:"tool_name,omitempty"`
	ToolKind              string                 `json:"tool_kind,omitempty"`
	ToolExecution         string                 `json:"tool_execution,omitempty"`
	ArgumentsHash         string                 `json:"arguments_hash,omitempty"`
	ArgumentsContent      string                 `json:"arguments_content,omitempty"`
	Target                string                 `json:"target,omitempty"`
	Sink                  string                 `json:"sink,omitempty"`
	InputContent          []string               `json:"input_content,omitempty"`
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
	RequestContent        string                 `json:"request_content,omitempty"`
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
	Attempt          int              `json:"attempt,omitempty"`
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
	OutputContent    []string         `json:"output_content,omitempty"`
	ResponseContent  string           `json:"response_content,omitempty"`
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
	ValueIndexPartial bool     `json:"value_index_partial,omitempty"`
	ValueKeys         []string `json:"value_keys,omitempty"`
	MatchReason       string   `json:"match_reason,omitempty"`
	ActionID          string   `json:"action_id"`
	ToolCallID        string   `json:"tool_call_id"`
	ResultContent     string   `json:"result_content,omitempty"`
	IsError           bool     `json:"is_error,omitempty"`
	Matched           bool     `json:"matched"`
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
	Content         string           `json:"content"`
	Integrity       string           `json:"integrity"`
	Confidentiality string           `json:"confidentiality"`
	Provenance      *LabelProvenance `json:"provenance,omitempty"`
	Taint           []string         `json:"taint,omitempty"`
}

// LabelProvenance is the recorded origin of a labelled value. SourceRefs names every content
// reference the value was derived from, so a reader can walk back to the inputs of a join.
type LabelProvenance struct {
	Origin     string   `json:"origin,omitempty"`
	SourceRefs []string `json:"source_refs,omitempty"`
	CallID     string   `json:"call_id,omitempty"`
	InstanceID string   `json:"instance_id,omitempty"`
	Depth      int      `json:"depth,omitempty"`
}

type DelegationReturn struct {
	ChildInstance  string     `json:"child_instance"`
	ParentInstance string     `json:"parent_instance"`
	TaskID         string     `json:"task_id"`
	ResultContent  []string   `json:"result_content,omitempty"`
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

type CapabilityGranted struct {
	InstanceID     string           `json:"agent_instance_id"`
	ParentInstance string           `json:"parent_instance_id,omitempty"`
	Capability     string           `json:"capability"`
	Source         string           `json:"source"`
	Token          *CapabilityToken `json:"token,omitempty"`
}

// CapabilityToken is the signed authority to perform one class of action. Its signature is checked
// during replay, so an event that names a token the signature does not cover is rejected.
type CapabilityToken struct {
	ID          string           `json:"id"`
	ProjectID   string           `json:"project_id"`
	TaskID      string           `json:"task_id"`
	InstanceID  string           `json:"agent_instance_id"`
	Capability  string           `json:"capability"`
	Constraints TokenConstraints `json:"constraints,omitempty"`
	IntentHash  string           `json:"intent_hash,omitempty"`
	ParentToken string           `json:"parent_token,omitempty"`
	ApprovalID  string           `json:"approval_id,omitempty"`
	IssuedAt    time.Time        `json:"issued_at"`
	ExpiresAt   time.Time        `json:"expires_at"`
	KeyID       string           `json:"key_id"`
	Signature   string           `json:"signature"`
}

type TokenConstraints struct {
	Tools      []string `json:"tools,omitempty"`
	Sinks      []string `json:"sinks,omitempty"`
	Labels     []string `json:"labels,omitempty"`
	MaxUses    int64    `json:"max_uses,omitempty"`
	CallBudget int64    `json:"call_budget,omitempty"`
}

type CapabilityConsumed struct {
	TokenID    string `json:"token_id"`
	InstanceID string `json:"agent_instance_id"`
	Capability string `json:"capability"`
	ActionID   string `json:"action_id,omitempty"`
	Tool       string `json:"tool,omitempty"`
	Sink       string `json:"sink,omitempty"`
	Label      string `json:"label,omitempty"`
	IntentHash string `json:"intent_hash,omitempty"`
	Uses       int64  `json:"uses"`
}

type DelegationGranted struct {
	ParentInstance string   `json:"parent_instance"`
	ChildInstance  string   `json:"child_instance"`
	ToolCallID     string   `json:"tool_call_id,omitempty"`
	Capabilities   []string `json:"capabilities"`
}

type ResponseDeleted struct {
	ResponseID string `json:"response_id"`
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
