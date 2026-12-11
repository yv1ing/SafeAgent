package builtin

import (
	"github.com/yv1ing/SafeAgent/internal/llm/model"
	"github.com/yv1ing/SafeAgent/internal/llm/provider"
)

func DeepSeek() provider.ProviderSpec {
	media := model.MediaCapability{ImageURL: true, ImageData: true}
	reasoning := model.ReasoningCapability{Full: true}
	tools := model.ToolCapability{Parallel: true}
	common := model.Capability{
		Media:         media,
		Tools:         tools,
		Reasoning:     reasoning,
		CacheControl:  false,
		TopK:          false,
		StopSequences: true,
		StreamUsage:   true,
		MultiChoice:   false,
		ToolArgStream: true,
	}
	chat := common
	chat.Format = model.Chat
	chat.Logprobs = true

	responses := common
	responses.Format = model.Responses
	responses.StopSequences = false
	responses.Tools.ServerCapabilities = []string{"deepseek_web_search", "deepseek_read_url"}

	messages := common
	messages.Format = model.Messages
	messages.Media.ToolResultMedia = true
	messages.NativeCount = true
	messages.Tools.ServerCapabilities = []string{"deepseek_web_search", "deepseek_read_url"}

	return provider.ProviderSpec{
		ID:    "deepseek",
		Label: "DeepSeek",
		Endpoints: map[model.Format]provider.EndpointSpec{
			model.Chat: {
				Format:     model.Chat,
				BaseURL:    "https://api.deepseek.com",
				Path:       "/chat/completions",
				Auth:       provider.AuthBearer,
				Capability: chat,
				Compat:     model.Compat{LegacyMaxTokens: true},
				Discovery:  provider.DiscoverySpec{Path: "/models", Shape: provider.DiscoveryOpenAI},
				Transport:  provider.TransportAuto,
			},
			model.Responses: {
				Format:     model.Responses,
				BaseURL:    "https://api.deepseek.com",
				Path:       "/responses",
				Auth:       provider.AuthBearer,
				Capability: responses,
				Compat:     model.Compat{},
				Discovery:  provider.DiscoverySpec{Path: "/models", Shape: provider.DiscoveryOpenAI},
				Transport:  provider.TransportAuto,
			},
			model.Messages: {
				Format:          model.Messages,
				BaseURL:         "https://api.deepseek.com/anthropic",
				Path:            "/v1/messages",
				CountTokensPath: "/v1/messages/count_tokens",
				Auth:            provider.AuthAPIKey,
				StaticHeaders:   map[string]string{"anthropic-version": "2023-06-01"},
				Capability:      messages,
				Compat: model.Compat{
					RequireMaxTokens:   true,
					IgnoreTopK:         true,
					IgnoreBudgetTokens: true,
					IgnoreServiceTier:  true,
					NoCustomToolType:   true,
					DefaultMaxOutput:   model.DefaultMaxOutputTokens,
				},
				Aliases: []provider.ModelAlias{
					{Prefix: "claude-opus", To: "deepseek-v4-pro"},
					{Prefix: "claude-", To: "deepseek-flash"},
				},
				Transport: provider.TransportAuto,
			},
		},
	}
}
