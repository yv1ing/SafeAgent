// Package evidence builds and verifies offline evidence bundles. It does not read the database.
package evidence

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/state"
)

const (
	checkpointKeyLabel = "SafeAgent/checkpoint/key/v1"
	manifestKeyLabel   = "SafeAgent/manifest/key/v1"
	BundleVersion      = 3
)

type Checkpoint struct {
	ID         string    `json:"id"`
	InstanceID string    `json:"agent_instance_id"`
	FromSeq    int64     `json:"from_seq"`
	ToSeq      int64     `json:"to_seq"`
	MerkleRoot string    `json:"merkle_root"`
	Signature  string    `json:"signature"`
	PrevHash   string    `json:"prev_hash"`
	CreatedAt  time.Time `json:"created_at"`
}

func MerkleRoot(hashes []string) string {
	if len(hashes) == 0 {
		return ledger.ContentHash([]byte("empty"))
	}
	level := make([]string, len(hashes))
	copy(level, hashes)
	for len(level) > 1 {
		next := make([]string, 0, (len(level)+1)/2)
		for index := 0; index < len(level); index += 2 {
			right := level[index]
			if index+1 < len(level) {
				right = level[index+1]
			}
			next = append(next, leafHash(level[index]+right))
		}
		level = next
	}
	return level[0]
}

func leafHash(value string) string {
	payload, _ := json.Marshal(struct {
		Domain string `json:"domain"`
		Value  string `json:"value"`
	}{"SafeAgent/Merkle/v1", value})
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func NewCheckpoint(instanceID string, events []ledger.Event, secret []byte, previous *Checkpoint) Checkpoint {
	hashes := make([]string, 0, len(events))
	for _, event := range events {
		hashes = append(hashes, event.Hash)
	}
	checkpoint := Checkpoint{
		ID: ledger.NewID("ckp"), InstanceID: instanceID,
		MerkleRoot: MerkleRoot(hashes), CreatedAt: time.Now().UTC(),
	}
	if len(events) > 0 {
		checkpoint.FromSeq, checkpoint.ToSeq = events[0].Seq, events[len(events)-1].Seq
		checkpoint.PrevHash = events[0].Hash
	}
	if previous != nil {
		checkpoint.PrevHash = previous.Signature
	}
	checkpoint.Signature = signCheckpoint(checkpoint, secret)
	return checkpoint
}

func signCheckpoint(checkpoint Checkpoint, secret []byte) string {
	createdAt := checkpoint.CreatedAt.UTC().Truncate(time.Microsecond)
	payload, _ := json.Marshal(struct {
		ID         string    `json:"id"`
		InstanceID string    `json:"agent_instance_id"`
		FromSeq    int64     `json:"from_seq"`
		ToSeq      int64     `json:"to_seq"`
		MerkleRoot string    `json:"merkle_root"`
		PrevHash   string    `json:"prev_hash"`
		CreatedAt  time.Time `json:"created_at"`
	}{checkpoint.ID, checkpoint.InstanceID, checkpoint.FromSeq, checkpoint.ToSeq, checkpoint.MerkleRoot, checkpoint.PrevHash, createdAt})
	key := hmac.New(sha256.New, secret)
	key.Write([]byte(checkpointKeyLabel))
	mac := hmac.New(sha256.New, key.Sum(nil))
	mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil))
}

type Segment struct {
	ID              string `json:"id"`
	MediaType       string `json:"media_type"`
	Content         []byte `json:"content,omitempty"`
	Integrity       string `json:"integrity"`
	Confidentiality string `json:"confidentiality"`
}

type Approval struct {
	ID             string    `json:"id"`
	InvocationHash string    `json:"invocation_hash"`
	Approver       string    `json:"approver,omitempty"`
	State          string    `json:"state"`
	ExpiresAt      time.Time `json:"expires_at,omitempty"`
	ExecutionCount int64     `json:"execution_count"`
}

type Policy struct {
	Version int64           `json:"version"`
	Hash    string          `json:"hash"`
	Rules   json.RawMessage `json:"rules,omitempty"`
}

type Manifest struct {
	Version     int       `json:"version"`
	BundleHash  string    `json:"bundle_hash"`
	Signature   string    `json:"signature"`
	Verifier    string    `json:"verifier"`
	GeneratedAt time.Time `json:"generated_at"`
}

