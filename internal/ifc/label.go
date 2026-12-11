// Package ifc implements the information-flow label lattice. Every content reference carries one
// label; joining two labels yields the least upper bound, which is what a context assembled from
// several values must carry. Provenance is never removed: a declassification can relax integrity or
// confidentiality, but the reader always keeps the path back to the origin.
package ifc

import (
	"encoding/json"
	"sort"
)

type Integrity string

const (
	Trusted   Integrity = "trusted"
	Unknown   Integrity = "unknown"
	Untrusted Integrity = "untrusted"
)

type Confidentiality string

const (
	Public       Confidentiality = "public"
	Private      Confidentiality = "private"
	UserIdentity Confidentiality = "user_identity"
	Secret       Confidentiality = "secret"
)

// Taint names the reason a value must be treated as data rather than instructions, or as material
// that cannot leave the boundary. A taint is sticky along derivation.
type Taint string

const (
	TaintInstruction Taint = "instruction"
	TaintCredential  Taint = "credential"
	TaintPersonal    Taint = "personal"
	TaintSecret      Taint = "secret"
	TaintExfil       Taint = "exfil"
)

// Provenance records where a value came from. SourceRefs lists the content references a join
// consumed, so a finding can be traced back to the exact items that produced it.
type Provenance struct {
	Origin     string   `json:"origin,omitempty"`
	SourceRefs []string `json:"source_refs,omitempty"`
	CallID     string   `json:"call_id,omitempty"`
	InstanceID string   `json:"instance_id,omitempty"`
	Depth      int      `json:"depth,omitempty"`
}

type Label struct {
	Integrity       Integrity       `json:"integrity"`
	Confidentiality Confidentiality `json:"confidentiality"`
	Provenance      Provenance      `json:"provenance,omitempty"`
	Taint           []Taint         `json:"taint,omitempty"`
}

func IntegrityRank(value Integrity) int {
	switch value {
	case Untrusted:
		return 3
	case Unknown:
		return 2
	case Trusted:
		return 1
	}
	return 0
}

func ConfidentialityRank(value Confidentiality) int {
	switch value {
	case Secret:
		return 4
	case UserIdentity:
		return 3
	case Private:
		return 2
	case Public:
		return 1
	}
	return 0
}

func StrongerIntegrity(left, right Integrity) Integrity {
	if IntegrityRank(right) > IntegrityRank(left) {
		return right
	}
	if left == "" {
		return right
	}
	return left
}

func StrongerConfidentiality(left, right Confidentiality) Confidentiality {
	if ConfidentialityRank(right) > ConfidentialityRank(left) {
		return right
	}
	if left == "" {
		return right
	}
	return left
}

func AtLeast(value Confidentiality, threshold Confidentiality) bool {
	return ConfidentialityRank(value) >= ConfidentialityRank(threshold)
}

// Join is the least upper bound. A concatenation is at least as untrusted as its most untrusted
// part and at least as confidential as its most confidential part, and inherits every taint.
func Join(left, right Label) Label {
	joined := Label{
		Integrity:       StrongerIntegrity(left.Integrity, right.Integrity),
		Confidentiality: StrongerConfidentiality(left.Confidentiality, right.Confidentiality),
		Provenance: Provenance{
			Origin:     left.Provenance.Origin,
			SourceRefs: MergeStrings(left.Provenance.SourceRefs, right.Provenance.SourceRefs),
			CallID:     left.Provenance.CallID,
			InstanceID: left.Provenance.InstanceID,
			Depth:      max(left.Provenance.Depth, right.Provenance.Depth),
		},
		Taint: MergeTaints(left.Taint, right.Taint),
	}
	if joined.Provenance.Origin == "" {
		joined.Provenance.Origin = right.Provenance.Origin
	}
	if joined.Provenance.CallID == "" {
		joined.Provenance.CallID = right.Provenance.CallID
	}
	if joined.Provenance.InstanceID == "" {
		joined.Provenance.InstanceID = right.Provenance.InstanceID
	}
	return joined
}

func HasTaint(label Label, taint Taint) bool {
	for _, candidate := range label.Taint {
		if candidate == taint {
			return true
		}
	}
	return false
}

// TaintOf maps an integrity label to the taint that explains it.
func TaintOf(value Integrity) Taint {
	if value == Untrusted {
		return TaintInstruction
	}
	return ""
}

func MergeTaints(left, right []Taint) []Taint {
	if len(left) == 0 {
		return append([]Taint(nil), right...)
	}
	if len(right) == 0 {
		return append([]Taint(nil), left...)
	}
	seen := make(map[Taint]bool, len(left)+len(right))
	merged := make([]Taint, 0, len(left)+len(right))
	for _, value := range append(append([]Taint(nil), left...), right...) {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		merged = append(merged, value)
	}
	sort.Slice(merged, func(a, b int) bool { return merged[a] < merged[b] })
	return merged
}

func MergeStrings(left, right []string) []string {
	if len(left) == 0 {
		return append([]string(nil), right...)
	}
	if len(right) == 0 {
		return append([]string(nil), left...)
	}
	seen := make(map[string]bool, len(left)+len(right))
	merged := make([]string, 0, len(left)+len(right))
	for _, value := range append(append([]string(nil), left...), right...) {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		merged = append(merged, value)
	}
	sort.Strings(merged)
	return merged
}

// Valid reports whether a label can be persisted: an unknown integrity or confidentiality string
// would silently widen the lattice, so it is rejected at the write boundary.
func (label Label) Valid() bool {
	_, integrity := integrityValues[label.Integrity]
	_, confidentiality := confidentialityValues[label.Confidentiality]
	return integrity && confidentiality
}

var integrityValues = map[Integrity]struct{}{Trusted: {}, Unknown: {}, Untrusted: {}}

var confidentialityValues = map[Confidentiality]struct{}{
	Public: {}, Private: {}, UserIdentity: {}, Secret: {},
}

// MarshalPayload renders a label for an event payload. A zero label becomes null so an event that
// carries no label does not claim one.
func (label Label) MarshalPayload() (json.RawMessage, error) {
	if label.Integrity == "" && label.Confidentiality == "" {
		return json.RawMessage("null"), nil
	}
	return json.Marshal(label)
}
