package entity

import (
	"encoding/json"
	"time"

	"github.com/uptrace/bun"
)

type Task struct {
	bun.BaseModel     `bun:"table:tasks,alias:t"`
	ID                string     `bun:",pk" json:"id" required:"true"`
	ProjectID         string     `json:"project_id"`
	AgentKeyID        string     `json:"agent_key_id"`
	Kind              string     `json:"kind"`
	State             string     `json:"state"`
	Unresolved        bool       `json:"unresolved"`
	RootInstanceID    string     `json:"root_instance_id"`
	Goal              string     `json:"goal"`
	Verdict           string     `json:"verdict"`
	Coverage          float64    `json:"coverage"`
	CoverageThreshold float64    `json:"coverage_threshold"`
	Risk              float64    `json:"risk"`
	MaxSeverity       string     `json:"max_severity"`
	FirstEventAt      time.Time  `json:"first_event_at"`
	LastEventAt       time.Time  `json:"last_event_at"`
	EndedAt           *time.Time `json:"ended_at,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
}

type Turn struct {
	bun.BaseModel  `bun:"table:turns,alias:tn"`
	ID             string     `bun:",pk" json:"id" required:"true"`
	TaskID         string     `json:"task_id"`
	ProjectID      string     `json:"project_id"`
	InstanceID     string     `json:"instance_id"`
	Ordinal        int64      `json:"ordinal"`
	State          string     `json:"state"`
	Goal           string     `json:"goal"`
	DuplicateCount int64      `json:"duplicate_count"`
	StartedAt      time.Time  `json:"started_at"`
	EndedAt        *time.Time `json:"ended_at,omitempty"`
}

type AgentDefinition struct {
	bun.BaseModel `bun:"table:agent_definitions,alias:ad"`
	ID            string    `bun:",pk" json:"id" required:"true"`
	ProjectID     string    `json:"project_id"`
	Fingerprint   string    `json:"fingerprint"`
	ClientFamily  string    `json:"client_family"`
	Stable        bool      `json:"stable"`
	FirstSeenAt   time.Time `json:"first_seen_at"`
	LastSeenAt    time.Time `json:"last_seen_at"`
}

type AgentInstance struct {
	bun.BaseModel      `bun:"table:agent_instances,alias:ai"`
	ID                 string     `bun:",pk" json:"id" required:"true"`
	ProjectID          string     `json:"project_id"`
	TaskID             string     `json:"task_id"`
	TurnID             string     `json:"turn_id"`
	DefinitionID       string     `json:"definition_id"`
	ParentInstanceID   string     `json:"parent_instance_id"`
	DelegationCallID   string     `json:"delegation_call_id"`
	Kind               string     `json:"kind"`
	Origin             string     `json:"origin"`
	State              string     `json:"state"`
	Coverage           float64    `json:"coverage"`
	Risk               float64    `json:"risk"`
	Verdict            string     `json:"verdict"`
	MaxSeverity        string     `json:"max_severity"`
	ChainHead          string     `json:"chain_head"`
	EventCount         int64      `json:"event_count"`
	ExpectedBoundaries int64      `json:"expected_boundaries"`
	ObservedBoundaries int64      `json:"observed_boundaries"`
	CaptureGaps        int64      `json:"capture_gaps"`
	FirstEventAt       time.Time  `json:"first_event_at"`
	LastEventAt        time.Time  `json:"last_event_at"`
	EndedAt            *time.Time `json:"ended_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
}

