// Package lineage derives tasks, turns and agent instances from observed model traffic. It is a pure
// package: it never reads storage or the wire model, and every decision carries the evidence that
// produced it. The gateway writes the facts; this package names the structure above them.
package lineage

import (
	"crypto/rand"
	"encoding/base64"
)

// RuleVersion identifies the deterministic rules that produced a resolution. A projection records
// it so a later re-read can explain why an assignment changed.
const RuleVersion = "lineage.v3"

type ID = string

type TaskState string

const (
	TaskOpen  TaskState = "open"
	TaskEnded TaskState = "ended"
)

type InstanceKind string

const (
	InstanceKindMain      InstanceKind = "main"
	InstanceKindSubagent  InstanceKind = "subagent"
	InstanceKindAuxiliary InstanceKind = "auxiliary"
)

// Origin says how strong the evidence behind one resolution is. It is not a probability.
type Origin string

const (
	OriginExact   Origin = "exact"
	OriginContent Origin = "content"
	OriginNative  Origin = "native"
	OriginNone    Origin = "none"
)

// ToolFact is the normalized identity of one declared tool. Arguments and results are not part of
// the definition fingerprint; only the name, kind, description and parameter schema are.
type ToolFact struct {
	Name        string
	Kind        string
	Description string
	Parameters  string
}

// ItemFact is one protocol-neutral item observed in a request or response. Text is present for
// matching only; the durable copy lives in an encrypted content object.
type ItemFact struct {
	Kind       string
	Role       string
	Text       string
	ToolCallID string
	ToolName   string
	Arguments  string
	IsError    bool
}

// NativeHints are optional identifiers a client already sends. They are evidence, never authority:
// a hint can raise confidence but cannot decide an assignment on its own.
type NativeHints struct {
	SessionID     string
	AgentID       string
	ParentAgentID string
}

// CallRecord is the observed shape of one logical model call, enough for every lineage decision.
type CallRecord struct {
	CallID     string
	ProjectID  string
	AgentKeyID string
	TaskID     string
	TurnID     string
	InstanceID string
	TaskState  TaskState

	DefinitionFingerprint string
	ClientFamily          string

	RequestItems []ItemFact
	// RequestOffset is the number of leading request items the linked parent already holds. It lets
	// turn detection inspect only the items this call added, so a repeated prompt at a new position
	// is a new turn even though its text is identical.
	RequestOffset int
	ResponseItems []ItemFact

	VerifiedParentID   string
	PreviousResponseID string
	ResponseID         string
	HistoryPrefix      string
	ConversationHash   string

	Native NativeHints
}

// Reason is one piece of evidence. Codes are stable identifiers; Detail is for an operator.
type Reason struct {
	Code   string
	Detail string
	Weight float64
}

// Candidate is one possible parent for a call, with the evidence that scored it.
type Candidate struct {
	Record          CallRecord
	Score           float64
	Lead            float64
	Delegation      bool
	SpawnToolCallID string
	Reasons         []Reason
}

// Resolution is the assignment the gateway applies and the projection records. Empty IDs mean the
// caller creates the node. Unresolved is a first-class outcome, not a failure to hide.
type Resolution struct {
	TaskID     string
	TurnID     string
	InstanceID string

	ParentTaskID     string
	ParentInstanceID string
	ParentCallID     string

	NewTask     bool
	NewTurn     bool
	NewInstance bool
	Delegation  bool
	Duplicate   bool
	CallID      string
	// DelegationToolCallID is the parent tool call that carried the child prompt, when delegation
	// was established by prompt evidence.
	DelegationToolCallID string

	Origin         Origin
	Score          float64
	Unresolved     bool
	Auxiliary      bool
	DurationMicros int64
	Candidates     []Candidate
	Reasons        []Reason
	RuleVersion    string
}

func NewID(prefix string) string {
	value := make([]byte, 12)
	if _, err := rand.Read(value); err != nil {
		panic(err)
	}
	return prefix + "_" + base64.RawURLEncoding.EncodeToString(value)
}
