package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMessagesInputCountsCacheReadsAndWritesOnce(t *testing.T) {
	const usage = `{"input_tokens":5,"cache_read_input_tokens":30,"cache_creation_input_tokens":7,"output_tokens":2}`
	jsonResult := validateJSON("messages", strings.NewReader(`{"content":[{"type":"text","text":"OK"}],"usage":`+usage+`}`))
	body := strings.Join([]string{
		`data: {"type":"message_start","message":{"usage":` + usage + `}}`,
		`data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"OK"}}`,
		`data: {"type":"message_delta","usage":` + usage + `}`,
		`data: {"type":"message_stop"}`,
	}, "\n")
	streamResult := validateStream("messages", strings.NewReader(body))
	for _, result := range []outcome{jsonResult, streamResult} {
		if !result.ok || result.promptTokens != 42 || result.completionTokens != 2 {
			t.Fatalf("incorrect usage: %+v", result)
		}
	}
}

func TestValidateStreamAcceptsTextAndTerminalEvent(t *testing.T) {
	body := strings.Join([]string{
		`data: {"choices":[{"delta":{"content":"OK"},"finish_reason":null}]}`,
		`data: {"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":8,"completion_tokens":1}}`,
		`data: [DONE]`,
		``,
	}, "\n")
	got := validateStream("chat", strings.NewReader(body))
	if !got.ok {
		t.Fatalf("expected a valid stream, got %s: %s", got.kind, got.detail)
	}
	if got.promptTokens != 8 || got.completionTokens != 1 {
		t.Fatalf("usage = %d/%d, want 8/1", got.promptTokens, got.completionTokens)
	}
}

func TestValidateStreamRejectsMissingTerminalEvent(t *testing.T) {
	body := `data: {"choices":[{"delta":{"content":"OK"},"finish_reason":null}]}` + "\n"
	got := validateStream("chat", strings.NewReader(body))
	if got.ok || got.kind != "protocol" {
		t.Fatalf("expected a protocol failure, got %+v", got)
	}
	if !strings.Contains(got.detail, "terminal") {
		t.Fatalf("detail = %q, want a terminal-event message", got.detail)
	}
}

func TestValidateStreamRejectsMalformedFrame(t *testing.T) {
	got := validateStream("chat", strings.NewReader("data: {not json}\n"))
	if got.ok || got.kind != "protocol" {
		t.Fatalf("expected a protocol failure, got %+v", got)
	}
}

func TestValidateJSONTreatsAnEmptyCompletionAsASuccessfulEmptySample(t *testing.T) {
	body := `{"choices":[{"message":{"content":""}}],"usage":{"prompt_tokens":8,"completion_tokens":0}}`
	got := validateJSON("chat", strings.NewReader(body))
	if !got.ok || !got.empty || got.promptTokens != 8 {
		t.Fatalf("expected an empty success, got %+v", got)
	}
}

func TestValidateJSONRejectsAMalformedCompletion(t *testing.T) {
	got := validateJSON("chat", strings.NewReader(`{"choices":[]}`))
	if got.ok || got.kind != "protocol" {
		t.Fatalf("expected a protocol failure, got %+v", got)
	}
}

func TestToolCallValidationAcceptsStructuredArguments(t *testing.T) {
	messages := `{"content":[{"type":"tool_use","name":"get_weather","input":{"city":"Paris"}}]}`
	if got := validateJSON("messages", strings.NewReader(messages), "tool-call"); !got.ok {
		t.Fatalf("messages tool call rejected: %+v", got)
	}
	gemini := `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"get_weather","args":{"city":"Paris"}}}]}}]}`
	if got := validateJSON("gemini", strings.NewReader(gemini), "tool-call"); !got.ok {
		t.Fatalf("gemini tool call rejected: %+v", got)
	}
}

func TestSanitizeEndpointRemovesQuerySecrets(t *testing.T) {
	got := sanitizeEndpoint("https://provider.example/v1/chat?key=sk-secret&model=m")
	if strings.Contains(got, "sk-secret") || !strings.Contains(got, "REDACTED") {
		t.Fatalf("sanitized endpoint = %q", got)
	}
	got = sanitizeEndpoint("https://alice:secret@provider.example/v1/chat")
	if strings.Contains(got, "alice") || strings.Contains(got, "secret") || !strings.Contains(got, "REDACTED") {
		t.Fatalf("sanitized endpoint with user info = %q", got)
	}
}

