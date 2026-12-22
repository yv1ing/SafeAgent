package config_test

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yv1ing/SafeAgent/internal/platform/config"
	"github.com/yv1ing/SafeAgent/internal/platform/signing"
)

// fixture writes an encryption key and a signing key pair and returns the configuration body that
// references them.
func fixture(t *testing.T) string {
	t.Helper()
	private, public, err := signing.Generate()
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	privatePath := filepath.Join(directory, "signing.pem")
	publicPath := filepath.Join(directory, "signing.pub")
	write(t, privatePath, private, 0o600)
	write(t, publicPath, public, 0o644)
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 32)))
	return "database_url = \"postgres://localhost/test\"\n" +
		"encryption_key = \"" + key + "\"\n" +
		"signing_key_file = \"" + privatePath + "\"\n" +
		"signing_public_file = \"" + publicPath + "\"\n" +
		"signing_key_id = \"test\"\n"
}

func write(t *testing.T, path string, payload []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, payload, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	write(t, path, []byte(body), 0o600)
	return path
}

func TestEncryptionKeyIsRequiredAndDecoded(t *testing.T) {
	configuration, err := config.Load(writeConfig(t, fixture(t)))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := configuration.Key()
	if err != nil {
		t.Fatal(err)
	}
	if string(decoded) != strings.Repeat("a", 32) {
		t.Fatalf("decoded key = %q", decoded)
	}
	signer, err := configuration.Signer()
	if err != nil {
		t.Fatal(err)
	}
	if signer.KeyID() != "test" || signer.Sign(signing.DomainEvent, []byte("x")) == "" {
		t.Fatal("the signer was not loaded")
	}
}

func TestKeysRejectMissingAndInvalidValues(t *testing.T) {
	valid := fixture(t)
	cases := map[string]string{
		"no encryption key":   "database_url = \"postgres://localhost/test\"\n",
		"invalid encryption":  strings.Replace(valid, "encryption_key = \"", "encryption_key = \"not-base64-", 1),
		"short encryption":    strings.Replace(valid, base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 32))), base64.StdEncoding.EncodeToString([]byte("short")), 1),
		"no signing key file": strings.Replace(valid, "signing_key_file", "unused_key_file", 1),
		"no signing public":   strings.Replace(valid, "signing_public_file", "unused_public_file", 1),
		"no signing key id":   strings.Replace(valid, "signing_key_id = \"test\"", "", 1),
		"missing key file":    strings.Replace(valid, "signing_key_file = \"", "signing_key_file = \"/nonexistent/", 1),
	}
	for name, body := range cases {
		if _, err := config.Load(writeConfig(t, body)); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
}

func TestSigningKeyMustNotBeGroupReadable(t *testing.T) {
	configuration, err := config.Load(writeConfig(t, fixture(t)))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(configuration.SigningKeyFile, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := configuration.Signer(); err == nil {
		t.Fatal("a world-readable signing key was loaded")
	}
}

func TestKeysAreNotReadFromTheEnvironment(t *testing.T) {
	t.Setenv("SAFEAGENT_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 32))))
	if _, err := config.Load(writeConfig(t, "database_url = \"postgres://localhost/test\"\n")); err == nil {
		t.Fatal("an environment variable must not satisfy the encryption key")
	}
}

func TestMetricsListenMustBeAnAddress(t *testing.T) {
	body := fixture(t) + "metrics_listen = \"not-an-address\"\n"
	if _, err := config.Load(writeConfig(t, body)); err == nil {
		t.Fatal("an invalid metrics address was accepted")
	}
}

func TestMetricsRemoteRequiresToken(t *testing.T) {
	if _, err := config.Load(writeConfig(t, fixture(t)+"metrics_listen = \"0.0.0.0:9090\"\n")); err == nil {
		t.Fatal("a remote metrics listener without a token was accepted")
	}
	configuration, err := config.Load(writeConfig(t, fixture(t)+"metrics_listen = \"0.0.0.0:9090\"\nmetrics_token = \"secret\"\n"))
	if err != nil || configuration.MetricsToken != "secret" {
		t.Fatalf("remote metrics listener with token: %+v %v", configuration, err)
	}
}
