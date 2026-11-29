package evidence_test

import (
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/evidence"
	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

const secret = "0123456789abcdef0123456789abcdef"

func reduced(t *testing.T, events []trajectory.Event) *state.State {
	t.Helper()
	current := state.New(events[0].TrajectoryID, events[0].ProjectID)
	for index := range events {
		next, err := state.Reduce(current, &events[index])
		if err != nil {
			t.Fatal(err)
		}
		current = next
	}
	return current
}

func TestBundleRejectsMissingSegment(t *testing.T) {
	event := trajectory.Event{
		ID: trajectory.NewID("evt"), TrajectoryID: "trj_1", ProjectID: "project_1", Seq: 1,
		Kind: trajectory.KindObservation, Boundary: trajectory.BoundaryIngress, Actor: trajectory.ActorGateway,
		At: time.Unix(1, 0).UTC(), Inputs: []trajectory.Ref{{Segment: "seg_missing", Role: "observation"}},
		Payload: trajectory.MustMarshal(map[string]int{"n": 1}),
	}
	if err := trajectory.Sign(&event, []byte(secret)); err != nil {
		t.Fatal(err)
	}
	events := []trajectory.Event{event}
	checkpoint := evidence.NewCheckpoint("trj_1", events, []byte(secret), nil)
	bundle := evidence.Build("trj_1", events, nil, nil, reduced(t, events), []evidence.Checkpoint{checkpoint}, nil, evidence.Policy{}, []byte(secret))
	report := evidence.Verify(bundle, []byte(secret))
	if report.Valid || len(report.Failures) == 0 || report.Failures[0] != "segment_missing:seg_missing" {
		t.Fatalf("missing segment was not detected: %+v", report)
	}
}

func TestBundleVerifiesAndDetectsTampering(t *testing.T) {
	events := []trajectory.Event{}
	previous := ""
	for index := 0; index < 2; index++ {
		event := trajectory.Event{
			ID: trajectory.NewID("evt"), TrajectoryID: "trj_1", ProjectID: "project_1", Seq: int64(index + 1),
			Kind: trajectory.KindObservation, Boundary: trajectory.BoundaryIngress, Actor: trajectory.ActorGateway,
			At: time.Unix(1, 0).UTC(), Payload: trajectory.MustMarshal(map[string]int{"n": index}), PrevHash: previous,
		}
		if err := trajectory.Sign(&event, []byte(secret)); err != nil {
			t.Fatal(err)
		}
		previous = event.Hash
		events = append(events, event)
	}
	checkpoint := evidence.NewCheckpoint("trj_1", events, []byte(secret), nil)
	content := []byte("hello")
	bundle := evidence.Build("trj_1", events, []evidence.Segment{{ID: trajectory.ContentHash(content), Content: content}}, nil, reduced(t, events), []evidence.Checkpoint{checkpoint}, nil, evidence.Policy{}, []byte(secret))
	if report := evidence.Verify(bundle, []byte(secret)); !report.Valid {
		t.Fatalf("valid bundle failed: %+v", report)
	}
	bundle.Events[0].Payload = []byte(`{"n":99}`)
	if report := evidence.Verify(bundle, []byte(secret)); report.Valid || report.Failures[0] != "chain:hash_mismatch" {
		t.Fatalf("tamper was not detected: %+v", report)
	}
}

func TestCheckpointChainVerifiesAndDetectsReplacements(t *testing.T) {
	events := make([]trajectory.Event, 0, 3)
	previous := ""
	for index := 0; index < 3; index++ {
		event := trajectory.Event{
			ID: trajectory.NewID("evt"), TrajectoryID: "trj_1", ProjectID: "project_1", Seq: int64(index + 1),
			Kind: trajectory.KindObservation, Boundary: trajectory.BoundaryIngress, Actor: trajectory.ActorGateway,
			At: time.Unix(1, 0).UTC(), Payload: trajectory.MustMarshal(map[string]int{"n": index}), PrevHash: previous,
		}
		if err := trajectory.Sign(&event, []byte(secret)); err != nil {
			t.Fatal(err)
		}
		previous = event.Hash
		events = append(events, event)
	}
	first := evidence.NewCheckpoint("trj_1", events[:2], []byte(secret), nil)
	second := evidence.NewCheckpoint("trj_1", events[2:], []byte(secret), &first)
	if report := evidence.VerifyCheckpoints(events, []evidence.Checkpoint{first, second}, []byte(secret)); !report.Valid {
		t.Fatalf("valid checkpoint chain failed: %+v", report)
	}
	if report := evidence.VerifyCheckpoints(events, []evidence.Checkpoint{second}, []byte(secret)); report.Valid || report.Failures[0] != "checkpoint_range" {
		t.Fatalf("a missing preceding checkpoint was not detected: %+v", report)
	}
}

func TestBundleRejectsMissingPayloadSegment(t *testing.T) {
	event := trajectory.Event{
		ID: trajectory.NewID("evt"), TrajectoryID: "trj_1", ProjectID: "project_1", Seq: 1,
		Kind: trajectory.KindActionProposed, Boundary: trajectory.BoundaryAction, Actor: trajectory.ActorGateway,
		At: time.Unix(1, 0).UTC(), Payload: trajectory.MustMarshal(trajectory.ActionProposed{
			ActionID: "act_1", ActionType: trajectory.ActionModel, RequestSegment: "seg_payload",
		}),
	}
	if err := trajectory.Sign(&event, []byte(secret)); err != nil {
		t.Fatal(err)
	}
	events := []trajectory.Event{event}
	checkpoint := evidence.NewCheckpoint("trj_1", events, []byte(secret), nil)
	bundle := evidence.Build("trj_1", events, nil, nil, reduced(t, events), []evidence.Checkpoint{checkpoint}, nil, evidence.Policy{}, []byte(secret))
	report := evidence.Verify(bundle, []byte(secret))
	if report.Valid || report.Failures[0] != "segment_missing:seg_payload" {
		t.Fatalf("payload segment omission was not detected: %+v", report)
	}
}

func TestBundleRejectsEditedProjectionsAndTruncatedRanges(t *testing.T) {
	events := []trajectory.Event{}
	previous := ""
	for index := 0; index < 3; index++ {
		event := trajectory.Event{
			ID: trajectory.NewID("evt"), TrajectoryID: "trj_1", ProjectID: "project_1", Seq: int64(index + 1),
			Kind: trajectory.KindObservation, Boundary: trajectory.BoundaryIngress, Actor: trajectory.ActorGateway,
			At: time.Unix(1, 0).UTC(), Payload: trajectory.MustMarshal(map[string]int{"n": index}), PrevHash: previous,
		}
		if err := trajectory.Sign(&event, []byte(secret)); err != nil {
			t.Fatal(err)
		}
		previous = event.Hash
		events = append(events, event)
	}
	checkpoint := evidence.NewCheckpoint("trj_1", events, []byte(secret), nil)
	current := reduced(t, events)
	bundle := evidence.Build("trj_1", events, nil, nil, current, []evidence.Checkpoint{checkpoint}, nil, evidence.Policy{}, []byte(secret))
	if report := evidence.Verify(bundle, []byte(secret)); !report.Valid {
		t.Fatalf("valid bundle failed: %+v", report)
	}
	bundle.State.Risk.Score = 9
	if report := evidence.Verify(bundle, []byte(secret)); report.Valid {
		t.Fatal("an edited state projection must not verify")
	}
	bundle = evidence.Build("trj_1", events, nil, nil, current, []evidence.Checkpoint{checkpoint}, nil, evidence.Policy{}, []byte(secret))
	bundle.Events = bundle.Events[:2]
	bundle.ToSeq = 2
	if report := evidence.Verify(bundle, []byte(secret)); report.Valid {
		t.Fatal("a truncated event range must not verify")
	}
	empty := evidence.Verify(evidence.Bundle{Manifest: evidence.Manifest{Version: evidence.BundleVersion}}, []byte(secret))
	if empty.Valid || len(empty.Failures) == 0 || empty.Failures[0] != "events_missing" {
		t.Fatalf("an empty bundle must not verify: %+v", empty)
	}
}

func TestBundleBindsCheckpointAndManifestTimestamps(t *testing.T) {
	event := trajectory.Event{
		ID: trajectory.NewID("evt"), TrajectoryID: "trj_1", ProjectID: "project_1", Seq: 1,
		Kind: trajectory.KindObservation, Boundary: trajectory.BoundaryIngress, Actor: trajectory.ActorGateway,
		At: time.Unix(1, 0).UTC(), Payload: trajectory.MustMarshal(map[string]int{"n": 1}),
	}
	if err := trajectory.Sign(&event, []byte(secret)); err != nil {
		t.Fatal(err)
	}
	events := []trajectory.Event{event}
	checkpoint := evidence.NewCheckpoint("trj_1", events, []byte(secret), nil)
	bundle := evidence.Build("trj_1", events, nil, nil, reduced(t, events), []evidence.Checkpoint{checkpoint}, nil, evidence.Policy{}, []byte(secret))
	if report := evidence.Verify(bundle, []byte(secret)); !report.Valid {
		t.Fatalf("valid bundle failed: %+v", report)
	}
	bundle.Checkpoints[0].CreatedAt = bundle.Checkpoints[0].CreatedAt.Add(time.Second)
	if report := evidence.Verify(bundle, []byte(secret)); report.Valid {
		t.Fatal("a tampered checkpoint timestamp verified")
	}
	bundle = evidence.Build("trj_1", events, nil, nil, reduced(t, events), []evidence.Checkpoint{checkpoint}, nil, evidence.Policy{}, []byte(secret))
	bundle.Manifest.GeneratedAt = bundle.Manifest.GeneratedAt.Add(time.Second)
	if report := evidence.Verify(bundle, []byte(secret)); report.Valid {
		t.Fatal("a tampered manifest timestamp verified")
	}
}
