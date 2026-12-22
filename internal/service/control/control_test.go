package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/yv1ing/SafeAgent/internal/llm/model"
	"github.com/yv1ing/SafeAgent/internal/llm/provider"
	"github.com/yv1ing/SafeAgent/internal/llm/provider/builtin"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
)

// TestReloadFailureIsLoggedNotReturned pins the post-mutation reload contract: the catalog read is
// best effort, because the mutation it follows is already committed.
func TestReloadFailureIsLoggedNotReturned(t *testing.T) {
	registry := provider.NewRegistry(provider.ProviderSpec{ID: "openai", Label: "OpenAI"})
	var logged bytes.Buffer
	service := &Service{
		providers: registry,
		logger:    slog.New(slog.NewTextHandler(&logged, nil)),
		loadCatalog: func(context.Context) ([]provider.ProviderSpec, error) {
			return nil, errors.New("an unrelated provider row is unreadable")
		},
	}
	service.reloadProviders(context.Background())
	if !strings.Contains(logged.String(), "provider catalog could not be reloaded") {
		t.Fatalf("the reload failure was not logged: %q", logged.String())
	}
	if _, found := registry.Get("openai"); !found {
		t.Fatal("a failed reload must keep the live catalog")
	}
}

// TestConnectHonoursTheEnabledInput pins the rows the connect flow stores: both carry the enabled
// flag of the request instead of a hard-coded value.
func TestConnectHonoursTheEnabledInput(t *testing.T) {
	endpoints := json.RawMessage(`{"openai_chat":{"BaseURL":"https://upstream.example.test"}}`)
	for _, enabled := range []bool{false, true} {
		normalized, err := normalizeProvider(ProviderInput{Label: "custom", Endpoints: endpoints, Enabled: enabled})
		if err != nil {
			t.Fatalf("normalize provider (enabled=%v): %v", enabled, err)
		}
		if stored := providerEntity(normalized); stored.Enabled != enabled {
			t.Fatalf("connect provider enabled = %v, want %v", stored.Enabled, enabled)
		}
		channel, err := normalizeChannel(ChannelInput{
			Name: "main", ProviderID: "custom", BaseURL: "https://upstream.example.test", Enabled: enabled,
		}, provider.ProviderSpec{})
		if err != nil {
			t.Fatalf("normalize channel (enabled=%v): %v", enabled, err)
		}
		if stored := channelEntity(channel); stored.Enabled != enabled {
			t.Fatalf("connect channel enabled = %v, want %v", stored.Enabled, enabled)
		}
	}
}

func builtinEndpoints(t *testing.T, id string) json.RawMessage {
	t.Helper()
	for _, spec := range builtin.All() {
		if spec.ID != id {
			continue
		}
		endpoints, err := provider.MarshalEndpoints(spec)
		if err != nil {
			t.Fatalf("marshal endpoints: %v", err)
		}
		return endpoints
	}
	t.Fatalf("provider %s is not builtin", id)
	return nil
}

func TestProviderFormatsFollowTheEndpointCatalog(t *testing.T) {
	formats := providerFormats(builtinEndpoints(t, "openai"))
	if !slices.Equal(formats, []string{string(model.Chat), string(model.Responses)}) {
		t.Fatalf("provider formats = %v", formats)
	}
	if formats := providerFormats(json.RawMessage(`not json`)); len(formats) != 0 {
		t.Fatalf("an unreadable catalog has no formats: %v", formats)
	}
	if formats := providerFormats(nil); len(formats) != 0 {
		t.Fatalf("an empty catalog has no formats: %v", formats)
	}
}

func TestProviderInfoCarriesReferenceCounts(t *testing.T) {
	info := providerInfo(repository.ProviderRecord{
		Provider:     entity.Provider{ID: "custom", Endpoints: builtinEndpoints(t, "openai")},
		ChannelCount: 2,
		ModelCount:   3,
	})
	if info.ChannelCount != 2 || info.ModelCount != 3 {
		t.Fatalf("provider info counts = channels %d models %d", info.ChannelCount, info.ModelCount)
	}
}

