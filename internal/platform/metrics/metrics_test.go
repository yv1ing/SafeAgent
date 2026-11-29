package metrics

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCounterIsExposed(t *testing.T) {
	Calls.Add(1)
	response := httptest.NewRecorder()
	request := httptest.NewRequest("GET", "/metrics", nil)
	Handler().ServeHTTP(response, request)
	if response.Code != 200 {
		t.Fatalf("status=%d", response.Code)
	}
	if !strings.Contains(response.Body.String(), "safeagent_calls_total") {
		t.Fatalf("body=%s", response.Body)
	}
}
