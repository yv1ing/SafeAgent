package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
	"github.com/yv1ing/SafeAgent/internal/pipeline"
)

// responsesSocket serves the Responses WebSocket: one create at a time and a cancel that aborts it.
// The default origin policy rejects a cross-origin browser connection; agent clients send no
// Origin and authenticate with their API key.
const socketIdleTimeout = 2 * time.Minute

func (handler *Handler) responsesSocket(ctx *gin.Context) {
	if _, failure := handler.pipeline.Authenticate(ctx.Request.Context(), pipeline.BearerToken(ctx.Request.Header, ctx.Query("key"))); failure != nil {
		ctx.JSON(failure.Status, map[string]any{"error": map[string]any{"message": failure.Message}})
		return
	}
	conn, err := websocket.Accept(ctx.Writer, ctx.Request, nil)
	if err != nil {
		return
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	if handler.settings.MaxRequestBytes > 0 {
		conn.SetReadLimit(handler.settings.MaxRequestBytes)
	}
	serveContext, cancel := context.WithCancel(ctx.Request.Context())
	defer cancel()
	writer := &socketWriter{conn: conn, ctx: serveContext}
	var mu sync.Mutex
	busy := false
	for {
		readContext, readCancel := context.WithTimeout(serveContext, socketIdleTimeout)
		_, data, err := conn.Read(readContext)
		readCancel()
		if err != nil {
			return
		}
		root, err := model.DecodeObject(data)
		if err != nil {
			writer.writeError("invalid_event", "The event must be a JSON object.")
			continue
		}
		switch model.String(root["type"]) {
		case "response.create":
			mu.Lock()
			if busy {
				mu.Unlock()
				writer.writeError("response_in_progress", "A response is already running on this connection.")
				continue
			}
			busy = true
			mu.Unlock()
			payload := createPayload(root)
			go func() {
				defer func() {
					if recovered := recover(); recovered != nil {
						slog.Error("responses socket call panicked", "panic", recovered)
						writer.writeError("internal_error", "The response could not be completed.")
					}
					mu.Lock()
					busy = false
					mu.Unlock()
				}()
				handler.pipeline.Serve(serveContext, pipeline.Request{
					Kind: model.Responses, Operation: classify.Generation, Header: ctx.Request.Header, QueryKey: ctx.Query("key"), Body: payload, ForceStream: true,
				}, writer)
			}()
		case "response.cancel":
			id := model.String(root["response_id"])
			cancelled, failure := handler.pipeline.CancelResponse(ctx.Request.Context(), pipeline.BearerToken(ctx.Request.Header, ctx.Query("key")), id)
			if failure != nil {
				writer.writeError(failure.Code, failure.Message)
				continue
			}
			if !cancelled {
				writer.writeError("response_not_running", "The response is not running.")
			}
		default:
			writer.writeError("unsupported_event", "The event type is not supported.")
		}
	}
}

func createPayload(root map[string]any) []byte {
	if response := model.Object(root["response"]); response != nil {
		return model.Marshal(response)
	}
	delete(root, "type")
	return model.Marshal(root)
}

type socketWriter struct {
	conn *websocket.Conn
	ctx  context.Context
	mu   sync.Mutex
}

func (writer *socketWriter) Header() http.Header    { return http.Header{} }
func (writer *socketWriter) WriteHeader(status int) {}
func (writer *socketWriter) Flush()                 {}

func (writer *socketWriter) Write(data []byte) (int, error) {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	written := 0
	for _, block := range bytes.Split(data, []byte("\n\n")) {
		for _, line := range bytes.Split(block, []byte("\n")) {
			line = bytes.TrimSpace(line)
			if !bytes.HasPrefix(line, []byte("data:")) {
				continue
			}
			payload := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
			if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
				continue
			}
			if err := writer.conn.Write(writer.ctx, websocket.MessageText, payload); err != nil {
				return 0, err
			}
			written++
		}
	}
	if written == 0 {
		trimmed := bytes.TrimSpace(data)
		if len(trimmed) > 0 && !bytes.HasPrefix(trimmed, []byte(":")) {
			if err := writer.conn.Write(writer.ctx, websocket.MessageText, trimmed); err != nil {
				return 0, err
			}
		}
	}
	return len(data), nil
}

func (writer *socketWriter) writeError(code, message string) {
	payload, _ := json.Marshal(map[string]any{"type": "error", "code": code, "message": message})
	writer.mu.Lock()
	defer writer.mu.Unlock()
	_ = writer.conn.Write(writer.ctx, websocket.MessageText, payload)
}