type AgentEvent struct {
	bun.BaseModel `bun:"table:agent_events,alias:ae"`
	ID            string          `bun:",pk" json:"id"`
	ProjectID     string          `json:"project_id"`
	TaskID        string          `json:"task_id"`
	TurnID        string          `json:"turn_id"`
	InstanceID    string          `json:"instance_id"`
	Seq           int64           `json:"seq"`
	Kind          string          `json:"kind"`
	Boundary      string          `json:"boundary"`
	Actor         string          `json:"actor"`
	Principal     string          `json:"principal"`
	CallID        string          `json:"call_id"`
	ActionID      string          `json:"action_id"`
	OccurredAt    time.Time       `json:"occurred_at"`
	Inputs        json.RawMessage `bun:"type:jsonb" json:"inputs"`
	Outputs       json.RawMessage `bun:"type:jsonb" json:"outputs"`
	Checks        json.RawMessage `bun:"type:jsonb" json:"checks"`
	Capture       json.RawMessage `bun:"type:jsonb" json:"capture"`
	Payload       json.RawMessage `bun:"type:jsonb" json:"payload"`
	PrevHash      string          `json:"prev_hash"`
	Hash          string          `json:"hash"`
	SchemaVersion string          `bun:"schema_version" json:"schema_version"`
}

type TaskEvent struct {
	bun.BaseModel `bun:"table:task_events,alias:te"`
	ID            string          `bun:",pk" json:"id"`
	ProjectID     string          `json:"project_id"`
	TaskID        string          `json:"task_id"`
	InstanceID    string          `json:"agent_instance_id"`
	Seq           int64           `json:"seq"`
	Kind          string          `json:"kind"`
	Boundary      string          `json:"boundary"`
	Actor         string          `json:"actor"`
	Principal     string          `json:"principal"`
	CallID        string          `json:"call_id"`
	ActionID      string          `json:"action_id"`
	OccurredAt    time.Time       `json:"occurred_at"`
	Checks        json.RawMessage `bun:"type:jsonb" json:"checks"`
	Payload       json.RawMessage `bun:"type:jsonb" json:"payload"`
	PrevHash      string          `json:"prev_hash"`
	Hash          string          `json:"hash"`
	SchemaVersion string          `bun:"schema_version" json:"schema_version"`
}

type TaskAuthorityStateRow struct {
	bun.BaseModel `bun:"table:task_authority_states,alias:tas"`
	TaskID        string          `bun:",pk" json:"task_id"`
	ProjectID     string          `json:"project_id"`
	Version       int64           `json:"version"`
	StateHash     string          `json:"state_hash"`
	HeadEvent     string          `json:"head_event"`
	State         json.RawMessage `bun:"type:jsonb" json:"state"`
	UpdatedAt     time.Time       `json:"updated_at"`
}

type TaskCheckpoint struct {
	bun.BaseModel      `bun:"table:task_checkpoints,alias:tcp"`
	ID                 string    `bun:",pk" json:"id"`
	ProjectID          string    `json:"project_id"`
	TaskID             string    `json:"task_id"`
	FromSeq            int64     `json:"from_seq"`
	ToSeq              int64     `json:"to_seq"`
	EventCount         int64     `json:"event_count"`
	HeadHash           string    `json:"head_hash"`
	MerkleRoot         string    `json:"merkle_root"`
	MerkleAlgorithm    string    `json:"merkle_algorithm"`
	PrevCheckpointHash string    `json:"prev_checkpoint_hash"`
	KeyID              string    `json:"key_id"`
	Algorithm          string    `json:"algorithm"`
	Signature          string    `json:"signature"`
	Final              bool      `json:"final"`
	CreatedAt          time.Time `json:"created_at"`
}

type CapabilityGrant struct {
	bun.BaseModel    `bun:"table:capability_grants,alias:cg"`
	ID               string          `bun:",pk" json:"id"`
	ProjectID        string          `json:"project_id"`
	TaskID           string          `json:"task_id"`
	InstanceID       string          `json:"agent_instance_id"`
	ParentInstanceID string          `json:"parent_instance_id"`
	ParentToken      string          `json:"parent_token"`
	ApprovalID       string          `json:"approval_id"`
	Capability       string          `json:"capability"`
	Source           string          `json:"source"`
	Constraints      json.RawMessage `bun:"type:jsonb" json:"constraints"`
	IntentHash       string          `json:"intent_hash"`
	Token            json.RawMessage `bun:"type:jsonb" json:"token"`
	KeyID            string          `json:"key_id"`
	IssuedAt         time.Time       `json:"issued_at"`
	ExpiresAt        time.Time       `json:"expires_at"`
	Used             int64           `json:"used"`
	RevokedAt        *time.Time      `json:"revoked_at,omitempty"`
	CreatedAt        time.Time       `json:"created_at"`
}

