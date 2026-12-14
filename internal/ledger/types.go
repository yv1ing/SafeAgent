// Package ledger defines the append-only event ledger. The ledger is the source of truth for
// every security decision and for the task, turn and agent-instance graph. One chain belongs to one
// agent instance; tasks and turns are projections over the chains.
package ledger

import (
	"encoding/json"
	"time"
)

type ID = string

type Kind string

const (
	KindTaskStarted     Kind = "task.started"
	KindTaskEnded       Kind = "task.ended"
	KindTurnStarted     Kind = "turn.started"
	KindTurnEnded       Kind = "turn.ended"
	KindInstanceStarted Kind = "agent.instance.started"
	KindInstanceEnded   Kind = "agent.instance.ended"

	KindLineageResolved   Kind = "lineage.resolved"
	KindLineageUnresolved Kind = "lineage.unresolved"
	KindDelegationSpawn   Kind = "delegation.spawn"
	KindDelegationReturn  Kind = "delegation.return"

	KindContentObserved    Kind = "content.observed"
	KindContextAssembled   Kind = "context.assembled"
	KindModelCallProposed  Kind = "model.call.proposed"
	KindModelCallExecuted  Kind = "model.call.executed"
	KindModelAttempt       Kind = "model.attempt"
	KindToolCallProposed   Kind = "tool.call.proposed"
	KindToolCallAuthorized Kind = "tool.call.authorized"
	KindToolCallExecuted   Kind = "tool.call.executed"
	KindToolCallUnobserved Kind = "tool.call.unobserved"
	KindToolResultObserved Kind = "tool.result.observed"
	KindGateDecision       Kind = "gate.decision"
	KindApprovalRequested  Kind = "approval.requested"
	KindApprovalGranted    Kind = "approval.granted"
	KindApprovalDenied     Kind = "approval.denied"
	KindApprovalConsumed   Kind = "approval.consumed"
	KindCapabilityGranted  Kind = "capability.granted"
	KindCapabilityConsumed Kind = "capability.consumed"
	KindDelegationGranted  Kind = "delegation.granted"
	KindPolicyChange       Kind = "policy.change"
	KindModelChange        Kind = "model.change"
	KindResponseDeleted    Kind = "response.deleted"
)

type Boundary string

const (
	BoundaryRoot      Boundary = "root"
	BoundaryIngress   Boundary = "ingress"
	BoundaryContext   Boundary = "context"
	BoundaryAction    Boundary = "action"
	BoundaryRecovery  Boundary = "recovery"
	BoundaryControl   Boundary = "control"
	BoundaryLineage   Boundary = "lineage"
	BoundaryLifecycle Boundary = "lifecycle"
)

type Actor string

const (
	ActorModel   Actor = "model"
	ActorTool    Actor = "tool"
	ActorHuman   Actor = "human"
	ActorGateway Actor = "gateway"
)

type Ref struct {
	Content string `json:"content"`
	Role    string `json:"role"`
}

type Check struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	Status     string   `json:"status"`
	Code       string   `json:"code,omitempty"`
	Origin     string   `json:"origin,omitempty"`
	Sink       string   `json:"sink,omitempty"`
	Severity   string   `json:"severity,omitempty"`
	Confidence float64  `json:"confidence,omitempty"`
	Detail     string   `json:"detail,omitempty"`
	Evidence   []string `json:"evidence,omitempty"`
}

type Capture struct {
	Recorder  string     `json:"recorder,omitempty"`
	Placement string     `json:"placement,omitempty"`
	Coverage  []Boundary `json:"coverage,omitempty"`
	Sequence  int64      `json:"sequence,omitempty"`
}

// Event is one immutable entry in an agent instance chain. Task and turn anchors are part of the
// envelope so a chain can be read without a second lookup.
type Event struct {
	ID         string          `json:"id"`
	TaskID     string          `json:"task_id,omitempty"`
	TurnID     string          `json:"turn_id,omitempty"`
	InstanceID string          `json:"agent_instance_id"`
	ProjectID  string          `json:"project_id"`
	Seq        int64           `json:"seq"`
	Kind       Kind            `json:"kind"`
	Boundary   Boundary        `json:"boundary"`
	Actor      Actor           `json:"actor"`
	Principal  string          `json:"principal"`
	CallID     string          `json:"call_id,omitempty"`
	ActionID   string          `json:"action_id,omitempty"`
	At         time.Time       `json:"occurred_at"`
	Inputs     []Ref           `json:"inputs"`
	Outputs    []Ref           `json:"outputs"`
	Checks     []Check         `json:"checks"`
	Capture    Capture         `json:"capture"`
	Payload    json.RawMessage `json:"payload"`
	PrevHash   string          `json:"prev_hash"`
	Hash       string          `json:"hash"`
	Schema     string          `json:"schema"`
}

