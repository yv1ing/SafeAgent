package control

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yv1ing/SafeAgent/internal/llm/provider"
)

func TestFetchModelsFollowsPaginationAndRejectsALoop(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Query().Get("after") == "" {
			_, _ = writer.Write([]byte(`{"data":[{"id":"a"}],"has_more":true,"last_id":"a"}`))
			return
		}
		_, _ = writer.Write([]byte(`{"data":[{"id":"b"}]}`))
	}))
	defer server.Close()
	endpoint := provider.EndpointSpec{Discovery: provider.DiscoverySpec{Path: "/models", Shape: provider.DiscoveryOpenAI}}
	names, err := fetchModels(context.Background(), endpoint, server.URL+"/models", "", nil, true)
	if err != nil || len(names) != 2 || names[0] != "a" || names[1] != "b" {
		t.Fatalf("names=%v err=%v", names, err)
	}

	loop := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = writer.Write([]byte(`{"data":[{"id":"a"}],"has_more":true,"last_id":"a"}`))
	}))
	defer loop.Close()
	if _, err := fetchModels(context.Background(), endpoint, loop.URL+"/models", "", nil, true); err == nil {
		t.Fatal("a repeated continuation token was accepted")
	}
}
