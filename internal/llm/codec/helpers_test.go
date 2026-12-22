package codec

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yv1ing/SafeAgent/internal/llm/model"
)

func TestNormalizeGeminiSchema(t *testing.T) {
	schema := map[string]any{
		"type": "OBJECT",
		"properties": map[string]any{
			"name": map[string]any{"type": []any{"STRING", "NULL"}, "nullable": true},
			"tags": map[string]any{"type": "array", "items": map[string]any{"type": "STRING"}},
		},
		"anyOf": []any{map[string]any{"type": "STRING"}, map[string]any{"type": "NUMBER"}},
	}
	normalized, err := NormalizeGeminiSchema(schema)
	if err != nil {
		t.Fatal(err)
	}
	if normalized["type"] != "object" {
		t.Fatalf("type = %v", normalized["type"])
	}
	properties := model.Object(normalized["properties"])
	name := model.Object(properties["name"])
	if _, found := name["anyOf"]; !found || name["type"] != nil || name["nullable"] != nil {
		t.Fatalf("nullable child = %+v", name)
	}
	alternatives := model.Array(normalized["anyOf"])
	if model.String(model.Object(alternatives[0])["type"]) != "string" {
		t.Fatalf("alternatives = %+v", alternatives)
	}
	if _, err := NormalizeGeminiSchema(map[string]any{"type": 1}); err == nil {
		t.Fatal("non-string type was accepted")
	}
	if _, err := NormalizeGeminiSchema(map[string]any{"type": []any{1}}); err == nil {
		t.Fatal("non-string type alternative was accepted")
	}
	if _, err := NormalizeGeminiSchema(map[string]any{"properties": "nope"}); err == nil {
		t.Fatal("invalid property map was accepted")
	}
	if _, err := NormalizeGeminiSchema(map[string]any{"anyOf": "nope"}); err == nil {
		t.Fatal("invalid alternatives were accepted")
	}
	if _, err := NormalizeGeminiSchema(map[string]any{"nullable": "yes"}); err == nil {
		t.Fatal("non-boolean nullable was accepted")
	}
	deep := map[string]any{"type": "object"}
	for index := 0; index < 66; index++ {
		deep = map[string]any{"type": "object", "properties": map[string]any{"next": deep}}
	}
	if _, err := NormalizeGeminiSchema(deep); err == nil {
		t.Fatal("deep schema was accepted")
	}
}

func TestResponseFormatParsingAndEncoding(t *testing.T) {
	for _, input := range []any{nil} {
		if format, err := ParseResponseFormat(input); format != nil || err != nil {
			t.Fatalf("nil format = %+v %v", format, err)
		}
	}
	if _, err := ParseResponseFormat("text"); err == nil {
		t.Fatal("non-object format was accepted")
	}
	format, err := ParseResponseFormat(map[string]any{
		"type": "json_schema", "json_schema": map[string]any{
			"name": "answer", "description": "desc", "strict": true, "schema": map[string]any{"type": "object"},
		},
	})
	if err != nil || format.Kind != "json_schema" || format.Name != "answer" || format.Strict == nil || !*format.Strict {
		t.Fatalf("format = %+v err=%v", format, err)
	}
	if _, err := ParseResponseFormat(map[string]any{"type": "json_schema"}); err == nil {
		t.Fatal("schema-less json_schema was accepted")
	}
	if _, err := ParseResponseFormat(map[string]any{"type": "xml"}); err == nil {
		t.Fatal("unknown format was accepted")
	}
	if format, err := ParseResponseFormat(map[string]any{"type": "json_object"}); err != nil || format.Kind != "json_object" {
		t.Fatalf("json_object = %+v %v", format, err)
	}

	for _, target := range []model.Format{model.Chat, model.Responses, model.Messages, model.Gemini} {
		root := map[string]any{}
		losses := encodeResponseFormat(format, target, root)
		if target == model.Messages || target == model.Gemini {
			if len(losses) == 0 {
				t.Fatalf("%s must report dropped schema metadata", target)
			}
		}
		if target == model.Chat {
			entry := model.Object(model.Object(root["response_format"])["json_schema"])
			if entry["schema"] == nil {
				t.Fatalf("%s encoded = %+v", target, root)
			}
		}
		if target == model.Responses {
			entry := model.Object(model.Object(root["text"])["format"])
			if entry["type"] != "json_schema" || entry["schema"] == nil {
				t.Fatalf("%s encoded = %+v", target, root)
			}
		}
	}
	if losses := encodeResponseFormat(&model.ResponseFormat{Kind: "json_object"}, model.Messages, map[string]any{}); len(losses) == 0 {
		t.Fatal("Messages json_object must report a loss")
	}
}