type Draft struct {
	ID        string
	TaskID    string
	TurnID    string
	Kind      Kind
	Boundary  Boundary
	Actor     Actor
	Principal string
	CallID    string
	ActionID  string
	At        time.Time
	Inputs    []Ref
	Outputs   []Ref
	Checks    []Check
	Capture   Capture
	Payload   any
}

// ContentObject is immutable, project-scoped content addressed by its digest. The repository seals
// the bytes; the object carries no task or instance ownership.
type ContentObject struct {
	ProjectID string    `json:"project_id"`
	Hash      string    `json:"hash"`
	Bytes     []byte    `json:"-"`
	MediaType string    `json:"media_type"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"created_at"`
}

// ContentRef is one boundary use of an object. Labels and provenance live on the reference, not on
// the object, so the same bytes observed by two tasks keep their own integrity and confidentiality.
type ContentRef struct {
	ID              string    `json:"id"`
	ProjectID       string    `json:"project_id"`
	ObjectHash      string    `json:"object_hash"`
	TaskID          string    `json:"task_id"`
	InstanceID      string    `json:"agent_instance_id"`
	EventID         string    `json:"event_id"`
	Role            string    `json:"role"`
	MediaType       string    `json:"media_type"`
	Size            int64     `json:"size"`
	Integrity       string    `json:"integrity"`
	Confidentiality string    `json:"confidentiality"`
	Provenance      []byte    `json:"provenance,omitempty"`
	Taint           []byte    `json:"taint,omitempty"`
	Assurance       string    `json:"assurance"`
	RetentionClass  string    `json:"retention_class"`
	CreatedAt       time.Time `json:"created_at"`
}

const (
	IntegrityTrusted   = "trusted"
	IntegrityUntrusted = "untrusted"
	IntegrityUnknown   = "unknown"

	ConfidentialityPublic       = "public"
	ConfidentialityPrivate      = "private"
	ConfidentialityUserIdentity = "user_identity"
	ConfidentialitySecret       = "secret"
)

type Edge struct {
	SourceTaskID  string    `json:"source_task_id,omitempty"`
	SourceEventID string    `json:"source_event_id,omitempty"`
	ProjectID     string    `json:"project_id"`
	TaskID        string    `json:"task_id"`
	From          string    `json:"src"`
	To            string    `json:"dst"`
	Relation      string    `json:"relation"`
	Origin        string    `json:"origin"`
	EventID       string    `json:"event_id"`
	Confidence    float64   `json:"confidence"`
	RuleVersion   string    `json:"rule_version"`
	CreatedAt     time.Time `json:"created_at"`
}

const (
	RoleTextMatch          = "text_match"
	RoleToolContext        = "tool_context"
	RelationTextMatch      = RoleTextMatch
	RelationContinuation   = "continuation"
	RelationDelegation     = "delegation"
	RelationPriorResult    = "prior_result_match"
	RelationToolContext    = RoleToolContext
	RelationReportedResult = "reported_result"
	RelationDerivedFrom    = "derived_from"
	RelationUsedData       = "used_data"
	RelationAuthorizedBy   = "authorized_by"
)

// Batch is what the request path submits. Instance events and task authority events are appended
// in one transaction; the repository assigns sequence numbers and hashes for each chain.
type Batch struct {
	ProjectID    string
	TaskID       string
	TurnID       string
	InstanceID   string
	Events       []Draft
	TaskEvents   []Draft
	ContentRefs  []ContentRef
	Objects      []ContentObject
	Fingerprints []Fingerprint
	// IdempotencyKey names the caller's attempt. A retry of the same attempt carries the same key, so
	// an append that committed before the connection dropped is recognised instead of duplicated.
	IdempotencyKey string
}

// Fingerprint is one call's content index rows, written in the append transaction.
type Fingerprint struct {
	ProjectID  string
	AgentKeyID string
	CallID     string
	Section    string
	Values     []string
	CreatedAt  time.Time
}

type ChainReport struct {
	Status   string `json:"status"`
	Events   int64  `json:"events"`
	Head     string `json:"head"`
	BrokenAt int64  `json:"broken_at,omitempty"`
	Error    string `json:"error,omitempty"`
}

const (
	StatusVerified    = "verified"
	StatusInProgress  = "in_progress"
	StatusIncomplete  = "incomplete"
	StatusBroken      = "broken"
	StatusUnavailable = "unavailable"
)
