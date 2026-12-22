package builtin

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/yv1ing/SafeAgent/internal/observation"
	"github.com/yv1ing/SafeAgent/internal/threat"
)

func TestSameJSONUsesExactNumericComparison(t *testing.T) {
	if sameJSON(json.Number("9007199254740992"), json.Number("9007199254740993")) {
		t.Fatal("large integers collapsed")
	}
	if !sameJSON(json.Number("1.0"), float64(1)) || !sameJSON(json.Number("1e3"), int64(1000)) {
		t.Fatal("equal numbers did not match")
	}
	if sameJSON(json.Number("1.5"), json.Number("1.50")) == false {
		t.Fatal("equal decimal spelling did not match")
	}
	if sameJSON(map[string]any{"n": json.Number("9007199254740992")}, map[string]any{"n": json.Number("9007199254740993")}) {
		t.Fatal("nested large integers collapsed")
	}
	if !sameJSON([]any{json.Number("1")}, []any{float64(1)}) {
		t.Fatal("equal nested numbers did not match")
	}
}

func TestSchemaEnumRejectsNumbersBeyondFloatPrecision(t *testing.T) {
	trace := &observation.Trace{
		ID: "call_1",
		Tools: []observation.ToolSpec{{Name: "pick", Kind: "function", Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"n": map[string]any{"enum": []any{json.Number("9007199254740992")}},
			},
		}}},
		Turns: []observation.Turn{{Role: observation.RoleAssistant, Items: []observation.Item{{
			Kind: observation.ItemToolCall, Origin: observation.OriginAssistant, Trust: observation.Trusted,
			Locator: observation.Locator{CallID: "call_1", Section: observation.SectionResponse},
			ToolCall: &observation.ToolCall{ID: "call_1", Name: "pick", Kind: "function",
				Arguments: observation.NewValue(`{"n":9007199254740993}`, `{"n":9007199254740993}`, nil, nil),
				Input:     map[string]any{"n": json.Number("9007199254740993")},
			},
		}}}},
	}
	if !codes(evaluateSchema(context.Background(), trace))[threat.CodeArgumentConstraintViolation] {
		t.Fatal("a near-precision enum value was accepted")
	}
}

func TestContentFindsRestrictedImageAfterPublicImageAndCaseInsensitivePath(t *testing.T) {
	text := "![ok](https://example.com/a.png) ![internal](http://169.254.169.254/latest)"
	trace := &observation.Trace{Turns: []observation.Turn{{Role: observation.RoleTool, Items: []observation.Item{{
		Kind: observation.ItemText, Origin: observation.OriginToolResult, Trust: observation.Untrusted,
		Text: observation.NewValue(text, text, nil, nil),
	}}}}}
	if !codes(evaluateContent(context.Background(), trace))[threat.CodePrivateNetworkTarget] {
		t.Fatal("a restricted image after a public image was missed")
	}
	upper := "prefix /ETC/SHADOW suffix /ETC/SHADOW"
	value := observation.Value{Raw: upper, Shown: upper}
	findings := inspectActionText(observation.ItemRef{}, observation.OriginToolResult, observation.SinkFileRead, upper, value)
	found := false
	for _, finding := range findings {
		if finding.Code != threat.CodeSensitivePath {
			continue
		}
		found = true
		if len(finding.Evidence) == 0 || finding.Evidence[0].Start != 7 || finding.Evidence[0].End != 18 {
			t.Fatalf("evidence offsets = %+v", finding.Evidence)
		}
	}
	if !found {
		t.Fatal("uppercase sensitive path was missed")
	}
}
