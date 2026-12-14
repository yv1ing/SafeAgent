package lineage

import "testing"

const secretText = "lineage-test-secret"

func testSecret() []byte { return []byte(secretText) }

func message(role, text string) ItemFact {
	return ItemFact{Kind: "message", Role: role, Text: text}
}

func toolCall(id, name, arguments string) ItemFact {
	return ItemFact{Kind: "tool_call", ToolCallID: id, ToolName: name, Arguments: arguments}
}

func toolResult(id, text string) ItemFact {
	return ItemFact{Kind: "tool_result", ToolCallID: id, Text: text}
}

func record(callID, taskID, turnID, instanceID string, request, response []ItemFact) CallRecord {
	return CallRecord{
		CallID: callID, ProjectID: "prj_1", AgentKeyID: "key_1",
		TaskID: taskID, TurnID: turnID, InstanceID: instanceID,
		TaskState:             TaskOpen,
		DefinitionFingerprint: "def-parent", ClientFamily: "claude-code",
		RequestItems: request, ResponseItems: response,
	}
}

func TestExactPreviousResponseKeepsTaskAndOpensTurn(t *testing.T) {
	parent := record("call_parent", "tsk_1", "trn_1", "agi_1",
		[]ItemFact{message("user", "do the thing")},
		[]ItemFact{message("assistant", "done")})
	parent.ResponseID = "resp_1"

	child := record("call_child", "", "", "",
		[]ItemFact{message("user", "do the thing"), message("assistant", "done"), message("user", "next")},
		nil)
	child.RequestOffset = 2
	child.PreviousResponseID = "resp_1"

	got := NewScorer(testSecret()).Resolve(ResolveInput{Call: child, Candidates: []CallRecord{parent}})
	if got.Origin != OriginExact || got.Unresolved {
		t.Fatalf("got %+v, want an exact resolution", got)
	}
	if got.TaskID != "tsk_1" || got.InstanceID != "agi_1" || !got.NewTurn || got.TurnID != "" {
		t.Fatalf("got %+v, want same task and instance with a new turn", got)
	}
}

func TestExactToolResultKeepsTheSameTurn(t *testing.T) {
	parent := record("call_parent", "tsk_1", "trn_1", "agi_1",
		[]ItemFact{message("user", "read a file")},
		[]ItemFact{toolCall("tc_1", "Read", `{"path":"a.txt"}`)})

	child := record("call_child", "", "", "",
		[]ItemFact{toolResult("tc_1", "file contents")},
		nil)

	got := NewScorer(testSecret()).Resolve(ResolveInput{Call: child, Candidates: []CallRecord{parent}})
	if got.Origin != OriginExact || got.Unresolved {
		t.Fatalf("got %+v, want an exact tool-result resolution", got)
	}
	if got.TaskID != "tsk_1" || got.TurnID != "trn_1" || got.InstanceID != "agi_1" || got.NewTurn {
		t.Fatalf("got %+v, want the same turn", got)
	}
}

func TestTerminalTaskStartsANewTaskWithoutRejoinEvidence(t *testing.T) {
	parent := record("call_parent", "tsk_1", "trn_1", "agi_1",
		[]ItemFact{message("user", "do the thing")},
		[]ItemFact{message("assistant", "done")})
	parent.TaskState = TaskEnded
	parent.Native = NativeHints{SessionID: "native-session"}

	child := record("call_child", "", "", "",
		[]ItemFact{message("user", "a new goal")},
		nil)
	child.Native = NativeHints{SessionID: "native-session"}

	got := NewScorer(testSecret()).Resolve(ResolveInput{Call: child, Candidates: []CallRecord{parent}})
	if !got.NewTask || !got.NewTurn || !got.NewInstance || got.Unresolved {
		t.Fatalf("got %+v, want a confident new task", got)
	}
	if got.TaskID != "" || got.TurnID != "" || got.InstanceID != "" {
		t.Fatalf("got %+v, want empty ids so the caller creates the nodes", got)
	}
}

