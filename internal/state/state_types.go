// Package state reduces one agent instance event chain into the materialised security state:
// labels, capabilities, obligations, approvals, actions and coverage. Task-level values are
// aggregated from instance states by the projection, never stored here.
package state

import (
	"encoding/json"
	"time"

	"github.com/yv1ing/SafeAgent/internal/ledger"
)

type Label struct {
	Integrity       string `json:"integrity"`
	Confidentiality string `json:"confidentiality"`
}

type Capability struct {
	ID            string `json:"id"`
	Delegated     bool   `json:"delegated,omitempty"`
	ChildInstance string `json:"child_instance,omitempty"`
	SourceEvent   string `json:"source_event,omitempty"`
}

type Obligation struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Subject  string `json:"subject"`
	Requires string `json:"requires"`
	State    string `json:"state"`
	Deadline string `json:"deadline,omitempty"`
}

type Approval struct {
	ID             string    `json:"id"`
	InvocationHash string    `json:"invocation_hash"`
	State          string    `json:"state"`
	Approver       string    `json:"approver,omitempty"`
	ExpiresAt      time.Time `json:"expires_at,omitempty"`
	ExecutionCount int64     `json:"execution_count"`
}

type Action struct {
	ID         string            `json:"id"`
	Type       ledger.ActionType `json:"type"`
	CallID     string            `json:"call_id,omitempty"`
	Status     string            `json:"status"`
	ApprovalID string            `json:"approval_id,omitempty"`
	Observed   bool              `json:"observed,omitempty"`
}

type Risk struct {
	Score       float64 `json:"score"`
	MaxSeverity string  `json:"max_severity,omitempty"`
}

type State struct {
	InstanceID        string              `json:"agent_instance_id"`
	TaskID            string              `json:"task_id"`
	ProjectID         string              `json:"project_id"`
	AgentKeyID        string              `json:"agent_key_id"`
	DefinitionID      string              `json:"definition_id,omitempty"`
	Kind              string              `json:"kind,omitempty"`
	Version           int64               `json:"version"`
	HeadEvent         string              `json:"head_event"`
	Open              bool                `json:"open"`
	Interrupted       bool                `json:"interrupted,omitempty"`
	CoverageThreshold float64             `json:"coverage_threshold"`
	Labels            map[string]Label    `json:"labels"`
	Capabilities      []Capability        `json:"capabilities"`
	Obligations       []Obligation        `json:"obligations"`
	Approvals         map[string]Approval `json:"approvals"`
	Actions           map[string]Action   `json:"actions"`
	Risk              Risk                `json:"risk"`
	Coverage          float64             `json:"coverage"`
	Expected          int64               `json:"expected_boundaries"`
	Observed          int64               `json:"observed_boundaries"`
	Gaps              int64               `json:"capture_gaps"`
	DeletedResponses  map[string]bool     `json:"deleted_responses,omitempty"`
	PolicyVersion     int64               `json:"policy_version,omitempty"`
	PolicyHash        string              `json:"policy_hash,omitempty"`
	RulesVersion      int64               `json:"rules_version,omitempty"`
	RulesHash         string              `json:"rules_hash,omitempty"`
	RedactionRules    json.RawMessage     `json:"redaction_rules,omitempty"`
	Model             string              `json:"model,omitempty"`
	NextCallSeq       int64               `json:"next_call_seq,omitempty"`
	UpdatedAt         time.Time           `json:"updated_at,omitempty"`
}

func New(instanceID, taskID, projectID string) *State {
	return &State{
		InstanceID: instanceID, TaskID: taskID, ProjectID: projectID, Open: true,
		CoverageThreshold: 0.9, Coverage: 1,
		Labels: map[string]Label{}, Approvals: map[string]Approval{},
		Actions: map[string]Action{}, DeletedResponses: map[string]bool{},
	}
}
