package model_test

import (
	"encoding/json"
	"testing"

	"github.com/yv1ing/SafeAgent/internal/llm/model"
)

func TestErrorStrings(t *testing.T) {
	if got := (&model.Error{Code: "code"}).Error(); got != "code" {
		t.Fatalf("error without message = %q", got)
	}
	if got := (&model.Error{Code: "code", Message: "message"}).Error(); got != "message" {
		t.Fatalf("error with message = %q", got)
	}
	if got := (&model.StreamError{Message: "stream"}).Error(); got != "stream" {
		t.Fatalf("stream error = %q", got)
	}
}

func TestCapabilityValidationCoversMediaAndFields(t *testing.T) {
	image := func(media *model.Media) *model.Request {
		return &model.Request{Source: model.Messages, Items: []model.Item{{Kind: model.ItemMessage, Role: model.RoleUser,
			Parts: []model.Part{{Kind: model.PartMedia, Media: media}}}}}
	}
	check := func(name string, request *model.Request, capability model.Capability, fatal bool, code model.LossCode) {
		t.Helper()
		losses := model.ValidateRequestCapability(request, capability)
		gotFatal, gotCode := false, code == ""
		for _, loss := range losses {
			gotFatal = gotFatal || loss.Fatal()
			gotCode = gotCode || loss.Code == code
		}
		if gotFatal != fatal || !gotCode {
			t.Fatalf("%s: fatal=%v (want %v) code=%v losses=%+v", name, gotFatal, fatal, gotCode, losses)
		}
	}
	chat := model.Capability{Format: model.Chat, Media: model.MediaCapability{ImageURL: true, ImageData: true, DocumentData: true, AudioInput: true}}
	responses := model.Capability{Format: model.Responses, Media: model.MediaCapability{ImageFileID: true, DocumentFileID: true}}
	messages := model.Capability{Format: model.Messages, Media: model.MediaCapability{DocumentURL: true, DocumentMIME: []string{"application/pdf"}}}
	gemini := model.Capability{Format: model.Gemini, Media: model.MediaCapability{ImageURL: true}}
	check("chat image file id", image(&model.Media{Kind: "image", FileID: "f"}), chat, true, model.LossMediaMapped)
	check("responses image file id", image(&model.Media{Kind: "image", FileID: "f"}), responses, false, "")
	check("messages document url", image(&model.Media{Kind: "document", MIMEType: "application/pdf", URL: "https://example.com/a.pdf"}), messages, false, "")
	check("messages mime mismatch", image(&model.Media{Kind: "document", MIMEType: "text/csv", Data: "YQ=="}), messages, true, model.LossMediaMapped)
	check("chat inline audio", image(&model.Media{Kind: "audio", MIMEType: "audio/wav", Data: "YQ=="}), chat, false, "")
	check("chat audio url", image(&model.Media{Kind: "audio", MIMEType: "audio/wav", URL: "https://example.com/a.wav"}), chat, true, model.LossMediaMapped)
	check("gemini missing mime", image(&model.Media{Kind: "image", URL: "https://example.com/a.png"}), gemini, true, model.LossMediaMapped)
	check("unknown media", image(&model.Media{Kind: "hologram"}), chat, true, model.LossMediaMapped)
	check("video unsupported", image(&model.Media{Kind: "video", MIMEType: "video/mp4", URL: "https://example.com/a.mp4"}), chat, true, model.LossMediaMapped)
	request := &model.Request{Source: model.Messages, Items: []model.Item{
		{Kind: model.ItemMessage, Role: model.RoleUser, Parts: []model.Part{{Kind: model.PartText, Text: "x", Citations: []model.Citation{{URL: "u"}}, CacheControl: &model.CacheControl{Type: "ephemeral"}}}, CacheControl: &model.CacheControl{Type: "ephemeral"}},
		{Kind: model.ItemReasoning, Role: model.RoleAssistant, Reasoning: &model.Reasoning{Signature: &model.Signature{Vendor: model.VendorAnthropic, Blob: "b"}}},
	}, Tools: []model.Tool{
		{Kind: model.ToolCustom, Name: "apply", Format: json.RawMessage(`{"type":"grammar"}`), CacheControl: &model.CacheControl{Type: "ephemeral"}},
		{Kind: model.ToolServer, Name: "search", Server: &model.ServerTool{Format: model.Responses, Type: "web_search"}},
	}}
	parallel := false
	topK := int64(1)
	request.ParallelToolCalls, request.Stop, request.TopK = &parallel, []string{"x"}, &topK
	losses := model.ValidateRequestCapability(request, model.Capability{Format: model.Chat})
	codes := map[model.LossCode]bool{}
	for _, loss := range losses {
		codes[loss.Code] = true
	}
	for _, code := range []model.LossCode{model.LossCitationMapped, model.LossFieldDropped, model.LossSignatureStripped, model.LossToolKindMapped, model.LossServerToolMapped} {
		if !codes[code] {
			t.Fatalf("missing %s in %+v", code, losses)
		}
	}
	required := model.CloneRequest(request)
	required.ToolChoice = &model.ToolChoice{Mode: "tool", Names: []string{"search"}}
	fatal := false
	for _, loss := range model.ValidateRequestCapability(required, model.Capability{Format: model.Chat}) {
		fatal = fatal || loss.Fatal()
	}
	if !fatal {
		t.Fatal("a required server tool without a target equivalent must be fatal")
	}
}

