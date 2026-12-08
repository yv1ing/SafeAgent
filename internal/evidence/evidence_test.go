package evidence_test

import (
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/evidence"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/state"
)

const secret = "0123456789abcdef0123456789abcdef"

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

func event(sequence int64, kind ledger.Kind, payload any, previous string) ledger.Event {
	return ledger.Event{
		ID: ledger.NewID("evt"), TaskID: "tsk_1", TurnID: "trn_1", InstanceID: "agi_1", ProjectID: "project_1",
		Seq: sequence, Kind: kind, Boundary: ledger.BoundaryIngress, Actor: ledger.ActorGateway,
		At: time.Unix(1, 0).UTC(), Payload: ledger.MustMarshal(payload), PrevHash: previous,
	}
}

func TestBundleRejectsMissingContent(t *testing.T) {
	value := event(1, ledger.KindContentObserved, map[string]int{"n": 1}, "")
	value.Inputs = []ledger.Ref{{Content: "seg_missing", Role: "observation"}}
	if err := ledger.Sign(&value, []byte(secret)); err != nil {
		t.Fatal(err)
	}
	events := []ledger.Event{value}
	checkpoint := evidence.NewCheckpoint("agi_1", events, []byte(secret), nil)
	bundle := evidence.Build("tsk_1", []string{"agi_1"}, events, nil, nil, []*state.State{reduced(t, events)}, []evidence.Checkpoint{checkpoint}, nil, nil, nil, evidence.Policy{}, []byte(secret))
	report := evidence.Verify(bundle, []byte(secret))
	if report.Valid || len(report.Failures) == 0 || report.Failures[0] != "content_missing:seg_missing" {
		t.Fatalf("missing segment was not detected: %+v", report)
	}
}

func TestBundleVerifiesAndDetectsTampering(t *testing.T) {
	events := []ledger.Event{}
	previous := ""
	for index := 0; index < 2; index++ {
		value := event(int64(index+1), ledger.KindContentObserved, map[string]int{"n": index}, previous)
		if err := ledger.Sign(&value, []byte(secret)); err != nil {
			t.Fatal(err)
		}
		previous = value.Hash
		events = append(events, value)
	}
	checkpoint := evidence.NewCheckpoint("agi_1", events, []byte(secret), nil)
	content := []byte("hello")
	bundle := evidence.Build("tsk_1", []string{"agi_1"}, events, []evidence.ContentRef{{ID: "cnt_1", ObjectHash: ledger.ContentHash(content), Content: content}}, nil, []*state.State{reduced(t, events)}, []evidence.Checkpoint{checkpoint}, nil, nil, nil, evidence.Policy{}, []byte(secret))
	if report := evidence.Verify(bundle, []byte(secret)); !report.Valid {
		t.Fatalf("valid bundle failed: %+v", report)
	}
	bundle.Events[0].Payload = []byte(`{"n":99}`)
	if report := evidence.Verify(bundle, []byte(secret)); report.Valid || report.Failures[0] != "chain:agi_1:hash_mismatch" {
		t.Fatalf("tamper was not detected: %+v", report)
	}
}

func TestCheckpointChainVerifiesAndDetectsReplacements(t *testing.T) {
	events := make([]ledger.Event, 0, 3)
	previous := ""
	for index := 0; index < 3; index++ {
		value := event(int64(index+1), ledger.KindContentObserved, map[string]int{"n": index}, previous)
		if err := ledger.Sign(&value, []byte(secret)); err != nil {
			t.Fatal(err)
		}
		previous = value.Hash
		events = append(events, value)
	}
	first := evidence.NewCheckpoint("agi_1", events[:2], []byte(secret), nil)
	second := evidence.NewCheckpoint("agi_1", events[2:], []byte(secret), &first)
	if report := evidence.VerifyCheckpoints(events, []evidence.Checkpoint{first, second}, []byte(secret)); !report.Valid {
		t.Fatalf("valid checkpoint chain failed: %+v", report)
	}
	if report := evidence.VerifyCheckpoints(events, []evidence.Checkpoint{second}, []byte(secret)); report.Valid || report.Failures[0] != "checkpoint_range:agi_1" {
		t.Fatalf("a missing preceding checkpoint was not detected: %+v", report)
	}
}

func TestBundleRejectsMissingPayloadContent(t *testing.T) {
	value := event(1, ledger.KindModelCallProposed, ledger.ActionProposed{
		ActionID: "act_1", ActionType: ledger.ActionModel, RequestContent: "seg_payload",
	}, "")
	value.Boundary = ledger.BoundaryAction
	if err := ledger.Sign(&value, []byte(secret)); err != nil {
		t.Fatal(err)
	}
	events := []ledger.Event{value}
	checkpoint := evidence.NewCheckpoint("agi_1", events, []byte(secret), nil)
	bundle := evidence.Build("tsk_1", []string{"agi_1"}, events, nil, nil, []*state.State{reduced(t, events)}, []evidence.Checkpoint{checkpoint}, nil, nil, nil, evidence.Policy{}, []byte(secret))
	report := evidence.Verify(bundle, []byte(secret))
	if report.Valid || report.Failures[0] != "content_missing:seg_payload" {
		t.Fatalf("payload segment omission was not detected: %+v", report)
	}
}

