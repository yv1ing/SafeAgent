//go:build integration

package pipeline_test

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/capability"
	"github.com/yv1ing/SafeAgent/internal/llm/provider"
	"github.com/yv1ing/SafeAgent/internal/pipeline"
	"github.com/yv1ing/SafeAgent/internal/platform/limit"
	"github.com/yv1ing/SafeAgent/internal/platform/routing"
	"github.com/yv1ing/SafeAgent/internal/platform/signing"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
	"github.com/yv1ing/SafeAgent/internal/testkit"
)

func integrationStore(t *testing.T) *repository.Store {
	t.Helper()
	dsn := os.Getenv("SAFEAGENT_TEST_DATABASE")
	if dsn == "" {
		t.Skip("SAFEAGENT_TEST_DATABASE is not set")
	}
	store := repository.Open(dsn, []byte(testkit.InstanceSecret), signing.New("integration", ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))))
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.DB.ExecContext(context.Background(), `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	if err := store.Prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	return store
}

func TestLineageAssignsLinkedCallsToOneTask(t *testing.T) {
	ctx := context.Background()
	store := integrationStore(t)
	project, err := store.CreateProject(ctx, &entity.Project{Name: "lineage", RetentionDays: 30, CoverageThreshold: 0.9, CreatedAt: time.Now().UTC()}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateAgentKey(ctx, project.ID, "agent", "agent-key", 0, 0, 0, "agent", true); err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"id": "chatcmpl-test", "object": "chat.completion", "created": time.Now().Unix(), "model": "gpt-test",
			"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": "hi"}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 2, "total_tokens": 12},
		})
	}))
	defer upstream.Close()
	registry := testkit.ProviderRegistryWithTransport("openai_chat", upstream.URL, provider.TransportAuto)
	spec, _ := registry.Get("test")
	endpoints, _ := provider.MarshalEndpoints(spec)
	channel := &entity.Channel{Name: "test", BaseURL: upstream.URL, AllowPrivateNetwork: true, Enabled: true}
	models := []*entity.Model{{UpstreamName: "gpt-test", Kind: entity.ModelGeneration, Enabled: true}}
	keys := []entity.ChannelKey{{Label: "key", Secret: "upstream-key"}}
	providerRow := &entity.Provider{Label: "test", Endpoints: endpoints, Enabled: true}
	if err := store.CreateChannelBundle(ctx, providerRow, channel, models, keys); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateRoute(ctx, &entity.Route{ProjectID: project.ID, Name: "gpt-test", Enabled: true}, []entity.RouteTarget{{
		ChannelID: channel.ID, ModelID: models[0].ID, Format: "openai_chat", Priority: 1, Weight: 1, Enabled: true,
	}}, nil); err != nil {
		t.Fatal(err)
	}
	lineage := pipeline.New(store, []byte(testkit.InstanceSecret), pipeline.Options{
		Providers: registry, Selector: routing.NewSelector(routing.NewBreakers(nil), routing.NewKeyPool(nil), routing.NewSticky(nil), 3),
		Limiter: limit.New(nil), Settings: pipeline.Settings{MaxRequestBytes: 1 << 20, MaxResponseBytes: 1 << 20, MaxStreamBytes: 1 << 20, StreamIdle: 5 * time.Second},
		Issuer: capability.NewIssuer(signing.New("integration", ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)))),
	})
	header := http.Header{"Authorization": {"Bearer agent-key"}, "Content-Type": {"application/json"}}
	first := &recorder{httptest.NewRecorder()}
	lineage.Serve(ctx, pipeline.Request{Kind: "openai_chat", Header: header, Body: []byte(`{"model":"gpt-test","messages":[{"role":"user","content":"remember BLUE"}]}`)}, first)
	if first.Code != 200 {
		t.Fatalf("first status=%d body=%s", first.Code, first.Body)
	}
	second := &recorder{httptest.NewRecorder()}
	lineage.Serve(ctx, pipeline.Request{Kind: "openai_chat", Header: header, Body: []byte(`{"model":"gpt-test","messages":[{"role":"user","content":"remember BLUE"},{"role":"assistant","content":"hi"},{"role":"user","content":"what color?"}]}`)}, second)
	if second.Code != 200 {
		t.Fatalf("second status=%d body=%s", second.Code, second.Body)
	}
	calls, err := store.Calls(ctx, project.ID, repository.CallFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 {
		t.Fatalf("calls=%d", len(calls))
	}
	if calls[0].TaskID == "" || calls[0].TaskID != calls[1].TaskID {
		t.Fatalf("linked calls disagree on task: %+v", calls)
	}
	if calls[0].AgentInstanceID == "" || calls[0].AgentInstanceID != calls[1].AgentInstanceID {
		t.Fatalf("linked main-agent calls disagree on instance: %+v", calls)
	}
	parent, child := calls[0], calls[1]
	if parent.ParentCallID != "" {
		parent, child = child, parent
	}
	if parent.ConversationHash == "" || child.HistoryPrefix != parent.ConversationHash {
		t.Fatalf("the follow-up history prefix does not match the parent conversation: parent=%q child=%q", parent.ConversationHash, child.HistoryPrefix)
	}
	turns, err := store.TurnsOfTask(ctx, project.ID, calls[0].TaskID)
	if err != nil {
		t.Fatal(err)
	}
	goals := map[string]bool{}
	for _, turn := range turns {
		goals[turn.Goal] = true
	}
	if !goals["remember BLUE"] || !goals["what color?"] {
		t.Fatalf("turn goals=%v, want each turn to carry its own user input", goals)
	}
	task, err := store.Task(ctx, project.ID, calls[0].TaskID)
	if err != nil || task.CoverageThreshold != 0.9 {
		t.Fatalf("task=%+v err=%v", task, err)
	}
	assignments, err := store.AssignmentsOfCalls(ctx, project.ID, []string{calls[0].ID, calls[1].ID})
	if err != nil || len(assignments) != 2 {
		t.Fatalf("assignments=%+v err=%v", assignments, err)
	}
	for _, assignment := range assignments {
		if assignment.TaskID != calls[0].TaskID || assignment.RuleVersion == "" {
			t.Fatalf("assignment=%+v", assignment)
		}
	}
	if err := store.CloseTask(ctx, project.ID, calls[0].TaskID, "admin"); err != nil {
		t.Fatal(err)
	}
	task, err = store.Task(ctx, project.ID, calls[0].TaskID)
	if err != nil || task.State != "ended" {
		t.Fatalf("task=%+v err=%v", task, err)
	}
}

func TestToolResultClosesTheOwningInstance(t *testing.T) {
	ctx := context.Background()
	store := integrationStore(t)
	project, err := store.CreateProject(ctx, &entity.Project{Name: "tool-lineage", RetentionDays: 30, CoverageThreshold: 0.9, CreatedAt: time.Now().UTC()}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateAgentKey(ctx, project.ID, "agent", "agent-key", 0, 0, 0, "agent", true); err != nil {
		t.Fatal(err)
	}
	var requests int
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests++
		writer.Header().Set("Content-Type", "application/json")
		if requests == 1 {
			_ = json.NewEncoder(writer).Encode(map[string]any{
				"id": "chatcmpl-tool", "object": "chat.completion", "created": time.Now().Unix(), "model": "gpt-test",
				"choices": []any{map[string]any{"index": 0, "message": map[string]any{
					"role": "assistant", "content": nil,
					"tool_calls": []any{map[string]any{"id": "call_1", "type": "function", "function": map[string]any{"name": "read_file", "arguments": `{"path":"a.txt"}`}}},
				}, "finish_reason": "tool_calls"}},
				"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 2, "total_tokens": 12},
			})
			return
		}
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"id": "chatcmpl-done", "object": "chat.completion", "created": time.Now().Unix(), "model": "gpt-test",
			"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": "done"}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 2, "total_tokens": 12},
		})
	}))
	defer upstream.Close()
	registry := testkit.ProviderRegistryWithTransport("openai_chat", upstream.URL, provider.TransportAuto)
	spec, _ := registry.Get("test")
	endpoints, _ := provider.MarshalEndpoints(spec)
	channel := &entity.Channel{Name: "test", BaseURL: upstream.URL, AllowPrivateNetwork: true, Enabled: true}
	models := []*entity.Model{{UpstreamName: "gpt-test", Kind: entity.ModelGeneration, Enabled: true}}
	keys := []entity.ChannelKey{{Label: "key", Secret: "upstream-key"}}
	if err := store.CreateChannelBundle(ctx, &entity.Provider{Label: "test", Endpoints: endpoints, Enabled: true}, channel, models, keys); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateRoute(ctx, &entity.Route{ProjectID: project.ID, Name: "gpt-test", Enabled: true}, []entity.RouteTarget{{
		ChannelID: channel.ID, ModelID: models[0].ID, Format: "openai_chat", Priority: 1, Weight: 1, Enabled: true,
	}}, nil); err != nil {
		t.Fatal(err)
	}
	service := pipeline.New(store, []byte(testkit.InstanceSecret), pipeline.Options{
		Providers: registry, Selector: routing.NewSelector(routing.NewBreakers(nil), routing.NewKeyPool(nil), routing.NewSticky(nil), 3),
		Limiter: limit.New(nil), Settings: pipeline.Settings{MaxRequestBytes: 1 << 20, MaxResponseBytes: 1 << 20, MaxStreamBytes: 1 << 20, StreamIdle: 5 * time.Second, AutoApproveTools: true},
		Issuer: capability.NewIssuer(signing.New("integration", ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)))),
	})
	header := http.Header{"Authorization": {"Bearer agent-key"}, "Content-Type": {"application/json"}}
	first := &recorder{httptest.NewRecorder()}
	service.Serve(ctx, pipeline.Request{Kind: "openai_chat", Header: header, Body: []byte(`{"model":"gpt-test","messages":[{"role":"user","content":"read a.txt"}],"tools":[{"type":"function","function":{"name":"read_file","description":"read","parameters":{"type":"object","properties":{"path":{"type":"string"}}}}}]}`)}, first)
	if first.Code != 200 {
		t.Fatalf("first status=%d body=%s", first.Code, first.Body)
	}
	second := &recorder{httptest.NewRecorder()}
	service.Serve(ctx, pipeline.Request{Kind: "openai_chat", Header: header, Body: []byte(`{"model":"gpt-test","messages":[{"role":"user","content":"read a.txt"},{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}}]},{"role":"tool","tool_call_id":"call_1","content":"file data"}],"tools":[{"type":"function","function":{"name":"read_file","description":"read","parameters":{"type":"object","properties":{"path":{"type":"string"}}}}}]}`)}, second)
	if second.Code != 200 {
		t.Fatalf("second status=%d body=%s", second.Code, second.Body)
	}
	calls, err := store.Calls(ctx, project.ID, repository.CallFilter{Limit: 10})
	if err != nil || len(calls) != 2 {
		t.Fatalf("calls=%+v err=%v", calls, err)
	}
	if calls[0].TaskID != calls[1].TaskID || calls[0].AgentInstanceID != calls[1].AgentInstanceID {
		t.Fatalf("tool continuation left the task or instance: %+v", calls)
	}
	tool, err := store.ToolCallByToolCall(ctx, project.ID, calls[0].TaskID, "call_1")
	if err != nil {
		t.Fatal(err)
	}
	if tool.AgentInstanceID != calls[0].AgentInstanceID || tool.Lifecycle != "executed" {
		t.Fatalf("tool=%+v", tool)
	}
	results, err := store.ToolResultsOfTask(ctx, project.ID, calls[0].TaskID)
	if err != nil || len(results) != 1 || results[0].Status != "matched" || results[0].MatchedToolCallID != tool.ID {
		t.Fatalf("results=%+v err=%v", results, err)
	}
	if err := store.CloseTask(ctx, project.ID, calls[0].TaskID, "admin"); err != nil {
		t.Fatal(err)
	}
	third := &recorder{httptest.NewRecorder()}
	service.Serve(ctx, pipeline.Request{Kind: "openai_chat", Header: header, Body: []byte(`{"model":"gpt-test","messages":[{"role":"user","content":"read a.txt"},{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}}]},{"role":"tool","tool_call_id":"call_1","content":"file data"}],"tools":[{"type":"function","function":{"name":"read_file","description":"read","parameters":{"type":"object","properties":{"path":{"type":"string"}}}}}]}`)}, third)
	if third.Code != 200 {
		t.Fatalf("result after owner close status=%d body=%s", third.Code, third.Body)
	}
	results, err = store.ToolResultsOfTask(ctx, project.ID, calls[0].TaskID)
	if err != nil || len(results) != 1 || results[0].Status != "matched" || results[0].MatchedToolCallID != tool.ID {
		t.Fatalf("the closed task must keep exactly its original result: %+v err=%v", results, err)
	}
	after, err := store.Calls(ctx, project.ID, repository.CallFilter{Limit: 10})
	if err != nil || len(after) != 3 {
		t.Fatalf("calls after close=%+v err=%v", after, err)
	}
	if after[0].TaskID == calls[0].TaskID || after[0].AgentInstanceID == calls[0].AgentInstanceID {
		t.Fatalf("a call after the task closed must start a new task and instance: %+v", after[0])
	}
	newResults, err := store.ToolResultsOfTask(ctx, project.ID, after[0].TaskID)
	if err != nil || len(newResults) != 1 || newResults[0].Status != "unmatched" || newResults[0].MatchedToolCallID != "" {
		t.Fatalf("a result received after the owner closed must stay unmatched: %+v err=%v", newResults, err)
	}
}
