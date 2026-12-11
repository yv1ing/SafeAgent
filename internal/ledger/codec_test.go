package ledger_test

import (
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/ledger"
)

func TestChainDetectsTampering(t *testing.T) {
	events := chain(t)
	report := ledger.VerifyChain(events)
	if report.Status != ledger.StatusVerified || report.Events != 3 {
		t.Fatalf("valid chain: %+v", report)
	}
	tampered := append([]ledger.Event(nil), events...)
	tampered[1].Payload = []byte(`{"changed":true}`)
	report = ledger.VerifyChain(tampered)
	if report.Status != ledger.StatusBroken || report.BrokenAt != 2 || report.Error != "hash_mismatch" {
		t.Fatalf("payload tamper: %+v", report)
	}
	tampered = append([]ledger.Event(nil), events...)
	tampered[2].PrevHash = "00"
	report = ledger.VerifyChain(tampered)
	if report.Status != ledger.StatusBroken || report.Error != "previous_hash_mismatch" {
		t.Fatalf("previous hash tamper: %+v", report)
	}
	tampered = append([]ledger.Event(nil), events...)
	tampered[1].Schema = "2099.01"
	report = ledger.VerifyChain(tampered)
	if report.Status != ledger.StatusBroken || report.Error != "unknown_schema" {
		t.Fatalf("schema tamper: %+v", report)
	}
}

func TestCanonicalPayloadIsStable(t *testing.T) {
	canonical, err := ledger.Canonicalize([]byte(`{"b":1.0,"a":1e2}`))
	if err != nil {
		t.Fatal(err)
	}
	if string(canonical) != `{"a":100,"b":1}` {
		t.Fatalf("canonical=%s", canonical)
	}
}

func TestPayloadNullEscapeIsReplaced(t *testing.T) {
	payload := ledger.SanitizePayload([]byte(`{"text":"a\u0000b"}`))
	if string(payload) != `{"text":"a\ufffdb"}` {
		t.Fatalf("sanitized=%s", payload)
	}
	event := ledger.Event{
		ID: ledger.NewID("evt"), InstanceID: "agi_1", TaskID: "tsk_1", TurnID: "trn_1", ProjectID: "project_1", Seq: 1,
		Kind: ledger.KindContentObserved, Boundary: ledger.BoundaryIngress, Actor: ledger.ActorGateway,
		At: time.Unix(1, 0).UTC(), Payload: []byte(`{"text":"a\u0000b"}`),
		Capture: ledger.Capture{Recorder: "gateway", Placement: "gateway"},
	}
	if err := ledger.Seal(&event); err != nil {
		t.Fatal(err)
	}
	if string(event.Payload) != `{"text":"a�b"}` {
		t.Fatalf("signed payload=%s", event.Payload)
	}
	if report := ledger.VerifyChain([]ledger.Event{event}); report.Status != ledger.StatusVerified {
		t.Fatalf("verified=%+v", report)
	}
}

func chain(t *testing.T) []ledger.Event {
	t.Helper()
	events := make([]ledger.Event, 0, 3)
	previous := ""
	for index := 0; index < 3; index++ {
		event := ledger.Event{
			ID: ledger.NewID("evt"), InstanceID: "agi_1", TaskID: "tsk_1", TurnID: "trn_1", ProjectID: "project_1", Seq: int64(index + 1),
			Kind: ledger.KindContentObserved, Boundary: ledger.BoundaryIngress, Actor: ledger.ActorGateway,
			At: time.Unix(1000+int64(index), 0).UTC(), Payload: ledger.MustMarshal(map[string]int{"n": index}), PrevHash: previous,
			Capture: ledger.Capture{Recorder: "gateway", Placement: "gateway"},
		}
		if err := ledger.Seal(&event); err != nil {
			t.Fatal(err)
		}
		previous = event.Hash
		events = append(events, event)
	}
	return events
}

func TestMarshalReportsUnsupportedPayload(t *testing.T) {
	if _, err := ledger.Marshal(func() {}); err == nil {
		t.Fatal("an unsupported payload must return an error")
	}
}
