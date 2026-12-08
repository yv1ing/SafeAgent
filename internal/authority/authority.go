// Package authority reduces one task authority chain. The chain carries the grants that a task
// owner issues: approvals, capability grants and delegations. It is independent of any agent
// instance chain, so a decision taken by one instance is visible to every other instance in the
// task without replaying unrelated execution events.
package authority

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/yv1ing/SafeAgent/internal/ledger"
)

var (
	ErrNotPending   = errors.New("the approval is not pending")
	ErrConsumed     = errors.New("the approval has already been consumed")
	ErrUnknownGrant = errors.New("the grant is unknown")
)

type Approval struct {
	ID             string    `json:"id"`
	ActionID       string    `json:"action_id,omitempty"`
	InstanceID     string    `json:"agent_instance_id,omitempty"`
	InvocationHash string    `json:"invocation_hash"`
	State          string    `json:"state"`
	Approver       string    `json:"approver,omitempty"`
	ExpiresAt      time.Time `json:"expires_at,omitempty"`
	ExecutionCount int64     `json:"execution_count"`
	Reason         string    `json:"reason,omitempty"`
}

type Capability struct {
	ID         string    `json:"id"`
	InstanceID string    `json:"agent_instance_id"`
	Parent     string    `json:"parent_instance_id,omitempty"`
	Source     string    `json:"source"`
	CreatedAt  time.Time `json:"created_at"`
}

type Delegation struct {
	ChildInstance  string    `json:"child_instance"`
	ParentInstance string    `json:"parent_instance"`
	ToolCallID     string    `json:"tool_call_id,omitempty"`
	Capabilities   []string  `json:"capabilities"`
	CreatedAt      time.Time `json:"created_at"`
}

type State struct {
	TaskID       string                `json:"task_id"`
	ProjectID    string                `json:"project_id"`
	Version      int64                 `json:"version"`
	HeadEvent    string                `json:"head_event"`
	Approvals    map[string]Approval   `json:"approvals"`
	Capabilities []Capability          `json:"capabilities"`
	Delegations  map[string]Delegation `json:"delegations"`
	UpdatedAt    time.Time             `json:"updated_at,omitempty"`
}

func New(taskID, projectID string) *State {
	return &State{
		TaskID: taskID, ProjectID: projectID,
		Approvals: map[string]Approval{}, Delegations: map[string]Delegation{},
	}
}

func Clone(previous *State) *State {
	next := New(previous.TaskID, previous.ProjectID)
	next.Version, next.HeadEvent, next.UpdatedAt = previous.Version, previous.HeadEvent, previous.UpdatedAt
	for id, approval := range previous.Approvals {
		next.Approvals[id] = approval
	}
	next.Capabilities = append([]Capability(nil), previous.Capabilities...)
	for id, delegation := range previous.Delegations {
		next.Delegations[id] = delegation
	}
	return next
}

func Hash(state *State) (string, error) {
	payload, err := json.Marshal(state)
	if err != nil {
		return "", err
	}
	return ledger.ContentHash(payload), nil
}