func TestToolChoiceParsingAndRestriction(t *testing.T) {
	cases := []struct {
		kind model.Format
		raw  any
		mode string
	}{
		{model.Chat, "auto", "auto"},
		{model.Chat, "required", "required"},
		{model.Gemini, map[string]any{"mode": "ANY"}, "required"},
		{model.Gemini, map[string]any{"mode": "NONE"}, "none"},
		{model.Gemini, map[string]any{"mode": "VALIDATED", "allowedFunctionNames": []any{"read", "write"}}, "allowed"},
		{model.Chat, map[string]any{"type": "function", "function": map[string]any{"name": "read"}}, "tool"},
		{model.Responses, map[string]any{"type": "custom", "custom": map[string]any{"name": "apply"}}, "tool"},
		{model.Messages, map[string]any{"type": "allowed_tools", "allowed_tools": map[string]any{"mode": "required", "tools": []any{map[string]any{"name": "read"}}}}, "allowed"},
	}
	for _, test := range cases {
		choice, err := ParseToolChoice(test.kind, test.raw)
		if err != nil || choice.Mode != test.mode {
			t.Fatalf("%s %+v => %+v err=%v", test.kind, test.raw, choice, err)
		}
	}
	for _, invalid := range []any{
		map[string]any{"type": "function"},
		map[string]any{"type": "allowed_tools", "allowed_tools": map[string]any{"mode": "weird", "tools": []any{map[string]any{"name": "read"}}}},
		map[string]any{"type": "allowed_tools", "allowed_tools": map[string]any{"tools": []any{}}},
		map[string]any{"type": "allowed_tools", "allowed_tools": map[string]any{"tools": []any{map[string]any{"type": "function"}}}},
		map[string]any{"type": "unknown"},
		"unknown",
		1,
	} {
		if _, err := ParseToolChoice(model.Chat, invalid); err == nil {
			t.Fatalf("invalid choice was accepted: %+v", invalid)
		}
	}
	if _, err := ParseToolChoice(model.Gemini, map[string]any{"mode": "NONE", "allowedFunctionNames": []any{"read"}}); err == nil {
		t.Fatal("Gemini NONE with named tools was accepted")
	}
	if _, err := ParseToolChoice(model.Gemini, map[string]any{"mode": "ANY", "allowedFunctionNames": []any{1}}); err == nil {
		t.Fatal("non-string Gemini tool name was accepted")
	}
	tools := []model.Tool{{Name: "read"}, {Name: "write"}}
	restricted := RestrictTools(tools, &model.ToolChoice{Mode: "allowed", Names: []string{"read"}})
	if len(restricted) != 1 || restricted[0].Name != "read" {
		t.Fatalf("restricted tools = %+v", restricted)
	}
	if len(RestrictTools(tools, nil)) != 2 {
		t.Fatal("nil choice must leave tools unchanged")
	}
}

