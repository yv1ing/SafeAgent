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

	"github.com/yv1ing/SafeAgent/internal/authority"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/state"
)

const (
	checkpointKeyLabel = "SafeAgent/checkpoint/key/v1"
	manifestKeyLabel   = "SafeAgent/manifest/key/v1"
	BundleVersion      = 4
)

type Checkpoint struct {
	ID         string    `json:"id"`
	TaskID     string    `json:"task_id,omitempty"`
	InstanceID string    `json:"agent_instance_id,omitempty"`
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
	return newCheckpoint("", instanceID, events, secret, previous)
}

func NewTaskCheckpoint(taskID string, events []ledger.Event, secret []byte, previous *Checkpoint) Checkpoint {
	return newCheckpoint(taskID, "", events, secret, previous)
}

func newCheckpoint(taskID, instanceID string, events []ledger.Event, secret []byte, previous *Checkpoint) Checkpoint {
	hashes := make([]string, 0, len(events))
	for _, event := range events {
		hashes = append(hashes, event.Hash)
	}
	checkpoint := Checkpoint{
		ID: ledger.NewID("ckp"), TaskID: taskID, InstanceID: instanceID,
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
		TaskID     string    `json:"task_id,omitempty"`
		InstanceID string    `json:"agent_instance_id,omitempty"`
		FromSeq    int64     `json:"from_seq"`
		ToSeq      int64     `json:"to_seq"`
		MerkleRoot string    `json:"merkle_root"`
		PrevHash   string    `json:"prev_hash"`
		CreatedAt  time.Time `json:"created_at"`
	}{checkpoint.ID, checkpoint.TaskID, checkpoint.InstanceID, checkpoint.FromSeq, checkpoint.ToSeq, checkpoint.MerkleRoot, checkpoint.PrevHash, createdAt})
	key := hmac.New(sha256.New, secret)
	key.Write([]byte(checkpointKeyLabel))
	mac := hmac.New(sha256.New, key.Sum(nil))
	mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil))
}

type ContentRef struct {
	ID              string `json:"id"`
	ObjectHash      string `json:"object_hash"`
	MediaType       string `json:"media_type"`
	Content         []byte `json:"content,omitempty"`
	Integrity       string `json:"integrity"`
	Confidentiality string `json:"confidentiality"`
	Assurance       string `json:"assurance,omitempty"`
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
	TaskID          string           `json:"task_id"`
	InstanceIDs     []string         `json:"agent_instance_ids"`
	Events          []ledger.Event   `json:"events"`
	Content         []ContentRef     `json:"content"`
	Edges           []ledger.Edge    `json:"edges"`
	States          []*state.State   `json:"states,omitempty"`
	Checkpoints     []Checkpoint     `json:"checkpoints"`
	TaskEvents      []ledger.Event   `json:"task_events"`
	TaskCheckpoints []Checkpoint     `json:"task_checkpoints"`
	Authority       *authority.State `json:"task_authority,omitempty"`
	Policy          Policy           `json:"policy"`
	Manifest        Manifest         `json:"manifest"`
}

type Report struct {
	Valid     bool      `json:"valid"`
	Status    string    `json:"status"`
	Events    int       `json:"events"`
	Content   int       `json:"content"`
	Failures  []string  `json:"failures,omitempty"`
	CheckedAt time.Time `json:"checked_at"`
}

func Build(taskID string, instanceIDs []string, events []ledger.Event, content []ContentRef, edges []ledger.Edge, states []*state.State, checkpoints []Checkpoint, taskEvents []ledger.Event, taskCheckpoints []Checkpoint, taskAuthority *authority.State, policy Policy, secret []byte) Bundle {
	bundle := Bundle{
		TaskID: taskID, InstanceIDs: instanceIDs, Events: events, Content: content, Edges: edges,
		States: states, Checkpoints: checkpoints, TaskEvents: taskEvents, TaskCheckpoints: taskCheckpoints,
		Authority: taskAuthority, Policy: policy,
		Manifest: Manifest{Version: BundleVersion, Verifier: "safeagent/evidence/v4", GeneratedAt: time.Now().UTC().Truncate(time.Microsecond)},
	}
	payload, _ := json.Marshal(struct {
		TaskID          string
		InstanceIDs     []string
		Events          []ledger.Event
		Content         []ContentRef
		Edges           []ledger.Edge
		Checkpoints     []Checkpoint
		TaskEvents      []ledger.Event
		TaskCheckpoints []Checkpoint
		Authority       *authority.State
		Policy          Policy
		States          []*state.State
	}{taskID, instanceIDs, events, content, edges, checkpoints, taskEvents, taskCheckpoints, taskAuthority, policy, states})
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
	return verifyCheckpointRanges(events, checkpoints, secret,
		func(event ledger.Event) string { return event.InstanceID },
		func(checkpoint Checkpoint) string { return checkpoint.InstanceID },
		"instance")
}