func TestLatencyForReportsSpread(t *testing.T) {
	got := latencyFor([]float64{10, 20, 30, 40})
	if got.Min != 10 || got.Max != 40 || got.Mean != 25 {
		t.Fatalf("latency spread = %+v", got)
	}
	if got.StdDev <= 0 {
		t.Fatalf("stddev = %v, want a positive value", got.StdDev)
	}
}

func TestPercentileUsesNearestRank(t *testing.T) {
	values := []float64{10, 20, 30, 40}
	if got := percentile(values, 95); got != 40 {
		t.Fatalf("p95 = %v, want 40", got)
	}
	if got := percentile(values, 50); got != 20 {
		t.Fatalf("p50 = %v, want 20", got)
	}
	if got := percentile(nil, 95); got != 0 {
		t.Fatalf("empty p95 = %v, want 0", got)
	}
}

func TestEvaluateAcceptsRelativeBudget(t *testing.T) {
	baseline := loadReport{
		Stream: true, Requests: 120, Concurrency: 4, SuccessRate: 1,
		LatencyMS: latency{P95: 1000}, ThroughputRPS: 5,
		ErrorCounts: map[string]int{},
	}
	candidate := loadReport{
		Stream: true, Requests: 120, Concurrency: 4, SuccessRate: 0.995,
		LatencyMS: latency{P95: 1200}, ThroughputRPS: 4.6,
		ErrorCounts: map[string]int{},
	}
	checks := checksByName(evaluate(baseline, candidate, thresholds{
		maxP95Ratio: 1.2, maxP95AddMS: 100, minThroughput: 0.9, maxErrorDeltaPct: 0.5,
	}))
	for _, name := range []string{"same scenario", "baseline valid", "gateway errors", "error delta", "p95 latency", "throughput"} {
		item, found := checks[name]
		if !found {
			t.Fatalf("%s was not evaluated", name)
		}
		if !item.pass {
			t.Fatalf("%s failed: %s", item.name, item.detail)
		}
	}
}

func TestEvaluateRejectsLatencyAndThroughputRegression(t *testing.T) {
	baseline := loadReport{
		Stream: false, Requests: 120, Concurrency: 4, SuccessRate: 1,
		LatencyMS: latency{P95: 1000}, ThroughputRPS: 5,
		ErrorCounts: map[string]int{},
	}
	candidate := loadReport{
		Stream: false, Requests: 120, Concurrency: 4, SuccessRate: 1,
		LatencyMS: latency{P95: 2000}, ThroughputRPS: 3,
		ErrorCounts: map[string]int{},
	}
	checks := evaluate(baseline, candidate, thresholds{
		maxP95Ratio: 1.2, maxP95AddMS: 100, minThroughput: 0.9, maxErrorDeltaPct: 0.5,
	})
	failed := map[string]bool{}
	for _, item := range checks {
		if !item.pass {
			failed[item.name] = true
		}
	}
	if !failed["p95 latency"] || !failed["throughput"] {
		t.Fatalf("expected p95 and throughput failures, got %v", failed)
	}
}

func TestStrictBenchmarkChecksPointAndConfidenceBudgets(t *testing.T) {
	limit := thresholds{requireCI: true, requirePoint: true, ciSlack: 100}
	baseline := []float64{500, 500, 500, 500}
	for _, test := range []struct {
		delta   float64
		samples []float64
		pass    bool
	}{
		{400, []float64{900, 900, 900, 900}, true},
		{441, []float64{941, 941, 941, 941}, false},
		{350, []float64{850}, false},
	} {
		item := limit.latencyCheck("first token", 95, test.delta, 400, baseline, test.samples)
		if item.pass != test.pass {
			t.Errorf("pass = %t for %s, want %t", item.pass, item.detail, test.pass)
		}
	}
}