func TestBundleRejectsEditedProjectionsAndTruncatedRanges(t *testing.T) {
	events := []ledger.Event{}
	previous := ""
	for index := 0; index < 3; index++ {
		value := event(int64(index+1), ledger.KindContentObserved, map[string]int{"n": index}, previous)
		if err := ledger.Sign(&value, []byte(secret)); err != nil {
			t.Fatal(err)
		}
		previous = value.Hash
		events = append(events, value)
	}
	checkpoint := evidence.NewCheckpoint("agi_1", events, []byte(secret), nil)
	current := reduced(t, events)
	bundle := evidence.Build("tsk_1", []string{"agi_1"}, events, nil, nil, []*state.State{current}, []evidence.Checkpoint{checkpoint}, nil, nil, nil, evidence.Policy{}, []byte(secret))
	if report := evidence.Verify(bundle, []byte(secret)); !report.Valid {
		t.Fatalf("valid bundle failed: %+v", report)
	}
	bundle.States[0].Risk.Score = 9
	if report := evidence.Verify(bundle, []byte(secret)); report.Valid {
		t.Fatal("an edited state projection must not verify")
	}
	bundle = evidence.Build("tsk_1", []string{"agi_1"}, events, nil, nil, []*state.State{current}, []evidence.Checkpoint{checkpoint}, nil, nil, nil, evidence.Policy{}, []byte(secret))
	bundle.Events = bundle.Events[:2]
	if report := evidence.Verify(bundle, []byte(secret)); report.Valid {
		t.Fatal("a truncated event range must not verify")
	}
	empty := evidence.Verify(evidence.Bundle{Manifest: evidence.Manifest{Version: evidence.BundleVersion}}, []byte(secret))
	if empty.Valid || len(empty.Failures) == 0 || empty.Failures[0] != "events_missing" {
		t.Fatalf("an empty bundle must not verify: %+v", empty)
	}
}

func TestBundleBindsCheckpointAndManifestTimestamps(t *testing.T) {
	value := event(1, ledger.KindContentObserved, map[string]int{"n": 1}, "")
	if err := ledger.Sign(&value, []byte(secret)); err != nil {
		t.Fatal(err)
	}
	events := []ledger.Event{value}
	checkpoint := evidence.NewCheckpoint("agi_1", events, []byte(secret), nil)
	bundle := evidence.Build("tsk_1", []string{"agi_1"}, events, nil, nil, []*state.State{reduced(t, events)}, []evidence.Checkpoint{checkpoint}, nil, nil, nil, evidence.Policy{}, []byte(secret))
	if report := evidence.Verify(bundle, []byte(secret)); !report.Valid {
		t.Fatalf("valid bundle failed: %+v", report)
	}
	bundle.Checkpoints[0].CreatedAt = bundle.Checkpoints[0].CreatedAt.Add(time.Second)
	if report := evidence.Verify(bundle, []byte(secret)); report.Valid {
		t.Fatal("a tampered checkpoint timestamp verified")
	}
	bundle = evidence.Build("tsk_1", []string{"agi_1"}, events, nil, nil, []*state.State{reduced(t, events)}, []evidence.Checkpoint{checkpoint}, nil, nil, nil, evidence.Policy{}, []byte(secret))
	bundle.Manifest.GeneratedAt = bundle.Manifest.GeneratedAt.Add(time.Second)
	if report := evidence.Verify(bundle, []byte(secret)); report.Valid {
		t.Fatal("a tampered manifest timestamp verified")
	}
}

func TestReferencedContentCollectsEveryReference(t *testing.T) {
	value := event(1, ledger.KindModelCallProposed, ledger.ActionProposed{
		ActionID: "act_1", CallID: "call_1", InputContent: []string{"seg_payload"},
		RequestContent: "seg_request", ArgumentsContent: "seg_arguments",
	}, "")
	value.Inputs = []ledger.Ref{{Content: "seg_input", Role: "prompt"}}
	value.Outputs = []ledger.Ref{{Content: "seg_payload", Role: "observation"}}
	got := evidence.ReferencedContent([]ledger.Event{value})
	want := map[string]bool{"seg_input": true, "seg_payload": true, "seg_request": true, "seg_arguments": true}
	if len(got) != len(want) {
		t.Fatalf("content=%v", got)
	}
	for _, id := range got {
		if !want[id] {
			t.Fatalf("unexpected content %s in %v", id, got)
		}
	}
}
