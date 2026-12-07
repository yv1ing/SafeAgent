package metrics

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func snapshot(t *testing.T) map[string]float64 {
	t.Helper()
	response := httptest.NewRecorder()
	Handler().ServeHTTP(response, httptest.NewRequest("GET", "/metrics", nil))
	if response.Code != 200 {
		t.Fatalf("status=%d", response.Code)
	}
	var values map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &values); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	numbers := map[string]float64{}
	for name, value := range values {
		if number, ok := value.(float64); ok {
			numbers[name] = number
		}
	}
	return numbers
}

func TestCountersAreExposed(t *testing.T) {
	Calls.Add(2)
	UpstreamAttempts.Inc()
	values := snapshot(t)
	if values["safeagent_calls_total"] < 2 {
		t.Fatalf("calls=%v", values["safeagent_calls_total"])
	}
	if values["safeagent_upstream_attempts_total"] < 1 {
		t.Fatalf("attempts=%v", values["safeagent_upstream_attempts_total"])
	}
	for _, name := range []string{
		"safeagent_blocked_total", "safeagent_gate_decisions_total", "safeagent_audit_failures_total",
		"safeagent_lineage_assignments_total", "safeagent_lineage_resolved_total",
		"safeagent_lineage_unresolved_total", "safeagent_lineage_corrections_total",
		"safeagent_lineage_resolution_nanoseconds_total",
		"safeagent_in_flight", "safeagent_goroutines",
	} {
		if _, found := values[name]; !found {
			t.Fatalf("%s is not exposed", name)
		}
	}
}

func TestInFlightGaugeMovesBothWays(t *testing.T) {
	InFlight.Set(0)
	InFlight.Inc()
	InFlight.Inc()
	InFlight.Dec()
	if value := snapshot(t)["safeagent_in_flight"]; value != 1 {
		t.Fatalf("in_flight=%v", value)
	}
	InFlight.Set(0)
}