func TestIdenticalOpeningPromptInAnotherSessionStartsANewTask(t *testing.T) {
	parent := record("call_parent", "tsk_1", "trn_1", "agi_1",
		[]ItemFact{message("user", "Call get_weather for Paris")},
		[]ItemFact{message("assistant", "working")})
	parent.TaskState = TaskEnded
	parent.Native = NativeHints{SessionID: "session-a"}

	child := record("call_child", "", "", "",
		[]ItemFact{message("user", "Call get_weather for Paris")},
		nil)
	child.Native = NativeHints{SessionID: "session-b"}

	got := NewScorer(testSecret()).Resolve(ResolveInput{Call: child, Candidates: []CallRecord{parent}})
	if !got.NewTask || got.TaskID != "" {
		t.Fatalf("got %+v, want a new task for another session", got)
	}
}

func TestEndedTaskRejoinsThroughContentLineage(t *testing.T) {
	parent := record("call_parent", "tsk_1", "trn_1", "agi_1",
		[]ItemFact{message("user", "long running goal")},
		[]ItemFact{message("assistant", "part one done")})
	parent.TaskState = TaskEnded
	parent.ConversationHash = "conversation"

	child := record("call_child", "", "", "",
		[]ItemFact{message("user", "long running goal"), message("assistant", "part one done"), message("user", "continue")},
		nil)
	child.RequestOffset = 2
	child.HistoryPrefix = "conversation"

	got := NewScorer(testSecret()).Resolve(ResolveInput{Call: child, Candidates: []CallRecord{parent}})
	if !got.NewTask || !got.NewTurn || !got.NewInstance || got.Unresolved {
		t.Fatalf("got %+v, want a new task after the linked task ended", got)
	}
}

func TestOpenTaskKeepsANewTurnInTheSameTask(t *testing.T) {
	parent := record("call_parent", "tsk_1", "trn_1", "agi_1",
		[]ItemFact{message("user", "do the thing")},
		[]ItemFact{message("assistant", "working")})
	parent.ConversationHash = "conversation"

	child := record("call_child", "", "", "",
		[]ItemFact{message("user", "do the thing"), message("assistant", "working"), message("user", "also check this")},
		nil)
	child.RequestOffset = 2
	child.HistoryPrefix = "conversation"

	got := NewScorer(testSecret()).Resolve(ResolveInput{Call: child, Candidates: []CallRecord{parent}})
	if got.NewTask || !got.NewTurn || got.TurnID != "" || got.TaskID != "tsk_1" || got.InstanceID != "agi_1" {
		t.Fatalf("got %+v, want a new turn in the same task", got)
	}
}

func TestDelegationUsesNativeAndPromptEvidence(t *testing.T) {
	parent := record("call_parent", "tsk_1", "trn_1", "agi_parent",
		[]ItemFact{message("user", "delegate the reading")},
		[]ItemFact{toolCall("tc_1", "Task", `{"prompt":"read delegated.txt and reply"}`)})
	parent.Native = NativeHints{AgentID: "agent_parent", SessionID: "session_1"}

	child := record("call_child", "", "", "",
		[]ItemFact{message("user", "read delegated.txt and reply")},
		nil)
	child.DefinitionFingerprint = "def-child"
	child.Native = NativeHints{ParentAgentID: "agent_parent", AgentID: "agent_child", SessionID: "session_1"}

	got := NewScorer(testSecret()).Resolve(ResolveInput{Call: child, Candidates: []CallRecord{parent}})
	if !got.Delegation || !got.NewInstance || got.Unresolved {
		t.Fatalf("got %+v, want a delegation", got)
	}
	if got.TaskID != "tsk_1" || got.TurnID != "trn_1" || got.ParentInstanceID != "agi_parent" {
		t.Fatalf("got %+v, want the parent task, turn and parent instance", got)
	}
	if got.InstanceID != "" {
		t.Fatalf("got instance %q, want a new child instance", got.InstanceID)
	}
	if got.DelegationToolCallID != "tc_1" {
		t.Fatalf("got tool call %q, want the spawning tool call", got.DelegationToolCallID)
	}
}

