package app

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/yv1ing/SafeAgent/internal/platform/secure"
)

type requestIDKey struct{}

// requestID gives every request an identifier that is visible to the client and to logs, so a
// failure reported by an operator can be tied to one call without guessing from timestamps.
func requestID(ctx *gin.Context) {
	id := "req_" + secure.Random(12)
	ctx.Header("X-SafeAgent-Request-ID", id)
	ctx.Request = ctx.Request.WithContext(context.WithValue(ctx.Request.Context(), requestIDKey{}, id))
	ctx.Next()
}

// RequestID returns the identifier attached by the middleware, or an empty string.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}
