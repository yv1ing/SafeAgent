// Package evidence builds and verifies offline evidence bundles. It never reads the database, so a
// bundle is a self-contained artefact: the reviewer needs only the bundle and the public key.
package evidence

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/yv1ing/SafeAgent/internal/authority"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/platform/signing"
	"github.com/yv1ing/SafeAgent/internal/state"
)

const (
	// BundleVersion changes whenever the bundle layout or the verification order changes. A verifier
	// refuses a bundle it does not know rather than ignoring sections it cannot interpret.
	BundleVersion = 5
	Verifier      = "safeagent/evidence"
)

// Checkpoint attests to one contiguous range of a chain. Its signature covers the range, the head
// hash and the previous checkpoint, so deleting or reordering checkpoints breaks the chain and
// rewriting one requires the private key.
type Checkpoint struct {
	ID                 string    `json:"id"`
	ProjectID          string    `json:"project_id"`
	Scope              string    `json:"scope"`
	TaskID             string    `json:"task_id,omitempty"`
	InstanceID         string    `json:"agent_instance_id,omitempty"`
	FromSeq            int64     `json:"from_seq"`
	ToSeq              int64     `json:"to_seq"`
	EventCount         int64     `json:"event_count"`
	HeadHash           string    `json:"head_hash"`
	MerkleRoot         string    `json:"merkle_root"`
	MerkleAlgorithm    string    `json:"merkle_algorithm"`
	PrevCheckpointHash string    `json:"prev_checkpoint_hash,omitempty"`
	KeyID              string    `json:"key_id"`
	Algorithm          string    `json:"algorithm"`
	Signature          string    `json:"signature"`
	Final              bool      `json:"final"`
	CreatedAt          time.Time `json:"created_at"`
}

const (
	ScopeInstance   = "instance"
	ScopeTask       = "task"
	MerkleAlgorithm = "SHA-256/domain-separated"
	SignatureAlg    = "Ed25519"
)

// MerkleRoot folds the event hashes of one range. Leaves bind the sequence number, so a range whose
// events were renumbered produces a different root even when the hashes themselves are unchanged.
func MerkleRoot(events []ledger.Event) string {
	if len(events) == 0 {
		return leafHash(0, "")
	}
	level := make([]string, len(events))
	for index, event := range events {
		level[index] = leafHash(event.Seq, event.Hash)
	}
	for len(level) > 1 {
		next := make([]string, 0, (len(level)+1)/2)
		for index := 0; index < len(level); index += 2 {
			right := level[index]
			if index+1 < len(level) {
				right = level[index+1]
			}
			next = append(next, nodeHash(level[index], right))
		}
		level = next
	}
	return level[0]
}

func leafHash(seq int64, hash string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s/leaf\x00%d\x00%s", signing.DomainCheckpoint, seq, hash)))
	return hex.EncodeToString(sum[:])
}

func nodeHash(left, right string) string {
	sum := sha256.Sum256([]byte(signing.DomainCheckpoint + "/node\x00" + left + right))
	return hex.EncodeToString(sum[:])
}

// NewCheckpoint signs one range. previous carries the chain link: the new checkpoint names the
// previous signature, which is what makes a removal detectable without an external witness.
func NewCheckpoint(projectID, scope, taskID, instanceID string, events []ledger.Event, keys *signing.KeySet, previous *Checkpoint, final bool) (Checkpoint, error) {
	if keys == nil {
		return Checkpoint{}, errors.New("a signing key is required")
	}
	checkpoint := Checkpoint{
		ID: ledger.NewID("ckp"), ProjectID: projectID, Scope: scope,
		TaskID: taskID, InstanceID: instanceID,
		MerkleRoot: MerkleRoot(events), MerkleAlgorithm: MerkleAlgorithm,
		KeyID: keys.KeyID(), Algorithm: SignatureAlg,
		Final: final, CreatedAt: time.Now().UTC().Truncate(time.Microsecond),
	}
	if len(events) > 0 {
		checkpoint.FromSeq, checkpoint.ToSeq = events[0].Seq, events[len(events)-1].Seq
		checkpoint.EventCount = int64(len(events))
		checkpoint.HeadHash = events[len(events)-1].Hash
	}
	if previous != nil {
		checkpoint.PrevCheckpointHash = previous.Signature
	}
	payload, err := checkpointPayload(checkpoint)
	if err != nil {
		return Checkpoint{}, err
	}
	checkpoint.Signature = keys.Sign(signing.DomainCheckpoint, payload)
	return checkpoint, nil
}

