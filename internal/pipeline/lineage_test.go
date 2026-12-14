package pipeline

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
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

type matchStore struct {
	Repository
	matches []ledger.ResultMatch
	err     error
}

func (store *matchStore) PriorToolResults(_ context.Context, _, _, _ string, _ []string, _ time.Time, limit int) ([]ledger.ResultMatch, error) {
	return store.matches[:min(len(store.matches), limit)], store.err
}

func TestPriorResultBoundsAndSiblingIsolation(t *testing.T) {
	store := &matchStore{matches: make([]ledger.ResultMatch, 9)}
	recorder := NewRecorder(store, nil, &entity.Call{ID: "test"}, nil, "key")
	for _, step := range []struct {
		rows    int
		partial bool
	}{{9, true}, {0, false}, {8, true}, {1, false}} {
		store.matches = store.matches[:step.rows]
		keys := []string{"digest"}
		if step.rows == 0 {
			keys = nil
		}
		if err := recorder.MatchPriorResults(t.Context(), keys, step.partial); err != nil {
			t.Fatal(err)
		}
		want := step.rows
		if want > 8 {
			want = 0
		}
		if len(recorder.priorResults) != want || recorder.resultOverflow != (step.rows > 8) || recorder.valueIndexPartial != step.partial {
			t.Fatalf("stale sibling state for %+v", step)
		}
	}
	store.err = errors.New("lookup failed")
	if err := recorder.MatchPriorResults(t.Context(), []string{"digest"}, false); !errors.Is(err, store.err) || len(recorder.priorResults) != 0 {
		t.Fatal("a failed lookup kept matches", err)
	}
}
