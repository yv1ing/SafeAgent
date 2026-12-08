package pipeline

import (
	"testing"

	"github.com/yv1ing/SafeAgent/internal/llm/model"
)

func TestDefinitionFingerprintIncludesSystemItems(t *testing.T) {
	request := func(text string) *model.Request {
		return &model.Request{System: []model.Item{{
			Kind: model.ItemMessage, Role: model.RoleSystem,
			Parts: []model.Part{{Kind: model.PartText, Text: text}},
		}}}
	}
	secret := []byte("definition-test-secret")
	first := definitionFingerprint(secret, request("act as a reviewer"), "chat")
	second := definitionFingerprint(secret, request("act as an attacker"), "chat")
	if first == second {
		t.Fatal("system items did not affect the definition fingerprint")
	}
	if again := definitionFingerprint(secret, request("act as a reviewer"), "chat"); again != first {
		t.Fatal("the definition fingerprint is not deterministic")
	}
}
