package evidence_test

import (
	"crypto/ed25519"
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/authority"
	"github.com/yv1ing/SafeAgent/internal/evidence"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/platform/signing"
	"github.com/yv1ing/SafeAgent/internal/state"
)

func keys(t *testing.T) *signing.KeySet {
	t.Helper()
	_, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return signing.New("test", private)
}

func event(sequence int64, kind ledger.Kind, payload any, previous string) ledger.Event {
	return ledger.Event{
		ID: ledger.NewID("evt"), TaskID: "tsk_1", TurnID: "trn_1", InstanceID: "agi_1", ProjectID: "project_1",
		Seq: sequence, Kind: kind, Boundary: ledger.BoundaryIngress, Actor: ledger.ActorGateway,
		At: time.Unix(int64(sequence), 0).UTC(), Payload: ledger.MustMarshal(payload), PrevHash: previous,
	}
}

func chain(t *testing.T, length int) []ledger.Event {
	t.Helper()
	events := make([]ledger.Event, 0, length)
	previous := ""
	for index := int64(1); index <= int64(length); index++ {
		value := event(index, ledger.KindContentObserved, ledger.ContentObserved{Source: "request", Integrity: "trusted", Confidentiality: "public"}, previous)
		if err := ledger.Seal(&value); err != nil {
			t.Fatal(err)
		}
		previous = value.Hash
		events = append(events, value)
	}
	return events
}

func reduced(t *testing.T, events []ledger.Event) *state.State {
	t.Helper()
	current := state.New(events[0].InstanceID, events[0].TaskID, events[0].ProjectID)
	for index := range events {
		next, err := state.Reduce(current, &events[index])
		if err != nil {
			t.Fatal(err)
		}
		current = next
	}
	return current
}

