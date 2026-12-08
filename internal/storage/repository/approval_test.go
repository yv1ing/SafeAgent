package repository

import (
	"errors"
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/authority"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

func approvalEvent(t *testing.T, kind ledger.Kind, payload any, at time.Time) *ledger.Event {
	t.Helper()
	return &ledger.Event{ID: ledger.NewID("evt"), TaskID: "tsk_1", InstanceID: "agi_1", Kind: kind, At: at, Payload: ledger.MustMarshal(payload)}
}

func TestApprovalTransitionsAreSingleUse(t *testing.T) {
	now := time.Now().UTC()
	current := authority.New("tsk_1", "project_1")
	requested := approvalEvent(t, ledger.KindApprovalRequested, ledger.ApprovalRequested{
		ApprovalID: "ap_1", InvocationHash: "hash", ExpiresAt: now.Add(time.Hour),
	}, now)
	next, err := authority.Reduce(current, requested)
	if err != nil {
		t.Fatal(err)
	}
	current = next
	granted := approvalEvent(t, ledger.KindApprovalGranted, ledger.ApprovalGranted{
		ApprovalID: "ap_1", InvocationHash: "hash", ExpiresAt: now.Add(time.Hour),
	}, now)
	if next, err = authority.Reduce(current, granted); err != nil {
		t.Fatal(err)
	}
	current = next

	first := approvalEvent(t, ledger.KindApprovalConsumed, ledger.ApprovalConsumed{
		ApprovalID: "ap_1", InvocationHash: "hash", ExecutionCount: 1,
	}, now)
	if next, err = authority.Reduce(current, first); err != nil {
		t.Fatal(err)
	}
	current = next
	second := approvalEvent(t, ledger.KindApprovalConsumed, ledger.ApprovalConsumed{
		ApprovalID: "ap_1", InvocationHash: "hash", ExecutionCount: 2,
	}, now)
	if _, err := authority.Reduce(current, second); !errors.Is(err, authority.ErrConsumed) {
		t.Fatalf("second consumption error=%v", err)
	}
}

func TestApprovalRejectsAnotherInvocation(t *testing.T) {
	now := time.Now().UTC()
	current := authority.New("tsk_1", "project_1")
	next, err := authority.Reduce(current, approvalEvent(t, ledger.KindApprovalRequested, ledger.ApprovalRequested{
		ApprovalID: "ap_1", InvocationHash: "hash", ExpiresAt: now.Add(time.Hour),
	}, now))
	if err != nil {
		t.Fatal(err)
	}
	event := approvalEvent(t, ledger.KindApprovalGranted, ledger.ApprovalGranted{
		ApprovalID: "ap_1", InvocationHash: "other", ExpiresAt: now.Add(time.Hour),
	}, now)
	if _, err := authority.Reduce(next, event); !errors.Is(err, authority.ErrNotPending) {
		t.Fatalf("mismatched invocation error=%v", err)
	}
}

func TestStoredStateHashDetectsTampering(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
	current.Risk.Score = 0.2
	hash, err := state.Hash(current)
	if err != nil {
		t.Fatal(err)
	}
	row := &entity.InstanceStateRow{InstanceID: "agi_1", StateHash: hash, HeadEvent: current.HeadEvent}
	if err := verifyStoredState(row, current); err != nil {
		t.Fatal(err)
	}
	current.Risk.Score = 9
	if err := verifyStoredState(row, current); err == nil {
		t.Fatal("a tampered state passed the hash check")
	}
}

func TestTaskAuthorityEventsRejectForeignActors(t *testing.T) {
	for _, test := range []struct {
		kind  ledger.Kind
		actor ledger.Actor
		ok    bool
	}{
		{ledger.KindApprovalRequested, ledger.ActorHuman, false},
		{ledger.KindApprovalRequested, ledger.ActorGateway, true},
		{ledger.KindApprovalGranted, ledger.ActorTool, false},
		{ledger.KindApprovalGranted, ledger.ActorHuman, true},
		{ledger.KindApprovalConsumed, ledger.ActorHuman, false},
		{ledger.KindApprovalConsumed, ledger.ActorGateway, true},
		{ledger.KindGateDecision, ledger.ActorGateway, false},
	} {
		err := validateTaskDraftActor(ledger.Draft{Kind: test.kind, Actor: test.actor})
		if (err == nil) != test.ok {
			t.Fatalf("kind=%s actor=%s error=%v", test.kind, test.actor, err)
		}
	}
}

func TestInstanceEventsRejectTaskAuthorityKinds(t *testing.T) {
	for _, test := range []struct {
		kind  ledger.Kind
		actor ledger.Actor
		ok    bool
	}{
		{ledger.KindGateDecision, ledger.ActorTool, false},
		{ledger.KindGateDecision, ledger.ActorGateway, true},
		{ledger.KindToolCallAuthorized, ledger.ActorModel, false},
		{ledger.KindTaskEnded, ledger.ActorHuman, true},
		{ledger.KindTaskEnded, ledger.ActorTool, false},
	} {
		err := validateDraftActor(ledger.Draft{Kind: test.kind, Actor: test.actor})
		if (err == nil) != test.ok {
			t.Fatalf("kind=%s actor=%s error=%v", test.kind, test.actor, err)
		}
	}
}

func TestStoredStateWithoutHashIsRejected(t *testing.T) {
	current := state.New("agi_1", "tsk_1", "project_1")
	row := &entity.InstanceStateRow{InstanceID: "agi_1"}
	if err := verifyStoredState(row, current); err == nil {
		t.Fatal("a stored state without a hash must be rejected")
	}
}

func TestApprovalGrantCannotWeakenThePendingBinding(t *testing.T) {
	now := time.Now().UTC()
	current := authority.New("tsk_1", "project_1")
	next, err := authority.Reduce(current, approvalEvent(t, ledger.KindApprovalRequested, ledger.ApprovalRequested{
		ApprovalID: "ap_1", InvocationHash: "hash", ExpiresAt: now.Add(time.Minute),
	}, now))
	if err != nil {
		t.Fatal(err)
	}
	missingHash := approvalEvent(t, ledger.KindApprovalGranted, ledger.ApprovalGranted{
		ApprovalID: "ap_1", ExpiresAt: now.Add(time.Minute),
	}, now)
	if _, err := authority.Reduce(next, missingHash); !errors.Is(err, authority.ErrNotPending) {
		t.Fatalf("a grant without the pending hash must be rejected: %v", err)
	}
	extended := approvalEvent(t, ledger.KindApprovalGranted, ledger.ApprovalGranted{
		ApprovalID: "ap_1", InvocationHash: "hash", ExpiresAt: now.Add(time.Hour),
	}, now)
	if _, err := authority.Reduce(next, extended); !errors.Is(err, authority.ErrNotPending) {
		t.Fatalf("a grant that extends the pending expiry must be rejected: %v", err)
	}
}
