package signing

import (
	"crypto/ed25519"
	"crypto/x509"
	"errors"
)

func parsePKCS8(payload []byte) (ed25519.PrivateKey, error) {
	parsed, err := x509.ParsePKCS8PrivateKey(payload)
	if err != nil {
		return nil, err
	}
	key, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("the private key is not Ed25519")
	}
	return key, nil
}

func parsePKIX(payload []byte) (ed25519.PublicKey, error) {
	parsed, err := x509.ParsePKIXPublicKey(payload)
	if err != nil {
		return nil, err
	}
	key, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("the public key is not Ed25519")
	}
	return key, nil
}

// MarshalPKCS8 renders a private key in the PKCS#8 form x509 reads back, which is the format the
// operator-facing `keygen` command writes.
func MarshalPKCS8(key ed25519.PrivateKey) ([]byte, error) {
	return x509.MarshalPKCS8PrivateKey(key)
}

func MarshalPKIX(key ed25519.PublicKey) ([]byte, error) {
	return x509.MarshalPKIXPublicKey(key)
}
