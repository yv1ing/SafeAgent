//go:build integration

package repository_test

import (
	"context"
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

func TestEnsureAssignmentRecordsTheOnlineBasis(t *testing.T) {
	ctx := context.Background()
	store, project, key := provision(t, "assignment-basis")
	assignment := assign(t, store, project, key, "record the basis")
	rows, err := store.AssignmentsOfCalls(ctx, project.ID, []string{assignment.Resolution.CallID})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("assignments=%d", len(rows))
	}
	row := rows[0]
	if row.TaskID != assignment.Task.ID || row.TurnID != assignment.Turn.ID || row.AgentInstanceID != assignment.Instance.ID {
		t.Fatalf("assignment=%+v", row)
	}
	if row.DurationMicros != 42 || row.RuleVersion == "" {
		t.Fatalf("basis=%+v", row)
	}
	health, err := store.LineageHealth(ctx, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if health.Assignments != 1 || health.UnresolvedAssignments != 0 {
		t.Fatalf("health=%+v", health)
	}
	if health.P95ResolutionUS != 42 || health.AverageResolutionUS != 42 {
		t.Fatalf("resolution latency=%+v", health)
	}
}

func TestFingerprintIndexFindsAnEarlierCall(t *testing.T) {
	ctx := context.Background()
	store, project, key := provision(t, "fingerprint-index")
	assignment := assign(t, store, project, key, "index a call")
	now := time.Now().UTC()
	if _, err := store.Append(ctx, ledger.Batch{
		InstanceID: assignment.Instance.ID, ProjectID: project.ID, TaskID: assignment.Task.ID, TurnID: assignment.Turn.ID,
		Events: []ledger.Draft{
			{Kind: ledger.KindTaskStarted, Boundary: ledger.BoundaryRoot, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.TaskStarted{ProjectID: project.ID, AgentKeyID: key.ID, Kind: "main"}},
			{Kind: ledger.KindInstanceStarted, Boundary: ledger.BoundaryLifecycle, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.InstanceStarted{TaskID: assignment.Task.ID, DefinitionID: assignment.Definition.ID, Kind: "main"}},
			{Kind: ledger.KindModelCallProposed, Boundary: ledger.BoundaryAction, Actor: ledger.ActorGateway, Principal: key.ID, CallID: "call_indexed", At: now, Payload: ledger.ActionProposed{ActionID: "act_indexed", ActionType: ledger.ActionModel, CallID: "call_indexed", Lane: classify.LaneMain, Operation: classify.Generation, Purpose: classify.PurposeChat}},
			{Kind: ledger.KindModelCallExecuted, Boundary: ledger.BoundaryAction, Actor: ledger.ActorModel, Principal: key.ID, CallID: "call_indexed", At: now, Payload: ledger.ActionExecuted{ActionID: "act_indexed", ActionType: ledger.ActionModel, CallID: "call_indexed", State: "completed", Outcome: classify.OutcomeOK}},
		},
		Fingerprints: []ledger.Fingerprint{{
			ProjectID: project.ID, AgentKeyID: key.ID, CallID: "call_indexed",
			Section: "response", Values: []string{"fingerprint-shared"}, CreatedAt: now,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	calls, err := store.CandidateCalls(ctx, project.ID, key.ID, []string{"fingerprint-shared"}, now.Add(time.Minute), 8)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, call := range calls {
		if call.ID == "call_indexed" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the indexed call is missing from candidates: %+v", calls)
	}
}

func TestAnnotationsAreProjectScopedRecords(t *testing.T) {
	ctx := context.Background()
	store, project, key := provision(t, "annotations")
	assignment := assign(t, store, project, key, "annotate")
	row := &entity.Annotation{
		ID: "ant_test", ProjectID: project.ID, TaskID: assignment.Task.ID, ActorUserID: "usr_1",
		Kind: "reassign", SubjectType: "call", SubjectID: "call_missing", TargetID: assignment.Task.ID,
		Reason: "test correction", CreatedAt: time.Now().UTC(),
	}
	if err := store.CreateAnnotation(ctx, row); err != nil {
		t.Fatal(err)
	}
	rows, err := store.ProjectAnnotations(ctx, project.ID, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != row.ID || rows[0].Reason != row.Reason {
		t.Fatalf("annotations=%+v", rows)
	}
}
