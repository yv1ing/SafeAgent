//go:build integration

package repository_test

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/authority"
	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/evidence"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/lineage"
	"github.com/yv1ing/SafeAgent/internal/platform/signing"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
)

const secret = "0123456789abcdef0123456789abcdef"

// signer is the deterministic Ed25519 identity the integration tests sign checkpoints with. A fixed
// seed keeps a rebuilt test database reproducible across runs.
func signer() *signing.KeySet {
	return signing.New("integration", ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)))
}

func database(t *testing.T) *repository.Store {
	t.Helper()
	dsn := os.Getenv("SAFEAGENT_TEST_DATABASE")
	if dsn == "" {
		t.Skip("SAFEAGENT_TEST_DATABASE is not set")
	}
	store := repository.Open(dsn, []byte(secret), signer())
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.DB.ExecContext(context.Background(), `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	if err := store.Prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	return store
}

func provision(t *testing.T, name string) (*repository.Store, *entity.Project, *entity.AgentKey) {
	t.Helper()
	ctx := context.Background()
	store := database(t)
	project, err := store.CreateProject(ctx, &entity.Project{Name: name, RetentionDays: 30, CoverageThreshold: 0.9, CreatedAt: time.Now().UTC()}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.CreateAgentKey(ctx, project.ID, "agent", "agent-secret", 0, 0, 0, "agent", true)
	if err != nil {
		t.Fatal(err)
	}
	return store, project, key
}

func assign(t *testing.T, store *repository.Store, project *entity.Project, key *entity.AgentKey, goal string) *repository.Assignment {
	t.Helper()
	assignment, err := store.EnsureAssignment(context.Background(), project.ID, key.ID, lineage.Resolution{
		NewTask: true, NewTurn: true, NewInstance: true, Origin: lineage.OriginNone,
		RuleVersion: lineage.RuleVersion,
		CallID:      lineage.NewID("cal"), DurationMicros: 42,
	}, entity.AgentDefinition{Fingerprint: "definition", ClientFamily: "http", Stable: true}, goal)
	if err != nil {
		t.Fatal(err)
	}
	return assignment
}

func TestTaskAppendProjectsStateCallsToolsAndCheckpoints(t *testing.T) {
	ctx := context.Background()
	store, project, key := provision(t, "integration")
	assignment := assign(t, store, project, key, "integration goal")
	now := time.Now().UTC()
	content := []byte("hello integration")
	segmentID := ledger.ContentHash(content)
	callID := "call_integration"
	_, err := store.Append(ctx, ledger.Batch{
		InstanceID: assignment.Instance.ID, ProjectID: project.ID, TaskID: assignment.Task.ID, TurnID: assignment.Turn.ID,
		ContentRefs: []ledger.ContentRef{{
			ID: segmentID, ProjectID: project.ID, TaskID: assignment.Task.ID, InstanceID: assignment.Instance.ID,
			MediaType: "text/plain", ObjectHash: segmentID, Size: int64(len(content)),
			Integrity: ledger.IntegrityTrusted, Confidentiality: ledger.ConfidentialityPrivate,
			EventID: "evt_start", Role: "prompt", CreatedAt: now,
		}},
		Objects: []ledger.ContentObject{{Hash: segmentID, Bytes: content, MediaType: "text/plain", CreatedAt: now}},
		TaskEvents: []ledger.Draft{{
			Kind: ledger.KindApprovalRequested, Boundary: ledger.BoundaryAction, Actor: ledger.ActorGateway,
			At: now, Payload: ledger.ApprovalRequested{
				ApprovalID: "ap_1", ActionID: "act_tool", InvocationHash: "invocation", ExpiresAt: now.Add(time.Hour),
			},
		}},
		Events: []ledger.Draft{
			{ID: "evt_start", Kind: ledger.KindTaskStarted, Boundary: ledger.BoundaryRoot, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.TaskStarted{ProjectID: project.ID, AgentKeyID: key.ID, Kind: "main", Goal: "integration goal"}},
			{ID: "evt_turn", Kind: ledger.KindTurnStarted, Boundary: ledger.BoundaryLifecycle, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.TurnStarted{TaskID: assignment.Task.ID, TurnID: assignment.Turn.ID, Ordinal: 1, Goal: "integration goal"}},
			{ID: "evt_agent", Kind: ledger.KindInstanceStarted, Boundary: ledger.BoundaryLifecycle, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.InstanceStarted{TaskID: assignment.Task.ID, TurnID: assignment.Turn.ID, DefinitionID: assignment.Definition.ID, Kind: "main", Origin: "none"}},
			{ID: "evt_model", Kind: ledger.KindModelCallProposed, Boundary: ledger.BoundaryAction, Actor: ledger.ActorGateway, Principal: key.ID, CallID: callID, ActionID: "act_model", At: now, Inputs: []ledger.Ref{{Content: segmentID, Role: "prompt"}}, Payload: ledger.ActionProposed{ActionID: "act_model", ActionType: ledger.ActionModel, CallID: callID, Operation: classify.Generation, Purpose: classify.PurposeChat, Lane: classify.LaneMain, PublicModel: "gpt-5", ClientSessionID: "session-1", ClientAgentID: "agent-1"}},
			{ID: "evt_observe", Kind: ledger.KindContentObserved, Boundary: ledger.BoundaryIngress, Actor: ledger.ActorGateway, Principal: key.ID, CallID: callID, At: now, Outputs: []ledger.Ref{{Content: segmentID, Role: "observation"}}, Payload: ledger.ContentObserved{Source: "client", Integrity: ledger.IntegrityTrusted, Confidentiality: ledger.ConfidentialityPrivate, CallID: callID}},
			{ID: "evt_tool", Kind: ledger.KindToolCallProposed, Boundary: ledger.BoundaryAction, Actor: ledger.ActorModel, Principal: key.ID, CallID: callID, ActionID: "act_tool", At: now, Inputs: []ledger.Ref{{Content: segmentID, Role: "tool_input"}}, Payload: ledger.ActionProposed{ActionID: "act_tool", ActionType: ledger.ActionTool, CallID: callID, ToolCallID: "tool_1", ToolName: "read", ToolKind: "function", Sink: "file_read", InputContent: []string{segmentID}}},
			{ID: "evt_attempt1", Kind: ledger.KindModelAttempt, Boundary: ledger.BoundaryAction, Actor: ledger.ActorGateway, Principal: key.ID, CallID: callID, ActionID: "act_attempt1", At: now, Payload: ledger.ActionProposed{ActionID: "act_attempt1", ActionType: ledger.ActionProviderAttempt, CallID: callID, Attempt: 1, Format: "openai_chat"}},
			{ID: "evt_attempt1_done", Kind: ledger.KindModelAttempt, Boundary: ledger.BoundaryAction, Actor: ledger.ActorGateway, Principal: key.ID, CallID: callID, ActionID: "act_attempt1", At: now, Payload: ledger.ActionExecuted{ActionID: "act_attempt1", ActionType: ledger.ActionProviderAttempt, CallID: callID, ErrorCode: "upstream_error"}},
			{ID: "evt_attempt2", Kind: ledger.KindModelAttempt, Boundary: ledger.BoundaryAction, Actor: ledger.ActorGateway, Principal: key.ID, CallID: callID, ActionID: "act_attempt2", At: now, Payload: ledger.ActionProposed{ActionID: "act_attempt2", ActionType: ledger.ActionProviderAttempt, CallID: callID, Attempt: 2, Format: "openai_chat"}},
			{ID: "evt_attempt2_done", Kind: ledger.KindModelAttempt, Boundary: ledger.BoundaryAction, Actor: ledger.ActorGateway, Principal: key.ID, CallID: callID, ActionID: "act_attempt2", At: now, Payload: ledger.ActionExecuted{ActionID: "act_attempt2", ActionType: ledger.ActionProviderAttempt, CallID: callID}},
			{ID: "evt_gate", Kind: ledger.KindGateDecision, Boundary: ledger.BoundaryAction, Actor: ledger.ActorGateway, Principal: key.ID, CallID: callID, ActionID: "act_tool", At: now, Checks: []ledger.Check{{ID: "check_1", Kind: "deterministic", Status: "finding", Code: "prompt_injection", Severity: "medium", Confidence: 0.8}}, Payload: ledger.GateDecision{DecisionID: "dec_1", Gate: "action", Action: "block", ActionKind: "tool_call", Blocked: true, CallID: callID, ActionID: "act_tool", Checks: []ledger.Check{{ID: "check_1", Kind: "deterministic", Status: "finding", Code: "prompt_injection", Severity: "medium", Confidence: 0.8}}}},
			{ID: "evt_execute", Kind: ledger.KindModelCallExecuted, Boundary: ledger.BoundaryAction, Actor: ledger.ActorModel, Principal: key.ID, CallID: callID, ActionID: "act_model", At: now, Payload: ledger.ActionExecuted{ActionID: "act_model", ActionType: ledger.ActionModel, CallID: callID, State: "completed", Outcome: classify.OutcomeBlocked, Blocked: true, ResponseContent: segmentID, ConversationHash: "conversation-hash"}},
			{ID: "evt_agent_end", Kind: ledger.KindInstanceEnded, Boundary: ledger.BoundaryRoot, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.InstanceEnded{Outcome: "ended"}},
			{ID: "evt_task_end", Kind: ledger.KindTaskEnded, Boundary: ledger.BoundaryRoot, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.TaskEnded{Outcome: "ended"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	call, err := store.Call(ctx, project.ID, callID)
	if err != nil {
		t.Fatal(err)
	}
	if call.AgentInstanceID != assignment.Instance.ID || call.TaskID != assignment.Task.ID || call.State != "completed" || call.Outcome != classify.OutcomeBlocked {
		t.Fatalf("call projection=%+v", call)
	}
	if call.FindingCount != 1 || call.MaxSeverity != "medium" {
		t.Fatalf("call finding projection=%+v", call)
	}
	if call.ResponseContent != segmentID || call.ConversationHash != "conversation-hash" {
		t.Fatalf("call response projection=%+v", call)
	}
	if call.ClientSessionID != "session-1" || call.ClientAgentID != "agent-1" {
		t.Fatalf("call native projection=%+v", call)
	}
	if call.Attempts != 2 {
		t.Fatalf("call attempts=%d", call.Attempts)
	}
	current, err := store.InstanceState(ctx, project.ID, assignment.Instance.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Coverage <= 0 || current.HeadEvent == "" {
		t.Fatalf("state=%+v", current)
	}
	findings, err := store.FindingsOfTask(ctx, project.ID, assignment.Task.ID)
	if err != nil || len(findings) == 0 {
		t.Fatalf("findings=%v err=%v", findings, err)
	}
	edges, err := store.LineageEdgesOfTask(ctx, project.ID, assignment.Task.ID)
	if err != nil || len(edges) == 0 {
		t.Fatalf("edges=%v err=%v", edges, err)
	}
	tools, err := store.ToolCallsOfTask(ctx, project.ID, assignment.Task.ID)
	if err != nil || len(tools) != 1 || tools[0].Lifecycle != "blocked" {
		t.Fatalf("tools=%+v err=%v", tools, err)
	}
	decisions, err := store.DecisionsOfTask(ctx, project.ID, assignment.Task.ID)
	if err != nil || len(decisions) != 1 {
		t.Fatalf("decisions=%+v err=%v", decisions, err)
	}
	stats, err := store.Statistics(ctx, project.ID, "24h", "agent_key")
	if err != nil {
		t.Fatal(err)
	}
	if len(stats.Groups) != 1 || stats.Groups[0].Label == "" {
		t.Fatalf("statistics=%+v", stats)
	}
	if report, err := store.VerifyInstance(ctx, project.ID, assignment.Instance.ID); err != nil || report.Status != ledger.StatusVerified {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	policyVersion, err := store.SavePolicyVersion(ctx, &entity.PolicyVersion{
		ID: lineage.NewID("pol"), ProjectID: project.ID, Document: json.RawMessage(`{"rules":[]}`),
		Hash: "policy-hash", CreatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := store.EvidenceBundle(ctx, project.ID, assignment.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if bundle.TaskID != assignment.Task.ID || len(bundle.Events) != 14 || len(bundle.Checkpoints) == 0 {
		t.Fatalf("bundle=%+v", bundle)
	}
	if bundle.Authority == nil || len(bundle.Authority.Approvals) != 1 {
		t.Fatalf("bundle authority=%+v", bundle.Authority)
	}
	if _, found := bundle.Authority.Approvals["ap_1"]; !found {
		t.Fatalf("bundle approvals=%+v", bundle.Authority.Approvals)
	}
	if bundle.Policy.Version != policyVersion || bundle.Policy.Hash != "policy-hash" {
		t.Fatalf("bundle policy=%+v", bundle.Policy)
	}
	if len(bundle.TaskEvents) != 1 || len(bundle.TaskCheckpoints) == 0 {
		t.Fatalf("bundle authority events=%d checkpoints=%d", len(bundle.TaskEvents), len(bundle.TaskCheckpoints))
	}
	lastTaskCheckpoint := bundle.TaskCheckpoints[len(bundle.TaskCheckpoints)-1]
	if !lastTaskCheckpoint.Final || lastTaskCheckpoint.ToSeq != int64(len(bundle.TaskEvents)) {
		t.Fatalf("the task chain has no final checkpoint: %+v", lastTaskCheckpoint)
	}
	if report := evidence.Verify(bundle, store.Signer.Public()); !report.Valid {
		t.Fatalf("bundle verification failed: %+v", report)
	}
	if audits, err := store.VerifyTasks(ctx, project.ID, assignment.Task.ID, 1); err != nil || len(audits) != 1 || audits[0].Report.Status != ledger.StatusVerified {
		t.Fatalf("task audit=%+v err=%v", audits, err)
	}
	if err := store.RebuildTask(ctx, project.ID, assignment.Task.ID); err != nil {
		t.Fatal(err)
	}
	rebuilt, err := store.InstanceState(ctx, project.ID, assignment.Instance.ID)
	if err != nil || rebuilt.HeadEvent != current.HeadEvent {
		t.Fatalf("rebuilt=%+v err=%v", rebuilt, err)
	}
	rebuiltCall, err := store.Call(ctx, project.ID, callID)
	if err != nil {
		t.Fatal(err)
	}
	if rebuiltCall.Attempts != 2 || rebuiltCall.FindingCount != 1 || rebuiltCall.MaxSeverity != "medium" {
		t.Fatalf("rebuilt call=%+v", rebuiltCall)
	}
	tamperPayload(ctx, t, store, `UPDATE agent_events SET payload = '{"tampered":true}' WHERE id = 'evt_observe'`)
	if report, err := store.VerifyInstance(ctx, project.ID, assignment.Instance.ID); err != nil || report.Status != ledger.StatusBroken || !strings.HasPrefix(report.Error, "chain:") {
		t.Fatalf("a tampered instance payload verified: %+v err=%v", report, err)
	}
	tamperPayload(ctx, t, store, `UPDATE task_events SET payload = '{"tampered":true}' WHERE id = (SELECT id FROM task_events LIMIT 1)`)
	if report, err := store.VerifyTasks(ctx, project.ID, assignment.Task.ID, 1); err != nil || len(report) != 1 || report[0].Report.Status != ledger.StatusBroken {
		t.Fatalf("a tampered authority payload verified: %+v err=%v", report, err)
	}
}

func tamperPayload(ctx context.Context, t *testing.T, store *repository.Store, statement string) {
	t.Helper()
	if _, err := store.DB.ExecContext(ctx, statement); err != nil {
		t.Fatal(err)
	}
}

func TestInterruptedCallIsClosedOnStartup(t *testing.T) {
	ctx := context.Background()
	store, project, key := provision(t, "recover")
	assignment := assign(t, store, project, key, "recover")
	now := time.Now().UTC()
	if _, err := store.Append(ctx, ledger.Batch{
		InstanceID: assignment.Instance.ID, ProjectID: project.ID, TaskID: assignment.Task.ID, TurnID: assignment.Turn.ID,
		Events: []ledger.Draft{
			{Kind: ledger.KindTaskStarted, Boundary: ledger.BoundaryRoot, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.TaskStarted{ProjectID: project.ID, AgentKeyID: key.ID, Kind: "main"}},
			{Kind: ledger.KindInstanceStarted, Boundary: ledger.BoundaryLifecycle, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.InstanceStarted{TaskID: assignment.Task.ID, DefinitionID: assignment.Definition.ID, Kind: "main"}},
			{Kind: ledger.KindModelCallProposed, Boundary: ledger.BoundaryAction, Actor: ledger.ActorGateway, Principal: key.ID, CallID: "call_running", ActionID: "act_running", At: now, Payload: ledger.ActionProposed{ActionID: "act_running", ActionType: ledger.ActionModel, CallID: "call_running", Lane: classify.LaneMain, Operation: classify.Generation, Purpose: classify.PurposeChat}},
		},
	}); err != nil {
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
}

func TestToolCallLookupFindsTheModelCall(t *testing.T) {
	ctx := context.Background()
	store, project, key := provision(t, "tool-lookup")
	assignment := assign(t, store, project, key, "lookup")
	now := time.Now().UTC()
	if _, err := store.Append(ctx, ledger.Batch{
		InstanceID: assignment.Instance.ID, ProjectID: project.ID, TaskID: assignment.Task.ID, TurnID: assignment.Turn.ID,
		Events: []ledger.Draft{
			{Kind: ledger.KindTaskStarted, Boundary: ledger.BoundaryRoot, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.TaskStarted{ProjectID: project.ID, AgentKeyID: key.ID, Kind: "main"}},
			{Kind: ledger.KindInstanceStarted, Boundary: ledger.BoundaryLifecycle, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.InstanceStarted{TaskID: assignment.Task.ID, DefinitionID: assignment.Definition.ID, Kind: "main"}},
			{Kind: ledger.KindModelCallProposed, Boundary: ledger.BoundaryAction, Actor: ledger.ActorGateway, Principal: key.ID, CallID: "call_tool", ActionID: "act_model", At: now, Payload: ledger.ActionProposed{ActionID: "act_model", ActionType: ledger.ActionModel, CallID: "call_tool", Lane: classify.LaneMain, Operation: classify.Generation, Purpose: classify.PurposeChat}},
			{Kind: ledger.KindToolCallProposed, Boundary: ledger.BoundaryAction, Actor: ledger.ActorModel, Principal: key.ID, CallID: "call_tool", ActionID: "act_tool", At: now, Payload: ledger.ActionProposed{ActionID: "act_tool", ActionType: ledger.ActionTool, CallID: "call_tool", ToolCallID: "tool_1", ToolName: "read", Sink: "file_read"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	calls, err := store.HistoryCandidates(ctx, project.ID, key.ID, "", []string{"tool_1"}, time.Now(), 8)
	if err != nil || len(calls) != 1 || calls[0].ID != "call_tool" {
		t.Fatalf("calls=%+v err=%v", calls, err)
	}
	tool, err := store.ToolCallByToolCall(ctx, project.ID, assignment.Task.ID, "tool_1")
	if err != nil || tool == nil || tool.AgentInstanceID != assignment.Instance.ID {
		t.Fatalf("tool=%+v err=%v", tool, err)
	}
}

func TestCloseTaskStopsFurtherAppends(t *testing.T) {
	ctx := context.Background()
	store, project, key := provision(t, "close")
	assignment := assign(t, store, project, key, "close")
	now := time.Now().UTC()
	if _, err := store.Append(ctx, ledger.Batch{
		InstanceID: assignment.Instance.ID, ProjectID: project.ID, TaskID: assignment.Task.ID, TurnID: assignment.Turn.ID,
		Events: []ledger.Draft{
			{Kind: ledger.KindTaskStarted, Boundary: ledger.BoundaryRoot, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.TaskStarted{ProjectID: project.ID, AgentKeyID: key.ID, Kind: "main"}},
			{Kind: ledger.KindInstanceStarted, Boundary: ledger.BoundaryLifecycle, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.InstanceStarted{TaskID: assignment.Task.ID, DefinitionID: assignment.Definition.ID, Kind: "main"}},
			{Kind: ledger.KindToolCallProposed, Boundary: ledger.BoundaryAction, Actor: ledger.ActorModel, Principal: key.ID, CallID: "call_missing", ActionID: "act_missing", At: now, Payload: ledger.ActionProposed{ActionID: "act_missing", ActionType: ledger.ActionTool, CallID: "call_missing", ToolCallID: "tool_missing", ToolName: "read", ToolKind: "function"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.CloseTask(ctx, project.ID, assignment.Task.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	events, err := store.InstanceEvents(ctx, project.ID, assignment.Instance.ID)
	if err != nil {
		t.Fatal(err)
	}
	unobserved := false
	for _, event := range events {
		if event.Kind == ledger.KindToolCallUnobserved {
			unobserved = true
		}
	}
	if !unobserved {
		t.Fatal("closing a task must record an unobserved tool call")
	}
	tool, err := store.ToolCallByToolCall(ctx, project.ID, assignment.Task.ID, "tool_missing")
	if err != nil || tool == nil || tool.Lifecycle != "unobserved" {
		t.Fatalf("tool=%+v err=%v", tool, err)
	}
	if err := store.CloseTask(ctx, project.ID, assignment.Task.ID, "admin"); !errors.Is(err, repository.ErrTaskNotOpen) {
		t.Fatalf("second close error=%v", err)
	}
	_, err = store.Append(ctx, ledger.Batch{
		InstanceID: assignment.Instance.ID, ProjectID: project.ID, TaskID: assignment.Task.ID, TurnID: assignment.Turn.ID,
		Events: []ledger.Draft{{Kind: ledger.KindContentObserved, Boundary: ledger.BoundaryIngress, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.ContentObserved{Source: "test"}}},
	})
	if !errors.Is(err, repository.ErrInstanceNotOpen) {
		t.Fatalf("append after close error=%v", err)
	}
}

func TestCloseTaskForcesAContinuationIntoANewTask(t *testing.T) {
	ctx := context.Background()
	store, project, key := provision(t, "close-child")
	root := assign(t, store, project, key, "parent goal")
	now := time.Now().UTC()
	if _, err := store.Append(ctx, ledger.Batch{
		InstanceID: root.Instance.ID, ProjectID: project.ID, TaskID: root.Task.ID, TurnID: root.Turn.ID,
		Events: []ledger.Draft{
			{Kind: ledger.KindTaskStarted, Boundary: ledger.BoundaryRoot, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.TaskStarted{ProjectID: project.ID, AgentKeyID: key.ID, Kind: "main"}},
			{Kind: ledger.KindInstanceStarted, Boundary: ledger.BoundaryLifecycle, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.InstanceStarted{TaskID: root.Task.ID, DefinitionID: root.Definition.ID, Kind: "main"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	child, err := store.EnsureAssignment(ctx, project.ID, key.ID, lineage.Resolution{
		TaskID: root.Task.ID, TurnID: root.Turn.ID, ParentInstanceID: root.Instance.ID, ParentCallID: "call_parent",
		Delegation: true, NewInstance: true, Origin: lineage.OriginContent,
		CallID: "call_child", RuleVersion: lineage.RuleVersion,
	}, entity.AgentDefinition{Fingerprint: "definition", ClientFamily: "http", Stable: true}, "child goal")
	if err != nil {
		t.Fatal(err)
	}
	if child.Instance.Kind != string(lineage.InstanceKindSubagent) || child.Instance.ParentInstanceID != root.Instance.ID {
		t.Fatalf("child instance=%+v", child.Instance)
	}
	if _, err := store.Append(ctx, ledger.Batch{
		InstanceID: child.Instance.ID, ProjectID: project.ID, TaskID: child.Task.ID, TurnID: child.Turn.ID,
		Events: []ledger.Draft{{
			Kind: ledger.KindInstanceStarted, Boundary: ledger.BoundaryLifecycle, Actor: ledger.ActorGateway, Principal: key.ID, At: now,
			Payload: ledger.InstanceStarted{TaskID: child.Task.ID, TurnID: child.Turn.ID, DefinitionID: child.Definition.ID, Kind: "subagent", ParentInstanceID: root.Instance.ID},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.CloseTask(ctx, project.ID, root.Task.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	events, err := store.InstanceEvents(ctx, project.ID, child.Instance.ID)
	if err != nil {
		t.Fatal(err)
	}
	for index := range events {
		if events[index].Kind != ledger.KindDelegationReturn {
			continue
		}
		payload, err := ledger.DecodePayload[ledger.DelegationReturn](&events[index])
		if err != nil {
			t.Fatal(err)
		}
		if payload.ChildInstance != child.Instance.ID || payload.ParentInstance != root.Instance.ID {
			t.Fatalf("return payload=%+v", payload)
		}
		resumed, err := store.EnsureAssignment(ctx, project.ID, key.ID, lineage.Resolution{
			TaskID: root.Task.ID, TurnID: child.Turn.ID, InstanceID: child.Instance.ID,
			CallID: lineage.NewID("cal"), RuleVersion: lineage.RuleVersion,
		}, entity.AgentDefinition{Fingerprint: "definition", ClientFamily: "http", Stable: true}, "child continuation")
		if err != nil {
			t.Fatal(err)
		}
		if resumed.Task.ID == root.Task.ID {
			t.Fatal("a continuation must not reopen the closed task")
		}
		if resumed.Instance.Kind != string(lineage.InstanceKindMain) {
			t.Fatalf("resumed instance=%+v", resumed.Instance)
		}
		return
	}
	t.Fatal("closing a delegated instance must record its return")
}

func TestDelegationSpawnLinksTheParentToolCall(t *testing.T) {
	ctx := context.Background()
	store, project, key := provision(t, "delegation-link")
	root := assign(t, store, project, key, "parent goal")
	now := time.Now().UTC()
	if _, err := store.Append(ctx, ledger.Batch{
		InstanceID: root.Instance.ID, ProjectID: project.ID, TaskID: root.Task.ID, TurnID: root.Turn.ID,
		Events: []ledger.Draft{
			{Kind: ledger.KindTaskStarted, Boundary: ledger.BoundaryRoot, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.TaskStarted{ProjectID: project.ID, AgentKeyID: key.ID, Kind: "main"}},
			{Kind: ledger.KindInstanceStarted, Boundary: ledger.BoundaryLifecycle, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.InstanceStarted{TaskID: root.Task.ID, DefinitionID: root.Definition.ID, Kind: "main"}},
			{Kind: ledger.KindModelCallProposed, Boundary: ledger.BoundaryAction, Actor: ledger.ActorGateway, Principal: key.ID, CallID: "call_parent", ActionID: "act_model", At: now, Payload: ledger.ActionProposed{ActionID: "act_model", ActionType: ledger.ActionModel, CallID: "call_parent", Operation: classify.Generation, Purpose: classify.PurposeChat, Lane: classify.LaneMain}},
			{Kind: ledger.KindToolCallProposed, Boundary: ledger.BoundaryAction, Actor: ledger.ActorModel, Principal: key.ID, CallID: "call_parent", ActionID: "act_spawn", At: now, Payload: ledger.ActionProposed{ActionID: "act_spawn", ActionType: ledger.ActionTool, CallID: "call_parent", ToolCallID: "tool_spawn", ToolName: "Agent", ToolKind: "function"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	child, err := store.EnsureAssignment(ctx, project.ID, key.ID, lineage.Resolution{
		TaskID: root.Task.ID, TurnID: root.Turn.ID, ParentInstanceID: root.Instance.ID, ParentCallID: "call_parent",
		Delegation: true, DelegationToolCallID: "tool_spawn", NewInstance: true, Origin: lineage.OriginContent,
		CallID: "call_child", RuleVersion: lineage.RuleVersion,
	}, entity.AgentDefinition{Fingerprint: "definition", ClientFamily: "http", Stable: true}, "child goal")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(ctx, ledger.Batch{
		InstanceID: child.Instance.ID, ProjectID: project.ID, TaskID: child.Task.ID, TurnID: child.Turn.ID,
		Events: []ledger.Draft{
			{Kind: ledger.KindInstanceStarted, Boundary: ledger.BoundaryLifecycle, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.InstanceStarted{TaskID: child.Task.ID, TurnID: child.Turn.ID, DefinitionID: child.Definition.ID, Kind: "subagent", ParentInstanceID: root.Instance.ID}},
			{Kind: ledger.KindDelegationSpawn, Boundary: ledger.BoundaryLineage, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.DelegationSpawn{ChildInstance: child.Instance.ID, ParentInstance: root.Instance.ID, TaskID: root.Task.ID, ToolCallID: "tool_spawn"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	tool, err := store.ToolCallByToolCall(ctx, project.ID, root.Task.ID, "tool_spawn")
	if err != nil || tool == nil || tool.DelegationInstanceID != child.Instance.ID {
		t.Fatalf("tool=%+v err=%v", tool, err)
	}
	if err := store.RebuildTask(ctx, project.ID, root.Task.ID); err != nil {
		t.Fatal(err)
	}
	tool, err = store.ToolCallByToolCall(ctx, project.ID, root.Task.ID, "tool_spawn")
	if err != nil || tool == nil || tool.DelegationInstanceID != child.Instance.ID {
		t.Fatalf("rebuilt tool=%+v err=%v", tool, err)
	}
}

func TestContentRefsKeepSeparateLabels(t *testing.T) {
	ctx := context.Background()
	store, project, key := provision(t, "content-refs")
	assignment := assign(t, store, project, key, "separate labels")
	now := time.Now().UTC()
	content := []byte("shared content")
	objectHash := ledger.ContentHash(content)
	trustedID, untrustedID := "cnt_trusted", "cnt_untrusted"
	if _, err := store.Append(ctx, ledger.Batch{
		InstanceID: assignment.Instance.ID, ProjectID: project.ID, TaskID: assignment.Task.ID, TurnID: assignment.Turn.ID,
		ContentRefs: []ledger.ContentRef{{ID: trustedID, ObjectHash: objectHash, MediaType: "text/plain", Size: int64(len(content)), Integrity: ledger.IntegrityTrusted, Confidentiality: ledger.ConfidentialityPrivate, EventID: "evt_start", Role: "prompt", CreatedAt: now}},
		Objects:     []ledger.ContentObject{{Hash: objectHash, Bytes: content, MediaType: "text/plain", CreatedAt: now}},
		Events: []ledger.Draft{
			{Kind: ledger.KindTaskStarted, Boundary: ledger.BoundaryRoot, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.TaskStarted{ProjectID: project.ID, AgentKeyID: key.ID, Kind: "main"}},
			{Kind: ledger.KindInstanceStarted, Boundary: ledger.BoundaryLifecycle, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.InstanceStarted{TaskID: assignment.Task.ID, DefinitionID: assignment.Definition.ID, Kind: "main"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(ctx, ledger.Batch{
		InstanceID: assignment.Instance.ID, ProjectID: project.ID, TaskID: assignment.Task.ID, TurnID: assignment.Turn.ID,
		ContentRefs: []ledger.ContentRef{{ID: untrustedID, ObjectHash: objectHash, MediaType: "text/plain", Size: int64(len(content)), Integrity: ledger.IntegrityUntrusted, Confidentiality: ledger.ConfidentialityPublic, EventID: "evt_observation", Role: "observation", CreatedAt: now}},
		Events: []ledger.Draft{
			{Kind: ledger.KindContentObserved, Boundary: ledger.BoundaryIngress, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Inputs: []ledger.Ref{{Content: untrustedID, Role: "observation"}}, Payload: ledger.ContentObserved{Source: "tool", Integrity: ledger.IntegrityUntrusted, Confidentiality: ledger.ConfidentialityPublic}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	references, err := store.ContentRefsOfTask(ctx, project.ID, assignment.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	labels := map[string]entity.ContentRef{}
	for _, reference := range references {
		labels[reference.ID] = reference
	}
	trusted, untrusted := labels[trustedID], labels[untrustedID]
	if trusted.Integrity != ledger.IntegrityTrusted || trusted.Confidentiality != ledger.ConfidentialityPrivate {
		t.Fatalf("trusted reference = %+v", trusted)
	}
	if untrusted.Integrity != ledger.IntegrityUntrusted || untrusted.Confidentiality != ledger.ConfidentialityPublic {
		t.Fatalf("untrusted reference = %+v", untrusted)
	}
	if trusted.ObjectHash != objectHash || untrusted.ObjectHash != objectHash {
		t.Fatalf("references do not share the object: %+v %+v", trusted, untrusted)
	}
}

func TestDeleteResponseAppendsAfterTaskEnd(t *testing.T) {
	ctx := context.Background()
	store, project, key := provision(t, "response-delete")
	assignment := assign(t, store, project, key, "response")
	now := time.Now().UTC()
	if _, err := store.Append(ctx, ledger.Batch{
		InstanceID: assignment.Instance.ID, ProjectID: project.ID, TaskID: assignment.Task.ID, TurnID: assignment.Turn.ID,
		Events: []ledger.Draft{
			{Kind: ledger.KindTaskStarted, Boundary: ledger.BoundaryRoot, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.TaskStarted{ProjectID: project.ID, AgentKeyID: key.ID, Kind: "main"}},
			{Kind: ledger.KindInstanceStarted, Boundary: ledger.BoundaryLifecycle, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.InstanceStarted{TaskID: assignment.Task.ID, DefinitionID: assignment.Definition.ID, Kind: "main"}},
			{Kind: ledger.KindModelCallProposed, Boundary: ledger.BoundaryAction, Actor: ledger.ActorGateway, Principal: key.ID, CallID: "call_response", At: now, Payload: ledger.ActionProposed{ActionID: "act_response", ActionType: ledger.ActionModel, CallID: "call_response", Lane: classify.LaneMain, Operation: classify.Generation, Purpose: classify.PurposeChat}},
			{Kind: ledger.KindModelCallExecuted, Boundary: ledger.BoundaryAction, Actor: ledger.ActorModel, Principal: key.ID, CallID: "call_response", At: now, Payload: ledger.ActionExecuted{ActionID: "act_response", ActionType: ledger.ActionModel, CallID: "call_response", State: "completed", Outcome: classify.OutcomeOK, ResponseID: "resp_test", ResponseStore: true}},
			{Kind: ledger.KindInstanceEnded, Boundary: ledger.BoundaryRoot, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.InstanceEnded{Outcome: "completed"}},
			{Kind: ledger.KindTaskEnded, Boundary: ledger.BoundaryRoot, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.TaskEnded{Outcome: "completed"}},
		},
	}); err != nil {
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

func TestPruneRunsWithAnEmptyTask(t *testing.T) {
	ctx := context.Background()
	store, project, key := provision(t, "prune-empty")
	assign(t, store, project, key, "empty task")
	if err := store.Prune(ctx, 30); err != nil {
		t.Fatalf("prune failed: %v", err)
	}
}

func TestEnsureAssignmentReusesTheDefinitionRow(t *testing.T) {
	ctx := context.Background()
	store, project, key := provision(t, "definition")
	resolution := func() lineage.Resolution {
		return lineage.Resolution{
			NewTask: true, NewTurn: true, NewInstance: true, Origin: lineage.OriginNone,
			RuleVersion: lineage.RuleVersion, CallID: lineage.NewID("cal"), DurationMicros: 1,
		}
	}
	definition := entity.AgentDefinition{Fingerprint: "definition", ClientFamily: "http", Stable: true}
	first, err := store.EnsureAssignment(ctx, project.ID, key.ID, resolution(), definition, "goal")
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.EnsureAssignment(ctx, project.ID, key.ID, resolution(), definition, "goal")
	if err != nil {
		t.Fatal(err)
	}
	if second.Definition.ID != first.Definition.ID {
		t.Fatalf("definition ids differ: %s / %s", first.Definition.ID, second.Definition.ID)
	}
	if !second.Definition.Stable || second.Definition.LastSeenAt.Before(first.Definition.LastSeenAt) {
		t.Fatalf("definition=%+v", second.Definition)
	}
	unstable := definition
	unstable.Stable = false
	third, err := store.EnsureAssignment(ctx, project.ID, key.ID, resolution(), unstable, "goal")
	if err != nil {
		t.Fatal(err)
	}
	if third.Definition.Stable || third.Definition.ID != first.Definition.ID {
		t.Fatalf("definition=%+v", third.Definition)
	}
	var rows int64
	if err := store.DB.NewRaw(`SELECT count(*) FROM agent_definitions WHERE project_id = ?`, project.ID).Scan(ctx, &rows); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Fatalf("definitions=%d", rows)
	}
}

func TestPruneRemovesCheckpointsOfRemovedTasks(t *testing.T) {
	ctx := context.Background()
	store, project, key := provision(t, "prune-checkpoint")
	assignment := assign(t, store, project, key, "checkpoint task")
	insert := func(id, instanceID string) {
		if _, err := store.DB.ExecContext(ctx, `INSERT INTO instance_checkpoints
			(id, project_id, instance_id, from_seq, to_seq, event_count, head_hash, merkle_root,
			 merkle_algorithm, prev_checkpoint_hash, key_id, algorithm, signature, final, created_at)
			VALUES (?, ?, ?, 1, 1, 1, 'head', 'root', 'SHA-256', '', 'test', 'Ed25519', 'signature', false, now())`,
			id, project.ID, instanceID); err != nil {
			t.Fatal(err)
		}
	}
	insert("cp_removed", assignment.Instance.ID)
	other := assign(t, store, project, key, "kept task")
	insert("cp_kept", other.Instance.ID)
	if _, err := store.DB.ExecContext(ctx, `UPDATE tasks SET state = 'ended', last_event_at = now() - interval '90 days' WHERE id = ?`, assignment.Task.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Prune(ctx, 30); err != nil {
		t.Fatalf("prune failed: %v", err)
	}
	var removed, kept int64
	if err := store.DB.NewRaw(`SELECT count(*) FROM instance_checkpoints WHERE id = 'cp_removed'`).Scan(ctx, &removed); err != nil {
		t.Fatal(err)
	}
	if err := store.DB.NewRaw(`SELECT count(*) FROM instance_checkpoints WHERE id = 'cp_kept'`).Scan(ctx, &kept); err != nil {
		t.Fatal(err)
	}
	if removed != 0 || kept != 1 {
		t.Fatalf("removed=%d kept=%d", removed, kept)
	}
}

func TestCloseIdleTasksKeepsARecentlyAssignedInstance(t *testing.T) {
	ctx := context.Background()
	store, project, key := provision(t, "idle-close")
	first := assign(t, store, project, key, "idle task")
	age := func(instanceID string) {
		t.Helper()
		if _, err := store.DB.ExecContext(ctx, `UPDATE tasks SET last_event_at = now() - interval '2 hours' WHERE id = ?`, first.Task.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := store.DB.ExecContext(ctx, `UPDATE agent_instances SET last_event_at = now() - interval '2 hours' WHERE id = ?`, instanceID); err != nil {
			t.Fatal(err)
		}
	}
	age(first.Instance.ID)
	second, err := store.EnsureAssignment(ctx, project.ID, key.ID, lineage.Resolution{
		TaskID: first.Task.ID, TurnID: first.Turn.ID, InstanceID: first.Instance.ID,
		CallID: lineage.NewID("cal"), RuleVersion: lineage.RuleVersion,
	}, entity.AgentDefinition{Fingerprint: "definition", ClientFamily: "http", Stable: true}, "idle task")
	if err != nil {
		t.Fatal(err)
	}
	if !second.Instance.LastEventAt.After(time.Now().Add(-time.Minute)) {
		t.Fatalf("instance was not touched: %+v", second.Instance.LastEventAt)
	}
	if _, err := store.DB.ExecContext(ctx, `UPDATE tasks SET last_event_at = now() - interval '2 hours' WHERE id = ?`, first.Task.ID); err != nil {
		t.Fatal(err)
	}
	if closed, err := store.CloseIdleTasks(ctx, time.Second); err != nil || closed != 0 {
		t.Fatalf("closed=%d err=%v", closed, err)
	}
	age(first.Instance.ID)
	if closed, err := store.CloseIdleTasks(ctx, time.Second); err != nil || closed == 0 {
		t.Fatalf("closed=%d err=%v", closed, err)
	}
	task, err := store.Task(ctx, project.ID, first.Task.ID)
	if err != nil || task.State != "ended" {
		t.Fatalf("task=%+v err=%v", task, err)
	}
	if report, err := store.VerifyInstance(ctx, project.ID, first.Instance.ID); err != nil || report.Status != ledger.StatusVerified {
		t.Fatalf("report=%+v err=%v", report, err)
	}
}

func TestPruneKeepsSharedContentForAnotherTask(t *testing.T) {
	ctx := context.Background()
	store, project, key := provision(t, "content-retention")
	first := assign(t, store, project, key, "first")
	second := assign(t, store, project, key, "second")
	now := time.Now().UTC()
	content := []byte("shared retention content")
	objectHash := ledger.ContentHash(content)
	for index, task := range []*repository.Assignment{first, second} {
		refID := "cnt_shared_" + string(rune('a'+index))
		if _, err := store.Append(ctx, ledger.Batch{
			InstanceID: task.Instance.ID, ProjectID: project.ID, TaskID: task.Task.ID, TurnID: task.Turn.ID,
			ContentRefs: []ledger.ContentRef{{
				ID: refID, ObjectHash: objectHash, MediaType: "text/plain", Size: int64(len(content)),
				Integrity: ledger.IntegrityTrusted, Confidentiality: ledger.ConfidentialityPrivate,
				EventID: "evt_shared_" + refID, Role: "prompt", CreatedAt: now,
			}},
			Objects: []ledger.ContentObject{{Hash: objectHash, Bytes: content, MediaType: "text/plain", CreatedAt: now}},
			Events: []ledger.Draft{
				{Kind: ledger.KindTaskStarted, Boundary: ledger.BoundaryRoot, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.TaskStarted{ProjectID: project.ID, AgentKeyID: key.ID, Kind: "main"}},
				{Kind: ledger.KindInstanceStarted, Boundary: ledger.BoundaryLifecycle, Actor: ledger.ActorGateway, Principal: key.ID, At: now, Payload: ledger.InstanceStarted{TaskID: task.Task.ID, DefinitionID: task.Definition.ID, Kind: "main"}},
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	expired := now.AddDate(0, 0, -40)
	if _, err := store.DB.ExecContext(ctx, `UPDATE tasks SET state = 'ended', last_event_at = ?, ended_at = ? WHERE id = ?`, expired, expired, first.Task.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Prune(ctx, 3650); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Task(ctx, project.ID, first.Task.ID); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("the expired task was not pruned: %v", err)
	}
	references, err := store.ContentRefsOfTask(ctx, project.ID, second.Task.ID)
	if err != nil || len(references) != 1 || references[0].ObjectHash != objectHash {
		t.Fatalf("the retained task lost its content reference: %+v err=%v", references, err)
	}
	if _, _, err := store.ContentRef(ctx, project.ID, references[0].ID); err != nil {
		t.Fatalf("the shared object was collected: %v", err)
	}
}

func TestTaskApprovalIsConsumedAcrossInstances(t *testing.T) {
	ctx := context.Background()
	store, project, key := provision(t, "approval-authority")
	root := assign(t, store, project, key, "approval")
	child, err := store.EnsureAssignment(ctx, project.ID, key.ID, lineage.Resolution{
		TaskID: root.Task.ID, TurnID: root.Turn.ID, ParentInstanceID: root.Instance.ID, ParentCallID: "call_parent",
		Delegation: true, NewInstance: true, Origin: lineage.OriginContent,
		CallID: "call_child", RuleVersion: lineage.RuleVersion,
	}, entity.AgentDefinition{Fingerprint: "definition", ClientFamily: "http", Stable: true}, "child")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := store.Append(ctx, ledger.Batch{
		InstanceID: root.Instance.ID, ProjectID: project.ID, TaskID: root.Task.ID,
		TaskEvents: []ledger.Draft{{
			Kind: ledger.KindApprovalRequested, Boundary: ledger.BoundaryAction, Actor: ledger.ActorGateway,
			At: now, Payload: ledger.ApprovalRequested{
				ApprovalID: "ap_cross", ActionID: "act_tool", InvocationHash: "invocation", ExpiresAt: now.Add(time.Hour),
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(ctx, ledger.Batch{
		ProjectID: project.ID, TaskID: root.Task.ID,
		TaskEvents: []ledger.Draft{{
			Kind: ledger.KindApprovalGranted, Boundary: ledger.BoundaryAction, Actor: ledger.ActorHuman, Principal: "admin",
			At: now, Payload: ledger.ApprovalGranted{
				ApprovalID: "ap_cross", Approver: "admin", InvocationHash: "invocation", ExpiresAt: now.Add(time.Hour),
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(ctx, ledger.Batch{
		InstanceID: child.Instance.ID, ProjectID: project.ID, TaskID: root.Task.ID,
		TaskEvents: []ledger.Draft{{
			Kind: ledger.KindApprovalConsumed, Boundary: ledger.BoundaryAction, Actor: ledger.ActorGateway,
			At: now, Payload: ledger.ApprovalConsumed{
				ApprovalID: "ap_cross", InvocationHash: "invocation", ExecutionCount: 1,
			},
		}},
	}); err != nil {
		t.Fatalf("a child instance must see the task approval: %v", err)
	}
	if _, err := store.Append(ctx, ledger.Batch{
		ProjectID: project.ID, TaskID: root.Task.ID,
		TaskEvents: []ledger.Draft{{
			Kind: ledger.KindApprovalConsumed, Boundary: ledger.BoundaryAction, Actor: ledger.ActorGateway,
			At: now, Payload: ledger.ApprovalConsumed{
				ApprovalID: "ap_cross", InvocationHash: "invocation", ExecutionCount: 2,
			},
		}},
	}); !errors.Is(err, authority.ErrConsumed) {
		t.Fatalf("a second consumption must be rejected, got %v", err)
	}
}

func TestTrajectoryBoundsAndAgentIsolation(t *testing.T) {
	ctx := context.Background()
	store, project, key := provision(t, "trajectory-bounds")
	other, err := store.CreateAgentKey(ctx, project.ID, "second", "different-secret", 0, 0, 0, "agent", true)
	if err != nil {
		t.Fatal(err)
	}
	root := assign(t, store, project, key, "root").Task.ID
	foreign := assign(t, store, project, other, "foreign").Task.ID
	insert := func(from, to string, count int) {
		t.Helper()
		edges := make([]entity.Edge, count)
		for i := range edges {
			edges[i] = entity.Edge{ProjectID: project.ID, TaskID: to, SourceTaskID: from, From: lineage.NewID("from"), To: lineage.NewID("to"), EventID: lineage.NewID("evt"), Relation: ledger.RelationContinuation, CreatedAt: time.Now().UTC()}
		}
		if _, err := store.DB.NewInsert().Model(&edges).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want int, limited bool) {
		t.Helper()
		links, truncated, err := store.Trajectory(ctx, project.ID, root)
		if err != nil || truncated != limited || len(links) != want {
			t.Fatalf("got %d links, truncated=%v err=%v", len(links), truncated, err)
		}
		for _, link := range links {
			if link.TaskID == foreign || link.SourceTaskID == foreign {
				t.Fatal("cross-key link returned")
			}
		}
	}
	insert(root, foreign, 1)
	insert(foreign, root, 1)
	check(0, false)
	last := root
	for range 12 {
		next := assign(t, store, project, key, "continued").Task.ID
		insert(last, next, 1)
		last = next
	}
	check(12, false)
	insert(last, assign(t, store, project, key, "beyond").Task.ID, 1)
	check(12, true)
	insert(root, last, 129)
	check(128, true)
}
