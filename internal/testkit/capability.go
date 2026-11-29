package testkit

import "github.com/yv1ing/SafeAgent/internal/llm/model"

// Capability is the test fixture for a wire format's declared capability. Production capabilities
// come from the provider catalog; keeping the fixture here prevents the codecs from carrying a
// second source of truth that only tests read.
func Capability(format model.Format) model.Capability {
	switch format {
	case model.Chat:
		return model.Capability{
			Format: model.Chat,
			Media: model.MediaCapability{
				ImageURL: true, ImageData: true,
				DocumentData: true, DocumentFileID: true,
				DocumentMIME: []string{"application/pdf", "text/plain", "text/markdown", "application/json"},
				AudioInput:   true,
			},
			Tools: model.ToolCapability{
				Custom: true, CustomGrammar: true, Strict: true, Parallel: true,
			},
			Reasoning:     model.ReasoningCapability{Full: true},
			Citations:     true,
			StopSequences: true,
			StreamUsage:   true,
			Logprobs:      true,
			Refusal:       true,
			MultiChoice:   true,
			NativeCount:   false,
			ToolArgStream: true,
		}
	case model.Responses:
		return model.Capability{
			Format: model.Responses,
			Media: model.MediaCapability{
				ImageURL: true, ImageData: true, ImageFileID: true,
				DocumentURL: true, DocumentData: true, DocumentFileID: true,
			},
			Tools: model.ToolCapability{
				Custom: true, CustomGrammar: true, Strict: true, Parallel: true,
				ServerCapabilities: []string{"web_search", "code_execution"},
			},
			Reasoning:     model.ReasoningCapability{Full: true, Summary: true, Signatures: true},
			Citations:     true,
			StopSequences: false,
			StreamUsage:   true,
			Refusal:       true,
			MultiChoice:   false,
			NativeCount:   true,
			ToolArgStream: true,
		}
	case model.Messages:
		return model.Capability{
			Format: model.Messages,
			Media: model.MediaCapability{
				ImageURL: true, ImageData: true, ImageFileID: true,
				DocumentURL: true, DocumentData: true, DocumentFileID: true,
				DocumentMIME:    []string{"application/pdf"},
				ToolResultMedia: true,
			},
			Tools: model.ToolCapability{
				ServerCapabilities: []string{"web_search", "code_execution"},
				Strict:             true,
				Parallel:           true,
			},
			Reasoning:     model.ReasoningCapability{Full: true, Redacted: true, Signatures: true},
			CacheControl:  true,
			TopK:          true,
			StopSequences: true,
			StreamUsage:   true,
			MultiChoice:   false,
			NativeCount:   true,
			ToolArgStream: true,
		}
	default:
		return model.Capability{
			Format: model.Gemini,
			Media: model.MediaCapability{
				ImageURL: true, ImageData: true,
				DocumentURL: true, DocumentData: true,
				AudioInput: true, VideoInput: true,
				ToolResultMedia: true,
			},
			Tools: model.ToolCapability{
				ServerCapabilities: []string{"web_search", "code_execution"},
				Strict:             false,
				Parallel:           true,
			},
			Reasoning:     model.ReasoningCapability{Full: true, Signatures: true},
			Citations:     true,
			TopK:          true,
			StopSequences: true,
			StreamUsage:   true,
			MultiChoice:   true,
			NativeCount:   true,
			ToolArgStream: false,
		}
	}
}
