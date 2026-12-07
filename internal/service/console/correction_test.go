package console

import (
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

func annotation(kind, subjectType, subjectID, taskID, target string) entity.Annotation {
	return entity.Annotation{
		ID: kind + subjectID, Kind: kind, SubjectType: subjectType, SubjectID: subjectID,
		TaskID: taskID, TargetID: target, CreatedAt: time.Now().UTC(),
	}
}

func TestMergeShowsTheUnionInBothTaskViews(t *testing.T) {
	rows := []entity.Annotation{annotation("merge", "task", "tsk_a", "tsk_a", "tsk_b")}
	fromSource := newCorrection("tsk_a", rows)
	if fromSource.requestedCanon != "tsk_b" {
		t.Fatalf("source canonical=%s", fromSource.requestedCanon)
	}
	if fromSource.effectiveTask("tsk_b") != "tsk_b" {
		t.Fatal("the merged source must include the target task")
	}
	turn := entity.Turn{ID: "trn_b", TaskID: "tsk_b"}
	if fromSource.effectiveTurn(turn) != "tsk_b" {
		t.Fatal("a target turn must be visible from the merged source")
	}
	fromTarget := newCorrection("tsk_b", rows)
	turn = entity.Turn{ID: "trn_a", TaskID: "tsk_a"}
	if fromTarget.effectiveTurn(turn) != "tsk_b" {
		t.Fatal("a source turn must be visible from the target")
	}
	if len(fromTarget.annotationsForView()) != 1 {
		t.Fatal("the merge annotation must be visible from the target")
	}
}

func TestReassignMovesOneCallOnly(t *testing.T) {
	rows := []entity.Annotation{annotation("reassign", "call", "call_1", "tsk_a", "tsk_b")}
	view := newCorrection("tsk_b", rows)
	view.applyMoves([]entity.Call{
		{ID: "call_1", TaskID: "tsk_a", AgentInstanceID: "agi_1", TurnID: "trn_a"},
		{ID: "call_2", TaskID: "tsk_a", AgentInstanceID: "agi_1", TurnID: "trn_a"},
	}, []entity.AgentInstance{{ID: "agi_1", TaskID: "tsk_a", TurnID: "trn_a"}})
	if view.effectiveCall(entity.Call{ID: "call_1", TaskID: "tsk_a"}) != "tsk_b" {
		t.Fatal("the reassigned call must move")
	}
	if view.effectiveCall(entity.Call{ID: "call_2", TaskID: "tsk_a"}) != "tsk_a" {
		t.Fatal("a sibling call must stay in the source task")
	}
	if view.effectiveInstance(entity.AgentInstance{ID: "agi_1", TaskID: "tsk_a"}) != "tsk_a" {
		t.Fatal("a call move must not move its instance")
	}
}

func TestSplitMovesAnInstanceTree(t *testing.T) {
	rows := []entity.Annotation{annotation("split", "agent_instance", "agi_parent", "tsk_a", "tsk_b")}
	view := newCorrection("tsk_b", rows)
	instances := []entity.AgentInstance{
		{ID: "agi_parent", TaskID: "tsk_a"},
		{ID: "agi_child", TaskID: "tsk_a", ParentInstanceID: "agi_parent"},
	}
	calls := []entity.Call{
		{ID: "call_parent", TaskID: "tsk_a", AgentInstanceID: "agi_parent"},
		{ID: "call_child", TaskID: "tsk_a", AgentInstanceID: "agi_child"},
		{ID: "call_other", TaskID: "tsk_a", AgentInstanceID: "agi_other"},
	}
	view.applyMoves(calls, instances)
	for _, id := range []string{"agi_parent", "agi_child"} {
		if view.effectiveInstance(entity.AgentInstance{ID: id, TaskID: "tsk_a"}) != "tsk_b" {
			t.Fatalf("instance %s did not move", id)
		}
	}
	for _, id := range []string{"call_parent", "call_child"} {
		if view.effectiveCall(entity.Call{ID: id, TaskID: "tsk_a"}) != "tsk_b" {
			t.Fatalf("call %s did not move", id)
		}
	}
	if view.effectiveCall(entity.Call{ID: "call_other", TaskID: "tsk_a"}) != "tsk_a" {
		t.Fatal("an unrelated call moved")
	}
}

func TestCorrectionOnlyLoadsRelevantTasks(t *testing.T) {
	rows := []entity.Annotation{
		annotation("merge", "task", "tsk_a", "tsk_a", "tsk_b"),
		annotation("reassign", "call", "call_x", "tsk_x", "tsk_y"),
	}
	view := newCorrection("tsk_b", rows)
	found := map[string]bool{}
	for _, id := range view.loadTasks {
		found[id] = true
	}
	if !found["tsk_a"] || !found["tsk_b"] {
		t.Fatalf("merge tasks were not loaded: %v", view.loadTasks)
	}
	if found["tsk_x"] || found["tsk_y"] {
		t.Fatalf("an unrelated correction was loaded: %v", view.loadTasks)
	}
}

func TestCorrectedSummaryUsesTheVisibleInstances(t *testing.T) {
	task := &entity.Task{ID: "tsk_a", State: "ended", Verdict: "safe", Coverage: 1}
	instances := []entity.AgentInstance{
		{ID: "agi_1", State: "open", Verdict: "safe", Coverage: 1, Risk: 0.2, ExpectedBoundaries: 4, ObservedBoundaries: 4},
		{ID: "agi_2", State: "ended", Verdict: "unsafe", Coverage: 1.0 / 3, Risk: 0.4, ExpectedBoundaries: 6, ObservedBoundaries: 2},
	}
	result := correctedSummary(task, instances, nil, true)
	if result.State != "open" || result.Verdict != "unsafe" {
		t.Fatalf("state=%s verdict=%s", result.State, result.Verdict)
	}
	if result.Risk < 0.59 || result.Risk > 0.61 {
		t.Fatalf("risk=%v", result.Risk)
	}
	if result.Coverage != 0.6 {
		t.Fatalf("coverage=%v", result.Coverage)
	}
	if !result.Unresolved {
		t.Fatal("the corrected summary lost the unresolved flag")
	}
}
