package pipeline

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/yv1ing/SafeAgent/internal/llm/model"
	"github.com/yv1ing/SafeAgent/internal/platform/routing"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

func TestRejectedFieldNeedsAnUnsupportedComplaint(t *testing.T) {
	cases := map[string]string{
		`{"error":{"message":"The reasoning_text in the thinking mode must be passed back to the API.","param":null}}`: "",
		`{"error":{"message":"The reasoning_content in the thinking mode must be passed back to the API."}}`:           "",
		`{"error":{"message":"Unsupported parameter: 'thinking' is not supported with this model."}}`:                  "thinking",
		`{"error":{"message":"thinking is not supported","param":"thinking"}}`:                                         "thinking",
		`{"error":{"message":"Unknown parameter: tools","param":"tools"}}`:                                             "tools",
		`{"error":{"message":"unsupported parameter: top_k"}}`:                                                         "top_k",
		`{"error":{"message":"reasoning_effort is not supported"}}`:                                                    "thinking",
		`{"error":{"message":"The tool output was rejected"}}`:                                                         "",
		`{"error":{"message":"Unsupported value: 'temperature' does not support 2"}}`:                                  "",
	}
	for payload, expected := range cases {
		if got := rejectedField([]byte(payload)); got != expected {
			t.Fatalf("%s: want %q, got %q", payload, expected, got)
		}
	}
}

func TestProviderMessageAndSentence(t *testing.T) {
	cases := map[string]string{
		`{"error":" plain reason "}`:              "plain reason",
		`{"error":{"message":" nested reason "}}`: "nested reason",
		`{"message":" top-level reason "}`:        "top-level reason",
		`not json`:                                "",
		`{"error":{"code":"x"}}`:                  "",
	}
	for payload, want := range cases {
		if got := providerMessage([]byte(payload)); got != want {
			t.Fatalf("%s => %q, want %q", payload, got, want)
		}
	}
	if sentence("") != "" || sentence("already.") != "already." || sentence(" text ") != "text." {
		t.Fatal("sentence normalization is wrong")
	}
}

func TestRetryAfterAndCoolingBounds(t *testing.T) {
	if got := retryAfter(""); got != time.Minute {
		t.Fatalf("empty retry-after = %v", got)
	}
	if got := retryAfter("30"); got != 30*time.Second {
		t.Fatalf("seconds retry-after = %v", got)
	}
	if got := retryAfter("999999"); got != 10*time.Minute {
		t.Fatalf("large retry-after was not capped: %v", got)
	}
	if got := retryAfter("bad"); got != time.Minute {
		t.Fatalf("invalid retry-after = %v", got)
	}
	past := time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat)
	if got := retryAfter(past); got != time.Second {
		t.Fatalf("past retry-after = %v", got)
	}
	future := time.Now().Add(2 * time.Minute).UTC().Format(http.TimeFormat)
	if got := retryAfter(future); got <= 0 || got > 10*time.Minute {
		t.Fatalf("future retry-after = %v", got)
	}
	if capCooling(0) != time.Second || capCooling(time.Hour) != 10*time.Minute {
		t.Fatal("capCooling bounds are wrong")
	}
}

func TestUTF8TruncationHelpers(t *testing.T) {
	if got := truncate("abcdef", 3); got != "abc…" {
		t.Fatalf("truncate = %q", got)
	}
	if got := truncate("éé", 1); got != "…" {
		t.Fatalf("truncate split rune = %q", got)
	}
	if !utf8.ValidString(truncate("aé", 2)) {
		t.Fatalf("truncate produced invalid UTF-8: %q", truncate("aé", 2))
	}
	if got := truncateBytes("aé", 2); got != "a" || truncateBytes("aé", 0) != "" {
		t.Fatalf("truncateBytes = %q / %q", truncateBytes("aé", 2), truncateBytes("aé", 0))
	}
	if got := truncatePolicyText("aé", 2); got != "aé" {
		t.Fatalf("truncatePolicyText = %q", got)
	}
	if truncatePolicyText("abc", 0) != "" || truncatePolicyText("abc", 5) != "abc" {
		t.Fatal("truncatePolicyText limits are wrong")
	}
}

func TestHeaderMergingAndReservedHeaders(t *testing.T) {
	target := http.Header{}
	mergeHeaders(target, http.Header{"Anthropic-Beta": {"one"}})
	mergeHeaders(target, http.Header{"Anthropic-Beta": {"two"}, "X-Custom": {"first", "second"}})
	if target.Get("Anthropic-Beta") != "one,two" || len(target.Values("X-Custom")) != 1 || target.Get("X-Custom") != "second" {
		t.Fatalf("merged headers = %+v", target)
	}
	for _, name := range []string{"Authorization", "X-Api-Key", "X-Goog-Api-Key", "Host", "Content-Length", "Transfer-Encoding", "Connection", "Cookie", "X-SafeAgent-Model"} {
		if !isReservedHeader(name) {
			t.Fatalf("%s must be reserved", name)
		}
	}
	if isReservedHeader("X-Custom") {
		t.Fatal("ordinary header was reserved")
	}
	request, err := http.NewRequest(http.MethodPost, "https://example.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Anthropic-Beta", "channel")
	channel := &entity.Channel{Headers: map[string]string{
		"X-Channel": "channel", "Authorization": "ignored", "Anthropic-Beta": "channel-beta",
	}}
	applyHeaders(request, channel, http.Header{
		"X-Client": {"forwarded"}, "Anthropic-Beta": {"client"},
	})
	if request.Header.Get("X-Client") != "forwarded" || request.Header.Get("X-Channel") != "channel" || request.Header.Get("Authorization") != "" || request.Header.Get("Anthropic-Beta") != "channel-beta" {
		t.Fatalf("applied headers = %+v", request.Header)
	}
}

func TestUpstreamFailureClassification(t *testing.T) {
	pipeline := &Pipeline{selector: routing.NewSelector(routing.NewBreakers(nil), routing.NewKeyPool(nil), routing.NewSticky(nil), 3)}
	channel := &entity.Channel{ID: "channel_1"}
	key := routing.Key{ID: "key_1"}
	cases := []struct {
		status int
		header http.Header
		body   string
		class  model.FailureClass
		code   string
	}{
		{401, nil, "", model.ClassAuth, "upstream_auth_failed"},
		{403, nil, "", model.ClassRejected, "upstream_forbidden"},
		{429, http.Header{"Retry-After": {"60"}}, "", model.ClassRateLimit, "upstream_rate_limited"},
		{500, nil, "", model.ClassTransient, "upstream_server_error"},
		{408, nil, "", model.ClassTransient, "upstream_server_error"},
		{400, nil, `{"error":{"message":"bad"}}`, model.ClassRejected, "upstream_rejected"},
	}
	for _, test := range cases {
		response := &http.Response{StatusCode: test.status, Header: test.header, Body: io.NopCloser(strings.NewReader(test.body))}
		failure, _ := pipeline.upstreamFailure(response, channel, key)
		if failure.Class != test.class || failure.Code != test.code {
			t.Fatalf("status %d => %+v, want %s/%s", test.status, failure, test.class, test.code)
		}
	}
	response := &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"unsupported parameter: top_k"}}`))}
	failure, field := pipeline.upstreamFailure(response, channel, key)
	if failure.Class != model.ClassRejected || field != "top_k" {
		t.Fatalf("rejected field = %+v %q", failure, field)
	}
}
