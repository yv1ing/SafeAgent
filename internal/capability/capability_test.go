package capability

import (
	"crypto/ed25519"
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/platform/signing"
)

func issuer(t *testing.T) (*Issuer, ed25519.PublicKey) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	keys := signing.New("test", private)
	if err := Verify(exampleToken(), public); err != nil && err != ErrUnknown {
		t.Fatal("verify rejected a structural token with the wrong error")
	}
	return NewIssuer(keys), public
}

func exampleToken() ledger.CapabilityToken {
	return ledger.CapabilityToken{ID: "cap_example", Capability: FileRead, Signature: "AXI"}
}

func issue(t *testing.T, signed *Issuer, capability string, now time.Time) ledger.CapabilityToken {
	t.Helper()
	token, err := signed.Issue(ledger.CapabilityToken{
		ProjectID: "p", TaskID: "t", InstanceID: "i", Capability: capability,
		IntentHash: "intent", IssuedAt: now, ExpiresAt: now.Add(time.Hour),
		Constraints: ledger.TokenConstraints{Tools: []string{"send"}, Sinks: []string{"external_send"}, MaxUses: 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestIssueAndCheck(t *testing.T) {
	signed, public := issuer(t)
	now := time.Now().UTC()
	token := issue(t, signed, ExternalSend, now)
	if token.Signature == "" || token.KeyID != "test" {
		t.Fatalf("token = %+v", token)
	}
	if token.Constraints.MaxUses != 2 {
		t.Fatalf("constraints lost: %+v", token.Constraints)
	}
	if err := Verify(token, public); err != nil {
		t.Fatalf("a freshly issued token did not verify: %v", err)
	}
	tampered := token
	tampered.Capability = ShellExec
	if err := Verify(tampered, public); err == nil {
		t.Fatal("a tampered token verified")
	}
	otherPublic, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(token, otherPublic); err == nil {
		t.Fatal("a token verified under another key")
	}
}

func TestAuthorizeRejectsEveryWidening(t *testing.T) {
	signed, _ := issuer(t)
	now := time.Now().UTC()
	token := issue(t, signed, ExternalSend, now)
	request := Request{ProjectID: "p", TaskID: "t", InstanceID: "i", Capability: ExternalSend,
		Tool: "send", Sink: "external_send", IntentHash: "intent"}
	if err := Authorize(token, request, now); err != nil {
		t.Fatalf("a valid request was refused: %v", err)
	}
	cases := map[string]func(*Request){
		"another capability": func(r *Request) { r.Capability = ShellExec },
		"another instance":   func(r *Request) { r.InstanceID = "other" },
		"another target":     func(r *Request) { r.Tool = "delete" },
		"another sink":       func(r *Request) { r.Sink = "shell_exec" },
		"another intent":     func(r *Request) { r.IntentHash = "other" },
	}
	for name, mutate := range cases {
		candidate := request
		mutate(&candidate)
		if err := Authorize(token, candidate, now); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
	request.Uses = 2
	if err := Authorize(token, request, now); err != ErrExhausted {
		t.Fatalf("a spent token was accepted: %v", err)
	}
	if err := Authorize(token, request, now.Add(2*time.Hour)); err != ErrExpired {
		t.Fatalf("an expired token was accepted: %v", err)
	}
}

func TestAttenuateOnlyNarrows(t *testing.T) {
	signed, _ := issuer(t)
	now := time.Now().UTC()
	parent := issue(t, signed, ExternalSend, now)
	parent.ApprovalID = "ap_1"
	child := parent
	child.InstanceID = "child"
	child.ExpiresAt = now.Add(30 * time.Minute)
	child.Constraints = ledger.TokenConstraints{Tools: []string{"send"}, Sinks: []string{"external_send"}, MaxUses: 1}
	narrowed, err := Attenuate(parent, child)
	if err != nil {
		t.Fatal(err)
	}
	if narrowed.Constraints.MaxUses != 1 || narrowed.ParentToken != parent.ID {
		t.Fatalf("narrowed = %+v", narrowed)
	}
	wide := child
	wide.ExpiresAt = now.Add(2 * time.Hour)
	if _, err := Attenuate(parent, wide); err != ErrEscalation {
		t.Fatalf("a longer expiry was accepted: %v", err)
	}
	wide = child
	wide.Capability = ShellExec
	if _, err := Attenuate(parent, wide); err != ErrEscalation {
		t.Fatalf("a different capability was accepted: %v", err)
	}
	wide = child
	wide.Constraints.Tools = []string{"send", "delete"}
	if _, err := Attenuate(parent, wide); err != ErrEscalation {
		t.Fatalf("a wider tool set was accepted: %v", err)
	}
	wide = child
	wide.ProjectID = "other"
	if _, err := Attenuate(parent, wide); err != ErrEscalation {
		t.Fatalf("a token from another project was accepted: %v", err)
	}
	wide = child
	wide.Constraints.MaxUses = 0
	if _, err := Attenuate(parent, wide); err != ErrEscalation {
		t.Fatalf("an unlimited child of a bounded parent was accepted: %v", err)
	}
	wide = child
	wide.Constraints.MaxUses = 3
	if _, err := Attenuate(parent, wide); err != ErrEscalation {
		t.Fatalf("a child with more uses than its parent was accepted: %v", err)
	}
	wide = child
	wide.Constraints.Tools = nil
	if _, err := Attenuate(parent, wide); err != ErrEscalation {
		t.Fatalf("a child that dropped its tool constraint was accepted: %v", err)
	}
	wide = child
	wide.ExpiresAt = time.Time{}
	if _, err := Attenuate(parent, wide); err != ErrEscalation {
		t.Fatalf("a child that never expires was accepted: %v", err)
	}
	wide = child
	wide.ApprovalID = ""
	if _, err := Attenuate(parent, wide); err != ErrEscalation {
		t.Fatalf("a child that dropped its approval binding was accepted: %v", err)
	}
	wide = child
	wide.ApprovalID = "ap_other"
	if _, err := Attenuate(parent, wide); err != ErrEscalation {
		t.Fatalf("a child that replaced its approval binding was accepted: %v", err)
	}
}

func TestAuthorizeBindsSensitiveTokensToAnIntent(t *testing.T) {
	signed, _ := issuer(t)
	now := time.Now().UTC()
	token := issue(t, signed, ExternalSend, now)
	request := Request{ProjectID: "p", TaskID: "t", InstanceID: "i", Capability: ExternalSend,
		Tool: "send", Sink: "external_send", IntentHash: "intent"}
	empty := token
	empty.IntentHash = ""
	if err := Authorize(empty, request, now); err != ErrBadIntent {
		t.Fatalf("a sensitive token without an intent was accepted: %v", err)
	}
	if err := Authorize(token, request, now); err != nil {
		t.Fatalf("a bound intentional call was refused: %v", err)
	}
}

func TestIntentHashBindsArguments(t *testing.T) {
	first := IntentHash("tool", `{"to":"a@example.com"}`, "mail")
	second := IntentHash("tool", `{"to":"b@example.com"}`, "mail")
	if first == second || first == "" {
		t.Fatal("the intent hash does not bind the arguments")
	}
	if first != IntentHash("tool", `{"to":"a@example.com"}`, "mail") {
		t.Fatal("the intent hash is not stable")
	}
}

func TestSensitive(t *testing.T) {
	for _, name := range []string{FileWrite, ShellExec, Network, ExternalSend, CredentialAccess, Payment} {
		if !Sensitive(name) {
			t.Fatalf("%s is not sensitive", name)
		}
	}
	if Sensitive(FileRead) {
		t.Fatal("a read capability is marked sensitive")
	}
}

func TestAuthorizeBindsAnyTokenWithAnIntent(t *testing.T) {
	signed, _ := issuer(t)
	now := time.Now().UTC()
	token := issue(t, signed, FileRead, now)
	request := Request{ProjectID: "p", TaskID: "t", InstanceID: "i", Capability: FileRead,
		Tool: "send", Sink: "external_send", IntentHash: "other"}
	if err := Authorize(token, request, now); err != ErrBadIntent {
		t.Fatalf("a non-sensitive token issued for another intent was accepted: %v", err)
	}
}
