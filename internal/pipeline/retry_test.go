package pipeline_test

import (
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/pipeline"
	"github.com/yv1ing/SafeAgent/internal/testkit"
)

func TestConnectionFailureIsRetriedInPlace(t *testing.T) {
	var attempts int
	rig := newRig(t, func(testkit.Received) testkit.Reply {
		attempts++
		if attempts == 1 {
			return testkit.Reply{Close: true}
		}
		return testkit.Reply{Frames: testkit.ChatText("hi")}
	})
	writer := rig.chat(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`)
	if writer.Code != 200 {
		t.Fatalf("status=%d body=%s", writer.Code, writer.Body)
	}
	if attempts != 2 {
		t.Fatalf("upstream attempts=%d, want 2", attempts)
	}
}

func TestConnectionFailureStopsAtAttemptLimit(t *testing.T) {
	rig := newRigSettings(t, "openai_chat", func(testkit.Received) testkit.Reply {
		return testkit.Reply{Close: true}
	}, pipeline.Settings{
		MaxRequestBytes: 1 << 20, MaxResponseBytes: 1 << 20, MaxStreamBytes: 1 << 20,
		StreamIdle: time.Second, MaxAttempts: 2,
	})
	writer := rig.chat(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`)
	if writer.Code != 502 {
		t.Fatalf("status=%d body=%s", writer.Code, writer.Body)
	}
	if attempts := len(rig.upstream.Requests()); attempts != 2 {
		t.Fatalf("upstream attempts=%d, want 2", attempts)
	}
}
