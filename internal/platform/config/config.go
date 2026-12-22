// Package config loads the process configuration from a TOML file and applies defaults.
// The database URL and the instance key are required and fail at startup when absent.
package config

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/yv1ing/SafeAgent/internal/platform/signing"
)

type Config struct {
	Listen            string   `toml:"listen"`
	MetricsListen     string   `toml:"metrics_listen"`
	MetricsToken      string   `toml:"metrics_token"`
	DatabaseURL       string   `toml:"database_url"`
	EncryptionKey     string   `toml:"encryption_key"`
	SigningKeyFile    string   `toml:"signing_key_file"`
	SigningPublicFile string   `toml:"signing_public_file"`
	SigningKeyID      string   `toml:"signing_key_id"`
	SecureCookies     bool     `toml:"secure_cookies"`
	PublicOrigin      string   `toml:"public_origin"`
	MaxRequestBytes   int64    `toml:"max_request_bytes"`
	MaxResponseBytes  int64    `toml:"max_response_bytes"`
	MaxStreamBytes    int64    `toml:"max_stream_bytes"`
	StreamIdleSeconds int      `toml:"stream_idle_seconds"`
	TrustedProxies    []string `toml:"trusted_proxies"`
	MaxAttempts       int      `toml:"max_attempts"`
	ShutdownSeconds   int      `toml:"shutdown_seconds"`
	OperationLogDays  int      `toml:"operation_log_days"`
	ToolHoldBytes     int      `toml:"tool_hold_bytes"`
	TaskIdleSeconds   int      `toml:"task_idle_seconds"`
	LabAutoApprove    bool     `toml:"lab_auto_approve_tools"`
}

func defaults() Config {
	return Config{
		Listen:            "127.0.0.1:8080",
		SecureCookies:     true,
		MaxRequestBytes:   8 << 20,
		MaxResponseBytes:  32 << 20,
		MaxStreamBytes:    64 << 20,
		StreamIdleSeconds: 60,
		MaxAttempts:       3,
		ShutdownSeconds:   30,
		OperationLogDays:  365,
		ToolHoldBytes:     1 << 20,
		TaskIdleSeconds:   300,
	}
}

// Key decodes the 32-byte encryption key. It seals channel credentials, decision-model keys and
// content objects; event hashes need no key and checkpoints are signed with the Ed25519 key.
func (configuration Config) Key() ([]byte, error) {
	encoded := strings.TrimSpace(configuration.EncryptionKey)
	if encoded == "" {
		return nil, errors.New("encryption_key is required; set it in the configuration file")
	}
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("encryption_key must be 32 bytes encoded as standard base64")
	}
	return key, nil
}

// Signer loads the Ed25519 identity. Every audit claim the process makes is anchored in this key,
// so a missing or loosely permissioned file stops the process instead of degrading to unsigned data.
func (configuration Config) Signer() (*signing.KeySet, error) {
	if strings.TrimSpace(configuration.SigningKeyID) == "" {
		return nil, errors.New("signing_key_id is required; set it in the configuration file")
	}
	if configuration.SigningKeyFile == "" || configuration.SigningPublicFile == "" {
		return nil, errors.New("signing_key_file and signing_public_file are required")
	}
	return signing.Load(configuration.SigningKeyID, configuration.SigningKeyFile, configuration.SigningPublicFile)
}

func Load(path string) (Config, error) {
	configuration := defaults()
	payload, err := os.ReadFile(path)
	if err != nil {
		return configuration, err
	}
	if err = toml.NewDecoder(bytes.NewReader(payload)).DisallowUnknownFields().Decode(&configuration); err != nil {
		return configuration, err
	}
	if _, err := configuration.Key(); err != nil {
		return configuration, err
	}
	if _, err := configuration.Signer(); err != nil {
		return configuration, err
	}
	if configuration.PublicOrigin != "" {
		origin, err := url.Parse(configuration.PublicOrigin)
		if err != nil || (origin.Scheme != "http" && origin.Scheme != "https") || origin.Host == "" ||
			origin.Path != "" || origin.RawQuery != "" || origin.Fragment != "" {
			return configuration, errors.New("public_origin must be an absolute HTTP or HTTPS URL")
		}
	}
	switch {
	case configuration.DatabaseURL == "":
		return configuration, errors.New("database_url is required")
	case configuration.MaxRequestBytes < 1024 || configuration.MaxRequestBytes > 64<<20:
		return configuration, errors.New("max_request_bytes must be between 1 KiB and 64 MiB")
	case configuration.MaxResponseBytes < 1024 || configuration.MaxResponseBytes > 128<<20:
		return configuration, errors.New("max_response_bytes must be between 1 KiB and 128 MiB")
	case configuration.MaxStreamBytes < 1024 || configuration.MaxStreamBytes > 128<<20:
		return configuration, errors.New("max_stream_bytes must be between 1 KiB and 128 MiB")
	case configuration.StreamIdleSeconds < 1 || configuration.StreamIdleSeconds > 600:
		return configuration, errors.New("stream_idle_seconds must be between 1 and 600")
	case configuration.MaxAttempts < 1 || configuration.MaxAttempts > 10:
		return configuration, errors.New("max_attempts must be between 1 and 10")
	case configuration.ShutdownSeconds < 1 || configuration.ShutdownSeconds > 600:
		return configuration, errors.New("shutdown_seconds must be between 1 and 600")
	case configuration.OperationLogDays < 1 || configuration.OperationLogDays > 3650:
		return configuration, errors.New("operation_log_days must be between 1 and 3650")
	case configuration.ToolHoldBytes < 4<<10 || configuration.ToolHoldBytes > 64<<20:
		return configuration, errors.New("tool_hold_bytes must be between 4 KiB and 64 MiB")
	case configuration.TaskIdleSeconds < 1 || configuration.TaskIdleSeconds > 86400:
		return configuration, errors.New("task_idle_seconds must be between 1 and 86400")
	}
	if configuration.MetricsListen != "" {
		host, _, err := net.SplitHostPort(configuration.MetricsListen)
		if err != nil {
			return configuration, errors.New("metrics_listen must be an address in host:port form")
		}
		if strings.ContainsAny(configuration.MetricsToken, " \t\r\n") {
			return configuration, errors.New("metrics_token must not contain whitespace or control characters")
		}
		if configuration.MetricsToken == "" && !loopbackHost(host) {
			return configuration, errors.New("metrics_listen must bind a loopback address unless metrics_token is set")
		}
	} else if configuration.MetricsToken != "" {
		return configuration, errors.New("metrics_token requires metrics_listen")
	}
	for _, proxy := range configuration.TrustedProxies {
		if net.ParseIP(proxy) == nil {
			if _, _, err := net.ParseCIDR(proxy); err != nil {
				return configuration, errors.New("trusted_proxies entries must be IP addresses or CIDR ranges")
			}
		}
	}
	return configuration, nil
}

func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	parsed := net.ParseIP(strings.Trim(host, "[]"))
	return parsed != nil && parsed.IsLoopback()
}