func checkpointPayload(checkpoint Checkpoint) ([]byte, error) {
	return json.Marshal(struct {
		ID                 string `json:"id"`
		ProjectID          string `json:"project_id"`
		Scope              string `json:"scope"`
		TaskID             string `json:"task_id,omitempty"`
		InstanceID         string `json:"agent_instance_id,omitempty"`
		FromSeq            int64  `json:"from_seq"`
		ToSeq              int64  `json:"to_seq"`
		EventCount         int64  `json:"event_count"`
		HeadHash           string `json:"head_hash"`
		MerkleRoot         string `json:"merkle_root"`
		MerkleAlgorithm    string `json:"merkle_algorithm"`
		PrevCheckpointHash string `json:"prev_checkpoint_hash,omitempty"`
		KeyID              string `json:"key_id"`
		Algorithm          string `json:"algorithm"`
		Final              bool   `json:"final"`
		CreatedAt          int64  `json:"created_at"`
	}{checkpoint.ID, checkpoint.ProjectID, checkpoint.Scope, checkpoint.TaskID, checkpoint.InstanceID,
		checkpoint.FromSeq, checkpoint.ToSeq, checkpoint.EventCount, checkpoint.HeadHash,
		checkpoint.MerkleRoot, checkpoint.MerkleAlgorithm, checkpoint.PrevCheckpointHash,
		checkpoint.KeyID, checkpoint.Algorithm, checkpoint.Final, checkpoint.CreatedAt.UTC().UnixMicro()})
}

// VerifySignature checks a checkpoint against the public key. It is separate from the range checks
// so a caller can order failures the way an auditor expects: signature first, then content.
func (checkpoint Checkpoint) VerifySignature(public []byte) error {
	payload, err := checkpointPayload(checkpoint)
	if err != nil {
		return err
	}
	if !signing.VerifyWith(public, signing.DomainCheckpoint, payload, checkpoint.Signature) {
		return errSignature
	}
	return nil
}

var errSignature = errors.New("checkpoint_signature")

type ContentRef struct {
	ID              string `json:"id"`
	ObjectHash      string `json:"object_hash"`
	MediaType       string `json:"media_type"`
	Content         []byte `json:"content,omitempty"`
	Integrity       string `json:"integrity"`
	Confidentiality string `json:"confidentiality"`
	Provenance      []byte `json:"provenance,omitempty"`
	Taint           []byte `json:"taint,omitempty"`
	Assurance       string `json:"assurance,omitempty"`
}

type Policy struct {
	Version int64           `json:"version"`
	Hash    string          `json:"hash"`
	Rules   json.RawMessage `json:"rules,omitempty"`
}

type Key struct {
	ID     string `json:"id"`
	Public []byte `json:"public"`
}

type Manifest struct {
	Version     int       `json:"version"`
	BundleHash  string    `json:"bundle_hash"`
	Signature   string    `json:"signature"`
	Verifier    string    `json:"verifier"`
	KeyID       string    `json:"key_id"`
	Algorithm   string    `json:"algorithm"`
	PublicKey   []byte    `json:"public_key"`
	GeneratedAt time.Time `json:"generated_at"`
}

// Bundle is one task's evidence: every agent instance chain, the delegation edges that connect them,
// the content they reference, the per-instance reduced state, and the authority chain.
type Bundle struct {
	TaskID          string           `json:"task_id"`
	ProjectID       string           `json:"project_id"`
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
	Scope     string    `json:"scope,omitempty"`
	Events    int       `json:"events"`
	Content   int       `json:"content"`
	Failures  []string  `json:"failures,omitempty"`
	CheckedAt time.Time `json:"checked_at"`
}

