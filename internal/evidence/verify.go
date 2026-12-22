package evidence

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"sort"

	"time"

	"github.com/yv1ing/SafeAgent/internal/authority"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/platform/signing"
	"github.com/yv1ing/SafeAgent/internal/state"
)

// Verify checks a bundle in the order an auditor reads it: structure, signature, hashes, checkpoint
// ranges, the authority chain, the reduced state and the content digests. The first failure names
// the exact section so a report is actionable rather than a single opaque "invalid".
func Verify(bundle Bundle, public ed25519.PublicKey) Report {
	report := Report{CheckedAt: time.Now().UTC(), Status: ledger.StatusVerified, Valid: true}
	report.Events, report.Content = len(bundle.Events), len(bundle.Content)
	fail := func(code string) Report {
		report.Valid, report.Status = false, ledger.StatusBroken
		report.Failures = append(report.Failures, code)
		return report
	}
	if bundle.Manifest.Version != BundleVersion {
		return fail("manifest_version")
	}
	if bundle.Manifest.Verifier != Verifier {
		return fail("manifest_verifier")
	}
	if bundle.Manifest.Algorithm != SignatureAlg {
		return fail("manifest_algorithm")
	}
	if !signing.VerifyWith(public, signing.DomainManifest, manifestPayload(bundle.Manifest), bundle.Manifest.Signature) {
		return fail("manifest_signature")
	}
	if len(bundle.Events) == 0 {
		return fail("events_missing")
	}
	if hash, err := bundleHash(bundle); err != nil {
		return fail("bundle_structure")
	} else if hash != bundle.Manifest.BundleHash {
		return fail("manifest_hash")
	}
	for _, event := range bundle.Events {
		if event.TaskID != bundle.TaskID || event.ProjectID != bundle.ProjectID {
			return fail("task_mismatch")
		}
	}
	for instanceID, chain := range groupEvents(bundle.Events, ScopeInstance) {
		if verification := ledger.VerifyChain(chain); verification.Status != ledger.StatusVerified {
			return fail("chain:" + instanceID + ":" + verification.Error)
		}
	}
	report = verifyRanges(bundle.Events, bundle.Checkpoints, public, ScopeInstance, report)
	if !report.Valid {
		return report
	}
	if len(bundle.TaskEvents) == 0 && len(bundle.TaskCheckpoints) > 0 {
		return fail("task_checkpoints_unexpected")
	}
	if len(bundle.TaskEvents) > 0 || bundle.Authority != nil {
		report = verifyAuthority(bundle, public, report)
		if !report.Valid {
			return report
		}
	}
	if taskEnded(bundle.Events) {
		report = verifyFinal(bundle, report)
		if !report.Valid {
			return report
		}
	} else {
		report.Status = ledger.StatusInProgress
	}
	report = verifyStates(bundle, report)
	if !report.Valid {
		return report
	}
	return verifyContent(bundle, report)
}

func taskEnded(events []ledger.Event) bool {
	for _, event := range events {
		if event.Kind == ledger.KindTaskEnded {
			return true
		}
	}
	return false
}

// verifyFinal requires an ended task to prove where its chains stopped. Without a final checkpoint
// on every chain, an exporter could drop trailing events and their checkpoints together and still
// produce a bundle that folds to a consistent head.
func verifyFinal(bundle Bundle, report Report) Report {
	fail := func(code string) Report {
		report.Valid, report.Status = false, ledger.StatusBroken
		report.Failures = append(report.Failures, code)
		return report
	}
	for instanceID, chain := range groupEvents(bundle.Events, ScopeInstance) {
		last, found := lastCheckpoint(bundle.Checkpoints, func(checkpoint Checkpoint) string { return checkpoint.InstanceID }, instanceID)
		if !found {
			return fail("checkpoint_missing:" + instanceID)
		}
		if !last.Final || last.ToSeq != int64(len(chain)) {
			return fail("checkpoint_not_final:" + instanceID)
		}
	}
	if len(bundle.TaskEvents) > 0 {
		taskID := bundle.TaskID
		last, found := lastCheckpoint(bundle.TaskCheckpoints, func(checkpoint Checkpoint) string { return checkpoint.TaskID }, taskID)
		if !found {
			return fail("task_checkpoints_missing")
		}
		if !last.Final || last.ToSeq != int64(len(bundle.TaskEvents)) {
			return fail("task_checkpoint_not_final")
		}
	}
	return report
}

func lastCheckpoint(checkpoints []Checkpoint, keyOf func(Checkpoint) string, key string) (Checkpoint, bool) {
	found := false
	var last Checkpoint
	for _, checkpoint := range checkpoints {
		if keyOf(checkpoint) != key {
			continue
		}
		if !found || checkpoint.ToSeq > last.ToSeq {
			last, found = checkpoint, true
		}
	}
	return last, found
}

