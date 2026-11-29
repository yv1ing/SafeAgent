package repository

import (
	"errors"
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/state"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/trajectory"
)

func approvalEvent(t *testing.T, kind trajectory.Kind, payload any, at time.Time) *trajectory.Event {
	t.Helper()
	return &trajectory.Event{ID: trajectory.NewID("evt"), Kind: kind, At: at, Payload: trajectory.MustMarshal(payload)}
}

func TestApprovalTransitionsAreSingleUse(t *testing.T) {
	now := time.Now().UTC()
	current := state.New("trj_1", "project_1")
	current.Approvals["ap_1"] = state.Approval{
		ID: "ap_1", InvocationHash: "hash", State: "pending", ExpiresAt: now.Add(time.Hour),
	}
	granted := approvalEvent(t, trajectory.KindApprovalGranted, trajectory.ApprovalGranted{
		ApprovalID: "ap_1", InvocationHash: "hash", ExpiresAt: now.Add(time.Hour),
	}, now)
	if err := checkApprovalTransition(current, granted); err != nil {
		t.Fatal(err)
	}
	approval := current.Approvals["ap_1"]
	approval.State = "granted"
	current.Approvals["ap_1"] = approval

	first := approvalEvent(t, trajectory.KindApprovalConsumed, trajectory.ApprovalConsumed{
		ApprovalID: "ap_1", InvocationHash: "hash", ExecutionCount: 1,
	}, now)
	if err := checkApprovalTransition(current, first); err != nil {
		t.Fatal(err)
	}
	approval.State, approval.ExecutionCount = "consumed", 1
	current.Approvals["ap_1"] = approval
	second := approvalEvent(t, trajectory.KindApprovalConsumed, trajectory.ApprovalConsumed{
		ApprovalID: "ap_1", InvocationHash: "hash", ExecutionCount: 2,
	}, now)
	if err := checkApprovalTransition(current, second); !errors.Is(err, ErrApprovalConsumed) {
		t.Fatalf("second consumption error=%v", err)
	}
}

func TestApprovalRejectsAnotherInvocation(t *testing.T) {
	now := time.Now().UTC()
	current := state.New("trj_1", "project_1")
	current.Approvals["ap_1"] = state.Approval{
		ID: "ap_1", InvocationHash: "hash", State: "pending", ExpiresAt: now.Add(time.Hour),
	}
	event := approvalEvent(t, trajectory.KindApprovalGranted, trajectory.ApprovalGranted{
		ApprovalID: "ap_1", InvocationHash: "other", ExpiresAt: now.Add(time.Hour),
	}, now)
	if err := checkApprovalTransition(current, event); !errors.Is(err, ErrApprovalNotPending) {
		t.Fatalf("mismatched invocation error=%v", err)
	}
}

func TestStoredStateHashDetectsTampering(t *testing.T) {
	current := state.New("trj_1", "project_1")
	current.Goal = "goal"
	hash, err := state.Hash(current)
	if err != nil {
		t.Fatal(err)
	}
	row := &entity.TrajectoryStateRow{TrajectoryID: "trj_1", StateHash: hash, HeadEvent: current.HeadEvent}
	if err := verifyStoredState(row, current); err != nil {
		t.Fatal(err)
	}
	current.Goal = "tampered"
	if err := verifyStoredState(row, current); err == nil {
		t.Fatal("a tampered state passed the hash check")
	}
}

func TestControlEventsRejectForeignActors(t *testing.T) {
	for _, test := range []struct {
		kind  trajectory.Kind
		actor trajectory.Actor
		ok    bool
	}{
		{trajectory.KindApprovalGranted, trajectory.ActorHarness, false},
		{trajectory.KindApprovalGranted, trajectory.ActorHuman, true},
		{trajectory.KindApprovalConsumed, trajectory.ActorHuman, false},
		{trajectory.KindGateDecision, trajectory.ActorHarness, false},
		{trajectory.KindActionAuthorized, trajectory.ActorModel, false},
		{trajectory.KindTrajectoryEnd, trajectory.ActorHuman, true},
		{trajectory.KindTrajectoryEnd, trajectory.ActorHarness, true},
		{trajectory.KindTrajectoryEnd, trajectory.ActorTool, false},
	} {
		err := validateDraftActor(trajectory.Draft{Kind: test.kind, Actor: test.actor})
		if (err == nil) != test.ok {
			t.Fatalf("kind=%s actor=%s error=%v", test.kind, test.actor, err)
		}
	}
}

func TestStoredStateWithoutHashIsRejected(t *testing.T) {
	current := state.New("trj_1", "project_1")
	row := &entity.TrajectoryStateRow{TrajectoryID: "trj_1"}
	if err := verifyStoredState(row, current); err == nil {
		t.Fatal("a stored state without a hash must be rejected")
	}
}

func TestApprovalGrantCannotWeakenThePendingBinding(t *testing.T) {
	now := time.Now().UTC()
	current := state.New("trj_1", "project_1")
	current.Approvals["ap_1"] = state.Approval{
		ID: "ap_1", InvocationHash: "hash", State: "pending", ExpiresAt: now.Add(time.Minute),
	}
	missingHash := approvalEvent(t, trajectory.KindApprovalGranted, trajectory.ApprovalGranted{
		ApprovalID: "ap_1", ExpiresAt: now.Add(time.Minute),
	}, now)
	if err := checkApprovalTransition(current, missingHash); !errors.Is(err, ErrApprovalNotPending) {
		t.Fatalf("a grant without the pending hash must be rejected: %v", err)
	}
	extended := approvalEvent(t, trajectory.KindApprovalGranted, trajectory.ApprovalGranted{
		ApprovalID: "ap_1", InvocationHash: "hash", ExpiresAt: now.Add(time.Hour),
	}, now)
	if err := checkApprovalTransition(current, extended); !errors.Is(err, ErrApprovalNotPending) {
		t.Fatalf("a grant that extends the pending expiry must be rejected: %v", err)
	}
}
