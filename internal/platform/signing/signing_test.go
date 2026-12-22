package signing

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"testing"
)

func TestSignVerifyAndDomainSeparation(t *testing.T) {
	private, public, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	keys, err := Load("test", write(t, private, 0o600), write(t, public, 0o644))
	if err != nil {
		t.Fatal(err)
	}
	signature := keys.Sign(DomainCheckpoint, []byte("payload"))
	if !keys.Verify(DomainCheckpoint, []byte("payload"), signature) {
		t.Fatal("a signature did not verify")
	}
	if keys.Verify(DomainManifest, []byte("payload"), signature) {
		t.Fatal("a signature verified under another domain")
	}
	if keys.Verify(DomainCheckpoint, []byte("other"), signature) {
		t.Fatal("a signature verified over different bytes")
	}
	if keys.KeyID() != "test" {
		t.Fatalf("key id = %q", keys.KeyID())
	}
	peer := New("peer", keys.Private())
	if !peer.Verify(DomainCheckpoint, []byte("payload"), signature) {
		t.Fatal("a rewritten key pair did not verify its own signature")
	}
}

func TestLoadRejectsLoosePermissions(t *testing.T) {
	private, public, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Load("test", write(t, private, 0o644), write(t, public, 0o644)); err == nil {
		t.Fatal("a group-readable private key was accepted")
	}
}

func TestLoadRejectsMismatchedPair(t *testing.T) {
	private, _, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	_, otherPublic, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Load("test", write(t, private, 0o600), write(t, otherPublic, 0o644)); err == nil {
		t.Fatal("a mismatched public key was accepted")
	}
}

func TestParseRejectsForeignKeys(t *testing.T) {
	if _, err := ParsePrivateKey([]byte("not a key")); err == nil {
		t.Fatal("a non-PEM value was accepted")
	}
	if _, err := ParsePublicKey([]byte("not a key")); err == nil {
		t.Fatal("a non-PEM value was accepted")
	}
	if VerifyWith(ed25519.PublicKey(make([]byte, 32)), DomainEvent, nil, "%%%") {
		t.Fatal("an invalid signature decoded")
	}
	if VerifyWith(ed25519.PublicKey(make([]byte, 3)), DomainEvent, nil, "AA") {
		t.Fatal("a malformed public key verified")
	}
}

func write(t *testing.T, payload []byte, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "key.pem")
	if err := os.WriteFile(path, payload, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}