// Bundle is one Task's evidence: every agent instance chain, the delegation edges that connect
// them, the content they reference, and the per-instance reduced state.
type Bundle struct {
	TaskID      string         `json:"task_id"`
	InstanceIDs []string       `json:"agent_instance_ids"`
	Events      []ledger.Event `json:"events"`
	Segments    []Segment      `json:"segments"`
	Edges       []ledger.Edge  `json:"edges"`
	States      []*state.State `json:"states,omitempty"`
	Checkpoints []Checkpoint   `json:"checkpoints"`
	Approvals   []Approval     `json:"approvals"`
	Policy      Policy         `json:"policy"`
	Manifest    Manifest       `json:"manifest"`
}

type Report struct {
	Valid     bool      `json:"valid"`
	Status    string    `json:"status"`
	Events    int       `json:"events"`
	Segments  int       `json:"segments"`
	Failures  []string  `json:"failures,omitempty"`
	CheckedAt time.Time `json:"checked_at"`
}

func Build(taskID string, instanceIDs []string, events []ledger.Event, segments []Segment, edges []ledger.Edge, states []*state.State, checkpoints []Checkpoint, approvals []Approval, policy Policy, secret []byte) Bundle {
	bundle := Bundle{
		TaskID: taskID, InstanceIDs: instanceIDs, Events: events, Segments: segments, Edges: edges,
		States: states, Checkpoints: checkpoints, Approvals: approvals, Policy: policy,
		Manifest: Manifest{Version: BundleVersion, Verifier: "safeagent/evidence/v2", GeneratedAt: time.Now().UTC().Truncate(time.Microsecond)},
	}
	payload, _ := json.Marshal(struct {
		TaskID      string
		InstanceIDs []string
		Events      []ledger.Event
		Segments    []Segment
		Edges       []ledger.Edge
		Checkpoints []Checkpoint
		Approvals   []Approval
		Policy      Policy
		States      []*state.State
	}{taskID, instanceIDs, events, segments, edges, checkpoints, approvals, policy, states})
	bundle.Manifest.BundleHash = ledger.ContentHash(payload)
	bundle.Manifest.Signature = signManifest(bundle.Manifest, secret)
	return bundle
}

