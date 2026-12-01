package codec_test

import (
	"testing"

	"github.com/yv1ing/SafeAgent/internal/llm/codec"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
)

func TestChatLimitFieldFollowsProviderCompatibility(t *testing.T) {
	limit := int64(7)
	request := &model.Request{MaxOutputTokens: &limit}
	modern := map[string]any{}
	if _, err := codec.EncodeParams(request, model.Chat, modern, model.Profile{}); err != nil {
		t.Fatal(err)
	}
	if modern["max_completion_tokens"] != int64(7) || modern["max_tokens"] != nil {
		t.Fatalf("modern chat limit = %+v", modern)
	}
	legacy := map[string]any{}
	if _, err := codec.EncodeParams(request, model.Chat, legacy, model.Profile{Compat: model.Compat{LegacyMaxTokens: true}}); err != nil {
		t.Fatal(err)
	}
	if legacy["max_tokens"] != int64(7) || legacy["max_completion_tokens"] != nil {
		t.Fatalf("legacy chat limit = %+v", legacy)
	}
}
