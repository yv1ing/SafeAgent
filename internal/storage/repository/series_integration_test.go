//go:build integration

package repository_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
)

func insertCall(ctx context.Context, t *testing.T, store *repository.Store, projectID, keyID, id string, at time.Time) {
	t.Helper()
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO model_calls
		(id, project_id, agent_key_id, created_at, updated_at, state, outcome, lane, input_tokens, output_tokens, duration_milliseconds)
		VALUES (?, ?, ?, ?, ?, 'completed', 'ok', 'main', 10, 20, 100)`,
		id, projectID, keyID, at, at); err != nil {
		t.Fatal(err)
	}
}

func seriesTotal(ctx context.Context, t *testing.T, store *repository.Store, projectID string, since, until time.Time) int64 {
	t.Helper()
	series, err := store.TrafficSeries(ctx, []string{projectID}, "1h", since, until, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	total := int64(0)
	for _, bucket := range series {
		total += bucket.Requests
	}
	return total
}

func TestTrafficSeriesCountsEveryCallOnce(t *testing.T) {
	ctx := context.Background()
	store, project, key := provision(t, "traffic-series")
	base := time.Now().UTC().Truncate(time.Hour).Add(-3 * time.Hour)
	for index := 0; index < 4; index++ {
		insertCall(ctx, t, store, project.ID, key.ID, fmt.Sprintf("call_early_%d", index), base.Add(5*time.Minute))
	}
	for index := 0; index < 3; index++ {
		insertCall(ctx, t, store, project.ID, key.ID, fmt.Sprintf("call_middle_%d", index), base.Add(time.Hour+5*time.Minute))
	}
	for index := 0; index < 3; index++ {
		insertCall(ctx, t, store, project.ID, key.ID, fmt.Sprintf("call_late_%d", index), base.Add(2*time.Hour+30*time.Minute))
	}
	if err := store.Rollup(ctx, base.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if total := seriesTotal(ctx, t, store, project.ID, base, base.Add(3*time.Hour)); total != 10 {
		t.Fatalf("the series counted %d calls, want 10", total)
	}
	// A clock that moved backwards must not drop the buckets a later run already rolled up.
	if err := store.Rollup(ctx, base.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if total := seriesTotal(ctx, t, store, project.ID, base, base.Add(3*time.Hour)); total != 10 {
		t.Fatalf("the series lost calls after a clock rollback: %d", total)
	}
	// A window that starts after the watermark is served entirely by the tail and must still count.
	if total := seriesTotal(ctx, t, store, project.ID, base.Add(2*time.Hour), base.Add(3*time.Hour)); total != 3 {
		t.Fatalf("a recent window counted %d calls, want 3", total)
	}
}

func TestAppendReplayReturnsTheCommittedInstance(t *testing.T) {
	ctx := context.Background()
	store, project, key := provision(t, "replay")
	assignment := assign(t, store, project, key, "replay goal")
	batch := ledger.Batch{
		InstanceID: assignment.Instance.ID, ProjectID: project.ID, TaskID: assignment.Task.ID, TurnID: assignment.Turn.ID,
		Events: []ledger.Draft{
			{Kind: ledger.KindTaskStarted, Boundary: ledger.BoundaryRoot, Actor: ledger.ActorGateway, Principal: key.ID, At: time.Now().UTC(), Payload: ledger.TaskStarted{ProjectID: project.ID, AgentKeyID: key.ID, Kind: "main"}},
			{Kind: ledger.KindInstanceStarted, Boundary: ledger.BoundaryLifecycle, Actor: ledger.ActorGateway, Principal: key.ID, At: time.Now().UTC(), Payload: ledger.InstanceStarted{TaskID: assignment.Task.ID, DefinitionID: assignment.Definition.ID, Kind: "main"}},
		},
	}
	batch.IdempotencyKey = "replay-key"
	first, err := store.Append(ctx, batch)
	if err != nil {
		t.Fatal(err)
	}
	if first.Instance.ID != assignment.Instance.ID || first.Events == 0 {
		t.Fatalf("first append=%+v", first)
	}
	replayed, err := store.Append(ctx, batch)
	if err != nil {
		t.Fatalf("a replay was reported as an error: %v", err)
	}
	if replayed.Instance.ID != assignment.Instance.ID {
		t.Fatalf("a replay lost the instance: %+v", replayed.Instance)
	}
	events, err := store.InstanceEvents(ctx, project.ID, assignment.Instance.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != first.Events {
		t.Fatalf("a replay duplicated the chain: %d events after %d", len(events), first.Events)
	}
}

func TestReconcileClosesCallsWhoseInstanceAlreadyEnded(t *testing.T) {
	ctx := context.Background()
	store, project, key := provision(t, "reconcile")
	assignment := assign(t, store, project, key, "reconcile goal")
	now := time.Now().UTC()
	if _, err := store.Append(ctx, ledger.Batch{
		InstanceID: assignment.Instance.ID, ProjectID: project.ID, TaskID: assignment.Task.ID, TurnID: assignment.Turn.ID,
		Events: []ledger.Draft{
			{Kind: ledger.KindTaskStarted, Boundary: ledger.BoundaryRoot, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.TaskStarted{ProjectID: project.ID, AgentKeyID: key.ID, Kind: "main"}},
			{Kind: ledger.KindInstanceStarted, Boundary: ledger.BoundaryLifecycle, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.InstanceStarted{TaskID: assignment.Task.ID, DefinitionID: assignment.Definition.ID, Kind: "main"}},
			{Kind: ledger.KindModelCallProposed, Boundary: ledger.BoundaryAction, Actor: ledger.ActorGateway, Principal: key.ID, CallID: "call_lost", ActionID: "act_lost", At: now, Payload: ledger.ActionProposed{ActionID: "act_lost", ActionType: ledger.ActionModel, CallID: "call_lost", Lane: classify.LaneMain, Operation: classify.Generation, Purpose: classify.PurposeChat}},
			{Kind: ledger.KindInstanceEnded, Boundary: ledger.BoundaryRoot, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.InstanceEnded{Outcome: "ended"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	reconciled, err := store.ReconcileRunningCalls(ctx, now.Add(time.Second))
	if err != nil || reconciled != 1 {
		t.Fatalf("reconciled=%d err=%v", reconciled, err)
	}
	call, err := store.Call(ctx, project.ID, "call_lost")
	if err != nil || call.State != "interrupted" {
		t.Fatalf("call=%+v err=%v", call, err)
	}
}