type Delegation struct {
	bun.BaseModel  `bun:"table:delegations,alias:dg"`
	TaskID         string          `bun:",pk" json:"task_id"`
	ChildInstance  string          `bun:",pk" json:"child_instance"`
	ProjectID      string          `json:"project_id"`
	ParentInstance string          `json:"parent_instance"`
	ToolCallID     string          `json:"tool_call_id"`
	Capabilities   json.RawMessage `bun:"type:jsonb" json:"capabilities"`
	CreatedAt      time.Time       `json:"created_at"`
}

type ContentObject struct {
	bun.BaseModel `bun:"table:content_objects,alias:co"`
	ProjectID     string    `bun:",pk" json:"project_id"`
	Hash          string    `bun:",pk" json:"hash"`
	Bytes         []byte    `json:"-"`
	MediaType     string    `json:"media_type"`
	Size          int64     `json:"size"`
	Encrypted     bool      `json:"encrypted"`
	CreatedAt     time.Time `json:"created_at"`
}

type ContentRef struct {
	bun.BaseModel   `bun:"table:content_refs,alias:cr"`
	ID              string          `bun:",pk" json:"id"`
	ProjectID       string          `json:"project_id"`
	ObjectHash      string          `json:"object_hash"`
	TaskID          string          `json:"task_id"`
	InstanceID      string          `json:"agent_instance_id"`
	EventID         string          `json:"event_id"`
	Role            string          `json:"role"`
	MediaType       string          `json:"media_type"`
	Size            int64           `json:"size"`
	Integrity       string          `json:"integrity"`
	Confidentiality string          `json:"confidentiality"`
	Provenance      json.RawMessage `bun:"type:jsonb" json:"provenance"`
	Taint           json.RawMessage `bun:"type:jsonb" json:"taint"`
	Assurance       string          `json:"assurance"`
	RetentionClass  string          `json:"retention_class"`
	CreatedAt       time.Time       `json:"created_at"`
}

type TrajectoryLink struct {
	SourceTaskID  string
	TaskID        string
	SourceEventID string
	EventID       string
	SourceID      string
	TargetID      string
	Relation      string
	Origin        string
	SourceTool    string
	TargetTool    string
	Lifecycle     string
	CreatedAt     time.Time
}

type Edge struct {
	bun.BaseModel `bun:"table:lineage_edges,alias:le"`
	SourceTaskID  string    `json:"source_task_id,omitempty"`
	SourceEventID string    `json:"source_event_id,omitempty"`
	ProjectID     string    `bun:",pk" json:"project_id"`
	TaskID        string    `json:"task_id"`
	From          string    `bun:"column:from_node,pk" json:"src"`
	To            string    `bun:"column:to_node,pk" json:"dst"`
	Relation      string    `bun:",pk" json:"relation"`
	Origin        string    `json:"origin"`
	Confidence    float64   `json:"confidence"`
	EventID       string    `json:"event_id"`
	RuleVersion   string    `json:"rule_version"`
	CreatedAt     time.Time `json:"created_at"`
}

type Checkpoint struct {
	bun.BaseModel      `bun:"table:instance_checkpoints,alias:cp"`
	ID                 string    `bun:",pk" json:"id"`
	ProjectID          string    `json:"project_id"`
	InstanceID         string    `json:"instance_id"`
	TaskID             string    `json:"task_id"`
	FromSeq            int64     `json:"from_seq"`
	ToSeq              int64     `json:"to_seq"`
	EventCount         int64     `json:"event_count"`
	HeadHash           string    `json:"head_hash"`
	MerkleRoot         string    `json:"merkle_root"`
	MerkleAlgorithm    string    `json:"merkle_algorithm"`
	PrevCheckpointHash string    `json:"prev_checkpoint_hash"`
	KeyID              string    `json:"key_id"`
	Algorithm          string    `json:"algorithm"`
	Signature          string    `json:"signature"`
	Final              bool      `json:"final"`
	CreatedAt          time.Time `json:"created_at"`
}

