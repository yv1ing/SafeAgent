package pipeline

import (
	"net/http"
	"testing"
)

func TestClientFamilyRecognizesAgentUserAgents(t *testing.T) {
	cases := []struct {
		name      string
		userAgent string
		family    string
	}{
		{"claude", "claude-cli/2.1.341", "claude-code"},
		{"codex", "codex_cli_rs/0.175.0", "codex"},
		{"gemini-sdk", "google-genai-sdk/1.82.0 gl-go/go1.28", "gemini-cli"},
		{"gemini-cli", "GeminiCLI/0.1", "gemini-cli"},
		{"pi", "pi-cli/1.9.0", "pi"},
		{"plain", "curl/8.5", "http"},
	}
	for _, testCase := range cases {
		header := http.Header{}
		header.Set("User-Agent", testCase.userAgent)
		if got := clientFamily(header); got != testCase.family {
			t.Fatalf("%s: want %s, got %s", testCase.name, testCase.family, got)
		}
	}
}
