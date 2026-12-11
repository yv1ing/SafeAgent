package console

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/yv1ing/SafeAgent/internal/classify"
)

// TestSpecificationRegistersTaskEndpoints proves the task and agent endpoint groups are declared
// through add() and therefore reach both the router and the OpenAPI document.
func TestSpecificationRegistersTaskEndpoints(t *testing.T) {
	payload, err := Specification()
	if err != nil {
		t.Fatalf("specification: %v", err)
	}
	var document struct {
		Paths map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(payload, &document); err != nil {
		t.Fatalf("specification is not JSON: %v", err)
	}
	for _, path := range []string{
		"/console/api/projects/{project_id}/tasks",
		"/console/api/projects/{project_id}/tasks/{task_id}",
		"/console/api/projects/{project_id}/tasks/{task_id}/events",
		"/console/api/projects/{project_id}/tasks/{task_id}/coverage",
		"/console/api/projects/{project_id}/tasks/{task_id}/bundle",
		"/console/api/projects/{project_id}/tasks/{task_id}/redactions",
		"/console/api/projects/{project_id}/agents",
		"/console/api/projects/{project_id}/agent-instances",
		"/console/api/projects/{project_id}/lineage/health",
	} {
		if _, found := document.Paths[path]; !found {
			t.Fatalf("path %q is missing from the contract", path)
		}
	}
	if _, found := document.Paths["/console/api/projects/{project_id}/conversations/{session_id}"]; found {
		t.Fatal("the removed conversation tree endpoint is still declared")
	}
}

// TestCallFilterEnumsTrackClassify keeps the OpenAPI enum tags honest: every advertised value must be
// accepted by the classifier, and every classifier value must be advertised.
func TestCallFilterEnumsTrackClassify(t *testing.T) {
	assertEnum(t, "Lane", []string{"main", "side", "auxiliary"}, func(value string) bool { return classify.Lane(value).Valid() })
	assertEnum(t, "Operation", []string{
		"generation", "count_tokens", "models", "model", "responses_retrieve",
		"responses_input_items", "responses_cancel", "responses_delete", "embeddings", "moderations",
	}, func(value string) bool { return classify.Operation(value).Valid() })
	assertEnum(t, "Purpose", []string{
		"chat", "subagent", "compaction", "title", "memory", "count_tokens", "model_list",
		"embedding", "moderation", "unknown",
	}, func(value string) bool { return classify.Purpose(value).Valid() })
	assertEnum(t, "Outcome", []string{
		"ok", "blocked", "rejected", "client_error", "upstream_error", "unsupported", "not_found",
		"rate_limited", "cancelled", "internal_error",
	}, func(value string) bool { return classify.Outcome(value).Valid() })
}

func assertEnum(t *testing.T, field string, expected []string, valid func(string) bool) {
	t.Helper()
	structField, found := reflect.TypeOf(CallView{}).FieldByName(field)
	if !found {
		t.Fatalf("listCallsInput has no %s field", field)
	}
	tag := structField.Tag.Get("enum")
	values := strings.Split(tag, ",")
	if len(values) != len(expected) {
		t.Fatalf("%s enum = %q, want %q", field, tag, expected)
	}
	seen := map[string]bool{}
	for _, value := range values {
		if !valid(value) {
			t.Fatalf("%s advertises a value classify rejects: %q", field, value)
		}
		seen[value] = true
	}
	for _, value := range expected {
		if !seen[value] {
			t.Fatalf("%s is missing %q", field, value)
		}
	}
}

// TestQueryParametersAreDeclared guards the contract against a handler reading a query parameter
// that the generated client cannot express.
func TestQueryParametersAreDeclared(t *testing.T) {
	payload, err := Specification()
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Paths map[string]map[string]struct {
			Parameters []struct {
				Name string `json:"name"`
				In   string `json:"in"`
			} `json:"parameters"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(payload, &document); err != nil {
		t.Fatal(err)
	}
	required := map[string][]string{
		"/console/api/channels":                     {"include_deleted"},
		"/console/api/models":                       {"provider_id", "unassociated", "include_deleted"},
		"/console/api/projects/{project_id}/routes": {"include_deleted"},
		"/console/api/providers":                    {"include_deleted"},
		"/console/api/configuration/impact":         {"channel_id", "model_id", "provider_id"},
		"/console/api/projects/{project_id}/calls":  {"state", "lane", "purpose", "outcome", "min_severity", "task_id", "agent_instance_id"},
		"/console/api/projects/{project_id}/tasks":  {"state", "agent_key_id", "kind", "min_severity"},
	}
	for path, names := range required {
		operation, found := document.Paths[path]["get"]
		if !found {
			t.Fatalf("%s has no GET operation", path)
		}
		declared := map[string]bool{}
		for _, parameter := range operation.Parameters {
			if parameter.In == "query" {
				declared[parameter.Name] = true
			}
		}
		for _, name := range names {
			if !declared[name] {
				t.Errorf("%s does not declare query parameter %q", path, name)
			}
		}
	}
}

func TestEveryOperationDeclaresCsrfHeaderAndRole(t *testing.T) {
	payload, err := Specification()
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Paths map[string]map[string]struct {
			Role       string `json:"x-safeagent-role"`
			Parameters []struct {
				Name     string `json:"name"`
				In       string `json:"in"`
				Required bool   `json:"required"`
			} `json:"parameters"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(payload, &document); err != nil {
		t.Fatal(err)
	}
	for path, item := range document.Paths {
		for method, operation := range item {
			switch method {
			case "get", "post", "put", "delete", "patch":
			default:
				continue
			}
			if operation.Role == "" {
				t.Errorf("%s %s declares no minimum role", method, path)
			}
			if method == "get" {
				continue
			}
			declared := false
			for _, parameter := range operation.Parameters {
				if parameter.Name == requestMarker && parameter.In == "header" && parameter.Required {
					declared = true
				}
			}
			if !declared {
				t.Errorf("%s %s does not require the %s header", method, path, requestMarker)
			}
		}
	}
}