type InstanceStateRow struct {
	bun.BaseModel `bun:"table:agent_instance_states,alias:ais"`
	InstanceID    string          `bun:",pk" json:"instance_id"`
	ProjectID     string          `json:"project_id"`
	TaskID        string          `json:"task_id"`
	Version       int64           `json:"version"`
	StateHash     string          `json:"state_hash"`
	HeadEvent     string          `json:"head_event"`
	State         json.RawMessage `bun:"type:jsonb" json:"state"`
	UpdatedAt     time.Time       `json:"updated_at"`
}

type ToolCall struct {
	bun.BaseModel        `bun:"table:tool_calls,alias:tc"`
	ID                   string     `bun:",pk" json:"id" required:"true"`
	ProjectID            string     `json:"project_id"`
	TaskID               string     `json:"task_id"`
	TurnID               string     `json:"turn_id"`
	AgentInstanceID      string     `json:"agent_instance_id"`
	ModelCallID          string     `json:"model_call_id"`
	ToolCallID           string     `json:"tool_call_id"`
	Name                 string     `json:"name"`
	Kind                 string     `json:"kind"`
	Execution            string     `json:"execution"`
	ArgumentsContent     string     `json:"arguments_content"`
	ArgumentsHash        string     `json:"arguments_hash"`
	Target               string     `json:"target"`
	Sink                 string     `json:"sink"`
	InvocationHash       string     `json:"invocation_hash"`
	Lifecycle            string     `json:"lifecycle"`
	ErrorCode            string     `json:"error_code"`
	ResultID             string     `json:"result_id"`
	ParentToolCallID     string     `json:"parent_tool_call_id"`
	DelegationInstanceID string     `json:"delegation_instance_id"`
	RequiredCapabilities []string   `bun:"type:jsonb" json:"required_capabilities"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`
	EndedAt              *time.Time `json:"ended_at,omitempty"`
}

type ToolResult struct {
	ValueKeys         []string `bun:",array" json:"-"`
	bun.BaseModel     `bun:"table:tool_results,alias:tr"`
	ID                string    `bun:",pk" json:"id" required:"true"`
	ProjectID         string    `json:"project_id"`
	TaskID            string    `json:"task_id"`
	TurnID            string    `json:"turn_id"`
	AgentInstanceID   string    `json:"agent_instance_id"`
	ModelCallID       string    `json:"model_call_id"`
	ToolCallID        string    `json:"tool_call_id"`
	ResultContent     string    `json:"result_content"`
	IsError           bool      `json:"is_error"`
	MatchedToolCallID string    `json:"matched_tool_call_id"`
	Status            string    `json:"status"`
	CreatedAt         time.Time `json:"created_at"`
}

type Decision struct {
	bun.BaseModel   `bun:"table:decisions,alias:d"`
	ID              string          `bun:",pk" json:"id" required:"true"`
	ProjectID       string          `json:"project_id"`
	TaskID          string          `json:"task_id"`
	TurnID          string          `json:"turn_id"`
	AgentInstanceID string          `json:"agent_instance_id"`
	ActionID        string          `json:"action_id"`
	ActionKind      string          `json:"action_kind"`
	Gate            string          `json:"gate"`
	Phase           string          `json:"phase"`
	Blocked         bool            `json:"blocked"`
	Terminal        bool            `json:"terminal"`
	Code            string          `json:"code"`
	Severity        string          `json:"severity"`
	Reason          string          `json:"reason"`
	CallID          string          `json:"call_id"`
	Checks          json.RawMessage `bun:"type:jsonb" json:"checks"`
	CreatedAt       time.Time       `json:"created_at"`
}

