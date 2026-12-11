package gateway

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
	"github.com/yv1ing/SafeAgent/internal/llm/provider"
)

// Route is one HTTP entry point of the gateway. cmd/docsgen renders the same list into the reference
// documentation, so the route table cannot drift from the registered handlers.
type Route struct {
	Method    string
	Path      string
	Operation string
	handler   func(*Handler) gin.HandlerFunc
}

func Routes() []Route {
	return []Route{
		{Method: http.MethodPost, Path: "/v1/chat/completions", Operation: "Chat Completions generation", handler: func(handler *Handler) gin.HandlerFunc { return handler.endpoint(model.Chat) }},
		{Method: http.MethodPost, Path: "/v1/responses", Operation: "Responses generation", handler: func(handler *Handler) gin.HandlerFunc { return handler.endpoint(model.Responses) }},
		{Method: http.MethodPost, Path: "/v1/messages", Operation: "Anthropic Messages generation", handler: func(handler *Handler) gin.HandlerFunc { return handler.endpoint(model.Messages) }},
		{Method: http.MethodPost, Path: "/v1/messages/count_tokens", Operation: "Anthropic Messages token counting", handler: func(handler *Handler) gin.HandlerFunc {
			return handler.countTokens(model.Messages, classify.CountTokens)
		}},
		{Method: http.MethodPost, Path: "/v1/responses/input_tokens", Operation: "Responses token counting", handler: func(handler *Handler) gin.HandlerFunc {
			return handler.countTokens(model.Responses, classify.CountTokens)
		}},
		{Method: http.MethodGet, Path: "/v1/models", Operation: "model listing", handler: func(handler *Handler) gin.HandlerFunc { return handler.models }},
		{Method: http.MethodGet, Path: "/v1/models/:model", Operation: "model retrieval", handler: func(handler *Handler) gin.HandlerFunc { return handler.model }},
		{Method: http.MethodGet, Path: "/v1beta/models", Operation: "Gemini model listing", handler: func(handler *Handler) gin.HandlerFunc { return handler.geminiModels }},
		{Method: http.MethodGet, Path: "/v1beta/models/:model", Operation: "Gemini model retrieval", handler: func(handler *Handler) gin.HandlerFunc { return handler.geminiModel }},
		{Method: http.MethodPost, Path: "/v1beta/models/*action", Operation: "Gemini generate, stream and token counting", handler: func(handler *Handler) gin.HandlerFunc { return handler.geminiAction }},
		{Method: http.MethodGet, Path: "/v1/responses", Operation: "Responses streaming over WebSocket", handler: func(handler *Handler) gin.HandlerFunc { return handler.responsesSocket }},
		{Method: http.MethodGet, Path: "/v1/responses/:id", Operation: "Responses retrieval", handler: func(handler *Handler) gin.HandlerFunc { return handler.retrieveResponse }},
		{Method: http.MethodGet, Path: "/v1/responses/:id/input_items", Operation: "Responses input items", handler: func(handler *Handler) gin.HandlerFunc { return handler.inputItems }},
		{Method: http.MethodPost, Path: "/v1/responses/:id/cancel", Operation: "Responses cancellation", handler: func(handler *Handler) gin.HandlerFunc { return handler.cancelResponse }},
		{Method: http.MethodDelete, Path: "/v1/responses/:id", Operation: "Responses deletion", handler: func(handler *Handler) gin.HandlerFunc { return handler.deleteResponse }},
		{Method: http.MethodPost, Path: "/v1/embeddings", Operation: "embeddings passthrough", handler: func(handler *Handler) gin.HandlerFunc {
			return handler.passthrough(provider.AuxiliaryEmbeddings, classify.Embeddings)
		}},
		{Method: http.MethodPost, Path: "/v1/moderations", Operation: "moderations passthrough", handler: func(handler *Handler) gin.HandlerFunc {
			return handler.passthrough(provider.AuxiliaryModerations, classify.Moderations)
		}},
	}
}

func (handler *Handler) Register(router *gin.Engine) {
	for _, route := range Routes() {
		router.Handle(route.Method, route.Path, route.handler(handler))
	}
}
