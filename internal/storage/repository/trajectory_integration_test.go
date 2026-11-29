//go:build integration

package repository_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

const secret = "0123456789abcdef0123456789abcdef"

func database(t *testing.T) *repository.Store {
	t.Helper()
	dsn := os.Getenv("SAFEAGENT_TEST_DATABASE")
	if dsn == "" {
		t.Skip("SAFEAGENT_TEST_DATABASE is not set")
	}
	store := repository.Open(dsn, []byte(secret))
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.DB.ExecContext(context.Background(), `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	if err := store.Prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	return store
}

func TestTrajectoryAppendProjectsStateCallsAndCheckpoints(t *testing.T) {
	ctx := context.Background()
	store := database(t)
	project, err := store.CreateProject(ctx, &entity.Project{Name: "integration", RetentionDays: 30, CoverageThreshold: 0.9, CreatedAt: time.Now().UTC()}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAgentKey(ctx, project.ID, "agent", "agent-secret", 0, 0, 0, "agent", true)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := store.EnsureTrajectory(ctx, project.ID, key.ID, "session-1", "test")
	if err != nil {
		t.Fatal(err)
	}
	content := []byte("hello integration")
	segmentID := trajectory.ContentHash(content)
	now := time.Now().UTC()
	callID := "call_integration"
	_, err = store.Append(ctx, trajectory.Batch{
		TrajectoryID: summary.ID, ProjectID: project.ID,
		Segments: []trajectory.Segment{{ID: segmentID, TrajectoryID: summary.ID, MediaType: "text/plain", BytesRef: segmentID, Size: int64(len(content)), Integrity: trajectory.IntegrityTrusted, Confidentiality: trajectory.ConfidentialityPrivate, SourceEvent: "evt_start", CreatedAt: now}},
		Blobs:    []trajectory.Blob{{Hash: segmentID, Bytes: content, MediaType: "text/plain", CreatedAt: now}},
		Events: []trajectory.Draft{
			{ID: "evt_start", Kind: trajectory.KindTrajectoryStart, Boundary: trajectory.BoundaryRoot, Actor: trajectory.ActorGateway, Principal: key.ID, At: now, Payload: trajectory.Start{ProjectID: project.ID, AgentKeyID: key.ID, SessionID: "session-1", Lane: classify.LaneMain, CoverageThreshold: 0.9, StartedAt: now}},
			{ID: "evt_action", Kind: trajectory.KindActionProposed, Boundary: trajectory.BoundaryAction, Actor: trajectory.ActorGateway, Principal: key.ID, CallID: callID, ActionID: "act_1", At: now, Inputs: []trajectory.Ref{{Segment: segmentID, Role: "prompt"}}, Payload: trajectory.ActionProposed{ActionID: "act_1", ActionType: trajectory.ActionModel, CallID: callID, Operation: classify.Generation, Purpose: classify.PurposeChat, Lane: classify.LaneMain, PublicModel: "gpt-5"}},
			{ID: "evt_observe", Kind: trajectory.KindObservation, Boundary: trajectory.BoundaryIngress, Actor: trajectory.ActorGateway, Principal: key.ID, CallID: callID, At: now, Outputs: []trajectory.Ref{{Segment: segmentID, Role: "observation"}}, Payload: trajectory.Observation{Source: "client", Integrity: trajectory.IntegrityTrusted, Confidentiality: trajectory.ConfidentialityPrivate, CallID: callID}},
			{ID: "evt_gate", Kind: trajectory.KindGateDecision, Boundary: trajectory.BoundaryAction, Actor: trajectory.ActorGateway, Principal: key.ID, CallID: callID, ActionID: "act_1", At: now, Checks: []trajectory.Check{{ID: "check_1", Kind: "deterministic", Status: "finding", Code: "prompt_injection", Severity: "medium", Confidence: 0.8}}, Payload: trajectory.GateDecision{DecisionID: "dec_1", Gate: "action", Action: "block", Blocked: true, CallID: callID, ActionID: "act_1", Checks: []trajectory.Check{{ID: "check_1", Kind: "deterministic", Status: "finding", Code: "prompt_injection", Severity: "medium", Confidence: 0.8}}}},
			{ID: "evt_execute", Kind: trajectory.KindActionExecuted, Boundary: trajectory.BoundaryAction, Actor: trajectory.ActorModel, Principal: key.ID, CallID: callID, ActionID: "act_1", At: now, Payload: trajectory.ActionExecuted{ActionID: "act_1", ActionType: trajectory.ActionModel, CallID: callID, State: "completed", Outcome: classify.OutcomeBlocked, Blocked: true}},
			{ID: "evt_end", Kind: trajectory.KindTrajectoryEnd, Boundary: trajectory.BoundaryRoot, Actor: trajectory.ActorGateway, Principal: key.ID, At: now, Payload: trajectory.TrajectoryEnd{Outcome: "blocked"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	call, err := store.Call(ctx, project.ID, callID)
	if err != nil {
		t.Fatal(err)
	}
	if call.TrajectoryID != summary.ID || call.State != "completed" || call.Outcome != classify.OutcomeBlocked {
		t.Fatalf("call projection=%+v", call)
	}
	if call.FindingCount != 1 || call.MaxSeverity != "medium" {
		t.Fatalf("call finding projection=%+v", call)
	}
	current, err := store.TrajectoryState(ctx, project.ID, summary.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Coverage <= 0 || current.HeadEvent == "" {
		t.Fatalf("state=%+v", current)
	}
	findings, err := store.FindingsOfTrajectory(ctx, project.ID, summary.ID)
	if err != nil || len(findings) == 0 {
		t.Fatalf("findings=%v err=%v", findings, err)
	}
	edges, err := store.EdgesOfTrajectory(ctx, project.ID, summary.ID)
	if err != nil || len(edges) == 0 {
		t.Fatalf("edges=%v err=%v", edges, err)
	}
	if report, err := store.VerifyTrajectory(ctx, project.ID, summary.ID); err != nil || report.Status != trajectory.StatusVerified {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	bundle, err := store.EvidenceBundle(ctx, project.ID, summary.ID)
	if err != nil {
		t.Fatal(err)
	}
	if bundle.TrajectoryID != summary.ID || len(bundle.Events) != 6 {
		t.Fatalf("bundle=%+v", bundle)
	}
	if err := store.RebuildTrajectory(ctx, project.ID, summary.ID); err != nil {
		t.Fatal(err)
	}
	rebuilt, err := store.TrajectoryState(ctx, project.ID, summary.ID)
	if err != nil || rebuilt.HeadEvent != current.HeadEvent {
		t.Fatalf("rebuilt=%+v err=%v", rebuilt, err)
	}
}

func TestInterruptedCallIsClosedOnStartup(t *testing.T) {
	ctx := context.Background()
	store := database(t)
	project, err := store.CreateProject(ctx, &entity.Project{Name: "recover", RetentionDays: 30, CoverageThreshold: 0.9, CreatedAt: time.Now().UTC()}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAgentKey(ctx, project.ID, "agent", "agent-secret", 0, 0, 0, "agent", true)
	if err != nil {
		t.Fatal(err)
	}
	summary, _ := store.EnsureTrajectory(ctx, project.ID, key.ID, "", "")
	now := time.Now().UTC()
	if _, err := store.Append(ctx, trajectory.Batch{TrajectoryID: summary.ID, ProjectID: project.ID, Events: []trajectory.Draft{
		{Kind: trajectory.KindTrajectoryStart, Boundary: trajectory.BoundaryRoot, Actor: trajectory.ActorGateway, Principal: key.ID, At: now, Payload: trajectory.Start{ProjectID: project.ID, AgentKeyID: key.ID, Lane: classify.LaneMain}},
		{Kind: trajectory.KindActionProposed, Boundary: trajectory.BoundaryAction, Actor: trajectory.ActorGateway, Principal: key.ID, CallID: "call_running", ActionID: "act_running", At: now, Payload: trajectory.ActionProposed{ActionID: "act_running", ActionType: trajectory.ActionModel, CallID: "call_running", Lane: classify.LaneMain, Operation: classify.Generation, Purpose: classify.PurposeChat}},
	}}); err != nil {
		t.Fatal(err)
	}
	interrupted, err := store.InterruptRunning(ctx)
	if err != nil || interrupted != 1 {
		t.Fatalf("interrupted=%d err=%v", interrupted, err)
	}
	call, err := store.Call(ctx, project.ID, "call_running")
	if err != nil || call.State != "interrupted" {
		t.Fatalf("call=%+v err=%v", call, err)
	}
	events, _ := store.TrajectoryEvents(ctx, project.ID, summary.ID)
	found := false
	for _, event := range events {
		if event.Kind == trajectory.KindTrajectoryEnd {
			found = true
		}
	}
	if !found {
		t.Fatal("interruption did not append trajectory.end")
	}
}

func TestCallByToolCallFindsTheProposal(t *testing.T) {
	ctx := context.Background()
	store := database(t)
	project, err := store.CreateProject(ctx, &entity.Project{Name: "tool-lookup", RetentionDays: 30, CoverageThreshold: 0.9, CreatedAt: time.Now().UTC()}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAgentKey(ctx, project.ID, "agent", "agent-secret", 0, 0, 0, "agent", true)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := store.EnsureTrajectory(ctx, project.ID, key.ID, "tool-session", "lookup")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := store.Append(ctx, trajectory.Batch{TrajectoryID: summary.ID, ProjectID: project.ID, Events: []trajectory.Draft{
		{Kind: trajectory.KindTrajectoryStart, Boundary: trajectory.BoundaryRoot, Actor: trajectory.ActorGateway, Principal: key.ID, At: now, Payload: trajectory.Start{ProjectID: project.ID, AgentKeyID: key.ID, SessionID: "tool-session", Lane: classify.LaneMain}},
		{Kind: trajectory.KindActionProposed, Boundary: trajectory.BoundaryAction, Actor: trajectory.ActorGateway, Principal: key.ID, CallID: "call_tool", ActionID: "act_model", At: now, Payload: trajectory.ActionProposed{ActionID: "act_model", ActionType: trajectory.ActionModel, CallID: "call_tool", Lane: classify.LaneMain, Operation: classify.Generation, Purpose: classify.PurposeChat}},
		{Kind: trajectory.KindActionProposed, Boundary: trajectory.BoundaryAction, Actor: trajectory.ActorModel, Principal: key.ID, CallID: "call_tool", ActionID: "act_tool", At: now, Payload: trajectory.ActionProposed{ActionID: "act_tool", ActionType: trajectory.ActionTool, CallID: "call_tool", ToolCallID: "tool_1", ToolName: "read", Sink: "file_read"}},
	}}); err != nil {
		t.Fatal(err)
	}
	call, err := store.CallByToolCall(ctx, project.ID, key.ID, "tool_1")
	if err != nil || call == nil || call.ID != "call_tool" {
		t.Fatalf("call=%+v err=%v", call, err)
	}
}

func TestCloseTrajectoryStopsFurtherAppends(t *testing.T) {
	ctx := context.Background()
	store := database(t)
	project, err := store.CreateProject(ctx, &entity.Project{Name: "close", RetentionDays: 30, CoverageThreshold: 0.9, CreatedAt: time.Now().UTC()}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAgentKey(ctx, project.ID, "agent", "agent-secret", 0, 0, 0, "agent", true)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := store.EnsureTrajectory(ctx, project.ID, key.ID, "close-session", "close")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := store.Append(ctx, trajectory.Batch{TrajectoryID: summary.ID, ProjectID: project.ID, Events: []trajectory.Draft{
		{Kind: trajectory.KindTrajectoryStart, Boundary: trajectory.BoundaryRoot, Actor: trajectory.ActorGateway, Principal: key.ID, At: now, Payload: trajectory.Start{ProjectID: project.ID, AgentKeyID: key.ID, SessionID: "close-session", Lane: classify.LaneMain}},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := store.CloseTrajectory(ctx, project.ID, summary.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := store.CloseTrajectory(ctx, project.ID, summary.ID, "admin"); !errors.Is(err, repository.ErrTrajectoryNotOpen) {
		t.Fatalf("second close error=%v", err)
	}
	_, err = store.Append(ctx, trajectory.Batch{TrajectoryID: summary.ID, ProjectID: project.ID, Events: []trajectory.Draft{
		{Kind: trajectory.KindCaptureHeartbeat, Boundary: trajectory.BoundaryControl, Actor: trajectory.ActorHarness, Principal: key.ID, At: now, Payload: trajectory.CaptureHeartbeat{Recorder: "harness", Sequence: 1}},
	}})
	if !errors.Is(err, repository.ErrTrajectoryNotOpen) {
		t.Fatalf("append after close error=%v", err)
	}
}

func TestSegmentMetadataMergesConservatively(t *testing.T) {
	ctx := context.Background()
	store := database(t)
	project, err := store.CreateProject(ctx, &entity.Project{Name: "segment-merge", RetentionDays: 30, CoverageThreshold: 0.9, CreatedAt: time.Now().UTC()}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAgentKey(ctx, project.ID, "agent", "agent-secret", 0, 0, 0, "agent", true)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := store.EnsureTrajectory(ctx, project.ID, key.ID, "segment-session", "merge")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	content := []byte("shared segment")
	segmentID := trajectory.ContentHash(content)
	if _, err := store.Append(ctx, trajectory.Batch{
		TrajectoryID: summary.ID, ProjectID: project.ID,
		Segments: []trajectory.Segment{{ID: segmentID, TrajectoryID: summary.ID, MediaType: "text/plain", BytesRef: segmentID, Size: int64(len(content)), Integrity: trajectory.IntegrityTrusted, Confidentiality: trajectory.ConfidentialityPrivate, SourceEvent: "evt_start", CreatedAt: now}},
		Blobs:    []trajectory.Blob{{Hash: segmentID, Bytes: content, MediaType: "text/plain", CreatedAt: now}},
		Events: []trajectory.Draft{
			{Kind: trajectory.KindTrajectoryStart, Boundary: trajectory.BoundaryRoot, Actor: trajectory.ActorGateway, Principal: key.ID, At: now, Payload: trajectory.Start{ProjectID: project.ID, AgentKeyID: key.ID, SessionID: "segment-session", Lane: classify.LaneMain}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(ctx, trajectory.Batch{
		TrajectoryID: summary.ID, ProjectID: project.ID,
		Segments: []trajectory.Segment{{ID: segmentID, TrajectoryID: summary.ID, MediaType: "text/plain", BytesRef: segmentID, Size: int64(len(content)), Integrity: trajectory.IntegrityUntrusted, Confidentiality: trajectory.ConfidentialityPublic, SourceEvent: "evt_observation", CreatedAt: now}},
		Events: []trajectory.Draft{
			{Kind: trajectory.KindObservation, Boundary: trajectory.BoundaryIngress, Actor: trajectory.ActorGateway, Principal: key.ID, At: now, Inputs: []trajectory.Ref{{Segment: segmentID, Role: "observation"}}, Payload: trajectory.Observation{Source: "tool", Integrity: trajectory.IntegrityUntrusted, Confidentiality: trajectory.ConfidentialityPublic}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	segments, err := store.SegmentsOfTrajectory(ctx, project.ID, summary.ID)
	if err != nil {
		t.Fatal(err)
	}
	var merged *entity.Segment
	for index := range segments {
		if segments[index].ID == segmentID {
			merged = &segments[index]
			break
		}
	}
	if merged == nil {
		t.Fatal("the segment was not stored")
	}
	if merged.Integrity != trajectory.IntegrityUntrusted || merged.Confidentiality != trajectory.ConfidentialityPrivate {
		t.Fatalf("segment metadata = %+v", merged)
	}
}

func TestDeleteResponseAppendsAfterTrajectoryEnd(t *testing.T) {
	ctx := context.Background()
	store := database(t)
	project, err := store.CreateProject(ctx, &entity.Project{Name: "response-delete", RetentionDays: 30, CoverageThreshold: 0.9, CreatedAt: time.Now().UTC()}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAgentKey(ctx, project.ID, "agent", "agent-secret", 0, 0, 0, "agent", true)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := store.EnsureTrajectory(ctx, project.ID, key.ID, "response-session", "response")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := store.Append(ctx, trajectory.Batch{TrajectoryID: summary.ID, ProjectID: project.ID, Events: []trajectory.Draft{
		{Kind: trajectory.KindTrajectoryStart, Boundary: trajectory.BoundaryRoot, Actor: trajectory.ActorGateway, Principal: key.ID, At: now, Payload: trajectory.Start{ProjectID: project.ID, AgentKeyID: key.ID, SessionID: "response-session", Lane: classify.LaneMain}},
		{Kind: trajectory.KindActionProposed, Boundary: trajectory.BoundaryAction, Actor: trajectory.ActorGateway, Principal: key.ID, CallID: "call_response", At: now, Payload: trajectory.ActionProposed{ActionID: "act_response", ActionType: trajectory.ActionModel, CallID: "call_response", Lane: classify.LaneMain, Operation: classify.Generation, Purpose: classify.PurposeChat}},
		{Kind: trajectory.KindActionExecuted, Boundary: trajectory.BoundaryAction, Actor: trajectory.ActorModel, Principal: key.ID, CallID: "call_response", At: now, Payload: trajectory.ActionExecuted{ActionID: "act_response", ActionType: trajectory.ActionModel, CallID: "call_response", State: "completed", Outcome: classify.OutcomeOK, ResponseID: "resp_test", ResponseStore: true}},
		{Kind: trajectory.KindTrajectoryEnd, Boundary: trajectory.BoundaryRoot, Actor: trajectory.ActorGateway, Principal: key.ID, At: now, Payload: trajectory.TrajectoryEnd{Outcome: "completed"}},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteResponse(ctx, key.ID, "resp_test"); err != nil {
		t.Fatal(err)
	}
	call, err := store.Call(ctx, project.ID, "call_response")
	if err != nil {
		t.Fatal(err)
	}
	if call.ResponseDeletedAt == nil || call.ResponseStore {
		t.Fatalf("call after deletion = %+v", call)
	}
	if _, err := store.CallByResponseID(ctx, key.ID, "resp_test"); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("deleted response lookup err = %v", err)
	}
}

func TestCloseTrajectoryRefusesARunningCall(t *testing.T) {
	ctx := context.Background()
	store := database(t)
	project, err := store.CreateProject(ctx, &entity.Project{Name: "busy", RetentionDays: 30, CoverageThreshold: 0.9, CreatedAt: time.Now().UTC()}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAgentKey(ctx, project.ID, "agent", "agent-secret", 0, 0, 0, "agent", true)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := store.EnsureTrajectory(ctx, project.ID, key.ID, "busy-session", "busy")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	callID := "call_busy"
	if _, err := store.Append(ctx, trajectory.Batch{TrajectoryID: summary.ID, ProjectID: project.ID, Events: []trajectory.Draft{
		{Kind: trajectory.KindTrajectoryStart, Boundary: trajectory.BoundaryRoot, Actor: trajectory.ActorGateway, Principal: key.ID, At: now, Payload: trajectory.Start{ProjectID: project.ID, AgentKeyID: key.ID, SessionID: "busy-session", Lane: classify.LaneMain}},
		{Kind: trajectory.KindActionProposed, Boundary: trajectory.BoundaryAction, Actor: trajectory.ActorGateway, Principal: key.ID, CallID: callID, ActionID: "act_busy", At: now, Payload: trajectory.ActionProposed{ActionID: "act_busy", ActionType: trajectory.ActionModel, CallID: callID, Operation: classify.Generation, Purpose: classify.PurposeChat, Lane: classify.LaneMain, PublicModel: "gpt-5"}},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := store.CloseTrajectory(ctx, project.ID, summary.ID, "admin"); !errors.Is(err, repository.ErrTrajectoryBusy) {
		t.Fatalf("close with a running call error=%v", err)
	}
}

func TestPruneSkipsOpenTrajectoriesAndRemovesClosedOnes(t *testing.T) {
	ctx := context.Background()
	store := database(t)
	project, err := store.CreateProject(ctx, &entity.Project{Name: "prune", RetentionDays: 1, CoverageThreshold: 0.9, CreatedAt: time.Now().UTC()}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAgentKey(ctx, project.ID, "agent", "agent-secret", 0, 0, 0, "agent", true)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := store.EnsureTrajectory(ctx, project.ID, key.ID, "prune-session", "prune")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := store.Append(ctx, trajectory.Batch{TrajectoryID: summary.ID, ProjectID: project.ID, Events: []trajectory.Draft{
		{Kind: trajectory.KindTrajectoryStart, Boundary: trajectory.BoundaryRoot, Actor: trajectory.ActorGateway, Principal: key.ID, At: now, Payload: trajectory.Start{ProjectID: project.ID, AgentKeyID: key.ID, SessionID: "prune-session", Lane: classify.LaneMain}},
	}}); err != nil {
		t.Fatal(err)
	}
	old := now.Add(-48 * time.Hour)
	if _, err := store.DB.ExecContext(ctx, `UPDATE trajectory_summaries SET last_event_at = ? WHERE id = ?`, old, summary.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Prune(ctx, 365); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Trajectory(ctx, project.ID, summary.ID); err != nil {
		t.Fatalf("an open trajectory was pruned: %v", err)
	}
	if err := store.CloseTrajectory(ctx, project.ID, summary.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.ExecContext(ctx, `UPDATE trajectory_summaries SET last_event_at = ? WHERE id = ?`, old, summary.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Prune(ctx, 365); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Trajectory(ctx, project.ID, summary.ID); err == nil {
		t.Fatal("an expired closed trajectory was retained")
	}
}

func appendMinimalCall(t *testing.T, store *repository.Store, project *entity.Project, key *entity.AgentKey, session string, at time.Time) (string, string) {
	t.Helper()
	ctx := context.Background()
	summary, err := store.EnsureTrajectory(ctx, project.ID, key.ID, session, "integration")
	if err != nil {
		t.Fatal(err)
	}
	callID := "call_" + session
	_, err = store.Append(ctx, trajectory.Batch{
		TrajectoryID: summary.ID, ProjectID: project.ID,
		Events: []trajectory.Draft{
			{ID: "evt_start_" + session, Kind: trajectory.KindTrajectoryStart, Boundary: trajectory.BoundaryRoot, Actor: trajectory.ActorGateway, Principal: key.ID, At: at, Payload: trajectory.Start{ProjectID: project.ID, AgentKeyID: key.ID, SessionID: session, Lane: classify.LaneMain, CoverageThreshold: 0.9, StartedAt: at}},
			{ID: "evt_action_" + session, Kind: trajectory.KindActionProposed, Boundary: trajectory.BoundaryAction, Actor: trajectory.ActorGateway, Principal: key.ID, CallID: callID, ActionID: "act_" + session, At: at, Payload: trajectory.ActionProposed{ActionID: "act_" + session, ActionType: trajectory.ActionModel, CallID: callID, Operation: classify.Generation, Purpose: classify.PurposeChat, Lane: classify.LaneMain, PublicModel: "gpt-5", ChannelID: "channel_1", ModelID: "model_1"}},
			{ID: "evt_execute_" + session, Kind: trajectory.KindActionExecuted, Boundary: trajectory.BoundaryAction, Actor: trajectory.ActorModel, Principal: key.ID, CallID: callID, ActionID: "act_" + session, At: at, Payload: trajectory.ActionExecuted{ActionID: "act_" + session, ActionType: trajectory.ActionModel, CallID: callID, State: "completed", Outcome: classify.OutcomeOK}},
			{ID: "evt_end_" + session, Kind: trajectory.KindTrajectoryEnd, Boundary: trajectory.BoundaryRoot, Actor: trajectory.ActorGateway, Principal: key.ID, At: at, Payload: trajectory.TrajectoryEnd{Outcome: "ok"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return summary.ID, callID
}

func TestAppendRefusesStateThatDoesNotMatchTheEventLog(t *testing.T) {
	ctx := context.Background()
	store := database(t)
	project, err := store.CreateProject(ctx, &entity.Project{Name: "integration", RetentionDays: 30, CoverageThreshold: 0.9, CreatedAt: time.Now().UTC()}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAgentKey(ctx, project.ID, "agent", "agent-secret", 0, 0, 0, "agent", true)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	summary, err := store.EnsureTrajectory(ctx, project.ID, key.ID, "session-1", "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(ctx, trajectory.Batch{TrajectoryID: summary.ID, ProjectID: project.ID, Events: []trajectory.Draft{
		{ID: "evt_start", Kind: trajectory.KindTrajectoryStart, Boundary: trajectory.BoundaryRoot, Actor: trajectory.ActorGateway, Principal: key.ID, At: now, Payload: trajectory.Start{ProjectID: project.ID, AgentKeyID: key.ID, SessionID: "session-1", Lane: classify.LaneMain, CoverageThreshold: 0.9, StartedAt: now}},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.NewUpdate().Model((*entity.TrajectoryStateRow)(nil)).Set("head_event = ?", "evt_wrong").Where("trajectory_id = ?", summary.ID).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = store.Append(ctx, trajectory.Batch{TrajectoryID: summary.ID, ProjectID: project.ID, Events: []trajectory.Draft{
		{ID: "evt_observe", Kind: trajectory.KindObservation, Boundary: trajectory.BoundaryIngress, Actor: trajectory.ActorGateway, Principal: key.ID, At: now, Payload: trajectory.Observation{Source: "client", Integrity: trajectory.IntegrityTrusted, Confidentiality: trajectory.ConfidentialityPrivate}},
	}})
	if err == nil {
		t.Fatal("append accepted a state row that does not match the event log")
	}
}

func TestTrafficSeriesCountsEachCallOnce(t *testing.T) {
	ctx := context.Background()
	store := database(t)
	project, err := store.CreateProject(ctx, &entity.Project{Name: "integration", RetentionDays: 30, CoverageThreshold: 0.9, CreatedAt: time.Now().UTC()}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAgentKey(ctx, project.ID, "agent", "agent-secret", 0, 0, 0, "agent", true)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for index, at := range []time.Time{now.Add(-3 * time.Hour), now.Add(-2 * time.Hour), now.Add(-time.Hour), now} {
		appendMinimalCall(t, store, project, key, "series-"+string(rune('a'+index)), at)
	}
	if err := store.Rollup(ctx, now); err != nil {
		t.Fatal(err)
	}
	series, err := store.TrafficSeries(ctx, []string{project.ID}, "1h", now.Add(-6*time.Hour), time.Now().UTC(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	total := int64(0)
	for _, bucket := range series {
		total += bucket.Requests
	}
	if total != 4 {
		t.Fatalf("the series counted %d calls, want 4: %+v", total, series)
	}
}

func TestPruneKeepsCallsOfRetainedTrajectories(t *testing.T) {
	ctx := context.Background()
	store := database(t)
	project, err := store.CreateProject(ctx, &entity.Project{Name: "integration", RetentionDays: 1, CoverageThreshold: 0.9, CreatedAt: time.Now().UTC()}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAgentKey(ctx, project.ID, "agent", "agent-secret", 0, 0, 0, "agent", true)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	_, callID := appendMinimalCall(t, store, project, key, "retained", now)
	if _, err := store.DB.NewUpdate().Model((*entity.Call)(nil)).Set("created_at = ?", now.Add(-48*time.Hour)).Where("id = ?", callID).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.Prune(ctx, 365); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Call(ctx, project.ID, callID); err != nil {
		t.Fatalf("a retained trajectory lost its call row: %v", err)
	}
}

func TestHarnessCannotEndATrajectoryWithARunningCall(t *testing.T) {
	ctx := context.Background()
	store := database(t)
	project, err := store.CreateProject(ctx, &entity.Project{Name: "integration", RetentionDays: 30, CoverageThreshold: 0.9, CreatedAt: time.Now().UTC()}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAgentKey(ctx, project.ID, "agent", "agent-secret", 0, 0, 0, "agent", true)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	summary, err := store.EnsureTrajectory(ctx, project.ID, key.ID, "session-1", "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(ctx, trajectory.Batch{TrajectoryID: summary.ID, ProjectID: project.ID, Events: []trajectory.Draft{
		{ID: "evt_start", Kind: trajectory.KindTrajectoryStart, Boundary: trajectory.BoundaryRoot, Actor: trajectory.ActorGateway, Principal: key.ID, At: now, Payload: trajectory.Start{ProjectID: project.ID, AgentKeyID: key.ID, SessionID: "session-1", Lane: classify.LaneMain, CoverageThreshold: 0.9, StartedAt: now}},
		{ID: "evt_action", Kind: trajectory.KindActionProposed, Boundary: trajectory.BoundaryAction, Actor: trajectory.ActorGateway, Principal: key.ID, CallID: "call_running", ActionID: "act_running", At: now, Payload: trajectory.ActionProposed{ActionID: "act_running", ActionType: trajectory.ActionModel, CallID: "call_running", Operation: classify.Generation, Purpose: classify.PurposeChat, Lane: classify.LaneMain, PublicModel: "gpt-5"}},
	}}); err != nil {
		t.Fatal(err)
	}
	err = store.AppendHarnessEvents(ctx, trajectory.Batch{TrajectoryID: summary.ID, ProjectID: project.ID, Events: []trajectory.Draft{
		{ID: "evt_end", Kind: trajectory.KindTrajectoryEnd, Boundary: trajectory.BoundaryRoot, Actor: trajectory.ActorHarness, Principal: key.ID, At: now, Payload: trajectory.TrajectoryEnd{Outcome: "ok"}},
	}})
	if !errors.Is(err, repository.ErrTrajectoryBusy) {
		t.Fatalf("a harness end must refuse a running call: %v", err)
	}
}

func TestDeleteProjectRemovesTheLedgerAndOrphanedBlobs(t *testing.T) {
	ctx := context.Background()
	store := database(t)
	project, err := store.CreateProject(ctx, &entity.Project{Name: "integration", RetentionDays: 30, CoverageThreshold: 0.9, CreatedAt: time.Now().UTC()}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAgentKey(ctx, project.ID, "agent", "agent-secret", 0, 0, 0, "agent", true)
	if err != nil {
		t.Fatal(err)
	}
	content := []byte("project ledger")
	segmentID := trajectory.ContentHash(content)
	now := time.Now().UTC()
	summary, err := store.EnsureTrajectory(ctx, project.ID, key.ID, "delete", "integration")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(ctx, trajectory.Batch{
		TrajectoryID: summary.ID, ProjectID: project.ID,
		Segments: []trajectory.Segment{{ID: segmentID, TrajectoryID: summary.ID, MediaType: "text/plain", BytesRef: segmentID, Size: int64(len(content)), Integrity: trajectory.IntegrityTrusted, Confidentiality: trajectory.ConfidentialityPrivate, SourceEvent: "evt_start", CreatedAt: now}},
		Blobs:    []trajectory.Blob{{Hash: segmentID, Bytes: content, MediaType: "text/plain", CreatedAt: now}},
		Events: []trajectory.Draft{
			{ID: "evt_start", Kind: trajectory.KindTrajectoryStart, Boundary: trajectory.BoundaryRoot, Actor: trajectory.ActorGateway, Principal: key.ID, At: now, Payload: trajectory.Start{ProjectID: project.ID, AgentKeyID: key.ID, SessionID: "delete", Lane: classify.LaneMain, CoverageThreshold: 0.9, StartedAt: now}},
			{ID: "evt_observe", Kind: trajectory.KindObservation, Boundary: trajectory.BoundaryIngress, Actor: trajectory.ActorGateway, Principal: key.ID, At: now, Outputs: []trajectory.Ref{{Segment: segmentID, Role: "observation"}}, Payload: trajectory.Observation{Source: "client", Integrity: trajectory.IntegrityTrusted, Confidentiality: trajectory.ConfidentialityPrivate}},
			{ID: "evt_end", Kind: trajectory.KindTrajectoryEnd, Boundary: trajectory.BoundaryRoot, Actor: trajectory.ActorGateway, Principal: key.ID, At: now, Payload: trajectory.TrajectoryEnd{Outcome: "ok"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteProject(ctx, project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Project(ctx, project.ID); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("the project still exists: %v", err)
	}
	var segments, blobs int64
	if err := store.DB.NewRaw(`SELECT count(*) FROM segments WHERE trajectory_id = ?`, summary.ID).Scan(ctx, &segments); err != nil {
		t.Fatal(err)
	}
	if err := store.DB.NewRaw(`SELECT count(*) FROM blobs WHERE hash = ?`, segmentID).Scan(ctx, &blobs); err != nil {
		t.Fatal(err)
	}
	if segments != 0 || blobs != 0 {
		t.Fatalf("ledger content survived project deletion: segments=%d blobs=%d", segments, blobs)
	}
}
