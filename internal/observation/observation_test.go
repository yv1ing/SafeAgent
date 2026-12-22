package observation

import "testing"

func TestValueGetDoesNotFallBackToRawWhenRedactedIsEmpty(t *testing.T) {
	if got := NewValue("raw", "", nil, nil).Shown; got != "raw" {
		t.Fatalf("constructor fallback = %q", got)
	}
	value := Value{Raw: "raw", Shown: ""}
	if value.Get(ViewRedacted) != "" || value.Get(ViewRaw) != "raw" {
		t.Fatalf("redacted=%q raw=%q", value.Get(ViewRedacted), value.Get(ViewRaw))
	}
	if value.Get(View("unknown")) != "raw" {
		t.Fatal("unknown view must use raw")
	}
}

func TestSinkEffectsAndPublicBoundary(t *testing.T) {
	for _, sink := range []Sink{SinkExternalSend, SinkShellExec, SinkFileWrite, SinkCredentialAccess, SinkPayment} {
		if !sink.HasSideEffect() {
			t.Fatalf("%s has no side effect", sink)
		}
	}
	for _, sink := range []Sink{SinkNone, SinkFileRead, SinkUnknown} {
		if sink.HasSideEffect() {
			t.Fatalf("%s is not side effecting", sink)
		}
	}
	if !SinkExternalSend.Public() || !SinkPayment.Public() || SinkFileWrite.Public() || SinkShellExec.Public() {
		t.Fatal("public sink classification is wrong")
	}
}

func TestTraceItemsStepsAndTextFlattenNestedResults(t *testing.T) {
	trace := &Trace{Turns: []Turn{
		{Role: RoleAssistant, Items: []Item{
			{Kind: ItemToolCall, ToolCall: &ToolCall{ID: "call_1", Name: "read", Sink: SinkFileRead}},
			{Kind: ItemToolResult, ToolResult: &ToolResult{CallID: "call_1", Content: []Item{
				{Kind: ItemText, Text: NewValue("hello", "", nil, nil)},
				{Kind: ItemText, Text: NewValue("world", "", nil, nil)},
			}}},
		}},
		{Role: RoleTool, Items: []Item{{Kind: ItemToolResult, ToolResult: &ToolResult{CallID: "orphan", Content: []Item{{Kind: ItemText, Text: NewValue("orphan", "", nil, nil)}}}}}},
	}}
	refs := trace.ItemRefs()
	if len(refs) != 6 {
		t.Fatalf("refs = %+v", refs)
	}
	positions := []int{}
	for _, ref := range refs {
		positions = append(positions, ref.Position)
	}
	if len(positions) != 6 || positions[0] != 0 || positions[1] != 1 || positions[2] != 1 || positions[3] != 1 || positions[4] != 0 || positions[5] != 0 {
		t.Fatalf("ref positions = %v", positions)
	}
	if items := trace.Items(); len(items) != 6 {
		t.Fatalf("items = %d", len(items))
	}
	trace.RebuildSteps()
	if len(trace.Steps) != 2 || trace.Steps[0].CallID != "call_1" || trace.Steps[0].Result.Raw != "hello\nworld" || trace.Steps[1].CallID != "orphan" {
		t.Fatalf("steps = %+v", trace.Steps)
	}
	if ToolResultText(trace.Turns[0].Items[1].ToolResult) != "hello\nworld" || ToolResultText(nil) != "" {
		t.Fatal("tool result text flattening failed")
	}
	trace.Tools = []ToolSpec{{Name: "read", Kind: "function"}}
	if spec, found := trace.ToolSpecByName("read"); !found || spec.Name != "read" {
		t.Fatalf("tool spec = %+v %v", spec, found)
	}
	if _, found := trace.ToolSpecByName("missing"); found {
		t.Fatal("missing tool spec was found")
	}
}