func verifyAuthority(bundle Bundle, public ed25519.PublicKey, report Report) Report {
	fail := func(code string) Report {
		report.Valid, report.Status = false, ledger.StatusBroken
		report.Failures = append(report.Failures, code)
		return report
	}
	if len(bundle.TaskEvents) == 0 {
		return fail("authority_events_missing")
	}
	for _, event := range bundle.TaskEvents {
		if event.TaskID != bundle.TaskID || event.ProjectID != bundle.ProjectID {
			return fail("task_authority_mismatch")
		}
	}
	if verification := ledger.VerifyChain(bundle.TaskEvents); verification.Status != ledger.StatusVerified {
		return fail("task_chain:" + verification.Error)
	}
	report = verifyRanges(bundle.TaskEvents, bundle.TaskCheckpoints, public, ScopeTask, report)
	if !report.Valid {
		return report
	}
	if err := authority.VerifyTokens(bundle.TaskEvents, public); err != nil {
		return fail("capability_signature")
	}
	if bundle.Authority == nil {
		return fail("authority_state_missing")
	}
	derived := authority.New(bundle.TaskID, bundle.ProjectID)
	for index := range bundle.TaskEvents {
		next, err := authority.Reduce(derived, &bundle.TaskEvents[index])
		if err != nil {
			return fail("authority_reduce")
		}
		derived = next
	}
	derivedHash, err := authority.Hash(derived)
	if err != nil {
		return fail("authority_reduce")
	}
	bundledHash, err := authority.Hash(bundle.Authority)
	if err != nil {
		return fail("authority_reduce")
	}
	if derivedHash != bundledHash {
		return fail("authority_state_mismatch")
	}
	return report
}

func verifyStates(bundle Bundle, report Report) Report {
	fail := func(code string) Report {
		report.Valid, report.Status = false, ledger.StatusBroken
		report.Failures = append(report.Failures, code)
		return report
	}
	if len(bundle.States) == 0 && len(groupEvents(bundle.Events, ScopeInstance)) == 0 {
		return report
	}
	states := map[string]*state.State{}
	for _, value := range bundle.States {
		if value != nil {
			states[value.InstanceID] = value
		}
	}
	for instanceID, chain := range groupEvents(bundle.Events, ScopeInstance) {
		derived := state.New(instanceID, chain[0].TaskID, chain[0].ProjectID)
		for index := range chain {
			next, err := state.Reduce(derived, &chain[index])
			if err != nil {
				return fail("state_reduce:" + instanceID)
			}
			derived = next
		}
		bundled, found := states[instanceID]
		if !found {
			return fail("state_missing:" + instanceID)
		}
		derivedHash, err := state.Hash(derived)
		if err != nil {
			return fail("state_reduce:" + instanceID)
		}
		bundledHash, err := state.Hash(bundled)
		if err != nil {
			return fail("state_reduce:" + instanceID)
		}
		if derivedHash != bundledHash {
			return fail("state_mismatch:" + instanceID)
		}
	}
	return report
}

func verifyContent(bundle Bundle, report Report) Report {
	fail := func(code string) Report {
		report.Valid, report.Status = false, ledger.StatusBroken
		report.Failures = append(report.Failures, code)
		return report
	}
	content := make(map[string]ContentRef, len(bundle.Content))
	for _, reference := range bundle.Content {
		content[reference.ID] = reference
	}
	for _, id := range ReferencedContent(bundle.Events) {
		reference, found := content[id]
		if !found {
			return fail("content_missing:" + id)
		}
		if reference.Content == nil && reference.Assurance != "opaque" {
			return fail("content_bytes_missing:" + id)
		}
	}
	for _, reference := range bundle.Content {
		if reference.Content == nil || reference.Assurance == "opaque" {
			continue
		}
		if ledger.ContentHash(reference.Content) != reference.ObjectHash {
			return fail("content_hash:" + reference.ID)
		}
	}
	return report
}