// Build assembles and signs a bundle. The caller supplies already-decrypted content; Build only
// hashes and signs, so it cannot change what the chain recorded.
func Build(bundle Bundle, keys *signing.KeySet) (Bundle, error) {
	if keys == nil {
		return Bundle{}, errors.New("a signing key is required")
	}
	bundle.Manifest = Manifest{
		Version: BundleVersion, Verifier: Verifier, KeyID: keys.KeyID(),
		Algorithm: SignatureAlg, PublicKey: keys.PublicPEM(),
		GeneratedAt: time.Now().UTC().Truncate(time.Microsecond),
	}
	hash, err := bundleHash(bundle)
	if err != nil {
		return Bundle{}, err
	}
	bundle.Manifest.BundleHash = hash
	bundle.Manifest.Signature = keys.Sign(signing.DomainManifest, manifestPayload(bundle.Manifest))
	return bundle, nil
}

func manifestPayload(manifest Manifest) []byte {
	payload, _ := json.Marshal(struct {
		Version     int    `json:"version"`
		BundleHash  string `json:"bundle_hash"`
		Verifier    string `json:"verifier"`
		KeyID       string `json:"key_id"`
		Algorithm   string `json:"algorithm"`
		GeneratedAt int64  `json:"generated_at"`
	}{manifest.Version, manifest.BundleHash, manifest.Verifier, manifest.KeyID, manifest.Algorithm,
		manifest.GeneratedAt.UTC().UnixMicro()})
	return payload
}

func bundleHash(bundle Bundle) (string, error) {
	payload, err := json.Marshal(struct {
		TaskID          string
		ProjectID       string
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
	}{bundle.TaskID, bundle.ProjectID, bundle.InstanceIDs, bundle.Events, bundle.Content, bundle.Edges,
		bundle.Checkpoints, bundle.TaskEvents, bundle.TaskCheckpoints, bundle.Authority, bundle.Policy, bundle.States})
	if err != nil {
		return "", err
	}
	return ledger.ContentHash(payload), nil
}

// ReferencedContent lists every content reference the events name, so a builder knows what to
// include and a verifier knows what must be present.
func ReferencedContent(events []ledger.Event) []string {
	seen := map[string]bool{}
	result := []string{}
	for _, event := range events {
		for _, ref := range append(append([]ledger.Ref{}, event.Inputs...), event.Outputs...) {
			if ref.Content != "" && !seen[ref.Content] {
				seen[ref.Content] = true
				result = append(result, ref.Content)
			}
		}
		for _, segment := range PayloadSegments(&event) {
			if segment != "" && !seen[segment] {
				seen[segment] = true
				result = append(result, segment)
			}
		}
	}
	sort.Strings(result)
	return result
}

// signingVerify and signingPublicKey keep the signing package's API out of the verifier's signature
// so callers pass a plain Ed25519 key.
func signingVerify(public ed25519.PublicKey, domain string, payload []byte, signature string) bool {
	if len(public) != ed25519.PublicKeySize {
		return false
	}
	return signing.VerifyWith(public, domain, payload, signature)
}

func signingPublicKey(payload []byte) (ed25519.PublicKey, error) {
	block, _ := pem.Decode(payload)
	if block == nil {
		return nil, errors.New("the public key is not PEM encoded")
	}
	return signing.ParsePublicKey(pem.EncodeToMemory(block))
}

// PayloadSegments extracts every content reference an event payload names. It is used by the bundle
// builder and verifier so both agree on what must be included.
func PayloadSegments(event *ledger.Event) []string {
	return payloadSegments(event)
}

func payloadSegments(event *ledger.Event) []string {
	if len(event.Payload) == 0 {
		return nil
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(event.Payload, &decoded); err != nil {
		return nil
	}
	segments := []string{}
	for _, field := range []string{"arguments_content", "request_content", "response_content", "result_content"} {
		if raw, found := decoded[field]; found {
			var value string
			if json.Unmarshal(raw, &value) == nil && value != "" {
				segments = append(segments, value)
			}
		}
	}
	for _, field := range []string{"input_content", "output_content", "result_content"} {
		if raw, found := decoded[field]; found {
			var values []string
			if json.Unmarshal(raw, &values) == nil {
				segments = append(segments, values...)
			}
		}
	}
	return segments
}
