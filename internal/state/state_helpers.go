package state

import (
	"encoding/json"
	"math"
	"sort"
	"time"

	"github.com/yv1ing/SafeAgent/internal/ifc"
	"github.com/yv1ing/SafeAgent/internal/ledger"
)

func clone(state *State) *State {
	clone := *state
	clone.Capabilities = append([]Capability(nil), state.Capabilities...)
	clone.Labels = make(map[string]Label, len(state.Labels))
	for key, value := range state.Labels {
		value.Taint = append([]string(nil), value.Taint...)
		clone.Labels[key] = value
	}
	clone.Actions = make(map[string]Action, len(state.Actions))
	for key, value := range state.Actions {
		clone.Actions[key] = value
	}
	clone.DeletedResponses = make(map[string]bool, len(state.DeletedResponses))
	for key, value := range state.DeletedResponses {
		clone.DeletedResponses[key] = value
	}
	return &clone
}

func mergeLabel(state *State, contentID, integrity, confidentiality string, taint []string) {
	if contentID == "" {
		return
	}
	label := state.Labels[contentID]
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
	if len(taint) > 0 {
		seen := make(map[string]bool, len(label.Taint)+len(taint))
		merged := make([]string, 0, len(label.Taint)+len(taint))
		for _, value := range append(append([]string(nil), label.Taint...), taint...) {
			if value == "" || seen[value] {
				continue
			}
			seen[value] = true
			merged = append(merged, value)
		}
		sort.Strings(merged)
		label.Taint = merged
	}
	state.Labels[contentID] = label
}

// IntegrityRank returns the monotonic rank of an integrity label. Callers compare ranks instead
// of enumerating values, so a stricter label can never be read as weaker.
func IntegrityRank(value string) int {
	return ifc.IntegrityRank(ifc.Integrity(value))
}

// ConfidentialityRank returns the monotonic rank of a confidentiality label.
func ConfidentialityRank(value string) int {
	return ifc.ConfidentialityRank(ifc.Confidentiality(value))
}

// ConfidentialityAtLeast reports whether a label is at least as restrictive as the threshold.
func ConfidentialityAtLeast(value, threshold string) bool {
	return ifc.AtLeast(ifc.Confidentiality(value), ifc.Confidentiality(threshold))
}

func grantCapability(state *State, capability Capability) {
	for _, existing := range state.Capabilities {
		if existing.ID == capability.ID && existing.Delegated == capability.Delegated && existing.ChildInstance == capability.ChildInstance {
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

func eventLabel(labels []ledger.LabelRef, contentID, integrity, confidentiality string, taint []string) (string, string, []string) {
	for _, label := range labels {
		if label.Content == contentID {
			return label.Integrity, label.Confidentiality, label.Taint
		}
	}
	return integrity, confidentiality, taint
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
	canonical, err := ledger.Canonicalize(payload)
	if err != nil {
		return "", err
	}
	return ledger.ContentHash(canonical), nil
}

func (state *State) Label(contentID string) Label { return state.Labels[contentID] }