func TestUpstreamStateAndServerCapabilities(t *testing.T) {
	background, conversation := true, "conv_1"
	if err := model.RejectUpstreamState(&model.Request{Background: &background}); err == nil || err.Code != "background_not_supported" {
		t.Fatalf("background error = %+v", err)
	}
	if err := model.RejectUpstreamState(&model.Request{Conversation: conversation}); err == nil || err.Code != "conversation_not_supported" {
		t.Fatalf("conversation error = %+v", err)
	}
	if err := model.RejectUpstreamState(&model.Request{}); err != nil {
		t.Fatalf("plain request rejected: %v", err)
	}
	capabilities := []struct {
		server *model.ServerTool
		want   string
	}{
		{&model.ServerTool{Format: model.Responses, Type: "web_search_preview"}, "web_search"},
		{&model.ServerTool{Format: model.Responses, Type: "code_interpreter"}, "code_execution"},
		{&model.ServerTool{Format: model.Messages, Type: "web_search_20250305"}, "web_search"},
		{&model.ServerTool{Format: model.Messages, Type: "code_execution_20250825"}, "code_execution"},
		{&model.ServerTool{Format: model.Gemini, Type: "googleSearch"}, "web_search"},
		{&model.ServerTool{Format: model.Gemini, Type: "codeExecution"}, "code_execution"},
		{&model.ServerTool{Format: model.Chat, Type: "custom_server"}, "custom_server"},
	}
	for _, entry := range capabilities {
		if got := model.ServerCapability(entry.server); got != entry.want {
			t.Fatalf("%+v => %q, want %q", entry.server, got, entry.want)
		}
	}
	capability := model.Capability{Tools: model.ToolCapability{ServerCapabilities: []string{"web_search"}}}
	if !capability.SupportsServer("web_search") || capability.SupportsServer("code_execution") {
		t.Fatal("server capability lookup is wrong")
	}
}

func TestCloneRequestClonesOptionalStructures(t *testing.T) {
	if model.CloneRequest(nil) != nil {
		t.Fatal("nil request clone must be nil")
	}
	strict, include := true, false
	budget := int64(10)
	original := &model.Request{
		ToolChoice:     &model.ToolChoice{Mode: "allowed", Names: []string{"read"}},
		ResponseFormat: &model.ResponseFormat{Kind: "json_schema", Schema: json.RawMessage(`{"type":"object"}`), Strict: &strict},
		Reasoning:      &model.ReasoningConfig{Effort: "high", BudgetTokens: &budget, IncludeThoughts: &include},
		StreamOptions:  &model.StreamOptions{IncludeUsage: true},
		Metadata:       map[string]string{"k": "v"},
		LogitBias:      map[string]float64{"a": 1},
		Stop:           []string{"x"},
		Tools:          []model.Tool{{Name: "read", Strict: &strict, CacheControl: &model.CacheControl{Type: "ephemeral"}}},
	}
	clone := model.CloneRequest(original)
	clone.ToolChoice.Names[0] = "write"
	clone.ResponseFormat.Schema[0] = '['
	clone.ResponseFormat.Strict = &include
	clone.Reasoning.BudgetTokens = &budget
	clone.Reasoning.IncludeThoughts = &strict
	clone.Metadata["k"] = "changed"
	clone.LogitBias["a"] = 2
	clone.Stop[0] = "changed"
	clone.Tools[0].Strict = &include
	if original.ToolChoice.Names[0] != "read" || string(original.ResponseFormat.Schema) != `{"type":"object"}` || !*original.ResponseFormat.Strict || *original.Reasoning.BudgetTokens != 10 || *original.Reasoning.IncludeThoughts || original.Metadata["k"] != "v" || original.LogitBias["a"] != 1 || original.Stop[0] != "x" || !*original.Tools[0].Strict {
		t.Fatalf("clone shared optional state: %+v", original)
	}
}

