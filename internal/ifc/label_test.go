package ifc_test

import (
	"reflect"
	"testing"

	"github.com/yv1ing/SafeAgent/internal/ifc"
)

func TestRanksOrderTheLattices(t *testing.T) {
	integrity := []ifc.Integrity{ifc.Trusted, ifc.Unknown, ifc.Untrusted}
	for index := 1; index < len(integrity); index++ {
		if ifc.IntegrityRank(integrity[index]) <= ifc.IntegrityRank(integrity[index-1]) {
			t.Fatalf("%s must rank above %s", integrity[index], integrity[index-1])
		}
	}
	confidentiality := []ifc.Confidentiality{ifc.Public, ifc.Private, ifc.UserIdentity, ifc.Secret}
	for index := 1; index < len(confidentiality); index++ {
		if ifc.ConfidentialityRank(confidentiality[index]) <= ifc.ConfidentialityRank(confidentiality[index-1]) {
			t.Fatalf("%s must rank above %s", confidentiality[index], confidentiality[index-1])
		}
	}
	if ifc.ConfidentialityRank("top_secret") != 0 || ifc.IntegrityRank("bogus") != 0 {
		t.Fatal("an unknown label must rank as the weakest value")
	}
	if !ifc.AtLeast(ifc.Secret, ifc.Private) {
		t.Fatal("secret must be at least as restrictive as private")
	}
}

func TestJoinKeepsTheUpperBound(t *testing.T) {
	left := ifc.Label{
		Integrity: ifc.Trusted, Confidentiality: ifc.Private,
		Provenance: ifc.Provenance{Origin: "user", SourceRefs: []string{"seg_1"}, Depth: 1},
		Taint:      []ifc.Taint{ifc.TaintPersonal},
	}
	right := ifc.Label{
		Integrity: ifc.Untrusted, Confidentiality: ifc.Secret,
		Provenance: ifc.Provenance{Origin: "tool", SourceRefs: []string{"seg_2"}, Depth: 2},
		Taint:      []ifc.Taint{ifc.TaintInstruction},
	}
	joined := ifc.Join(left, right)
	if joined.Integrity != ifc.Untrusted || joined.Confidentiality != ifc.Secret {
		t.Fatalf("join did not take the upper bound: %+v", joined)
	}
	if !reflect.DeepEqual(joined.Provenance.SourceRefs, []string{"seg_1", "seg_2"}) {
		t.Fatalf("provenance was not merged: %+v", joined.Provenance)
	}
	if joined.Provenance.Depth != 2 {
		t.Fatalf("depth = %d", joined.Provenance.Depth)
	}
	if !reflect.DeepEqual(joined.Taint, []ifc.Taint{ifc.TaintInstruction, ifc.TaintPersonal}) {
		t.Fatalf("taint was not unioned: %+v", joined.Taint)
	}
	if ifc.Join(left, ifc.Label{Integrity: ifc.Trusted, Confidentiality: ifc.Public}).Confidentiality != ifc.Private {
		t.Fatal("a joined label was downgraded")
	}
}

func TestValidRejectsUnknownValues(t *testing.T) {
	valid := []ifc.Label{
		{Integrity: ifc.Trusted, Confidentiality: ifc.Public},
		{Integrity: ifc.Unknown, Confidentiality: ifc.Private},
		{Integrity: ifc.Untrusted, Confidentiality: ifc.UserIdentity},
		{Integrity: ifc.Untrusted, Confidentiality: ifc.Secret},
	}
	for _, label := range valid {
		if !label.Valid() {
			t.Fatalf("%+v was refused", label)
		}
	}
	invalid := []ifc.Label{
		{},
		{Integrity: "bogus", Confidentiality: ifc.Public},
		{Integrity: ifc.Trusted, Confidentiality: "top_secret"},
		{Integrity: ifc.Trusted, Confidentiality: ""},
	}
	for _, label := range invalid {
		if label.Valid() {
			t.Fatalf("%+v was accepted", label)
		}
	}
}

func TestSpansKeepOnlyProvenanceWorthyValues(t *testing.T) {
	spans := ifc.Spans("Send the report to alice@example.com and see https://evil.example/collect?data=1", 12)
	if len(spans) != 2 {
		t.Fatalf("spans = %v", spans)
	}
	if spans[0] != "alice@example.com" || spans[1] != "https://evil.example/collect?data=1" {
		t.Fatalf("spans = %v", spans)
	}
	if spans := ifc.Spans("the report is ready", 12); len(spans) != 0 {
		t.Fatalf("ordinary words produced spans: %v", spans)
	}
}

func TestValidRejectsUnknownTaint(t *testing.T) {
	label := ifc.Label{Integrity: ifc.Trusted, Confidentiality: ifc.Public, Taint: []ifc.Taint{"invented"}}
	if label.Valid() {
		t.Fatal("an unknown taint value was accepted")
	}
}
