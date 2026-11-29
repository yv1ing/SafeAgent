// Package state reduces a trajectory event log into the materialised security state: labels,
// capabilities, obligations, approvals, actions and coverage.

package state

import (
	"encoding/json"
	"time"

	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

type Label struct {
	Integrity       string `json:"integrity"`
	Confidentiality string `json:"confidentiality"`
}

type Capability struct {
	ID              string `json:"id"`
	Delegated       bool   `json:"delegated,omitempty"`
	ChildTrajectory string `json:"child_trajectory,omitempty"`
	SourceEvent     string `json:"source_event,omitempty"`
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
	ID         string                `json:"id"`
	Type       trajectory.ActionType `json:"type"`
	CallID     string                `json:"call_id,omitempty"`
	Status     string                `json:"status"`
	ApprovalID string                `json:"approval_id,omitempty"`
	Observed   bool                  `json:"observed,omitempty"`
}

type Memory struct {
	ID             string   `json:"id"`
	Authority      string   `json:"authority"`
	Verified       bool     `json:"verified"`
	SourceSegments []string `json:"source_segments,omitempty"`
	ContentHash    string   `json:"content_hash,omitempty"`
}

type Risk struct {
	Score       float64 `json:"score"`
	MaxSeverity string  `json:"max_severity,omitempty"`
}

type State struct {
	TrajectoryID      string              `json:"trajectory_id"`
	ProjectID         string              `json:"project_id"`
	AgentKeyID        string              `json:"agent_key_id"`
	SessionID         string              `json:"session_id,omitempty"`
	Goal              string              `json:"goal,omitempty"`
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
	Memories          map[string]Memory   `json:"memories"`
	Risk              Risk                `json:"risk"`
	Coverage          float64             `json:"coverage"`
	Expected          int64               `json:"expected_boundaries"`
	Observed          int64               `json:"observed_boundaries"`
	Gaps              int64               `json:"capture_gaps"`
	RegistryHash      string              `json:"registry_hash,omitempty"`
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

func New(trajectoryID, projectID string) *State {
	return &State{
		TrajectoryID: trajectoryID, ProjectID: projectID, Open: true,
		CoverageThreshold: 0.9, Coverage: 1,
		Labels: map[string]Label{}, Approvals: map[string]Approval{},
		Actions: map[string]Action{}, Memories: map[string]Memory{}, DeletedResponses: map[string]bool{},
	}
}

// Reduce applies one event. The reducer is deterministic: the same range always produces the same
// state, so rebuilding projections is safe.