func TestEvaluateUsesTheP99UpperBoundAtSmallSamples(t *testing.T) {
	baselineSamples := make([]float64, 80)
	candidateSamples := make([]float64, 80)
	for index := range baselineSamples {
		baselineSamples[index] = 0.8
		candidateSamples[index] = 100
	}
	candidateSamples[78] = 168
	candidateSamples[79] = 168.5
	baseline := loadReport{
		Requests: 80, Concurrency: 8, SuccessRate: 1,
		LatencyMS: latency{P50: 0.8, P95: 0.9, P99: 1.1}, ThroughputRPS: 5000,
		LatencySamplesMS: baselineSamples, ErrorCounts: map[string]int{},
	}
	candidate := loadReport{
		Requests: 80, Concurrency: 8, SuccessRate: 1,
		LatencyMS: latency{P50: 100, P95: 115.8, P99: 168.5}, ThroughputRPS: 34,
		LatencySamplesMS: candidateSamples, ErrorCounts: map[string]int{},
	}
	checks := checksByName(evaluate(baseline, candidate, thresholds{
		maxP95Ratio: 1, maxP95AddMS: 130, maxP99Ratio: 1, maxP99AddMS: 150,
		ciSlack: 50, requireCI: true, maxErrorDeltaPct: 0,
	}))
	item, found := checks["p99 latency"]
	if !found {
		t.Fatal("p99 latency was not evaluated")
	}
	if !item.pass {
		t.Fatalf("two host-jitter outliers must fit the p99 interval budget: %s", item.detail)
	}
	if !strings.Contains(item.detail, "upper bound") {
		t.Fatalf("detail = %q, want the interval bound", item.detail)
	}
}

func TestEvaluateUsesTheP95UpperBoundAtSmallSamples(t *testing.T) {
	baselineSamples := make([]float64, 80)
	candidateSamples := make([]float64, 80)
	for index := range baselineSamples {
		baselineSamples[index] = 0.8
		candidateSamples[index] = 100
	}
	for index := 75; index < 80; index++ {
		candidateSamples[index] = 131
	}
	baseline := loadReport{
		Requests: 80, Concurrency: 8, SuccessRate: 1,
		LatencyMS: latency{P50: 0.8, P95: 0.9, P99: 1.1}, ThroughputRPS: 5000,
		LatencySamplesMS: baselineSamples, ErrorCounts: map[string]int{},
	}
	candidate := loadReport{
		Requests: 80, Concurrency: 8, SuccessRate: 1,
		LatencyMS: latency{P50: 100, P95: 131, P99: 131}, ThroughputRPS: 34,
		LatencySamplesMS: candidateSamples, ErrorCounts: map[string]int{},
	}
	checks := checksByName(evaluate(baseline, candidate, thresholds{
		maxP95Ratio: 1, maxP95AddMS: 130, maxP99Ratio: 1, maxP99AddMS: 150,
		ciSlack: 50, requireCI: true, maxErrorDeltaPct: 0,
	}))
	item, found := checks["p95 latency"]
	if !found {
		t.Fatal("p95 latency was not evaluated")
	}
	if !item.pass {
		t.Fatalf("a point estimate inside the interval budget must pass: %s", item.detail)
	}
	if !strings.Contains(item.detail, "upper bound") {
		t.Fatalf("detail = %q, want the interval bound", item.detail)
	}
}

func TestEvaluateRejectsAP99RegressionUnderStrictSampling(t *testing.T) {
	baselineSamples := make([]float64, 80)
	candidateSamples := make([]float64, 80)
	for index := range baselineSamples {
		baselineSamples[index] = 0.8
		candidateSamples[index] = 100
	}
	for index := 40; index < 80; index++ {
		candidateSamples[index] = 300
	}
	baseline := loadReport{
		Requests: 80, Concurrency: 8, SuccessRate: 1,
		LatencyMS: latency{P50: 0.8, P95: 0.9, P99: 1.1}, ThroughputRPS: 5000,
		LatencySamplesMS: baselineSamples, ErrorCounts: map[string]int{},
	}
	candidate := loadReport{
		Requests: 80, Concurrency: 8, SuccessRate: 1,
		LatencyMS: latency{P50: 100, P95: 300, P99: 300}, ThroughputRPS: 34,
		LatencySamplesMS: candidateSamples, ErrorCounts: map[string]int{},
	}
	checks := checksByName(evaluate(baseline, candidate, thresholds{
		maxP95Ratio: 1, maxP95AddMS: 130, maxP99Ratio: 1, maxP99AddMS: 150,
		ciSlack: 50, requireCI: true, maxErrorDeltaPct: 0,
	}))
	item, found := checks["p99 latency"]
	if !found {
		t.Fatal("p99 latency was not evaluated")
	}
	if item.pass {
		t.Fatalf("a sustained tail regression must fail: %s", item.detail)
	}
}

