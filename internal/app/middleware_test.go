package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
)

func TestRequestIDIsExposedToTheClientAndTheHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(requestID)
	router.GET("/", func(ctx *gin.Context) {
		if RequestID(ctx.Request.Context()) == "" {
			t.Error("the handler did not receive the request id")
		}
		ctx.Status(http.StatusNoContent)
	})
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Header().Get("X-SafeAgent-Request-ID") == "" {
		t.Fatal("the response does not carry the request id")
	}
}

func TestUnknownConsoleRoutesUseTheApiErrorShape(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	serveFrontend(router, fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<!doctype html>")}})
	for _, test := range []struct {
		method string
		path   string
		status int
		api    bool
	}{
		{http.MethodGet, "/console/api", http.StatusNotFound, true},
		{http.MethodPost, "/console/api/missing", http.StatusNotFound, true},
		{http.MethodGet, "/console/missing", http.StatusOK, false},
		{http.MethodGet, "/other", http.StatusNotFound, false},
	} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(test.method, test.path, nil))
		if response.Code != test.status {
			t.Fatalf("%s %s: status=%d want %d", test.method, test.path, response.Code, test.status)
		}
		contentType := response.Header().Get("Content-Type")
		if test.api && !strings.Contains(contentType, "application/json") {
			t.Fatalf("%s %s: content type=%q", test.method, test.path, contentType)
		}
	}
}