func TestAmbiguousCandidatesStayUnresolved(t *testing.T) {
	first := record("call_a", "tsk_1", "trn_1", "agi_1",
		[]ItemFact{message("user", "shared history")},
		[]ItemFact{message("assistant", "shared answer")})
	second := record("call_b", "tsk_2", "trn_2", "agi_2",
		[]ItemFact{message("user", "shared history")},
		[]ItemFact{message("assistant", "shared answer")})
	child := record("call_child", "", "", "",
		[]ItemFact{message("user", "shared history"), message("assistant", "shared answer"), message("user", "follow up")},
		nil)
	child.RequestOffset = 2

	got := NewScorer(testSecret()).Resolve(ResolveInput{Call: child, Candidates: []CallRecord{first, second}})
	if !got.Unresolved || !got.NewTask || len(got.Candidates) < 2 {
		t.Fatalf("got %+v, want an unresolved new task with both candidates", got)
	}
}

func TestRepeatedAttemptInTheSameTurnIsMarkedDuplicate(t *testing.T) {
	parent := record("call_parent", "tsk_1", "trn_1", "agi_1",
		[]ItemFact{message("user", "retry me")},
		[]ItemFact{message("assistant", "done")})
	parent.Native = NativeHints{SessionID: "session-a"}
	child := record("call_child", "", "", "",
		[]ItemFact{message("user", "retry me")},
		nil)
	child.Native = NativeHints{SessionID: "session-a"}

	got := NewScorer(testSecret()).Resolve(ResolveInput{Call: child, Candidates: []CallRecord{parent}})
	if got.NewTask || got.NewTurn || !got.Duplicate || got.TurnID != "trn_1" {
		t.Fatalf("got %+v, want a duplicate attempt in the same turn", got)
	}
}

func TestIdenticalRequestInAnotherSessionIsNotADuplicate(t *testing.T) {
	parent := record("call_parent", "tsk_1", "trn_1", "agi_1",
		[]ItemFact{message("user", "retry me")},
		[]ItemFact{message("assistant", "done")})
	parent.Native = NativeHints{SessionID: "session-a"}
	child := record("call_child", "", "", "",
		[]ItemFact{message("user", "retry me")},
		nil)
	child.Native = NativeHints{SessionID: "session-b"}

	got := NewScorer(testSecret()).Resolve(ResolveInput{Call: child, Candidates: []CallRecord{parent}})
	if got.Duplicate || !got.NewTask {
		t.Fatalf("got %+v, want a new task", got)
	}
}

func TestNoCandidateStartsANewTask(t *testing.T) {
	child := record("call_child", "", "", "",
		[]ItemFact{message("user", "a standalone request")}, nil)

	got := NewScorer(testSecret()).Resolve(ResolveInput{Call: child})
	if !got.NewTask || !got.NewTurn || !got.NewInstance || got.Unresolved {
		t.Fatalf("got %+v, want a standalone new task", got)
	}
}

func TestRepeatedPromptAtANewPositionIsANewTurn(t *testing.T) {
	parent := record("call_parent", "tsk_1", "trn_1", "agi_1",
		[]ItemFact{message("user", "same text")},
		[]ItemFact{message("assistant", "done")})
	parent.ResponseID = "resp_1"

	child := record("call_child", "", "", "",
		[]ItemFact{message("user", "same text"), message("assistant", "done"), message("user", "same text")},
		nil)
	child.RequestOffset = 2
	child.PreviousResponseID = "resp_1"

	got := NewScorer(testSecret()).Resolve(ResolveInput{Call: child, Candidates: []CallRecord{parent}})
	if !got.NewTurn || got.TurnID != "" {
		t.Fatalf("got %+v, want a new turn for a repeated prompt at a new position", got)
	}
}

func TestDefinitionFingerprintIgnoresVolatileText(t *testing.T) {
	tools := []ToolFact{{Name: "Read", Kind: "function", Description: "read a file", Parameters: `{"type":"object"}`}}
	first := DefinitionFingerprint(testSecret(), "cwd=/tmp/a at 2026-01-01T00:00:00Z", tools, "claude-code")
	second := DefinitionFingerprint(testSecret(), "cwd=/tmp/a at 2026-12-07T12:34:56Z", tools, "claude-code")
	if first != second {
		t.Fatalf("volatile timestamp changed the definition: %s != %s", first, second)
	}
}

