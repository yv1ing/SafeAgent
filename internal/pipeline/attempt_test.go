package pipeline_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/pipeline"
	"github.com/yv1ing/SafeAgent/internal/testkit"
)

func (rig *rig) chatWith(ctx context.Context, body string) *recorder {
	writer := &recorder{httptest.NewRecorder()}
	rig.pipeline.Serve(ctx, pipeline.Request{
		Kind: "openai_chat", Header: http.Header{"Authorization": {"Bearer agent-key"}}, Body: []byte(body),
	}, writer)
	return writer
}

func TestCompletedCallClosesItsAttempt(t *testing.T) {
	rig := newRig(t, func(testkit.Received) testkit.Reply {
		return testkit.Reply{Frames: testkit.ChatText("hi")}
	})
	response := rig.chat(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`)
	if response.Code != 200 {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	if len(rig.store.Calls) != 1 {
		t.Fatalf("calls=%d", len(rig.store.Calls))
	}
	rows := rig.store.AttemptRows[rig.store.Calls[0].ID]
	if len(rows) != 1 || rows[1] == nil || rows[1].Result != "succeeded" {
		t.Fatalf("attempt rows=%+v", rows)
	}
}

func TestFailoverClosesEveryAttempt(t *testing.T) {
	var requests int
	rig := newRig(t, func(testkit.Received) testkit.Reply {
		requests++
		if requests == 1 {
			return testkit.Reply{Close: true}
		}
		return testkit.Reply{Frames: testkit.ChatText("hi")}
	})
	response := rig.chat(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`)
	if response.Code != 200 {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	if len(rig.store.Calls) != 1 {
		t.Fatalf("calls=%d", len(rig.store.Calls))
	}
	rows := rig.store.AttemptRows[rig.store.Calls[0].ID]
	if len(rows) != 2 {
		t.Fatalf("attempt rows=%+v", rows)
	}
	if rows[1].Result != "failed" || rows[1].ErrorCode != "upstream_unreachable" {
		t.Fatalf("failed attempt=%+v", rows[1])
	}
	if rows[2].Result != "succeeded" {
		t.Fatalf("successful attempt=%+v", rows[2])
	}
}

func TestClientCancellationClosesItsAttemptAsCancelled(t *testing.T) {
	started := make(chan struct{})
	var once sync.Once
	rig := newRig(t, func(testkit.Received) testkit.Reply {
		once.Do(func() { close(started) })
		return testkit.Reply{Frames: []testkit.Frame{{
			Wait: 200 * time.Millisecond,
			Data: `{"id":"c1","model":"m","choices":[{"index":0,"delta":{"content":"hi"}}]}`,
		}}}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-started
		cancel()
	}()
	rig.chatWith(ctx, `{"model":"gpt-5","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if len(rig.store.Calls) != 1 {
		t.Fatalf("calls=%d", len(rig.store.Calls))
	}
	call := rig.store.Calls[0]
	rows := rig.store.AttemptRows[call.ID]
	if len(rows) != 1 || rows[1] == nil || rows[1].Result != "cancelled" {
		t.Fatalf("attempt rows=%+v", rows)
	}
	if call.State != "cancelled" {
		t.Fatalf("call state=%s outcome=%s", call.State, call.Outcome)
	}
}

func TestNonStreamReadCancellationDoesNotFailTheAttempt(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusOK)
		if flusher, ok := writer.(http.Flusher); ok {
			flusher.Flush()
		}
		close(started)
		<-request.Context().Done()
	}))
	defer server.Close()
	rig := newRig(t, func(testkit.Received) testkit.Reply {
		return testkit.Reply{Frames: testkit.ChatText("unused")}
	})
	rig.store.Channel[0].BaseURL = server.URL
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-started
		cancel()
	}()
	rig.chatWith(ctx, `{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`)
	if len(rig.store.Calls) != 1 {
		t.Fatalf("calls = %+v", rig.store.Calls)
	}
	call := rig.store.Calls[0]
	if call.State != "cancelled" || call.Outcome != "cancelled" {
		t.Fatalf("cancelled read call = %+v", call)
	}
	if health := rig.selector.Health("channel_1", "model_1", "openai_chat"); health.State != "closed" || health.Failures != 0 {
		t.Fatalf("client cancellation affected the breaker: %+v", health)
	}
}