// bundle builds a complete two-checkpoint bundle over one instance chain.
func bundle(t *testing.T, signed *signing.KeySet, events []ledger.Event) evidence.Bundle {
	t.Helper()
	middle := (len(events) + 1) / 2
	first, err := buildCheckpoint("project_1", evidence.ScopeInstance, "tsk_1", "agi_1", events[:middle], signed, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	second, err := buildCheckpoint("project_1", evidence.ScopeInstance, "tsk_1", "agi_1", events[middle:], signed, &first, true)
	if err != nil {
		t.Fatal(err)
	}
	built, err := evidence.Build(evidence.Bundle{
		TaskID: "tsk_1", ProjectID: "project_1", InstanceIDs: []string{"agi_1"},
		Events: events, States: []*state.State{reduced(t, events)},
		Checkpoints: []evidence.Checkpoint{first, second},
	}, signed)
	if err != nil {
		t.Fatal(err)
	}
	return built
}

func TestVerifyAcceptsACompleteBundle(t *testing.T) {
	signed := keys(t)
	value := bundle(t, signed, chain(t, 4))
	report := evidence.Verify(value, signed.Public())
	if !report.Valid || report.Status != ledger.StatusInProgress {
		t.Fatalf("report = %+v", report)
	}
	payload, err := evidence.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := evidence.Unmarshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if report := evidence.Verify(restored, signed.Public()); !report.Valid {
		t.Fatalf("an exported bundle did not verify: %+v", report)
	}
	public, err := evidence.PublicKeyOf(restored)
	if err != nil {
		t.Fatal(err)
	}
	if report := evidence.Verify(restored, public); !report.Valid {
		t.Fatal("the bundle key did not verify the bundle")
	}
}

func TestVerifyRejectsEveryTampering(t *testing.T) {
	signed := keys(t)
	base := bundle(t, signed, chain(t, 4))
	other := keys(t)
	cases := []struct {
		name   string
		mutate func(*evidence.Bundle)
		public ed25519.PublicKey
		want   string
	}{
		{"event payload", func(b *evidence.Bundle) { b.Events[1].Payload = []byte(`{"changed":true}`) }, signed.Public(), "manifest_hash"},
		{"dropped tail", func(b *evidence.Bundle) {
			b.Events = b.Events[:2]
			b.Checkpoints = b.Checkpoints[:1]
		}, signed.Public(), "manifest_hash"},
		{"dropped checkpoint", func(b *evidence.Bundle) { b.Checkpoints = b.Checkpoints[1:] }, signed.Public(), "manifest_hash"},
		{"reordered events", func(b *evidence.Bundle) {
			b.Events[0], b.Events[1] = b.Events[1], b.Events[0]
		}, signed.Public(), "manifest_hash"},
		{"foreign key", func(b *evidence.Bundle) {}, other.Public(), "manifest_signature"},
		{"state", func(b *evidence.Bundle) { b.States[0].Risk.Score = 1 }, signed.Public(), "manifest_hash"},
		{"missing state", func(b *evidence.Bundle) { b.States = nil }, signed.Public(), "manifest_hash"},
	}
	for _, test := range cases {
		candidate := base
		candidate.Events = append([]ledger.Event(nil), base.Events...)
		candidate.Checkpoints = append([]evidence.Checkpoint(nil), base.Checkpoints...)
		candidate.States = append([]*state.State(nil), base.States...)
		test.mutate(&candidate)
		report := evidence.Verify(candidate, test.public)
		if report.Valid {
			t.Fatalf("%s: a tampered bundle verified", test.name)
		}
		if report.Failures[0] != test.want {
			t.Fatalf("%s: failure = %v, want %s", test.name, report.Failures, test.want)
		}
	}
}

// resign rewrites a bundle's manifest so the tests can reach the checks behind the hash: without it
// only the manifest would ever fail.
func resign(t *testing.T, value evidence.Bundle, signed *signing.KeySet) evidence.Bundle {
	t.Helper()
	built, err := evidence.Build(value, signed)
	if err != nil {
		t.Fatal(err)
	}
	return built
}

func TestVerifyDetectsInnerTamperingAfterResigning(t *testing.T) {
	signed := keys(t)
	events := chain(t, 4)
	base := bundle(t, signed, events)
	cases := []struct {
		name   string
		mutate func(*evidence.Bundle)
		want   string
	}{
		{"chain hash", func(b *evidence.Bundle) {
			b.Events[2].Hash = b.Events[0].Hash
		}, "chain:agi_1:hash_mismatch"},
		{"checkpoint signature", func(b *evidence.Bundle) {
			b.Checkpoints[1].KeyID = "other"
		}, "checkpoint_signature:agi_1"},
		{"checkpoint chain", func(b *evidence.Bundle) {
			b.Checkpoints[1].PrevCheckpointHash = ""
		}, "checkpoint_chain:agi_1"},
		{"merkle root", func(b *evidence.Bundle) {
			b.Checkpoints[0].MerkleRoot = b.Checkpoints[1].MerkleRoot
		}, "merkle_root:agi_1"},
		{"head hash", func(b *evidence.Bundle) {
			b.Checkpoints[1].HeadHash = b.Checkpoints[0].HeadHash
		}, "checkpoint_head:agi_1"},
		{"checkpoint range", func(b *evidence.Bundle) {
			b.Checkpoints = b.Checkpoints[:1]
		}, "checkpoint_range:agi_1"},
		{"state mismatch", func(b *evidence.Bundle) {
			b.States[0].Risk.Score = 1
		}, "state_mismatch:agi_1"},
		{"content missing", func(b *evidence.Bundle) {
			b.Events[0].Inputs = []ledger.Ref{{Content: "seg_missing", Role: "observation"}}
		}, "chain:agi_1:hash_mismatch"},
	}
	for _, test := range cases {
		candidate := base
		candidate.Events = append([]ledger.Event(nil), base.Events...)
		candidate.Checkpoints = append([]evidence.Checkpoint(nil), base.Checkpoints...)
		candidate.States = append([]*state.State(nil), base.States...)
		test.mutate(&candidate)
		candidate = resign(t, candidate, signed)
		report := evidence.Verify(candidate, signed.Public())
		if report.Valid {
			t.Fatalf("%s: a tampered bundle verified", test.name)
		}
		if report.Failures[0] != test.want {
			t.Fatalf("%s: failure = %v, want %s", test.name, report.Failures, test.want)
		}
	}
}

func TestVerifyRequiresAuthorityEventsWhenAuthorityStateIsPresent(t *testing.T) {
	signed := keys(t)
	events := chain(t, 2)
	built := bundle(t, signed, events)
	built.Authority = authority.New("tsk_1", "project_1")
	built = resign(t, built, signed)
	report := evidence.Verify(built, signed.Public())
	if report.Valid || report.Failures[0] != "authority_events_missing" {
		t.Fatalf("report = %+v", report)
	}
}

func TestMerkleRootBindsSequence(t *testing.T) {
	events := chain(t, 3)
	renumbered := append([]ledger.Event(nil), events...)
	renumbered[2].Seq = 9
	if evidence.MerkleRoot(events) == evidence.MerkleRoot(renumbered) {
		t.Fatal("renumbering an event kept the Merkle root")
	}
	swapped := append([]ledger.Event(nil), events...)
	swapped[0], swapped[1] = swapped[1], swapped[0]
	if evidence.MerkleRoot(events) == evidence.MerkleRoot(swapped) {
		t.Fatal("reordering events kept the Merkle root")
	}
	if evidence.MerkleRoot(nil) == "" {
		t.Fatal("an empty range has no root")
	}
}

func TestFinalCheckpointMustReachTheHead(t *testing.T) {
	signed := keys(t)
	events := chain(t, 4)
	first, err := buildCheckpoint("project_1", evidence.ScopeInstance, "tsk_1", "agi_1", events[:2], signed, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	report := evidence.VerifyCheckpoints(events, []evidence.Checkpoint{first}, signed.Public())
	if report.Valid || report.Failures[0] != "checkpoint_range:agi_1" {
		t.Fatalf("report = %+v", report)
	}
}

func buildCheckpoint(projectID, scope, taskID, instanceID string, events []ledger.Event, signed *signing.KeySet, prior *evidence.Checkpoint, final bool) (evidence.Checkpoint, error) {
	return evidence.NewCheckpoint(projectID, scope, taskID, instanceID, events, signed, prior, final)
}

func endedChain(t *testing.T, length int) []ledger.Event {
	t.Helper()
	events := chain(t, length-1)
	previous := events[len(events)-1].Hash
	value := event(int64(length), ledger.KindTaskEnded, ledger.TaskEnded{Outcome: "completed"}, previous)
	if err := ledger.Seal(&value); err != nil {
		t.Fatal(err)
	}
	return append(events, value)
}

func TestEndedTaskRequiresFinalCheckpoints(t *testing.T) {
	signed := keys(t)
	events := endedChain(t, 4)
	middle := (len(events) + 1) / 2
	first, err := buildCheckpoint("project_1", evidence.ScopeInstance, "tsk_1", "agi_1", events[:middle], signed, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	second, err := buildCheckpoint("project_1", evidence.ScopeInstance, "tsk_1", "agi_1", events[middle:], signed, &first, true)
	if err != nil {
		t.Fatal(err)
	}
	build := func(checkpoints []evidence.Checkpoint, states []*state.State) evidence.Bundle {
		value, err := evidence.Build(evidence.Bundle{
			TaskID: "tsk_1", ProjectID: "project_1", InstanceIDs: []string{"agi_1"},
			Events: events, States: states, Checkpoints: checkpoints,
		}, signed)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	states := []*state.State{reduced(t, events)}
	if report := evidence.Verify(build([]evidence.Checkpoint{first, second}, states), signed.Public()); !report.Valid || report.Status != ledger.StatusVerified {
		t.Fatalf("an ended task bundle did not verify: %+v", report)
	}
	openSecond, err := buildCheckpoint("project_1", evidence.ScopeInstance, "tsk_1", "agi_1", events[middle:], signed, &first, false)
	if err != nil {
		t.Fatal(err)
	}
	if report := evidence.Verify(build([]evidence.Checkpoint{first, openSecond}, states), signed.Public()); report.Valid || report.Failures[0] != "checkpoint_not_final:agi_1" {
		t.Fatalf("an unterminated instance chain was accepted: %+v", report)
	}
	earlyFirst, err := buildCheckpoint("project_1", evidence.ScopeInstance, "tsk_1", "agi_1", events[:middle], signed, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if report := evidence.Verify(build([]evidence.Checkpoint{earlyFirst, second}, states), signed.Public()); report.Valid || report.Failures[0] != "checkpoint_final_early:agi_1" {
		t.Fatalf("a middle final checkpoint was accepted: %+v", report)
	}
	if report := evidence.Verify(build([]evidence.Checkpoint{first, second}, nil), signed.Public()); report.Valid || report.Failures[0] != "state_missing:agi_1" {
		t.Fatalf("a bundle without states was accepted: %+v", report)
	}
}