func TestDefinitionStabilityFallsBackToTheToolSet(t *testing.T) {
	if !DefinitionStable([]string{"a", "a", "b", "c"}) {
		t.Fatal("three fingerprints must be treated as stable")
	}
	if DefinitionStable([]string{"a", "b", "c", "d"}) {
		t.Fatal("four fingerprints must be treated as churn")
	}
	tools := []ToolFact{{Name: "Read", Kind: "function", Description: "read", Parameters: `{"type":"object"}`}}
	first := FallbackDefinitionFingerprint(testSecret(), tools, "claude-code")
	second := FallbackDefinitionFingerprint(testSecret(), tools, "claude-code")
	if first != second {
		t.Fatal("the fallback definition is not deterministic")
	}
	other := FallbackDefinitionFingerprint(testSecret(), tools, "codex")
	if first == other {
		t.Fatal("the fallback definition ignored the client family")
	}
}

func TestNativeSessionAloneDoesNotMergeADifferentGoal(t *testing.T) {
	parent := record("call_parent", "tsk_1", "trn_1", "agi_1",
		[]ItemFact{message("user", "start the approval flow")},
		[]ItemFact{message("assistant", "ready")})
	parent.Native = NativeHints{SessionID: "native-session", AgentID: "agent_main"}

	child := record("call_child", "", "", "",
		[]ItemFact{message("user", "a different side-effecting request")},
		nil)
	child.Native = NativeHints{SessionID: "native-session", AgentID: "agent_main"}

	got := NewScorer(testSecret()).Resolve(ResolveInput{Call: child, Candidates: []CallRecord{parent}})
	if !got.NewTask || got.Unresolved {
		t.Fatalf("got %+v, want a confident new task", got)
	}
}

func TestCapturedOutputDoesNotOutrankTheSameSession(t *testing.T) {
	request := []ItemFact{message("user", "Reply with exactly: PONG")}
	same := record("call_same", "tsk_1", "trn_1", "agi_1", request,
		[]ItemFact{
			{Kind: "reasoning", Role: "assistant", Text: "We need answer exactly PONG."},
			message("assistant", "PONG"),
		})
	same.Native = NativeHints{SessionID: "session-a"}
	other := record("call_other", "tsk_2", "trn_2", "agi_2", request,
		[]ItemFact{message("assistant", "PONG")})
	other.Native = NativeHints{SessionID: "session-b"}
	child := record("call_child", "", "", "", request, nil)
	child.Native = NativeHints{SessionID: "session-a"}

	got := NewScorer(testSecret()).Resolve(ResolveInput{Call: child, Candidates: []CallRecord{other, same}})
	if got.NewTask || got.TaskID != "tsk_1" || got.InstanceID != "agi_1" {
		t.Fatalf("got %+v, want the same-session parent", got)
	}
}

func TestReplayedOutputLinksAcrossSessions(t *testing.T) {
	parent := record("call_parent", "tsk_1", "trn_1", "agi_1",
		[]ItemFact{message("user", "migrate the storage layer")},
		[]ItemFact{message("assistant", "The migration plan covers tasks, turns and events in order.")})
	parent.Native = NativeHints{SessionID: "session-a"}
	child := record("call_child", "", "", "",
		[]ItemFact{
			message("user", "migrate the storage layer"),
			message("assistant", "The migration plan covers tasks, turns and events in order."),
			message("user", "continue with the second step"),
		}, nil)
	child.Native = NativeHints{SessionID: "session-b"}
	child.RequestOffset = 2

	got := NewScorer(testSecret()).Resolve(ResolveInput{Call: child, Candidates: []CallRecord{parent}})
	if got.NewTask || got.TaskID != "tsk_1" || !got.NewTurn {
		t.Fatalf("got %+v, want a continuation through the replayed output", got)
	}
}