func signManifest(manifest Manifest, secret []byte) string {
	generatedAt := manifest.GeneratedAt.UTC().Truncate(time.Microsecond)
	payload, _ := json.Marshal(struct {
		Version     int       `json:"version"`
		BundleHash  string    `json:"bundle_hash"`
		Verifier    string    `json:"verifier"`
		GeneratedAt time.Time `json:"generated_at"`
	}{manifest.Version, manifest.BundleHash, manifest.Verifier, generatedAt})
	key := hmac.New(sha256.New, secret)
	key.Write([]byte(manifestKeyLabel))
	mac := hmac.New(sha256.New, key.Sum(nil))
	mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyCheckpoints verifies every instance chain and the checkpoint ranges that cover it.
func VerifyCheckpoints(events []ledger.Event, checkpoints []Checkpoint, secret []byte) Report {
	report := Report{CheckedAt: time.Now().UTC(), Status: ledger.StatusVerified, Valid: true, Events: len(events)}
	if len(events) == 0 {
		return fail(report, "events_missing")
	}
	byInstance := map[string][]ledger.Event{}
	for _, event := range events {
		byInstance[event.InstanceID] = append(byInstance[event.InstanceID], event)
	}
	byCheckpoint := map[string][]Checkpoint{}
	for _, checkpoint := range checkpoints {
		byCheckpoint[checkpoint.InstanceID] = append(byCheckpoint[checkpoint.InstanceID], checkpoint)
	}
	if len(byInstance) != len(byCheckpoint) {
		return fail(report, "checkpoint_instance_mismatch")
	}
	for instanceID, chain := range byInstance {
		if chain[0].Seq != 1 {
			return fail(report, "chain_start:"+instanceID)
		}
		if verification := ledger.VerifyChain(chain, secret); verification.Status != ledger.StatusVerified {
			return fail(report, "chain:"+instanceID+":"+verification.Error)
		}
		ranges := byCheckpoint[instanceID]
		sort.Slice(ranges, func(left, right int) bool { return ranges[left].FromSeq < ranges[right].FromSeq })
		if len(ranges) == 0 {
			return fail(report, "checkpoint_missing:"+instanceID)
		}
		previous := ""
		expectedFrom := int64(1)
		for index := range ranges {
			checkpoint := ranges[index]
			if checkpoint.FromSeq != expectedFrom || checkpoint.ToSeq < checkpoint.FromSeq || checkpoint.ToSeq > int64(len(chain)) {
				return fail(report, "checkpoint_range:"+instanceID)
			}
			rangeEvents := chain[checkpoint.FromSeq-1 : checkpoint.ToSeq]
			hashes := make([]string, 0, len(rangeEvents))
			for _, event := range rangeEvents {
				hashes = append(hashes, event.Hash)
			}
			if MerkleRoot(hashes) != checkpoint.MerkleRoot {
				return fail(report, "merkle_root:"+instanceID)
			}
			if expected := signCheckpoint(checkpoint, secret); !hmac.Equal([]byte(expected), []byte(checkpoint.Signature)) {
				return fail(report, "checkpoint_signature:"+instanceID)
			}
			expectedPrevious := previous
			if index == 0 {
				expectedPrevious = rangeEvents[0].Hash
			}
			if checkpoint.PrevHash != expectedPrevious {
				return fail(report, "checkpoint_chain:"+instanceID)
			}
			previous = checkpoint.Signature
			expectedFrom = checkpoint.ToSeq + 1
		}
		if expectedFrom != int64(len(chain))+1 {
			return fail(report, "checkpoint_range:"+instanceID)
		}
	}
	return report
}

// Verify checks a complete bundle: every chain and checkpoint, every referenced segment, the
// manifest and the per-instance reduced state.
func Verify(bundle Bundle, secret []byte) Report {
	report := Report{CheckedAt: time.Now().UTC(), Status: ledger.StatusVerified, Valid: true}
	report.Events, report.Segments = len(bundle.Events), len(bundle.Segments)
	if len(bundle.Events) == 0 {
		return fail(report, "events_missing")
	}
	if bundle.Manifest.Version != BundleVersion {
		return fail(report, "manifest_version")
	}
	if !hmac.Equal([]byte(signManifest(bundle.Manifest, secret)), []byte(bundle.Manifest.Signature)) {
		return fail(report, "manifest_signature")
	}
	report = VerifyCheckpoints(bundle.Events, bundle.Checkpoints, secret)
	report.Segments = len(bundle.Segments)
	if !report.Valid {
		return report
	}
	for _, event := range bundle.Events {
		if event.TaskID != bundle.TaskID {
			return fail(report, "task_mismatch")
		}
	}
	if len(bundle.States) > 0 {
		states := map[string]*state.State{}
		for _, value := range bundle.States {
			if value != nil {
				states[value.InstanceID] = value
			}
		}
		for instanceID, chain := range groupEvents(bundle.Events) {
			derived := state.New(instanceID, chain[0].TaskID, chain[0].ProjectID)
			for index := range chain {
				next, err := state.Reduce(derived, &chain[index])
				if err != nil {
					return fail(report, "state_reduce:"+instanceID)
				}
				derived = next
			}
			bundled, found := states[instanceID]
			if !found {
				return fail(report, "state_missing:"+instanceID)
			}
			derivedHash, err := state.Hash(derived)
			if err != nil {
				return fail(report, "state_reduce:"+instanceID)
			}
			bundledHash, err := state.Hash(bundled)
			if err != nil {
				return fail(report, "state_reduce:"+instanceID)
			}
			if derivedHash != bundledHash {
				return fail(report, "state_mismatch:"+instanceID)
			}
		}
	}
	segments := make(map[string]Segment, len(bundle.Segments))
	for _, segment := range bundle.Segments {
		segments[segment.ID] = segment
	}
	referenced := map[string]bool{}
	for index := range bundle.Events {
		event := &bundle.Events[index]
		for _, ref := range append(append([]ledger.Ref{}, event.Inputs...), event.Outputs...) {
			referenced[ref.Segment] = true
		}
		for _, segment := range payloadSegments(event) {
			referenced[segment] = true
		}
	}
	for id := range referenced {
		segment, found := segments[id]
		if !found {
			return fail(report, "segment_missing:"+id)
		}
		if segment.Content == nil {
			return fail(report, "segment_content_missing:"+id)
		}
	}
	for _, segment := range bundle.Segments {
		if segment.Content == nil {
			continue
		}
		if ledger.ContentHash(segment.Content) != segment.ID {
			return fail(report, "segment_hash:"+segment.ID)
		}
	}
	manifest, _ := json.Marshal(struct {
		TaskID      string
		InstanceIDs []string
		Events      []ledger.Event
		Segments    []Segment
		Edges       []ledger.Edge
		Checkpoints []Checkpoint
		Approvals   []Approval
		Policy      Policy
		States      []*state.State
	}{bundle.TaskID, bundle.InstanceIDs, bundle.Events, bundle.Segments, bundle.Edges, bundle.Checkpoints, bundle.Approvals, bundle.Policy, bundle.States})
	if ledger.ContentHash(manifest) != bundle.Manifest.BundleHash {
		return fail(report, "manifest_hash")
	}
	return report
}

func groupEvents(events []ledger.Event) map[string][]ledger.Event {
	result := map[string][]ledger.Event{}
	for _, event := range events {
		result[event.InstanceID] = append(result[event.InstanceID], event)
	}
	return result
}

func fail(report Report, reason string) Report {
	report.Valid = false
	report.Status = ledger.StatusBroken
	report.Failures = append(report.Failures, reason)
	return report
}

// ReferencedSegments returns every segment id the events name, including segment lists inside a
// typed payload. A bundle must carry all of them, not only the segments the task itself recorded.
func ReferencedSegments(events []ledger.Event) []string {
	seen := map[string]bool{}
	ids := []string{}
	add := func(id string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	for index := range events {
		event := &events[index]
		for _, ref := range event.Inputs {
			add(ref.Segment)
		}
		for _, ref := range event.Outputs {
			add(ref.Segment)
		}
		for _, id := range payloadSegments(event) {
			add(id)
		}
	}
	return ids
}

func payloadSegments(event *ledger.Event) []string {
	switch event.Kind {
	case ledger.KindModelCallProposed, ledger.KindToolCallProposed:
		if payload, err := ledger.DecodePayload[ledger.ActionProposed](event); err == nil {
			segments := append([]string{}, payload.InputSegments...)
			if payload.RequestSegment != "" {
				segments = append(segments, payload.RequestSegment)
			}
			if payload.ArgumentsSegment != "" {
				segments = append(segments, payload.ArgumentsSegment)
			}
			return segments
		}
	case ledger.KindModelCallExecuted, ledger.KindToolCallExecuted:
		if payload, err := ledger.DecodePayload[ledger.ActionExecuted](event); err == nil {
			segments := append([]string{}, payload.OutputSegments...)
			if payload.ResponseSegment != "" {
				segments = append(segments, payload.ResponseSegment)
			}
			return segments
		}
	case ledger.KindContentObserved:
		if payload, err := ledger.DecodePayload[ledger.ContentObserved](event); err == nil {
			segments := make([]string, 0, len(payload.Labels))
			for _, label := range payload.Labels {
				segments = append(segments, label.Segment)
			}
			return segments
		}
	case ledger.KindContextAssembled:
		if payload, err := ledger.DecodePayload[ledger.ContextAssembled](event); err == nil {
			return payload.Segments
		}
	case ledger.KindDelegationSpawn:
		return nil
	case ledger.KindDelegationReturn:
		if payload, err := ledger.DecodePayload[ledger.DelegationReturn](event); err == nil {
			return payload.ResultSegments
		}
	}
	return nil
}

func Marshal(bundle Bundle) ([]byte, error) {
	return json.MarshalIndent(bundle, "", "  ")
}

func Unmarshal(payload []byte) (Bundle, error) {
	var bundle Bundle
	if err := json.Unmarshal(payload, &bundle); err != nil {
		return Bundle{}, err
	}
	if bundle.TaskID == "" {
		return Bundle{}, errors.New("the bundle has no task id")
	}
	return bundle, nil
}
