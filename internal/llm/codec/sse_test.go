package codec_test

import (
	"strings"
	"testing"

	"github.com/yv1ing/SafeAgent/internal/llm/codec"
)

func TestFrameEncodingSplitsEveryDataLine(t *testing.T) {
	encoded, err := (codec.Frame{Event: "message", Data: []byte("first\nsecond")}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	text := string(encoded)
	if !strings.Contains(text, "event: message\ndata: first\ndata: second\n\n") {
		t.Fatalf("multiline data was not encoded as separate data lines: %q", text)
	}
	reader, err := codec.NewReader(strings.NewReader(text), 1024)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := reader.Next()
	if err != nil {
		t.Fatal(err)
	}
	if frame.Event != "message" || string(frame.Data) != "first\nsecond" {
		t.Fatalf("round trip frame = %+v", frame)
	}
}