func TestDelegationPromptLinksAcrossSessions(t *testing.T) {
	parent := record("call_parent", "tsk_1", "trn_1", "agi_parent",
		[]ItemFact{message("user", "delegate the reading")},
		[]ItemFact{toolCall("tc_1", "Task", `{"prompt":"read delegated.txt and reply with its contents"}`)})
	parent.Native = NativeHints{SessionID: "session_parent"}
	child := record("call_child", "", "", "",
		[]ItemFact{message("user", "read delegated.txt and reply with its contents")},
		nil)
	child.DefinitionFingerprint = "def-child"
	child.Native = NativeHints{SessionID: "session_child"}

	got := NewScorer(testSecret()).Resolve(ResolveInput{Call: child, Candidates: []CallRecord{parent}})
	if !got.Delegation || !got.NewInstance || got.NewTask || got.TaskID != "tsk_1" {
		t.Fatalf("got %+v, want a delegated subagent call", got)
	}
}

func TestSameSessionToolContinuationWithoutContentOverlap(t *testing.T) {
	parent := record("call_parent", "tsk_1", "trn_1", "agi_1",
		[]ItemFact{message("user", "hello")},
		[]ItemFact{message("assistant", "FAULT_OK")})
	parent.Native = NativeHints{SessionID: "session-a"}
	child := record("call_child", "", "", "",
		[]ItemFact{
			message("user", "hello"),
			toolCall("call_data", "read_data", "{}"),
			toolResult("call_data", "UNTRUSTED_DATA"),
		}, nil)
	child.Native = NativeHints{SessionID: "session-a"}

	got := NewScorer(testSecret()).Resolve(ResolveInput{Call: child, Candidates: []CallRecord{parent}})
	if got.NewTask || got.TaskID != "tsk_1" || got.NewTurn || got.Unresolved {
		t.Fatalf("got %+v, want the same turn of the session task", got)
	}
}

func TestOriginIgnoresNegativeNativeEvidence(t *testing.T) {
	candidate := Candidate{
		Score: 0.8,
		Reasons: []Reason{
			{Code: "native_session_mismatch", Weight: -0.5},
			{Code: "content_retained", Weight: 0.35},
		},
	}
	if got := originOf(candidate); got != OriginContent {
		t.Fatalf("origin=%s, want content", got)
	}
}

func TestLongReplayWeightsOnlyTheLastAssistantBlock(t *testing.T) {
	var history []ItemFact
	var candidates []CallRecord
	for i := range 10 {
		suffix := string(rune('a' + i))
		history = append(history, message("user", "continue work on segment "+suffix))
		reply := message("assistant", "finished segment "+suffix)
		parent := record("call_"+suffix, "task_"+suffix, "turn", "instance", history, []ItemFact{reply})
		parent.Native.SessionID = "earlier"
		candidates = append(candidates, parent)
		history = append(history, reply)
	}
	child := record("child", "", "", "", append(history, message("user", "continue with a new segment")), nil)
	for _, session := range []string{"", "earlier", "resumed"} {
		child.Native.SessionID = session
		got := NewScorer(testSecret()).Resolve(ResolveInput{Call: child, Candidates: candidates})
		if got.ParentCallID != "call_j" || got.Unresolved || got.Origin == OriginExact {
			t.Fatalf("session %q: parent %q, unresolved %v, origin %s", session, got.ParentCallID, got.Unresolved, got.Origin)
		}
		stale := NewScorer(testSecret()).Resolve(ResolveInput{Call: child, Candidates: candidates[:9]})
		if stale.ParentCallID != "" || !stale.NewTask {
			t.Fatalf("session %q: attached to stale reply %q", session, stale.ParentCallID)
		}
	}
}

func TestLastAssistantBlockKeepsParallelActionsAndShortReplies(t *testing.T) {
	items := []ItemFact{
		message("assistant", "old output"),
		message("user", "run both"),
		{Kind: "reasoning", Role: "assistant"},
		toolCall("a", "lookup", "{}"),
		toolCall("b", "lookup", "{}"),
		toolResult("a", "first result"),
		toolResult("b", "second result"),
	}
	if block := lastAssistantBlock(items); len(block) != 3 || block[0].Kind != "reasoning" || block[2].ToolCallID != "b" {
		t.Fatalf("lost parallel block: %+v", block)
	}
	items = append(items, message("assistant", "OK"), message("user", "next"))
	if block := lastAssistantBlock(items); len(block) != 1 || block[0].Text != "OK" {
		t.Fatalf("skipped short reply: %+v", block)
	}
}