func TestEvaluateRejectsInvalidBaseline(t *testing.T) {
	baseline := loadReport{
		Stream: false, Requests: 120, Concurrency: 4, SuccessRate: 0.95,
		LatencyMS: latency{P95: 1000}, ThroughputRPS: 5,
		ErrorCounts: map[string]int{"http_429": 6},
	}
	candidate := baseline
	checks := checksByName(evaluate(baseline, candidate, thresholds{
		maxP95Ratio: 1.2, maxP95AddMS: 100, minThroughput: 0.9, maxErrorDeltaPct: 0.5,
	}))
	item, found := checks["baseline valid"]
	if !found {
		t.Fatal("baseline validity was not evaluated")
	}
	if item.pass {
		t.Fatal("a baseline with 429 responses must be invalid")
	}
}

func checksByName(checks []check) map[string]check {
	index := make(map[string]check, len(checks))
	for _, item := range checks {
		index[item.name] = item
	}
	return index
}

func TestMeasurePairedInterleavesBothTargets(t *testing.T) {
	server := func(content string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			writer.Header().Set("Content-Type", "application/json")
			_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"` + content + `"}}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`))
		}))
	}
	primaryServer := server("primary")
	defer primaryServer.Close()
	peerServer := server("peer")
	defer peerServer.Close()
	config := runConfig{
		label: "paired", endpoint: primaryServer.URL, model: "route", protocol: "chat", auth: "bearer",
		prompt: defaultPrompt, requests: 10, concurrency: 2, warmup: 1, maxTokens: 8, pairBlock: 3,
		timeout: 5 * time.Second, peer: targetConfig{endpoint: peerServer.URL, model: "direct", protocol: "chat", auth: "bearer", key: "peer"},
	}
	primary, peer, err := measurePaired(config, "key")
	if err != nil {
		t.Fatalf("measure paired: %v", err)
	}
	if primary.Succeeded != 10 || peer.Succeeded != 10 {
		t.Fatalf("succeeded = %d/%d, want 10/10", primary.Succeeded, peer.Succeeded)
	}
	if primary.Paired == nil {
		t.Fatal("paired statistics are missing")
	}
	if primary.Paired.Blocks != 4 {
		t.Fatalf("blocks = %d, want 4 for 10 requests of block 3", primary.Paired.Blocks)
	}
	if len(primary.LatencySamplesMS) != 10 || len(peer.LatencySamplesMS) != 10 {
		t.Fatalf("sample sizes = %d/%d, want 10/10", len(primary.LatencySamplesMS), len(peer.LatencySamplesMS))
	}
	if primary.Usage.CompletionTokens != 10 || primary.UsageMissing != 0 {
		t.Fatalf("usage = %+v, missing %d", primary.Usage, primary.UsageMissing)
	}
	if primary.Peer == nil || primary.Peer.Label != "paired" {
		t.Fatalf("peer report was not attached: %+v", primary.Peer)
	}
}

func TestMeasurePairedRetriesATransportFailureDuringWarmUp(t *testing.T) {
	server := func(content string, dropFirst bool) (*httptest.Server, *atomic.Int64) {
		calls := &atomic.Int64{}
		return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			count := calls.Add(1)
			if dropFirst && count == 1 {
				if hijacker, ok := writer.(http.Hijacker); ok {
					connection, _, err := hijacker.Hijack()
					if err == nil {
						_ = connection.Close()
						return
					}
				}
			}
			writer.Header().Set("Content-Type", "application/json")
			_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"` + content + `"}}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`))
		})), calls
	}
	primaryServer, _ := server("primary", false)
	defer primaryServer.Close()
	peerServer, peerCalls := server("peer", true)
	defer peerServer.Close()
	config := runConfig{
		label: "paired", endpoint: primaryServer.URL, model: "route", protocol: "chat", auth: "bearer",
		prompt: defaultPrompt, requests: 4, concurrency: 2, warmup: 1, maxTokens: 8, pairBlock: 2,
		timeout: 5 * time.Second, peer: targetConfig{endpoint: peerServer.URL, model: "direct", protocol: "chat", auth: "bearer", key: "peer"},
	}
	primary, peer, err := measurePaired(config, "key")
	if err != nil {
		t.Fatalf("a dropped warm-up connection must be retried: %v", err)
	}
	if peerCalls.Load() < 2 {
		t.Fatalf("peer warm-up attempts = %d, want a retry", peerCalls.Load())
	}
	if primary.Succeeded != 4 || peer.Succeeded != 4 {
		t.Fatalf("succeeded = %d/%d, want 4/4", primary.Succeeded, peer.Succeeded)
	}
}