// VerifyTaskCheckpoints verifies one task authority chain and the ranges that cover it.
func VerifyTaskCheckpoints(events []ledger.Event, checkpoints []Checkpoint, secret []byte) Report {
	return verifyCheckpointRanges(events, checkpoints, secret,
		func(event ledger.Event) string { return event.TaskID },
		func(checkpoint Checkpoint) string { return checkpoint.TaskID },
		"task")
}

func verifyCheckpointRanges(events []ledger.Event, checkpoints []Checkpoint, secret []byte, chainOf func(ledger.Event) string, scopeOf func(Checkpoint) string, label string) Report {
	report := Report{CheckedAt: time.Now().UTC(), Status: ledger.StatusVerified, Valid: true, Events: len(events)}
	if len(events) == 0 {
		return fail(report, "events_missing")
	}
	byChain := map[string][]ledger.Event{}
	for _, event := range events {
		key := chainOf(event)
		byChain[key] = append(byChain[key], event)
	}
	byCheckpoint := map[string][]Checkpoint{}
	for _, checkpoint := range checkpoints {
		key := scopeOf(checkpoint)
		if key == "" {
			return fail(report, label+"_scope_missing")
		}
		byCheckpoint[key] = append(byCheckpoint[key], checkpoint)
	}
	if len(byChain) != len(byCheckpoint) {
		return fail(report, label+"_mismatch")
	}
	for key, chain := range byChain {
		if chain[0].Seq != 1 {
			return fail(report, "chain_start:"+key)
		}
		if verification := ledger.VerifyChain(chain, secret); verification.Status != ledger.StatusVerified {
			return fail(report, "chain:"+key+":"+verification.Error)
		}
		ranges := byCheckpoint[key]
		sort.Slice(ranges, func(left, right int) bool { return ranges[left].FromSeq < ranges[right].FromSeq })
		if len(ranges) == 0 {
			return fail(report, "checkpoint_missing:"+key)
		}
		previous := ""
		expectedFrom := int64(1)
		for index := range ranges {
			checkpoint := ranges[index]
			if checkpoint.FromSeq != expectedFrom || checkpoint.ToSeq < checkpoint.FromSeq || checkpoint.ToSeq > int64(len(chain)) {
				return fail(report, "checkpoint_range:"+key)
			}
			rangeEvents := chain[checkpoint.FromSeq-1 : checkpoint.ToSeq]
			hashes := make([]string, 0, len(rangeEvents))
			for _, event := range rangeEvents {
				hashes = append(hashes, event.Hash)
			}
			if MerkleRoot(hashes) != checkpoint.MerkleRoot {
				return fail(report, "merkle_root:"+key)
			}
			if expected := signCheckpoint(checkpoint, secret); !hmac.Equal([]byte(expected), []byte(checkpoint.Signature)) {
				return fail(report, "checkpoint_signature:"+key)
			}
			expectedPrevious := previous
			if index == 0 {
				expectedPrevious = rangeEvents[0].Hash
			}
			if checkpoint.PrevHash != expectedPrevious {
				return fail(report, "checkpoint_chain:"+key)
			}
			previous = checkpoint.Signature
			expectedFrom = checkpoint.ToSeq + 1
		}
		if expectedFrom != int64(len(chain))+1 {
			return fail(report, "checkpoint_range:"+key)
		}
	}
	return report
}