// Reduce applies one authority event. Every transition is checked against the reduced state, so a
// replay, an extended expiry or a foreign invocation is rejected before it becomes durable.
func Reduce(previous *State, event *ledger.Event) (*State, error) {
	state := Clone(previous)
	state.Version, state.HeadEvent, state.UpdatedAt = event.Seq, event.ID, event.At
	switch event.Kind {
	case ledger.KindApprovalRequested:
		payload, err := ledger.DecodePayload[ledger.ApprovalRequested](event)
		if err != nil {
			return nil, err
		}
		if payload.ApprovalID == "" || payload.InvocationHash == "" {
			return nil, errors.New("an approval request needs an id and an invocation hash")
		}
		state.Approvals[payload.ApprovalID] = Approval{
			ID: payload.ApprovalID, ActionID: payload.ActionID, InstanceID: event.InstanceID,
			InvocationHash: payload.InvocationHash, State: "pending", ExpiresAt: payload.ExpiresAt,
			Reason: payload.Reason,
		}
	case ledger.KindApprovalGranted:
		payload, err := ledger.DecodePayload[ledger.ApprovalGranted](event)
		if err != nil {
			return nil, err
		}
		approval, found := state.Approvals[payload.ApprovalID]
		if !found || approval.State != "pending" {
			return nil, ErrNotPending
		}
		if payload.InvocationHash != approval.InvocationHash {
			return nil, ErrNotPending
		}
		if !payload.ExpiresAt.IsZero() {
			if !payload.ExpiresAt.After(event.At) {
				return nil, ErrNotPending
			}
			if !approval.ExpiresAt.IsZero() && payload.ExpiresAt.After(approval.ExpiresAt) {
				return nil, ErrNotPending
			}
			approval.ExpiresAt = payload.ExpiresAt
		}
		approval.State, approval.Approver = "granted", payload.Approver
		state.Approvals[payload.ApprovalID] = approval
	case ledger.KindApprovalDenied:
		payload, err := ledger.DecodePayload[ledger.ApprovalDenied](event)
		if err != nil {
			return nil, err
		}
		approval, found := state.Approvals[payload.ApprovalID]
		if !found || approval.State != "pending" {
			return nil, ErrNotPending
		}
		approval.State = "denied"
		if payload.Reason != "" {
			approval.Reason = payload.Reason
		}
		state.Approvals[payload.ApprovalID] = approval
	case ledger.KindApprovalConsumed:
		payload, err := ledger.DecodePayload[ledger.ApprovalConsumed](event)
		if err != nil {
			return nil, err
		}
		approval, found := state.Approvals[payload.ApprovalID]
		if !found || approval.State != "granted" {
			return nil, ErrConsumed
		}
		if payload.InvocationHash != approval.InvocationHash {
			return nil, ErrConsumed
		}
		if !approval.ExpiresAt.IsZero() && !approval.ExpiresAt.After(event.At) {
			return nil, ErrConsumed
		}
		if payload.ExecutionCount != approval.ExecutionCount+1 {
			return nil, ErrConsumed
		}
		approval.State, approval.ExecutionCount = "consumed", payload.ExecutionCount
		state.Approvals[payload.ApprovalID] = approval
	case ledger.KindCapabilityGranted:
		payload, err := ledger.DecodePayload[ledger.CapabilityGranted](event)
		if err != nil {
			return nil, err
		}
		state.Capabilities = append(state.Capabilities, Capability{
			ID: payload.Capability, InstanceID: payload.InstanceID,
			Parent: payload.ParentInstance, Source: payload.Source, CreatedAt: event.At,
		})
	case ledger.KindDelegationGranted:
		payload, err := ledger.DecodePayload[ledger.DelegationGranted](event)
		if err != nil {
			return nil, err
		}
		state.Delegations[payload.ChildInstance] = Delegation{
			ChildInstance: payload.ChildInstance, ParentInstance: payload.ParentInstance,
			ToolCallID: payload.ToolCallID, Capabilities: payload.Capabilities, CreatedAt: event.At,
		}
	}
	return state, nil
}

func (state *State) Granted(invocationHash string, now time.Time) bool {
	for _, approval := range state.Approvals {
		if approval.State == "granted" && approval.InvocationHash == invocationHash &&
			(approval.ExpiresAt.IsZero() || approval.ExpiresAt.After(now)) {
			return true
		}
	}
	return false
}

func (state *State) Pending(invocationHash string, now time.Time) bool {
	for _, approval := range state.Approvals {
		if approval.State == "pending" && approval.InvocationHash == invocationHash &&
			(approval.ExpiresAt.IsZero() || approval.ExpiresAt.After(now)) {
			return true
		}
	}
	return false
}

// Attenuate returns the requested capabilities that the parent already holds. Delegation can only
// narrow authority; order follows the child's declaration so the audit stays deterministic.
func Attenuate(parent, requested []string) []string {
	held := make(map[string]bool, len(parent))
	for _, capability := range parent {
		held[capability] = true
	}
	kept := make([]string, 0, len(requested))
	for _, capability := range requested {
		if held[capability] {
			kept = append(kept, capability)
		}
	}
	return kept
}

func Allows(held []string, capability string) bool {
	for _, candidate := range held {
		if candidate == capability {
			return true
		}
	}
	return false
}
