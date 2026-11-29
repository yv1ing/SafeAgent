package state

import (
	"encoding/json"
	"math"
	"time"

	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

func clone(state *State) *State {
	clone := *state
	clone.Capabilities = append([]Capability(nil), state.Capabilities...)
	clone.Obligations = append([]Obligation(nil), state.Obligations...)
	clone.Labels = make(map[string]Label, len(state.Labels))
	for key, value := range state.Labels {
		clone.Labels[key] = value
	}
	clone.Approvals = make(map[string]Approval, len(state.Approvals))
	for key, value := range state.Approvals {
		clone.Approvals[key] = value
	}
	clone.Actions = make(map[string]Action, len(state.Actions))
	for key, value := range state.Actions {
		clone.Actions[key] = value
	}
	clone.Memories = make(map[string]Memory, len(state.Memories))
	for key, value := range state.Memories {
		clone.Memories[key] = value
	}
	clone.DeletedResponses = make(map[string]bool, len(state.DeletedResponses))
	for key, value := range state.DeletedResponses {
		clone.DeletedResponses[key] = value
	}
	return &clone
}

func mergeLabel(state *State, segment, integrity, confidentiality string) {
	if segment == "" {
		return
	}
	label := state.Labels[segment]
	if integrity != "" {
		if label.Integrity == "" || IntegrityRank(integrity) > IntegrityRank(label.Integrity) {
			label.Integrity = integrity
		}
	}
	if confidentiality != "" {
		if label.Confidentiality == "" || ConfidentialityRank(confidentiality) > ConfidentialityRank(label.Confidentiality) {
			label.Confidentiality = confidentiality
		}
	}
	state.Labels[segment] = label
}

// IntegrityRank returns the monotonic rank of an integrity label. Callers compare ranks instead
// of enumerating values, so a stricter label can never be read as weaker.
func IntegrityRank(value string) int {
	switch value {
	case trajectory.IntegrityUntrusted:
		return 3
	case trajectory.IntegrityUnknown:
		return 2
	case trajectory.IntegrityTrusted:
		return 1
	}
	return 0
}

// ConfidentialityRank returns the monotonic rank of a confidentiality label.
func ConfidentialityRank(value string) int {
	switch value {
	case trajectory.ConfidentialityUserIdentity:
		return 3
	case trajectory.ConfidentialityPrivate:
		return 2
	case trajectory.ConfidentialityPublic:
		return 1
	}
	return 0
}

// ConfidentialityAtLeast reports whether a label is at least as restrictive as the threshold.
func ConfidentialityAtLeast(value, threshold string) bool {
	return ConfidentialityRank(value) >= ConfidentialityRank(threshold)
}

func grantCapability(state *State, capability Capability) {
	for _, existing := range state.Capabilities {
		if existing.ID == capability.ID && existing.Delegated == capability.Delegated && existing.ChildTrajectory == capability.ChildTrajectory {
			return
		}
	}
	state.Capabilities = append(state.Capabilities, capability)
}

func markObserved(state *State, actionID string) {
	action, found := state.Actions[actionID]
	if !found || action.Observed {
		return
	}
	action.Observed = true
	state.Actions[actionID] = action
	state.Observed++
}

// CoverageForCall is the capture coverage a gate may act on while a call is still running. Every
// action of the current call that has not been observed is excluded from the denominator; an
// unfinished action from an earlier call stays in it.
func (state *State) CoverageForCall(callID string) float64 {
	open := int64(0)
	for _, action := range state.Actions {
		if action.CallID == callID && !action.Observed {
			open++
		}
	}
	expected := state.Expected + state.Gaps - open
	if expected <= 0 {
		return 1
	}
	return math.Max(0, math.Min(1, float64(state.Observed)/float64(expected)))
}

func eventLabel(labels []trajectory.LabelRef, segment, integrity, confidentiality string) (string, string) {
	for _, label := range labels {
		if label.Segment == segment {
			return label.Integrity, label.Confidentiality
		}
	}
	return integrity, confidentiality
}

func coverageOf(state *State) float64 {
	expected := state.Expected + state.Gaps
	if expected <= 0 {
		return 1
	}
	coverage := float64(state.Observed) / float64(expected)
	return math.Max(0, math.Min(1, coverage))
}

// Hash returns the canonical state hash. It excludes the timestamp so two reductions of the same
// event range compare equal. A caller that persists or verifies a state must treat an error as a
// failed integrity check; an empty hash is never a valid substitute.
func Hash(current *State) (string, error) {
	clone := *current
	clone.UpdatedAt = time.Time{}
	payload, err := json.Marshal(clone)
	if err != nil {
		return "", err
	}
	canonical, err := trajectory.Canonicalize(payload)
	if err != nil {
		return "", err
	}
	return trajectory.ContentHash(canonical), nil
}

func (state *State) Label(segment string) Label { return state.Labels[segment] }

func (state *State) Action(id string) (Action, bool) {
	action, found := state.Actions[id]
	return action, found
}

func (state *State) Approval(id string) (Approval, bool) {
	approval, found := state.Approvals[id]
	return approval, found
}