type Approval struct {
	bun.BaseModel   `bun:"table:approvals,alias:ap"`
	ID              string     `bun:",pk" json:"id" required:"true"`
	ProjectID       string     `json:"project_id"`
	TaskID          string     `json:"task_id"`
	AgentInstanceID string     `json:"agent_instance_id"`
	ActionID        string     `json:"action_id"`
	InvocationHash  string     `json:"invocation_hash"`
	State           string     `json:"state"`
	Approver        string     `json:"approver"`
	RequestedBy     string     `json:"requested_by"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	ExecutionCount  int64      `json:"execution_count"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type LineageAssignment struct {
	bun.BaseModel    `bun:"table:lineage_assignments,alias:la"`
	ID               string          `bun:",pk" json:"id" required:"true"`
	ProjectID        string          `json:"project_id"`
	AgentKeyID       string          `json:"agent_key_id"`
	CallID           string          `json:"call_id"`
	TaskID           string          `json:"task_id"`
	TurnID           string          `json:"turn_id"`
	AgentInstanceID  string          `json:"agent_instance_id"`
	ParentInstanceID string          `json:"parent_instance_id"`
	ParentCallID     string          `json:"parent_call_id"`
	ParentSource     string          `json:"parent_source"`
	Origin           string          `json:"origin"`
	Score            float64         `json:"score"`
	Unresolved       bool            `json:"unresolved"`
	Delegation       bool            `json:"delegation"`
	DurationMicros   int64           `json:"duration_micros"`
	Candidates       json.RawMessage `bun:"type:jsonb" json:"candidates"`
	Reasons          json.RawMessage `bun:"type:jsonb" json:"reasons"`
	RuleVersion      string          `json:"rule_version"`
	CreatedAt        time.Time       `json:"created_at"`
}

type CallFingerprint struct {
	bun.BaseModel `bun:"table:call_fingerprints"`
	ProjectID     string    `bun:"project_id"`
	AgentKeyID    string    `bun:"agent_key_id"`
	CallID        string    `bun:"call_id"`
	Section       string    `bun:"section"`
	Fingerprint   string    `bun:"fingerprint"`
	CreatedAt     time.Time `bun:"created_at"`
}

type Annotation struct {
	bun.BaseModel `bun:"table:annotations,alias:an"`
	ID            string    `bun:",pk" json:"id" required:"true"`
	ProjectID     string    `json:"project_id"`
	TaskID        string    `json:"task_id"`
	ActorUserID   string    `json:"actor_user_id"`
	Kind          string    `json:"kind"`
	SubjectType   string    `json:"subject_type"`
	SubjectID     string    `json:"subject_id"`
	TargetID      string    `json:"target_id"`
	Reason        string    `json:"reason"`
	CreatedAt     time.Time `json:"created_at"`
}

type Finding struct {
	bun.BaseModel    `bun:"table:findings,alias:f"`
	ID               string          `bun:",pk" json:"id" required:"true"`
	ProjectID        string          `json:"project_id"`
	TaskID           string          `json:"task_id"`
	InstanceID       string          `json:"instance_id"`
	EventID          string          `json:"event_id"`
	CallID           string          `json:"call_id"`
	Fingerprint      string          `json:"fingerprint"`
	Code             string          `json:"code"`
	Origin           string          `json:"origin"`
	Trust            string          `json:"trust"`
	Sink             string          `json:"sink"`
	Axes             json.RawMessage `bun:"type:jsonb" json:"axes"`
	Severity         string          `json:"severity"`
	Confidence       float64         `json:"confidence"`
	DetectorID       string          `json:"detector_id"`
	DetectorVersion  string          `json:"detector_version"`
	CatalogueVersion string          `json:"catalogue_version"`
	TaxonomyVersion  string          `json:"taxonomy_version"`
	Evidence         json.RawMessage `bun:"type:jsonb" json:"evidence"`
	Attribution      json.RawMessage `bun:"type:jsonb" json:"attribution"`
	Flow             json.RawMessage `bun:"type:jsonb" json:"flow"`
	Invariant        string          `json:"invariant"`
	Transfer         string          `json:"transfer"`
	Control          string          `json:"control"`
	ContentRefs      json.RawMessage `bun:"type:jsonb" json:"content_refs"`
	CreatedAt        time.Time       `json:"created_at"`
}
