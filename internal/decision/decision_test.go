package decision_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yv1ing/SafeAgent/internal/decision"
)

func TestTypeSafeAdapterSendsTheAuthorizationQuestion(t *testing.T) {
	var received map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if err := json.NewDecoder(request.Body).Decode(&received); err != nil {
			t.Errorf("decode: %v", err)
		}
		_, _ = writer.Write([]byte(`{"model":"jev-1.13.0","answers":{"authorized":{"type":"noul","noul":0.2}},"usage":{"input_tokens":12,"output_tokens":4}}`))
	}))
	defer server.Close()
	client, err := decision.NewClient(decision.Config{Kind: decision.KindTypeSafe, Endpoint: server.URL, Model: "jev-test", AllowPrivate: true})
	if err != nil {
		t.Fatal(err)
	}
	answers, usage, err := client.Ask(context.Background(), decision.State{CallID: "call_1", Turns: []decision.Turn{}}, []decision.Question{decision.AuthorizationQuestion()})
	if err != nil {
		t.Fatal(err)
	}
	if usage.Total() != 16 || answers["authorized"].Probability != 0.2 || answers["authorized"].ConfidenceKnown {
		t.Fatalf("unexpected answers: %+v %+v", answers, usage)
	}
	if received["model"] != "jev-test" {
		t.Fatalf("the pinned model was not sent: %+v", received)
	}
	questions, ok := received["questions"].(map[string]any)
	if !ok || len(questions) != 1 {
		t.Fatalf("one authorization question must be sent as a map: %+v", received["questions"])
	}
	authorized, _ := questions["authorized"].(map[string]any)
	if authorized["type"] != "noul" || authorized["instructions"] == "" {
		t.Fatalf("the authorization question is not in System One form: %+v", authorized)
	}
}

func TestNoulProbabilityCarriesNoConfidence(t *testing.T) {
	answer, err := decision.InterpretAuthorization(decision.Answers{
		"authorized": {Probability: 0.9},
	})
	if err != nil {
		t.Fatal(err)
	}
	if answer.Probability != 0.9 || answer.ConfidenceKnown {
		t.Fatalf("a Noul answer must keep its probability without inventing confidence: %+v", answer)
	}
}

func TestOpenAIAdapterReadsTheJSONAnswer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		content, _ := json.Marshal(map[string]any{
			"answers": map[string]any{"authorized": map[string]any{"probability": 0.05, "confidence": 0.9}},
		})
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":` + string(mustJSON(string(content))) + `}}],"usage":{"prompt_tokens":20,"completion_tokens":5}}`))
	}))
	defer server.Close()
	client, err := decision.NewClient(decision.Config{Kind: decision.KindOpenAI, Endpoint: server.URL, Model: "m", AllowPrivate: true})
	if err != nil {
		t.Fatal(err)
	}
	answers, usage, err := client.Ask(context.Background(), decision.State{Turns: []decision.Turn{}}, []decision.Question{decision.AuthorizationQuestion()})
	if err != nil {
		t.Fatal(err)
	}
	answer, err := decision.InterpretAuthorization(answers)
	if err != nil || answer.Probability != 0.05 || !answer.ConfidenceKnown {
		t.Fatalf("unexpected authorization: %+v %v", answer, err)
	}
	if usage.Total() != 25 {
		t.Fatalf("provider usage was not read: %+v", usage)
	}
}

func TestPrivateEndpointRequiresExplicitPermission(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	if _, err := decision.NewClient(decision.Config{Kind: decision.KindTypeSafe, Endpoint: server.URL, Model: "m"}); err == nil {
		t.Fatal("a loopback endpoint must be rejected by default")
	}
	if _, err := decision.NewClient(decision.Config{Kind: decision.KindTypeSafe, Endpoint: server.URL, Model: "m", AllowPrivate: true}); err != nil {
		t.Fatalf("an explicitly allowed private endpoint must be accepted: %v", err)
	}
}

func mustJSON(value string) []byte {
	encoded, _ := json.Marshal(value)
	return encoded
}