func TestIntervalForBracketsThePoint(t *testing.T) {
	values := []float64{10, 12, 14, 16, 18, 20}
	got := intervalFor(values, func(sample []float64) float64 { return percentile(sample, 95) })
	if got.Low > 20 || got.High < 20 || got.Low > got.High {
		t.Fatalf("interval = %+v, want it to bracket the p95", got)
	}
	if empty := intervalFor(nil, meanOf); empty != (interval{}) {
		t.Fatalf("empty interval = %+v", empty)
	}
}

func TestEvaluateRequiresConfidenceSamplesWhenRequested(t *testing.T) {
	baseline := loadReport{Stream: false, Requests: 40, Concurrency: 2, SuccessRate: 1, LatencyMS: latency{P50: 90, P95: 100, P99: 120}, ThroughputRPS: 5, ErrorCounts: map[string]int{}}
	candidate := loadReport{Stream: false, Requests: 40, Concurrency: 2, SuccessRate: 1, LatencyMS: latency{P50: 95, P95: 120, P99: 140}, ThroughputRPS: 4.8, ErrorCounts: map[string]int{}}
	checks := checksByName(evaluate(baseline, candidate, thresholds{
		maxP95Ratio: 1.2, maxP95AddMS: 100, minThroughput: 0.9, maxErrorDeltaPct: 0.5, minRequests: 20, requireCI: true,
	}))
	item, found := checks["p95 latency"]
	if !found || item.pass {
		t.Fatalf("missing confidence samples must fail the p95 latency check: %+v", item)
	}
}

func TestEvaluateRejectsUsageAndTokenMismatch(t *testing.T) {
	baseline := loadReport{Stream: false, Requests: 40, Concurrency: 2, SuccessRate: 1, LatencyMS: latency{P95: 100}, ThroughputRPS: 5, Usage: usage{CompletionTokens: 100}, ErrorCounts: map[string]int{}}
	candidate := loadReport{Stream: false, Requests: 40, Concurrency: 2, SuccessRate: 1, LatencyMS: latency{P95: 110}, ThroughputRPS: 4.8, Usage: usage{CompletionTokens: 200}, UsageMissing: 2, ErrorCounts: map[string]int{}}
	checks := checksByName(evaluate(baseline, candidate, thresholds{
		maxP95Ratio: 1.2, maxP95AddMS: 100, minThroughput: 0.9, maxErrorDeltaPct: 0.5, minRequests: 20,
		maxTokenDelta: 0.15, requireUsage: true,
	}))
	if checks["token comparability"].pass {
		t.Fatalf("a doubled completion token count must fail comparability: %+v", checks["token comparability"])
	}
	if checks["usage coverage"].pass {
		t.Fatalf("a response without usage must fail usage coverage: %+v", checks["usage coverage"])
	}
}

func TestEvaluateRejectsBaselineDrift(t *testing.T) {
	baseline := loadReport{Stream: false, Requests: 40, Concurrency: 2, SuccessRate: 1, LatencyMS: latency{P95: 100}, ThroughputRPS: 5, ErrorCounts: map[string]int{}}
	candidate := baseline
	candidate.LatencyMS = latency{P95: 110}
	candidate.Paired = &pairedReport{DriftRatio: 0.5, PeerFirstHalfP95: 100, PeerSecondHalfP95: 150}
	checks := checksByName(evaluate(baseline, candidate, thresholds{
		maxP95Ratio: 1.2, maxP95AddMS: 100, minThroughput: 0.9, maxErrorDeltaPct: 0.5, minRequests: 20,
		maxDriftRatio: 0.3, driftFloorMS: 10,
	}))
	if checks["baseline drift"].pass {
		t.Fatalf("a large baseline drift must fail: %+v", checks["baseline drift"])
	}
}