// verifyRanges walks one chain's checkpoints: every range must continue where the previous one
// ended, cover the whole chain, carry a valid signature and fold to the recorded Merkle root. A
// chain that ends before its last event fails, which is how a truncated tail is caught when the
// last checkpoint is marked final.
func verifyRanges(events []ledger.Event, checkpoints []Checkpoint, public ed25519.PublicKey, scope string, report Report) Report {
	fail := func(code string) Report {
		report.Valid, report.Status = false, ledger.StatusBroken
		report.Failures = append(report.Failures, code)
		return report
	}
	if len(events) == 0 {
		return fail("events_missing")
	}
	if len(checkpoints) == 0 {
		return fail(scope + "_checkpoints_missing")
	}
	byChain := groupEvents(events, scope)
	byScope := map[string][]Checkpoint{}
	for _, checkpoint := range checkpoints {
		if checkpoint.Scope != scope {
			return fail("checkpoint_scope")
		}
		key := checkpoint.InstanceID
		if scope == ScopeTask {
			key = checkpoint.TaskID
		}
		if key == "" {
			return fail(scope + "_scope_missing")
		}
		byScope[key] = append(byScope[key], checkpoint)
	}
	if len(byChain) != len(byScope) {
		return fail(scope + "_mismatch")
	}
	for key, chain := range byChain {
		ranges := byScope[key]
		if len(ranges) == 0 {
			return fail("checkpoint_missing:" + key)
		}
		sort.Slice(ranges, func(left, right int) bool { return ranges[left].FromSeq < ranges[right].FromSeq })
		previousSignature := ""
		expectedFrom := int64(1)
		for index := range ranges {
			checkpoint := ranges[index]
			if checkpoint.ProjectID != chain[0].ProjectID {
				return fail("checkpoint_project:" + key)
			}
			if checkpoint.TaskID != chain[0].TaskID {
				return fail("checkpoint_task:" + key)
			}
			if checkpoint.Algorithm != SignatureAlg || checkpoint.MerkleAlgorithm != MerkleAlgorithm {
				return fail("checkpoint_algorithm:" + key)
			}
			if checkpoint.Final && index != len(ranges)-1 {
				return fail("checkpoint_final_early:" + key)
			}
			if checkpoint.FromSeq != expectedFrom || checkpoint.ToSeq < checkpoint.FromSeq || checkpoint.ToSeq > int64(len(chain)) {
				return fail("checkpoint_range:" + key)
			}
			rangeEvents := chain[checkpoint.FromSeq-1 : checkpoint.ToSeq]
			if checkpoint.EventCount != int64(len(rangeEvents)) {
				return fail("checkpoint_count:" + key)
			}
			if MerkleRoot(rangeEvents) != checkpoint.MerkleRoot {
				return fail("merkle_root:" + key)
			}
			if checkpoint.HeadHash != rangeEvents[len(rangeEvents)-1].Hash {
				return fail("checkpoint_head:" + key)
			}
			if checkpoint.PrevCheckpointHash != previousSignature {
				return fail("checkpoint_chain:" + key)
			}
			if err := checkpoint.VerifySignature(public); err != nil {
				return fail("checkpoint_signature:" + key)
			}
			if checkpoint.KeyID != ranges[0].KeyID {
				return fail("checkpoint_key:" + key)
			}
			previousSignature = checkpoint.Signature
			expectedFrom = checkpoint.ToSeq + 1
		}
		if expectedFrom != int64(len(chain))+1 {
			return fail("checkpoint_range:" + key)
		}
	}
	return report
}

// groupEvents splits a chain set by its owning scope. An instance verification groups by instance;
// a task authority verification groups by task, because every event of that chain carries the same
// task id and a different instance id only when a human acted through one.
func groupEvents(events []ledger.Event, scope string) map[string][]ledger.Event {
	groups := map[string][]ledger.Event{}
	for _, event := range events {
		key := event.InstanceID
		if scope == ScopeTask {
			key = event.TaskID
		}
		groups[key] = append(groups[key], event)
	}
	for key := range groups {
		sort.Slice(groups[key], func(left, right int) bool { return groups[key][left].Seq < groups[key][right].Seq })
	}
	return groups
}

// Marshal renders a bundle for export. The signature covers the bundle hash, not the JSON spelling,
// so a reader may re-indent the file without breaking verification.
func Marshal(bundle Bundle) ([]byte, error) { return json.MarshalIndent(bundle, "", "  ") }

func Unmarshal(payload []byte) (Bundle, error) {
	var bundle Bundle
	err := json.Unmarshal(payload, &bundle)
	if err == nil && bundle.Manifest.Version == 0 {
		err = errors.New("the bundle has no manifest")
	}
	return bundle, err
}

// PublicKeyOf returns the key a bundle carries. A verifier combines it with an out-of-band pinned
// key when the operator wants to prove which process produced the bundle.
func PublicKeyOf(bundle Bundle) (ed25519.PublicKey, error) {
	if len(bundle.Manifest.PublicKey) == 0 {
		return nil, errors.New("the bundle carries no public key")
	}
	return signingPublicKey(bundle.Manifest.PublicKey)
}

// VerifyCheckpoints verifies one instance chain against the checkpoints that cover it.
func VerifyCheckpoints(events []ledger.Event, checkpoints []Checkpoint, public ed25519.PublicKey) Report {
	report := Report{CheckedAt: time.Now().UTC(), Status: ledger.StatusVerified, Valid: true, Events: len(events)}
	return verifyRanges(events, checkpoints, public, ScopeInstance, report)
}

// VerifyTaskCheckpoints verifies the task authority chain and its checkpoints.
func VerifyTaskCheckpoints(events []ledger.Event, checkpoints []Checkpoint, public ed25519.PublicKey) Report {
	report := Report{CheckedAt: time.Now().UTC(), Status: ledger.StatusVerified, Valid: true, Events: len(events)}
	return verifyRanges(events, checkpoints, public, ScopeTask, report)
}
