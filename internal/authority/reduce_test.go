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
