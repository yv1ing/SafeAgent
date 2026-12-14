package lineage

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestValueKeysMatchValuesOnly(t *testing.T) {
	const id = "obj_7648947-173924"
	keys := func(key, text, decl string) []string {
		keys, partial := ValueKeys(testSecret(), "project", key, text, decl)
		if partial {
			t.Fatalf("unexpected partial index for %s", text)
		}
		return keys
	}
	want := keys("a", id, "")
	if len(want) != 1 || want[0] == id {
		t.Fatal(want)
	}
	if got := keys("a", `{"ignored_9876543210":{"nested":["obj_7648947-173924","obj_7648947-173924"]}}`, ""); !slices.Equal(got, want) {
		t.Fatal(got, want)
	}
	if len(keys("a", id, id)) > 0 || len(keys("a", "ordinary_repeatable_label", "")) > 0 || slices.Equal(keys("b", id, ""), want) {
		t.Fatal("insufficient isolation or specificity")
	}
}

func TestGeneratedRecordIDsAreNotIndexed(t *testing.T) {
	for _, id := range []string{
		"evt_AbCdEf0123456789",
		"act_tool_call_a_srvt_1",
		"cnt_9xY8zW7v6U5t4S3r2Q1p",
		"tsk_0123456789abcdef",
	} {
		if keys, partial := ValueKeys(testSecret(), "project", "key", id, ""); len(keys) != 0 || partial {
			t.Fatalf("%q was indexed: keys=%v partial=%v", id, keys, partial)
		}
	}
	if keys, _ := ValueKeys(testSecret(), "project", "key", "object_7648947-173924", ""); len(keys) != 1 {
		t.Fatalf("a tool value was excluded: %v", keys)
	}
}

func TestHistoricalToolResultsDoNotShadowCurrentTurn(t *testing.T) {
	parent := record("first", "original", "turn", "main", nil, []ItemFact{toolCall("old", "read", `{}`)})
	child := record("last", "", "", "", []ItemFact{toolResult("old", "ok"), message("assistant", "done"), message("user", "new question")}, nil)
	if score, _, _, _ := NewScorer(testSecret()).Score(parent, child); score == 1 {
		t.Fatal("an old result was treated as a current reply")
	}
	child.RequestItems = []ItemFact{toolResult("old", "ok")}
	child.RequestOffset = 1
	if score, _, _, _ := NewScorer(testSecret()).Score(parent, child); score == 1 {
		t.Fatal("a replayed prefix supplied the result")
	}
}

func TestClosedTaskRetainsThePriorCallOnly(t *testing.T) {
	parent := record("first", "old", "turn", "agent", nil, nil)
	parent.TaskState = TaskEnded
	child := record("next", "", "", "", nil, nil)
	child.VerifiedParentID = parent.CallID
	got := (Scorer{}).Resolve(ResolveInput{Call: child, Candidates: []CallRecord{parent}})
	if !got.NewTask || got.ParentCallID != parent.CallID || got.TaskID != "" || got.InstanceID != "" || got.ParentInstanceID != "" || got.Candidates[0].Lead != 1 {
		t.Fatalf("%+v", got)
	}
}

func TestValueKeyBounds(t *testing.T) {
	var ids []string
	for i := 0; i < 33; i++ {
		ids = append(ids, fmt.Sprintf("object_00000000%02d", i))
	}
	keys, partial := ValueKeys(testSecret(), "p", "k", strings.Join(ids, " "), "")
	if !partial || len(keys) != 32 {
		t.Fatal(keys, partial)
	}
	for _, text := range []string{strings.Repeat("v", 1<<20) + "9999", `{"unclosed_000000000000":"`} {
		keys, partial := ValueKeys(testSecret(), "p", "k", text, "")
		if !partial || len(keys) > 0 {
			t.Fatal(keys, partial)
		}
	}
}

func TestAmbiguousToolResultDoesNotResolveByRecency(t *testing.T) {
	first := record("a", "one", "turn", "main", nil, []ItemFact{toolCall("same", "read", "{}")})
	second := record("b", "two", "turn", "main", nil, []ItemFact{toolCall("same", "read", "{}")})
	child := record("c", "", "", "", []ItemFact{toolResult("same", "ok")}, nil)
	scorer := NewScorer(testSecret())
	scorer.MaxCandidates = 1
	link := scorer.Resolve(ResolveInput{Call: child, Candidates: []CallRecord{second, first}})
	if !link.Unresolved || !link.NewTask || link.ParentCallID != "" || link.Candidates[0].Lead != 0 {
		t.Fatalf("%+v", link)
	}
}
