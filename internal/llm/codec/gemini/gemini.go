// Package gemini implements the Google Gemini wire protocol.
package gemini

import "github.com/yv1ing/SafeAgent/internal/llm/model"

type Codec struct{}

func New() Codec { return Codec{} }

func (Codec) Format() model.Format { return model.Gemini }

var requestKeys = []string{
	"contents", "systemInstruction.parts", "tools", "toolConfig.functionCallingConfig",
	"generationConfig.maxOutputTokens", "generationConfig.temperature", "generationConfig.topP",
	"generationConfig.topK", "generationConfig.stopSequences", "generationConfig.seed",
	"generationConfig.frequencyPenalty", "generationConfig.presencePenalty",
	"generationConfig.responseMimeType", "generationConfig.responseJsonSchema",
	"generationConfig.responseSchema", "generationConfig.thinkingConfig.thinkingLevel",
	"generationConfig.thinkingConfig.thinkingBudget", "generationConfig.thinkingConfig.includeThoughts",
	"generationConfig.candidateCount", "safetySettings",
}

var partKeys = []string{"text", "thought", "thoughtSignature", "functionCall.name", "functionCall.args", "functionCall.id", "functionResponse.name", "functionResponse.response", "functionResponse.id", "inlineData", "fileData"}

func errorStatus(kind string) string {
	switch kind {
	case "invalid_request":
		return "INVALID_ARGUMENT"
	case "unauthorized":
		return "UNAUTHENTICATED"
	case "blocked":
		return "PERMISSION_DENIED"
	case "rate_limited":
		return "RESOURCE_EXHAUSTED"
	case "timeout":
		return "DEADLINE_EXCEEDED"
	}
	return "INTERNAL"
}
