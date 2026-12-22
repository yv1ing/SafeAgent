// Package signing owns the process's Ed25519 identity. One key signs every attestation the process
// issues; each call names a domain so a signature made for one purpose can never be replayed as
// another. The key is loaded from disk at startup and is never derived from the encryption key.
package signing

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"
)

const (
	DomainEvent      = "SafeAgent/event"
	DomainCheckpoint = "SafeAgent/checkpoint"
	DomainManifest   = "SafeAgent/manifest"
	DomainCapability = "SafeAgent/capability"
)

type KeySet struct {
	keyID   string
	private ed25519.PrivateKey
	public  ed25519.PublicKey
}

// Load reads a PEM-encoded PKCS#8 private key and its public key. A private key file readable by
// anyone other than its owner is refused: the identity anchors every audit claim, so a shared
// permission is treated as a misconfiguration rather than a warning.
func Load(keyID, privatePath, publicPath string) (*KeySet, error) {
	if strings.TrimSpace(keyID) == "" {
		return nil, errors.New("a key id is required for the signing key")
	}
	if privatePath == "" || publicPath == "" {
		return nil, errors.New("the signing key needs both a private and a public key file")
	}
	info, err := os.Stat(privatePath)
	if err != nil {
		return nil, fmt.Errorf("signing key %s: %w", privatePath, err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("signing key %s must not be group or world readable", privatePath)
	}
	privatePEM, err := os.ReadFile(privatePath)
	if err != nil {
		return nil, err
	}
	privateKey, err := ParsePrivateKey(privatePEM)
	if err != nil {
		return nil, fmt.Errorf("signing key %s: %w", privatePath, err)
	}
	publicPEM, err := os.ReadFile(publicPath)
	if err != nil {
		return nil, err
	}
	publicKey, err := ParsePublicKey(publicPEM)
	if err != nil {
		return nil, fmt.Errorf("signing key %s: %w", publicPath, err)
	}
	if !publicKey.Equal(privateKey.Public()) {
		return nil, errors.New("the signing public key does not match the private key")
	}
	return &KeySet{keyID: keyID, private: privateKey, public: publicKey}, nil
}

func New(keyID string, private ed25519.PrivateKey) *KeySet {
	return &KeySet{keyID: keyID, private: private, public: private.Public().(ed25519.PublicKey)}
}

func ParsePrivateKey(payload []byte) (ed25519.PrivateKey, error) {
	block, _ := pem.Decode(payload)
	if block == nil {
		return nil, errors.New("the private key is not PEM encoded")
	}
	if key, err := decodeRaw(block.Bytes, ed25519.PrivateKeySize); err == nil {
		return ed25519.PrivateKey(key), nil
	}
	parsed, err := parsePKCS8(block.Bytes)
	if err != nil {
		return nil, err
	}
	return parsed, nil
}

func ParsePublicKey(payload []byte) (ed25519.PublicKey, error) {
	block, _ := pem.Decode(payload)
	if block == nil {
		return nil, errors.New("the public key is not PEM encoded")
	}
	if key, err := decodeRaw(block.Bytes, ed25519.PublicKeySize); err == nil {
		return ed25519.PublicKey(key), nil
	}
	parsed, err := parsePKIX(block.Bytes)
	if err != nil {
		return nil, err
	}
	return parsed, nil
}

func decodeRaw(payload []byte, size int) ([]byte, error) {
	if len(payload) == size {
		return payload, nil
	}
	return nil, errors.New("not a raw key")
}

// Sign returns the base64 signature of domain-prefixed bytes. The domain prefix uses a NUL
// separator so no payload can extend a domain name into another one.
func (keys *KeySet) Sign(domain string, payload []byte) string {
	material := append([]byte(domain+"\x00"), payload...)
	return base64.RawURLEncoding.EncodeToString(ed25519.Sign(keys.private, material))
}

func (keys *KeySet) Verify(domain string, payload []byte, signature string) bool {
	raw, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil {
		return false
	}
	material := append([]byte(domain+"\x00"), payload...)
	return ed25519.Verify(keys.public, material, raw)
}

// VerifyWith checks a signature using only the public key, so a verifier can validate a bundle
// without holding the private key.
func VerifyWith(public ed25519.PublicKey, domain string, payload []byte, signature string) bool {
	if len(public) != ed25519.PublicKeySize {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil {
		return false
	}
	return ed25519.Verify(public, append([]byte(domain+"\x00"), payload...), raw)
}

func (keys *KeySet) KeyID() string { return keys.keyID }

func (keys *KeySet) Public() ed25519.PublicKey { return keys.public }

func (keys *KeySet) Private() ed25519.PrivateKey { return keys.private }

// PublicPEM renders the public key for a bundle or the console.
func (keys *KeySet) PublicPEM() []byte {
	der, err := MarshalPKIX(keys.public)
	if err != nil {
		panic(err)
	}
	return pemEncode("PUBLIC KEY", der)
}

func PrivatePEM(key ed25519.PrivateKey) []byte {
	der, err := MarshalPKCS8(key)
	if err != nil {
		panic(err)
	}
	return pemEncode("PRIVATE KEY", der)
}

// Generate returns a new key pair in the PEM files Load expects.
func Generate() (privatePEM, publicPEM []byte, err error) {
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		return nil, nil, err
	}
	return PrivatePEM(private), pemEncode("PUBLIC KEY", mustPKIX(public)), nil
}

func mustPKIX(key ed25519.PublicKey) []byte {
	der, err := MarshalPKIX(key)
	if err != nil {
		panic(err)
	}
	return der
}

func pemEncode(kind string, payload []byte) []byte {
	block := &pem.Block{Type: kind, Bytes: payload}
	return pem.EncodeToMemory(block)
}