// Verify checks a complete bundle: every chain and checkpoint, every referenced segment, the
// manifest and the per-instance reduced state.
func Verify(bundle Bundle, secret []byte) Report {
	report := Report{CheckedAt: time.Now().UTC(), Status: ledger.StatusVerified, Valid: true}
	report.Events, report.Content = len(bundle.Events), len(bundle.Content)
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
	report.Content = len(bundle.Content)
	if !report.Valid {
		return report
	}
	for _, event := range bundle.Events {
		if event.TaskID != bundle.TaskID {
			return fail(report, "task_mismatch")
		}
	}
	if len(bundle.TaskEvents) > 0 {
		for _, event := range bundle.TaskEvents {
			if event.TaskID != bundle.TaskID {
				return fail(report, "task_authority_mismatch")
			}
		}
		if verification := VerifyTaskCheckpoints(bundle.TaskEvents, bundle.TaskCheckpoints, secret); !verification.Valid {
			return fail(report, verification.Failures[0])
		}
		derived := authority.New(bundle.TaskID, bundle.TaskEvents[0].ProjectID)
		for index := range bundle.TaskEvents {
			next, err := authority.Reduce(derived, &bundle.TaskEvents[index])
			if err != nil {
				return fail(report, "authority_reduce")
			}
			derived = next
		}
		if bundle.Authority == nil {
			return fail(report, "authority_state_missing")
		}
		derivedHash, err := authority.Hash(derived)
		if err != nil {
			return fail(report, "authority_reduce")
		}
		bundledHash, err := authority.Hash(bundle.Authority)
		if err != nil {
			return fail(report, "authority_reduce")
		}
		if derivedHash != bundledHash {
			return fail(report, "authority_state_mismatch")
		}
	} else if bundle.Authority != nil && (len(bundle.Authority.Approvals) > 0 || len(bundle.Authority.Capabilities) > 0 || len(bundle.Authority.Delegations) > 0) {
		return fail(report, "authority_events_missing")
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
	content := make(map[string]ContentRef, len(bundle.Content))
	for _, reference := range bundle.Content {
		content[reference.ID] = reference
	}
	referenced := map[string]bool{}
	for index := range bundle.Events {
		event := &bundle.Events[index]
		for _, ref := range append(append([]ledger.Ref{}, event.Inputs...), event.Outputs...) {
			referenced[ref.Content] = true
		}
		for _, segment := range payloadSegments(event) {
			referenced[segment] = true
		}
	}
	for id := range referenced {
		reference, found := content[id]
		if !found {
			return fail(report, "content_missing:"+id)
		}
		if reference.Content == nil && reference.Assurance != "opaque" {
			return fail(report, "content_bytes_missing:"+id)
		}
	}
	for _, reference := range bundle.Content {
		if reference.Content == nil || reference.Assurance == "opaque" {
			continue
		}
		if ledger.ContentHash(reference.Content) != reference.ObjectHash {
			return fail(report, "content_hash:"+reference.ID)
		}
	}
	manifest, _ := json.Marshal(struct {
		TaskID          string
		InstanceIDs     []string
		Events          []ledger.Event
		Content         []ContentRef
		Edges           []ledger.Edge
		Checkpoints     []Checkpoint
		TaskEvents      []ledger.Event
		TaskCheckpoints []Checkpoint
		Authority       *authority.State
		Policy          Policy
		States          []*state.State
	}{bundle.TaskID, bundle.InstanceIDs, bundle.Events, bundle.Content, bundle.Edges, bundle.Checkpoints, bundle.TaskEvents, bundle.TaskCheckpoints, bundle.Authority, bundle.Policy, bundle.States})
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

// ReferencedContent returns every segment id the events name, including segment lists inside a
// typed payload. A bundle must carry all of them, not only the segments the task itself recorded.
func ReferencedContent(events []ledger.Event) []string {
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
			add(ref.Content)
		}
		for _, ref := range event.Outputs {
			add(ref.Content)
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
			segments := append([]string{}, payload.InputContent...)
			if payload.RequestContent != "" {
				segments = append(segments, payload.RequestContent)
			}
			if payload.ArgumentsContent != "" {
				segments = append(segments, payload.ArgumentsContent)
			}
			return segments
		}
	case ledger.KindModelCallExecuted, ledger.KindToolCallExecuted:
		if payload, err := ledger.DecodePayload[ledger.ActionExecuted](event); err == nil {
			segments := append([]string{}, payload.OutputContent...)
			if payload.ResponseContent != "" {
				segments = append(segments, payload.ResponseContent)
			}
			return segments
		}
	case ledger.KindContentObserved:
		if payload, err := ledger.DecodePayload[ledger.ContentObserved](event); err == nil {
			segments := make([]string, 0, len(payload.Labels))
			for _, label := range payload.Labels {
				segments = append(segments, label.Content)
			}
			return segments
		}
	case ledger.KindContextAssembled:
		if payload, err := ledger.DecodePayload[ledger.ContextAssembled](event); err == nil {
			return payload.Content
		}
	case ledger.KindDelegationSpawn:
		return nil
	case ledger.KindDelegationReturn:
		if payload, err := ledger.DecodePayload[ledger.DelegationReturn](event); err == nil {
			return payload.ResultContent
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
