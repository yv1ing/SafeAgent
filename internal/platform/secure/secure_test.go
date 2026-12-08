package secure

import (
	"strings"
	"testing"
)

const key = "0123456789abcdef0123456789abcdef"

func TestSealRoundTripAndTamperDetection(t *testing.T) {
	sealed, err := Seal([]byte(key), []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sealed, "secret") {
		t.Fatal("the ciphertext leaks the plaintext")
	}
	opened, err := Open([]byte(key), sealed)
	if err != nil || string(opened) != "secret" {
		t.Fatalf("opened=%q error=%v", opened, err)
	}
	second, err := Seal([]byte(key), []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	if sealed == second {
		t.Fatal("two seals of the same value must use different nonces")
	}
	raw := []byte(sealed)
	raw[len(raw)-1] ^= 1
	if _, err := Open([]byte(key), string(raw)); err == nil {
		t.Fatal("a tampered value opened")
	}
	if _, err := Seal([]byte("short"), []byte("secret")); err == nil {
		t.Fatal("a short key was accepted")
	}
	if _, err := Open([]byte("other-key-0123456789abcdef012345"), sealed); err == nil {
		t.Fatal("a different key opened the value")
	}
	bound, err := SealContext([]byte(key), []byte("secret"), []byte("row-a"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenContext([]byte(key), bound, []byte("row-b")); err == nil {
		t.Fatal("a value opened under another AAD")
	}
	if opened, err := OpenContext([]byte(key), bound, []byte("row-a")); err != nil || string(opened) != "secret" {
		t.Fatalf("bound value opened=%q error=%v", opened, err)
	}
}

func TestPasswordHashing(t *testing.T) {
	hash, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(hash, "correct horse battery") {
		t.Fatal("the password did not verify")
	}
	if VerifyPassword(hash, "wrong horse battery") {
		t.Fatal("a wrong password verified")
	}
	if VerifyPassword("", "anything") {
		t.Fatal("an empty hash verified")
	}
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("a short password was hashed")
	}
	if _, err := HashPassword(strings.Repeat("a", 73)); err == nil {
		t.Fatal("an over-long password was hashed")
	}
}