func TestMediaEncodingAndValidation(t *testing.T) {
	media := &model.Media{Kind: "image", FileID: "file_1"}
	for _, target := range []model.Format{model.Responses, model.Messages} {
		encoded, err := EncodeMedia(media, target)
		if err != nil || encoded == nil {
			t.Fatalf("%s file media = %+v err=%v", target, encoded, err)
		}
	}
	if _, err := EncodeMedia(media, model.Chat); err == nil {
		t.Fatal("Chat image file id was accepted")
	}
	document := &model.Media{Kind: "document", FileID: "file_2"}
	if _, err := EncodeMedia(document, model.Chat); err != nil {
		t.Fatal(err)
	}
	audio := &model.Media{Kind: "audio", MIMEType: "audio/wav", Data: "UklGRg=="}
	if encoded, err := EncodeMedia(audio, model.Chat); err != nil || model.Object(encoded["input_audio"])["format"] != "wav" {
		t.Fatalf("chat audio = %+v err=%v", encoded, err)
	}
	if _, err := EncodeMedia(&model.Media{Kind: "audio", MIMEType: "audio/ogg", Data: "YQ=="}, model.Chat); err == nil {
		t.Fatal("unsupported Chat audio was accepted")
	}
	if _, err := EncodeMedia(&model.Media{Kind: "video", URL: "https://example.com/v.mp4", MIMEType: "video/mp4"}, model.Chat); err == nil {
		t.Fatal("video on Chat was accepted")
	}
	if _, err := EncodeMedia(&model.Media{Kind: "image", Data: "YQ=="}, model.Gemini); err == nil {
		t.Fatal("Gemini media without MIME was accepted")
	}
	decoded, err := decodeMedia(map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,YQ==", "detail": "high"}})
	if err != nil || decoded.MIMEType != "image/png" || decoded.Data != "YQ==" || decoded.Detail != "high" {
		t.Fatalf("decoded data URL = %+v err=%v", decoded, err)
	}
	if _, err := decodeMedia(map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png,raw"}}); err == nil {
		t.Fatal("non-base64 data URL was accepted")
	}
	if _, err := decodeMedia(map[string]any{"type": "file", "file": map[string]any{"file_id": "f"}}); err != nil {
		t.Fatal(err)
	}
	gemini, err := DecodeGeminiMedia(map[string]any{"fileData": map[string]any{"fileUri": "https://example.com/a.pdf", "mimeType": "application/pdf"}})
	if err != nil || gemini.Kind != "document" || gemini.URL == "" {
		t.Fatalf("gemini media = %+v err=%v", gemini, err)
	}
}

func TestRawHelpersAndCacheControl(t *testing.T) {
	cache := DecodeCacheControl(map[string]any{"type": "ephemeral", "ttl": "1h"})
	if cache == nil || cache.Type != "ephemeral" || EncodeCacheControl(cache)["ttl"] != "1h" {
		t.Fatalf("cache control = %+v", cache)
	}
	if DecodeCacheControl(nil) != nil {
		t.Fatal("nil cache control must be nil")
	}
	if value := DecodeCacheControl(map[string]any{}); value == nil || value.Type != "ephemeral" {
		t.Fatalf("default cache control = %+v", value)
	}
	raw := &model.Raw{Format: model.Chat, Fields: map[string]json.RawMessage{"native": json.RawMessage(`{"id":"1","nested":{"a":1}}`)}}
	copied := RawObjectCopy(raw, model.Chat)
	if model.String(copied["id"]) != "1" {
		t.Fatalf("copied raw = %+v", copied)
	}
	copied["id"] = "changed"
	model.Object(copied["nested"])["a"] = 2
	original := RawObject(raw, model.Chat)
	value, _ := model.Integer(model.Object(original["nested"])["a"])
	if model.String(original["id"]) != "1" || value != 1 {
		t.Fatalf("raw object mutation leaked: %+v", original)
	}
	if len(RawObjectCopy(nil, model.Chat)) != 0 {
		t.Fatal("nil raw must copy to an empty object")
	}
	losses := PrefixLosses([]model.Loss{{Path: "a"}, {Path: ""}}, "root")
	if losses[0].Path != "root.a" || losses[1].Path != "root" {
		t.Fatalf("prefixed losses = %+v", losses)
	}
	if FirstNonEmpty("", "a", "b") != "a" || !ValidJSON(`{"a":1}`) || ValidJSON("no") {
		t.Fatal("string helpers disagreed")
	}
}

func TestReasoningEncodingForGeminiAndMessages(t *testing.T) {
	root := map[string]any{"max_tokens": int64(512)}
	losses, err := encodeReasoningConfig(&model.ReasoningConfig{Effort: "low"}, model.Gemini, "gemini-2.5-pro", root, model.Compat{})
	if err != nil || len(losses) == 0 {
		t.Fatalf("Gemini mapped effort losses = %+v err=%v", losses, err)
	}
	config := model.Object(model.Object(root["generationConfig"])["thinkingConfig"])
	if config["thinkingBudget"] != int64(1024) {
		t.Fatalf("Gemini thinking = %+v", config)
	}
	levelRoot := map[string]any{}
	include := true
	if _, err := encodeReasoningConfig(&model.ReasoningConfig{Effort: "high", IncludeThoughts: &include}, model.Gemini, "gemini-3-pro", levelRoot, model.Compat{}); err != nil {
		t.Fatal(err)
	}
	level := model.Object(model.Object(levelRoot["generationConfig"])["thinkingConfig"])
	if level["thinkingLevel"] != "high" || level["includeThoughts"] != true {
		t.Fatalf("Gemini 3 thinking = %+v", level)
	}
	messageRoot := map[string]any{"max_tokens": int64(512)}
	losses = encodeMessagesThinking(&model.ReasoningConfig{BudgetTokens: int64Pointer(2048), Display: "summarized", BetweenTools: true}, "", int64Pointer(2048), messageRoot)
	if len(losses) == 0 || model.Object(messageRoot["thinking"])["budget_tokens"] != int64(2048) || model.Object(messageRoot["thinking"])["display"] != "summarized" {
		t.Fatalf("Messages thinking = %+v losses=%+v", messageRoot, losses)
	}
	if limit, _ := model.Integer(messageRoot["max_tokens"]); limit <= 2048 {
		t.Fatalf("max_tokens was not raised: %v", messageRoot["max_tokens"])
	}
	unknown := map[string]any{}
	if losses, err := encodeReasoningConfig(&model.ReasoningConfig{Effort: "high"}, model.Gemini, "unknown-model", unknown, model.Compat{}); err != nil || len(losses) == 0 {
		t.Fatalf("unknown model effort = %+v %v", losses, err)
	}
	if _, err := encodeReasoningConfig(&model.ReasoningConfig{Effort: "impossible"}, model.Chat, "m", map[string]any{}, model.Compat{}); err == nil {
		t.Fatal("unknown effort was accepted")
	}
}

func TestCitationsEncodeAndDecodeAcrossFormats(t *testing.T) {
	start, end := int64(1), int64(4)
	citation := model.Citation{Kind: "url_citation", URL: "https://example.com", Title: "doc", CitedText: "text", Start: &start, End: &end}
	for _, target := range []model.Format{model.Messages, model.Responses, model.Gemini, model.Chat} {
		encoded, losses := EncodeCitation(citation, target)
		if encoded == nil || len(losses) != 0 {
			t.Fatalf("%s citation = %+v losses=%+v", target, encoded, losses)
		}
	}
	if _, losses := EncodeCitation(model.Citation{Kind: "char_location"}, model.Chat); len(losses) == 0 {
		t.Fatal("a range-only citation must be dropped for Chat")
	}
	messages := DecodeCitation(model.Messages, map[string]any{
		"type": "char_location", "cited_text": "text", "start_char_index": float64(1), "end_char_index": float64(4),
	})
	if messages.Start == nil || *messages.Start != 1 || messages.Kind != "char_location" {
		t.Fatalf("messages citation = %+v", messages)
	}
	responses := DecodeCitation(model.Responses, map[string]any{
		"type": "url_citation", "url": "https://example.com", "title": "doc", "start_index": float64(2), "end_index": float64(5),
	})
	if responses.URL != "https://example.com" || responses.Start == nil || *responses.Start != 2 {
		t.Fatalf("responses citation = %+v", responses)
	}
	if !strings.Contains(string(responses.Raw.Fields["native"]), "url_citation") {
		t.Fatalf("raw citation = %s", responses.Raw.Fields["native"])
	}
}

func int64Pointer(value int64) *int64 { return &value }
