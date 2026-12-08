package ledger_test

import (
	"testing"

	"github.com/yv1ing/SafeAgent/internal/ledger"
)

func TestTaskAuthorityKindsAreASubsetOfTheRegistry(t *testing.T) {
	all := map[ledger.Kind]bool{}
	for _, kind := range ledger.Kinds() {
		if all[kind] {
			t.Fatalf("kind %s is listed twice", kind)
		}
		all[kind] = true
	}
	seen := map[ledger.Kind]bool{}
	for _, kind := range ledger.TaskKinds() {
		if !all[kind] {
			t.Fatalf("task kind %s is missing from the event registry", kind)
		}
		if seen[kind] {
			t.Fatalf("task kind %s is listed twice", kind)
		}
		seen[kind] = true
	}
}