func TestHeaderMaskingAndValidation(t *testing.T) {
	masked := MaskHeaders(map[string]string{"Authorization": "secret", "X-Custom": "visible", "X-Empty": ""})
	if masked["Authorization"] != "****" || masked["X-Custom"] != "visible" || masked["X-Empty"] != "" {
		t.Fatalf("masked headers = %+v", masked)
	}
	merged := mergeHeaders(
		map[string]string{"Authorization": "secret"},
		map[string]string{"authorization": "****", "X-Custom": "value"},
	)
	if merged["Authorization"] != "secret" || merged["X-Custom"] != "value" {
		t.Fatalf("merged headers = %+v", merged)
	}
	valid, err := validateHeaders(map[string]string{"x-custom": "value"})
	if err != nil || valid["X-Custom"] != "value" {
		t.Fatalf("valid headers = %+v err=%v", valid, err)
	}
	for _, headers := range []map[string]string{
		{"Authorization": "secret"},
		{"X-SafeAgent-Internal": "x"},
		{"Bad Header": "x"},
		{"X-Custom": "line\nbreak"},
	} {
		if _, err := validateHeaders(headers); err == nil {
			t.Fatalf("invalid headers accepted: %+v", headers)
		}
	}
	forwarded, err := validateForwardHeaders([]string{"X-Custom", "x-custom", "  X-Other  "})
	if err != nil || !slices.Equal(forwarded, []string{"x-custom", "x-other"}) {
		t.Fatalf("forward headers = %v err=%v", forwarded, err)
	}
	if _, err := validateForwardHeaders([]string{"Authorization"}); err == nil {
		t.Fatal("reserved forward header was accepted")
	}
}

func TestEndpointValidationRejectsUnsafeShapes(t *testing.T) {
	for _, valid := range []string{"https://api.example.com/v1", "http://127.0.0.1:8080"} {
		if !validEndpoint(valid) {
			t.Fatalf("valid endpoint rejected: %s", valid)
		}
	}
	for _, invalid := range []string{"", "ftp://example.com", "https://user:pass@example.com", "https://example.com/?q=1", "https://example.com/#x", "https://example.com/a b", "https://example.com/" + strings.Repeat("a", MaximumEndpointLength)} {
		if validEndpoint(invalid) {
			t.Fatalf("invalid endpoint accepted: %s", invalid)
		}
	}
	if !validateEndpointPath("/v1/messages") || validateEndpointPath("v1") || validateEndpointPath("/a b") || validateEndpointPath("/"+strings.Repeat("a", MaximumEndpointLength)) {
		t.Fatal("endpoint path validation disagreed")
	}
	if _, _, err := normalizeEndpoints(json.RawMessage(`{"unknown_format":{"Path":"/v1"}}`)); err == nil {
		t.Fatal("an unknown format key was accepted")
	}
	if _, _, err := normalizeEndpoints(json.RawMessage(`{"openai_chat":{"Format":"openai_responses","Path":"/v1"}}`)); err == nil {
		t.Fatal("a mismatched format was accepted")
	}
	normalized, endpoints, err := normalizeEndpoints(json.RawMessage(`{"openai_chat":{"Path":"/chat"}}`))
	if err != nil || len(endpoints) != 1 || !strings.Contains(string(normalized), `"Format":"openai_chat"`) {
		t.Fatalf("normalized = %s %+v err=%v", normalized, endpoints, err)
	}
}

func TestChannelAndModelNormalization(t *testing.T) {
	spec, _ := provider.NewRegistry(builtin.All()...).Get("openai")
	channel, err := normalizeChannel(ChannelInput{Name: " main ", ProviderID: "openai"}, spec)
	if err != nil || channel.Name != "main" || channel.TimeoutSeconds != DefaultTimeoutSeconds || channel.FirstByteTimeoutSeconds != DefaultFirstByteTimeoutSeconds {
		t.Fatalf("channel defaults = %+v err=%v", channel, err)
	}
	if _, err := normalizeChannel(ChannelInput{Name: "main", ProviderID: "openai", BaseURL: "ftp://x"}, spec); err == nil {
		t.Fatal("invalid channel base URL accepted")
	}
	if _, err := normalizeChannel(ChannelInput{Name: "main", ProviderID: "openai", TimeoutSeconds: MaximumTimeoutSeconds + 1}, spec); err == nil {
		t.Fatal("out of range timeout accepted")
	}
	model, err := normalizeModel(ModelInput{ProviderID: "openai", UpstreamName: "gpt-5", Kind: "generation"}, spec)
	if err != nil || model.Currency != DefaultCurrency || model.Enabled {
		t.Fatalf("model = %+v err=%v", model, err)
	}
	for _, invalid := range []ModelInput{
		{ProviderID: "openai", UpstreamName: "gpt-5", Kind: "video"},
		{ProviderID: "openai", UpstreamName: "gpt-5", Kind: "generation", InputPrice: -1},
		{ProviderID: "openai", UpstreamName: "gpt-5", Kind: "generation", Currency: "BTC"},
	} {
		if _, err := normalizeModel(invalid, spec); err == nil {
			t.Fatalf("invalid model accepted: %+v", invalid)
		}
	}
}
