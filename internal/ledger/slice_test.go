package ledger

import "testing"

func TestSliceSeparatesContextFromEvidenceOfReuse(t *testing.T) {
	edges := []Edge{
		{From: "read", To: "other", Relation: RelationContinuation},
		{From: "read", To: "agent", Relation: RelationDelegation},
		{From: "read", To: "result", Relation: RelationReportedResult},
		{From: "result", To: "send", Relation: RelationPriorResult},
		{From: "send", To: "auth", Relation: RelationAuthorizedBy},
		{From: "other", To: "auth", Relation: RelationAuthorizedBy},
		{From: "result", To: "unrelated", Relation: RelationToolContext},
		{From: "result", To: "read", Relation: RelationTextMatch},
	}
	if got := Slice(edges, "result", false); len(got) != 3 {
		t.Fatalf("blast=%v", got)
	}
	if got := Slice(edges, "send", true); len(got) != 4 {
		t.Fatalf("why=%v", got)
	}
	if got := Slice(edges, "unrelated", true); len(got) != 1 || got[0].Relation != RelationToolContext {
		t.Fatal(got)
	}
}
