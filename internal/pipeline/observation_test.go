package pipeline

import (
	"testing"

	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
)

func TestServerToolContentTrust(t *testing.T) {
	integrity, confidentiality := labelsForItem(model.Item{Kind: model.ItemServerToolResult, Role: model.RoleUser})
	if integrity != ledger.IntegrityUntrusted || confidentiality != ledger.ConfidentialityPrivate {
		t.Fatalf("server result labels=%s/%s", integrity, confidentiality)
	}
	integrity, _ = labelsForItem(model.Item{Kind: model.ItemServerToolCall, Role: model.RoleAssistant})
	if integrity != ledger.IntegrityTrusted {
		t.Fatalf("server call labels=%s", integrity)
	}
}
