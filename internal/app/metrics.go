package app

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/yv1ing/SafeAgent/internal/platform/metrics"
)

// startMetrics listens on a separate address. An empty address disables the endpoint; a listener
// that cannot bind fails startup instead of silently serving no metrics.
func startMetrics(address, token string) (*http.Server, error) {
	if address == "" {
		return nil, nil
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, fmt.Errorf("metrics listener: %w", err)
	}
	handler := metrics.Handler()
	if token != "" {
		expected := []byte("Bearer " + token)
		inner := handler
		handler = http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			provided := []byte(request.Header.Get("Authorization"))
			if len(provided) != len(expected) || subtle.ConstantTimeCompare(provided, expected) != 1 {
				http.Error(writer, "unauthorized", http.StatusUnauthorized)
				return
			}
			inner.ServeHTTP(writer, request)
		})
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("metrics server stopped", "error", err)
		}
	}()
	slog.Info("metrics listening", "address", address)
	return server, nil
}

func stopMetrics(server *http.Server, timeout time.Duration) {
	if server == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		slog.Error("metrics server did not shut down cleanly", "error", err)
	}
}
