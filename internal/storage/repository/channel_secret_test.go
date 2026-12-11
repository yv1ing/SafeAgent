package repository

import (
	"testing"

	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

func TestChannelHeadersAreSealedAtRest(t *testing.T) {
	store := &Store{EncryptionKey: []byte("0123456789abcdef0123456789abcdef")}
	channel := &entity.Channel{ID: "channel_1", Headers: map[string]string{"X-Custom-Secret": "value"}}
	if err := store.sealChannelHeaders(channel); err != nil {
		t.Fatal(err)
	}
	if channel.HeadersSealed == "" || len(channel.Headers) != 0 {
		t.Fatalf("headers were not sealed: %+v", channel)
	}
	if err := store.openChannel(channel); err != nil {
		t.Fatal(err)
	}
	if channel.Headers["X-Custom-Secret"] != "value" {
		t.Fatalf("headers=%v", channel.Headers)
	}
	channel.ID = "channel_2"
	if err := store.openChannel(channel); err == nil {
		t.Fatal("sealed headers opened under another channel id")
	}
}
