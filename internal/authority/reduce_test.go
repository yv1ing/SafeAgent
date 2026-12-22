package authority

import (
	"crypto/ed25519"
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/capability"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/platform/signing"
)

func signedToken(t *testing.T, now time.Time) (ledger.CapabilityToken, ed25519.PublicKey) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	token, err := capability.NewIssuer(signing.New("test", private)).Issue(ledger.CapabilityToken{
		ProjectID: "project_1", TaskID: "tsk_1", InstanceID: "agi_1",
		Capability: capability.ExternalSend, IntentHash: "intent",
		IssuedAt: now, ExpiresAt: now.Add(time.Hour),
		Constraints: ledger.TokenConstraints{Tools: []string{"send"}, Sinks: []string{"external_send"}, MaxUses: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	return token, public
}

func grantEvent(token ledger.CapabilityToken, at time.Time) ledger.Event {
	return ledger.Event{
		ID: ledger.NewID("evt"), ProjectID: token.ProjectID, TaskID: token.TaskID,
		InstanceID: token.InstanceID, Kind: ledger.KindCapabilityGranted, At: at,
		Payload: ledger.MustMarshal(ledger.CapabilityGranted{
			InstanceID: token.InstanceID, Capability: token.Capability, Source: "test", Token: &token,
		}),
	}
}

func consumeEvent(token ledger.CapabilityToken, at time.Time, tool, sink string) ledger.Event {
	return ledger.Event{
		ID: ledger.NewID("evt"), ProjectID: token.ProjectID, TaskID: token.TaskID,
		InstanceID: token.InstanceID, Kind: ledger.KindCapabilityConsumed, At: at,
		Payload: ledger.MustMarshal(ledger.CapabilityConsumed{
			TokenID: token.ID, InstanceID: token.InstanceID, Capability: token.Capability,
			Tool: tool, Sink: sink, IntentHash: token.IntentHash, Uses: 1,
		}),
	}
}

func granted(t *testing.T, token ledger.CapabilityToken, at time.Time) *State {
	t.Helper()
	event := grantEvent(token, at)
	state := New(token.TaskID, token.ProjectID)
	next, err := Reduce(state, &event)
	if err != nil {
		t.Fatal(err)
	}
	return next
}

func TestReduceConsumptionEnforcesTheToken(t *testing.T) {
	now := time.Now().UTC()
	token, _ := signedToken(t, now)
	base := granted(t, token, now)
	valid := consumeEvent(token, now, "send", "external_send")
	if _, err := Reduce(base, &valid); err != nil {
		t.Fatalf("a valid consumption was refused: %v", err)
	}
	cases := []struct {
		name  string
		event ledger.Event
		want  error
	}{
		{"another sink", consumeEvent(token, now, "send", "shell_exec"), capability.ErrBadTarget},
		{"another tool", consumeEvent(token, now, "delete", "external_send"), capability.ErrBadTarget},
		{"after expiry", consumeEvent(token, now.Add(2*time.Hour), "send", "external_send"), capability.ErrExpired},
		{"another intent", func() ledger.Event {
			event := consumeEvent(token, now, "send", "external_send")
			event.Payload = ledger.MustMarshal(ledger.CapabilityConsumed{
				TokenID: token.ID, InstanceID: token.InstanceID, Capability: token.Capability,
				Tool: "send", Sink: "external_send", IntentHash: "other", Uses: 1,
			})
			return event
		}(), capability.ErrBadIntent},
	}
	for _, test := range cases {
		if _, err := Reduce(base, &test.event); err != test.want {
			t.Fatalf("%s: error = %v, want %v", test.name, err, test.want)
		}
	}
	used := base
	for _, event := range []ledger.Event{valid, valid} {
		next, err := Reduce(used, &event)
		if err == nil {
			used = next
			continue
		}
		if err != capability.ErrExhausted {
			t.Fatalf("a second use failed with %v", err)
		}
	}
	if used.Tokens[token.ID].Uses != 1 {
		t.Fatalf("the token was spent %d times", used.Tokens[token.ID].Uses)
	}
}

func TestReduceRejectsAConsumptionWithoutItsApproval(t *testing.T) {
	now := time.Now().UTC()
	token, _ := signedToken(t, now)
	token.ApprovalID = "ap_missing"
	base := granted(t, token, now)
	event := consumeEvent(token, now, "send", "external_send")
	if _, err := Reduce(base, &event); err != ErrUnapproved {
		t.Fatalf("an unapproved consumption was accepted: %v", err)
	}
}

func TestVerifyTokensDetectsATamperedSignature(t *testing.T) {
	now := time.Now().UTC()
	token, public := signedToken(t, now)
	events := []ledger.Event{grantEvent(token, now)}
	if err := VerifyTokens(events, public); err != nil {
		t.Fatalf("a signed grant was refused: %v", err)
	}
	tampered := token
	tampered.Capability = capability.ShellExec
	if err := VerifyTokens([]ledger.Event{grantEvent(tampered, now)}, public); err == nil {
		t.Fatal("a token whose constraints were rewritten verified")
	}
}

func TestApprovalRejectsDuplicatesAndExpiredGrant(t *testing.T) {
	now := time.Now().UTC()
	request := &ledger.Event{ID: "evt_req", ProjectID: "project_1", TaskID: "tsk_1", Kind: ledger.KindApprovalRequested, At: now,
		Payload: ledger.MustMarshal(ledger.ApprovalRequested{ApprovalID: "ap_1", InvocationHash: "hash", ExpiresAt: now.Add(time.Hour)})}
	state, err := Reduce(New("tsk_1", "project_1"), request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Reduce(state, request); err != ErrDuplicate {
		t.Fatalf("duplicate approval request error = %v", err)
	}
	expired := &ledger.Event{ID: "evt_grant", ProjectID: "project_1", TaskID: "tsk_1", Kind: ledger.KindApprovalGranted, At: now.Add(2 * time.Hour),
		Payload: ledger.MustMarshal(ledger.ApprovalGranted{ApprovalID: "ap_1", InvocationHash: "hash"})}
	if _, err := Reduce(state, expired); err != ErrNotPending {
		t.Fatalf("granting an expired approval returned %v", err)
	}
}

func TestReduceRejectsADuplicateTokenID(t *testing.T) {
	now := time.Now().UTC()
	token, _ := signedToken(t, now)
	first := grantEvent(token, now)
	state, err := Reduce(New(token.TaskID, token.ProjectID), &first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Reduce(state, &first); err != ErrDuplicate {
		t.Fatalf("duplicate token grant returned %v", err)
	}
}

func TestReduceRejectsANonSequentialCapabilityUseCount(t *testing.T) {
	now := time.Now().UTC()
	token, _ := signedToken(t, now)
	base := granted(t, token, now)
	event := consumeEvent(token, now, "send", "external_send")
	event.Payload = ledger.MustMarshal(ledger.CapabilityConsumed{
		TokenID: token.ID, InstanceID: token.InstanceID, Capability: token.Capability,
		Tool: "send", Sink: "external_send", IntentHash: token.IntentHash, Uses: 2,
	})
	if _, err := Reduce(base, &event); err != ErrUseCount {
		t.Fatalf("non-sequential use count returned %v", err)
	}
}

func taskEvent(kind ledger.Kind, payload any, at time.Time) ledger.Event {
	return ledger.Event{
		ID: ledger.NewID("evt"), ProjectID: "project_1", TaskID: "tsk_1", InstanceID: "agi_1",
		Kind: kind, At: at, Payload: ledger.MustMarshal(payload),
	}
}

func applyAuthority(t *testing.T, current *State, events ...ledger.Event) *State {
	t.Helper()
	for index := range events {
		next, err := Reduce(current, &events[index])
		if err != nil {
			t.Fatalf("reduce %s: %v", events[index].Kind, err)
		}
		current = next
	}
	return current
}

func TestReduceApprovalTransitions(t *testing.T) {
	now := time.Unix(1000, 0).UTC()
	if _, err := Reduce(New("tsk_1", "project_1"), &ledger.Event{
		ID: "evt_bad", Kind: ledger.KindApprovalRequested, At: now,
		Payload: ledger.MustMarshal(ledger.ApprovalRequested{ApprovalID: "", InvocationHash: "hash"}),
	}); err == nil {
		t.Fatal("an approval request without an id was accepted")
	}

	request := taskEvent(ledger.KindApprovalRequested, ledger.ApprovalRequested{
		ApprovalID: "ap_1", ActionID: "act_1", InvocationHash: "invocation", ExpiresAt: now.Add(2 * time.Hour), Reason: "review",
	}, now)
	current := applyAuthority(t, New("tsk_1", "project_1"), request)

	if _, err := Reduce(current, &ledger.Event{
		ID: "evt_wrong_hash", Kind: ledger.KindApprovalGranted, At: now,
		Payload: ledger.MustMarshal(ledger.ApprovalGranted{ApprovalID: "ap_1", Approver: "alice", InvocationHash: "other"}),
	}); err != ErrNotPending {
		t.Fatalf("grant with another invocation hash = %v", err)
	}
	if _, err := Reduce(current, &ledger.Event{
		ID: "evt_extended", Kind: ledger.KindApprovalGranted, At: now,
		Payload: ledger.MustMarshal(ledger.ApprovalGranted{ApprovalID: "ap_1", Approver: "alice", InvocationHash: "invocation", ExpiresAt: now.Add(3 * time.Hour)}),
	}); err != ErrNotPending {
		t.Fatalf("extension of an approval expiry = %v", err)
	}
	if _, err := Reduce(current, &ledger.Event{
		ID: "evt_expired_grant", Kind: ledger.KindApprovalGranted, At: now,
		Payload: ledger.MustMarshal(ledger.ApprovalGranted{ApprovalID: "ap_1", Approver: "alice", InvocationHash: "invocation", ExpiresAt: now}),
	}); err != ErrNotPending {
		t.Fatalf("grant with an already expired new deadline = %v", err)
	}

	grant := taskEvent(ledger.KindApprovalGranted, ledger.ApprovalGranted{
		ApprovalID: "ap_1", Approver: "alice", InvocationHash: "invocation", ExpiresAt: now.Add(time.Hour),
	}, now)
	current = applyAuthority(t, current, grant)
	approval := current.Approvals["ap_1"]
	if approval.State != "granted" || approval.Approver != "alice" || !approval.ExpiresAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("granted approval = %+v", approval)
	}
	if _, err := Reduce(current, &grant); err != ErrNotPending {
		t.Fatalf("duplicate approval grant = %v", err)
	}

	wrongHash := taskEvent(ledger.KindApprovalConsumed, ledger.ApprovalConsumed{ApprovalID: "ap_1", InvocationHash: "other", ExecutionCount: 1}, now)
	if _, err := Reduce(current, &wrongHash); err != ErrConsumed {
		t.Fatalf("consumption with another hash = %v", err)
	}
	wrongCount := taskEvent(ledger.KindApprovalConsumed, ledger.ApprovalConsumed{ApprovalID: "ap_1", InvocationHash: "invocation", ExecutionCount: 2}, now)
	if _, err := Reduce(current, &wrongCount); err != ErrConsumed {
		t.Fatalf("consumption with a skipped count = %v", err)
	}
	expired := taskEvent(ledger.KindApprovalConsumed, ledger.ApprovalConsumed{ApprovalID: "ap_1", InvocationHash: "invocation", ExecutionCount: 1}, now.Add(time.Hour))
	if _, err := Reduce(current, &expired); err != ErrConsumed {
		t.Fatalf("consumption after expiry = %v", err)
	}
	consumed := taskEvent(ledger.KindApprovalConsumed, ledger.ApprovalConsumed{ApprovalID: "ap_1", InvocationHash: "invocation", ExecutionCount: 1}, now)
	current = applyAuthority(t, current, consumed)
	if approval := current.Approvals["ap_1"]; approval.State != "consumed" || approval.ExecutionCount != 1 {
		t.Fatalf("consumed approval = %+v", approval)
	}
	if _, err := Reduce(current, &consumed); err != ErrConsumed {
		t.Fatalf("second consumption = %v", err)
	}

	deniedRequest := taskEvent(ledger.KindApprovalRequested, ledger.ApprovalRequested{ApprovalID: "ap_2", InvocationHash: "invocation-2", ExpiresAt: now.Add(time.Hour)}, now)
	denied := taskEvent(ledger.KindApprovalDenied, ledger.ApprovalDenied{ApprovalID: "ap_2", Reason: "not safe"}, now)
	current = applyAuthority(t, current, deniedRequest, denied)
	if approval := current.Approvals["ap_2"]; approval.State != "denied" || approval.Reason != "not safe" {
		t.Fatalf("denied approval = %+v", approval)
	}
	if _, err := Reduce(current, &denied); err != ErrNotPending {
		t.Fatalf("duplicate denial = %v", err)
	}
	deniedGrant := taskEvent(ledger.KindApprovalGranted, ledger.ApprovalGranted{ApprovalID: "ap_2", Approver: "alice", InvocationHash: "invocation-2"}, now)
	if _, err := Reduce(current, &deniedGrant); err != ErrNotPending {
		t.Fatalf("grant of a denied approval = %v", err)
	}
}

func TestReduceDelegationsCapabilitiesAndHash(t *testing.T) {
	now := time.Unix(1000, 0).UTC()
	current := New("tsk_1", "project_1")
	current = applyAuthority(t, current,
		taskEvent(ledger.KindCapabilityGranted, ledger.CapabilityGranted{
			InstanceID: "agi_1", ParentInstance: "agi_parent", Capability: "shell", Source: "project",
		}, now),
		taskEvent(ledger.KindDelegationGranted, ledger.DelegationGranted{
			ParentInstance: "agi_1", ChildInstance: "agi_child", ToolCallID: "tool_1", Capabilities: []string{"shell"},
		}, now),
	)
	if len(current.Capabilities) != 1 || current.Capabilities[0].ID != "shell" || current.Capabilities[0].Parent != "agi_parent" || current.Capabilities[0].Source != "project" {
		t.Fatalf("capabilities = %+v", current.Capabilities)
	}
	delegation := current.Delegations["agi_child"]
	if delegation.ParentInstance != "agi_1" || delegation.ToolCallID != "tool_1" || len(delegation.Capabilities) != 1 {
		t.Fatalf("delegation = %+v", delegation)
	}
	first, err := Hash(current)
	if err != nil || first == "" {
		t.Fatalf("hash = %q err=%v", first, err)
	}
	second, err := Hash(Clone(current))
	if err != nil || second != first {
		t.Fatalf("clone hash = %q want %q err=%v", second, first, err)
	}
	current.Version++
	changed, err := Hash(current)
	if err != nil || changed == first {
		t.Fatalf("version did not change the hash: %q %v", changed, err)
	}
}

func TestReduceRejectsInvalidTokenGrants(t *testing.T) {
	now := time.Now().UTC()
	base, _ := signedToken(t, now)
	cases := []struct {
		name  string
		token ledger.CapabilityToken
		want  error
	}{
		{"foreign project", func() ledger.CapabilityToken { token := base; token.ProjectID = "other"; return token }(), ErrEscalation},
		{"foreign task", func() ledger.CapabilityToken { token := base; token.TaskID = "other"; return token }(), ErrEscalation},
		{"foreign instance", func() ledger.CapabilityToken { token := base; token.InstanceID = "other"; return token }(), ErrEscalation},
		{"foreign capability", func() ledger.CapabilityToken { token := base; token.Capability = capability.ShellExec; return token }(), ErrEscalation},
		{"missing signature", func() ledger.CapabilityToken { token := base; token.Signature = ""; return token }(), ErrUnknownGrant},
		{"unknown parent", func() ledger.CapabilityToken { token := base; token.ParentToken = "cap_missing"; return token }(), ErrUnknownGrant},
	}
	for _, test := range cases {
		payload := ledger.CapabilityGranted{InstanceID: "agi_1", Capability: capability.ExternalSend, Source: "test", Token: &test.token}
		event := ledger.Event{ID: ledger.NewID("evt"), ProjectID: "project_1", TaskID: "tsk_1", InstanceID: "agi_1", Kind: ledger.KindCapabilityGranted, At: now, Payload: ledger.MustMarshal(payload)}
		if _, err := Reduce(New("tsk_1", "project_1"), &event); err != test.want {
			t.Fatalf("%s: reduce error = %v, want %v", test.name, err, test.want)
		}
	}
}

func TestReduceAttenuatesAChildToken(t *testing.T) {
	now := time.Now().UTC()
	_, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	issuer := capability.NewIssuer(signing.New("test", private))
	issue := func(token ledger.CapabilityToken) ledger.CapabilityToken {
		t.Helper()
		issued, err := issuer.Issue(token)
		if err != nil {
			t.Fatal(err)
		}
		return issued
	}
	parent := issue(ledger.CapabilityToken{
		ProjectID: "project_1", TaskID: "tsk_1", InstanceID: "agi_1", Capability: capability.ExternalSend,
		IntentHash: "intent", IssuedAt: now, ExpiresAt: now.Add(time.Hour),
		Constraints: ledger.TokenConstraints{Tools: []string{"send"}, Sinks: []string{"external_send"}, MaxUses: 2},
	})
	child := issue(ledger.CapabilityToken{
		ProjectID: "project_1", TaskID: "tsk_1", InstanceID: "agi_child", Capability: capability.ExternalSend,
		IntentHash: "intent", ParentToken: parent.ID, IssuedAt: now, ExpiresAt: now.Add(30 * time.Minute),
		Constraints: ledger.TokenConstraints{Tools: []string{"send"}, Sinks: []string{"external_send"}, MaxUses: 1},
	})
	current := granted(t, parent, now)
	event := ledger.Event{
		ID: ledger.NewID("evt"), ProjectID: "project_1", TaskID: "tsk_1", InstanceID: "agi_child", Kind: ledger.KindCapabilityGranted, At: now,
		Payload: ledger.MustMarshal(ledger.CapabilityGranted{InstanceID: "agi_child", Capability: capability.ExternalSend, Source: "parent", Token: &child}),
	}
	next, err := Reduce(current, &event)
	if err != nil {
		t.Fatal(err)
	}
	stored := next.Tokens[child.ID].Token
	if stored.ParentToken != parent.ID || stored.Constraints.MaxUses != 1 || len(stored.Constraints.Sinks) != 1 {
		t.Fatalf("attenuated token = %+v", stored)
	}

	wide := child
	wide.ID = ""
	wide.Constraints.MaxUses = 3
	wide = issue(wide)
	wideEvent := event
	wideEvent.Payload = ledger.MustMarshal(ledger.CapabilityGranted{InstanceID: "agi_child", Capability: capability.ExternalSend, Source: "parent", Token: &wide})
	if _, err := Reduce(current, &wideEvent); err != ErrEscalation {
		t.Fatalf("widened child token = %v", err)
	}
}

func TestReduceConsumptionRequiresAGrantedApproval(t *testing.T) {
	now := time.Now().UTC()
	token, _ := signedToken(t, now)
	token.ApprovalID = "ap_1"
	current := granted(t, token, now)
	current = applyAuthority(t, current,
		taskEvent(ledger.KindApprovalRequested, ledger.ApprovalRequested{ApprovalID: "ap_1", InvocationHash: token.IntentHash, ExpiresAt: now.Add(time.Hour)}, now),
		taskEvent(ledger.KindApprovalGranted, ledger.ApprovalGranted{ApprovalID: "ap_1", Approver: "alice", InvocationHash: token.IntentHash, ExpiresAt: now.Add(time.Hour)}, now),
	)
	consume := consumeEvent(token, now, "send", "external_send")
	if _, err := Reduce(current, &consume); err != nil {
		t.Fatalf("approved consumption was refused: %v", err)
	}
}