func TestRepairRelaxesAnUnavailableToolChoice(t *testing.T) {
	request := &model.Request{
		Tools:      []model.Tool{{Name: "read"}},
		ToolChoice: &model.ToolChoice{Mode: "tool", Names: []string{"write"}},
		Items:      []model.Item{text(model.RoleUser, "hi")},
	}
	repairs := model.RepairRequest(request, model.Chat)
	if request.ToolChoice != nil || len(repairs) != 1 || repairs[0].Kind != "relaxed_tool_choice" {
		t.Fatalf("repairs = %+v choice=%+v", repairs, request.ToolChoice)
	}
	available := &model.Request{Tools: []model.Tool{{Name: "read"}}, ToolChoice: &model.ToolChoice{Mode: "tool", Names: []string{"read"}}}
	if repairs := model.RepairRequest(available, model.Chat); len(repairs) != 0 || available.ToolChoice == nil {
		t.Fatalf("available choice was changed: %+v %+v", repairs, available.ToolChoice)
	}
}

func TestJournalTracksContentStatusAndRemoval(t *testing.T) {
	journal := model.NewJournal()
	if journal.Content() || journal.Response(model.Chat).Status != "completed" {
		t.Fatal("empty journal must have no content")
	}
	item := model.Item{Kind: model.ItemMessage, Role: model.RoleAssistant}
	journal.Apply(model.Event{Kind: model.EventItemStart, ItemIndex: 0, Item: &item})
	journal.Apply(model.Event{Kind: model.EventPartStart, ItemIndex: 0, PartIndex: 0, Part: &model.Part{Kind: model.PartText}})
	journal.Apply(model.Event{Kind: model.EventPartDelta, ItemIndex: 0, PartIndex: 0, Delta: "hello"})
	journal.Apply(model.Event{Kind: model.EventPartStop, ItemIndex: 0, PartIndex: 0, Part: &model.Part{Kind: model.PartText, Text: "hello"}})
	journal.Apply(model.Event{Kind: model.EventItemStop, ItemIndex: 0, Item: &item})
	journal.Apply(model.Event{Kind: model.EventPartStart, ItemIndex: 1, PartIndex: 0, Part: &model.Part{Kind: model.PartText}})
	if !journal.Content() || len(journal.Items()) != 1 || journal.Items()[0].Text() != "hello" {
		t.Fatalf("journal content = %v items=%+v", journal.Content(), journal.Items())
	}
	journal.Apply(model.Event{Kind: model.EventMessageDelta, Finish: &model.Finish{Kind: model.FinishLength}, Usage: &model.Usage{Input: 1}, Failure: &model.Error{Code: "x"}})
	response := journal.Response(model.Chat)
	if response.Status != "failed" || journal.Failure() == nil || journal.Usage() == nil || journal.Finish().Kind != model.FinishLength {
		t.Fatalf("journal response = %+v", response)
	}
	journal.Remove(0)
	journal.Remove(99)
	if len(journal.Items()) != 0 {
		t.Fatalf("remove left items: %+v", journal.Items())
	}
	if model.ResponseStatus(&model.Response{Finish: model.Finish{Kind: model.FinishLength}}) != "incomplete" {
		t.Fatal("length finish must be incomplete")
	}
}
