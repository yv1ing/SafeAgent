// Command load drives a bounded text workload against a provider directly and through the
// gateway. The compare subcommand checks the two reports against the relative acceptance
// thresholds.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	defaultPrompt    = "Reply with exactly: OK"
	defaultRequests  = 50
	defaultWorkers   = 2
	defaultWarmup    = 1
	defaultMaxTokens = 16
	maxBodyBytes     = 4 << 20
	maxErrorSample   = 240
	bootstrapSamples = 2000
	bootstrapSeed    = 42
	ciLow            = 0.05
	ciHigh           = 0.95
)

type runConfig struct {
	label          string
	endpoint       string
	model          string
	protocol       string
	auth           string
	apiVersion     string
	prompt         string
	workload       string
	stream         bool
	noThinking     bool
	requests       int
	concurrency    int
	warmup         int
	maxTokens      int
	timeout        time.Duration
	reportPath     string
	peerReport     string
	peer           targetConfig
	pairBlock      int
	fallbackReason string
}

type targetConfig struct {
	endpoint string
	model    string
	protocol string
	auth     string
	key      string
}

type outcome struct {
	ok               bool
	empty            bool
	kind             string
	status           int
	detail           string
	promptTokens     int
	completionTokens int
	firstToken       time.Duration
}

type result struct {
	started time.Time
	latency time.Duration
	outcome outcome
	side    int
	block   int
}

type latency struct {
	Mean   float64 `json:"mean_ms"`
	Min    float64 `json:"min_ms"`
	P50    float64 `json:"p50_ms"`
	P95    float64 `json:"p95_ms"`
	P99    float64 `json:"p99_ms"`
	Max    float64 `json:"max_ms"`
	StdDev float64 `json:"stddev_ms"`
}

type interval struct {
	Low  float64 `json:"low"`
	High float64 `json:"high"`
}

type latencyInterval struct {
	Mean interval `json:"mean"`
	P50  interval `json:"p50"`
	P95  interval `json:"p95"`
	P99  interval `json:"p99"`
}

type usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
}

type hostInfo struct {
	OS     string `json:"os"`
	Arch   string `json:"arch"`
	NumCPU int    `json:"num_cpu"`
	Go     string `json:"go_version"`
}

type pairedReport struct {
	Block             int      `json:"block"`
	Blocks            int      `json:"blocks"`
	MeanDeltaMS       float64  `json:"mean_delta_ms"`
	MeanDeltaCI       interval `json:"mean_delta_ci90"`
	P95DeltaMS        float64  `json:"p95_delta_ms"`
	P99DeltaMS        float64  `json:"p99_delta_ms"`
	PeerFirstHalfP95  float64  `json:"peer_first_half_p95_ms"`
	PeerSecondHalfP95 float64  `json:"peer_second_half_p95_ms"`
	DriftRatio        float64  `json:"drift_ratio"`
}

type loadReport struct {
	Label                string              `json:"label"`
	Workload             string              `json:"workload"`
	Protocol             string              `json:"protocol"`
	Auth                 string              `json:"auth"`
	Endpoint             string              `json:"endpoint"`
	Model                string              `json:"model"`
	Prompt               string              `json:"prompt"`
	MaxTokens            int                 `json:"max_tokens"`
	Stream               bool                `json:"stream"`
	NoThinking           bool                `json:"no_thinking"`
	Requests             int                 `json:"requests"`
	Concurrency          int                 `json:"concurrency"`
	EffectiveConcurrency int                 `json:"effective_concurrency"`
	FallbackReason       string              `json:"fallback_reason,omitempty"`
	Warmup               int                 `json:"warmup"`
	StartedAt            time.Time           `json:"started_at"`
	DurationSeconds      float64             `json:"duration_seconds"`
	Succeeded            int                 `json:"succeeded"`
	EmptyText            int                 `json:"empty_text,omitempty"`
	Failed               int                 `json:"failed"`
	SuccessRate          float64             `json:"success_rate"`
	ErrorCounts          map[string]int      `json:"error_counts"`
	StatusCounts         map[string]int      `json:"status_counts"`
	ErrorSamples         map[string][]string `json:"error_samples"`
	LatencyMS            latency             `json:"latency_ms"`
	LatencyCI            latencyInterval     `json:"latency_ci90_ms"`
	LatencyCV            float64             `json:"latency_cv"`
	FirstTokenMS         latency             `json:"first_token_ms"`
	FirstTokenCI         latencyInterval     `json:"first_token_ci90_ms"`
	ThroughputRPS        float64             `json:"throughput_rps"`
	TokensPerSecond      float64             `json:"tokens_per_second"`
	FirstHalfP95MS       float64             `json:"first_half_p95_ms"`
	SecondHalfP95MS      float64             `json:"second_half_p95_ms"`
	Usage                usage               `json:"usage"`
	UsageSamples         int                 `json:"usage_samples"`
	UsageMissing         int                 `json:"usage_missing"`
	Host                 hostInfo            `json:"host"`
	// LatencySamplesMS and FirstTokenSamplesMS are raw per-request values, kept so the comparator
	// can build confidence intervals instead of trusting a single sample.
	LatencySamplesMS    []float64     `json:"latency_samples_ms,omitempty"`
	FirstTokenSamplesMS []float64     `json:"first_token_samples_ms,omitempty"`
	Paired              *pairedReport `json:"paired,omitempty"`
	Peer                *loadReport   `json:"peer,omitempty"`
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "compare" {
		os.Exit(compare(os.Args[2:]))
	}
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet("load", flag.ExitOnError)
	label := fs.String("label", "load", "report label")
	endpoint := fs.String("endpoint", "", "full endpoint")
	model := fs.String("model", "", "model name sent in the request")
	protocol := fs.String("protocol", "chat", "chat, responses, messages or gemini")
	auth := fs.String("auth", "", "bearer, anthropic or gemini; derived from protocol when empty")
	apiVersion := fs.String("api-version", "v1beta", "Gemini API version for a base URL")
	stream := fs.Bool("stream", false, "use a streaming response")
	noThinking := fs.Bool("no-thinking", true, "disable provider reasoning for a text-only load")
	requests := fs.Int("requests", defaultRequests, "measured requests per target")
	concurrency := fs.Int("concurrency", defaultWorkers, "concurrent workers")
	warmup := fs.Int("warmup", defaultWarmup, "sequential warm-up requests per target")
	maxTokens := fs.Int("max-tokens", defaultMaxTokens, "completion token cap")
	timeout := fs.Duration("timeout", 90*time.Second, "per-request timeout")
	prompt := fs.String("prompt", defaultPrompt, "user prompt")
	promptFile := fs.String("prompt-file", "", "read the prompt from a file")
	workload := fs.String("workload", "text", "text, long-context, tool-call or tool-large")
	fallbackReason := fs.String("fallback-reason", "", "why the run used a different concurrency")
	reportPath := fs.String("report", "", "write the JSON report to this path")
	peerEndpoint := fs.String("peer-endpoint", "", "second endpoint measured interleaved with the first")
	peerModel := fs.String("peer-model", "", "model name for the second endpoint")
	peerProtocol := fs.String("peer-protocol", "", "protocol for the second endpoint; defaults to the first")
	peerAuth := fs.String("peer-auth", "", "auth for the second endpoint; derived when empty")
	peerReport := fs.String("peer-report", "", "report path for the second endpoint")
	pairBlock := fs.Int("pair-block", 5, "requests per interleaved block")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	key := os.Getenv("SAFEAGENT_LOAD_KEY")
	peerKey := os.Getenv("SAFEAGENT_LOAD_PEER_KEY")
	if peerKey == "" {
		peerKey = key
	}
	if key == "" {
		fmt.Fprintln(os.Stderr, "SAFEAGENT_LOAD_KEY is required")
		return 2
	}
	if *endpoint == "" || *model == "" || *reportPath == "" {
		fmt.Fprintln(os.Stderr, "endpoint, model and report are required")
		return 2
	}
	if *requests < 1 || *concurrency < 1 || *concurrency > *requests || *warmup < 0 || *maxTokens < 1 {
		fmt.Fprintln(os.Stderr, "invalid requests, concurrency, warmup or max-tokens")
		return 2
	}
	if *auth == "" {
		*auth = defaultAuth(*protocol)
	}
	if *promptFile != "" {
		raw, err := os.ReadFile(*promptFile)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		*prompt = string(raw)
	}
	switch *workload {
	case "text", "long-context", "tool-call", "tool-large":
	default:
		fmt.Fprintln(os.Stderr, "workload must be text, long-context or tool-call")
		return 2
	}
	config := runConfig{
		label: *label, endpoint: *endpoint, model: *model, protocol: *protocol, auth: *auth,
		apiVersion: *apiVersion, prompt: *prompt, workload: *workload, stream: *stream, noThinking: *noThinking, requests: *requests,
		concurrency: *concurrency, warmup: *warmup, maxTokens: *maxTokens,
		timeout: *timeout, reportPath: *reportPath, peerReport: *peerReport, pairBlock: *pairBlock,
	}
	config.fallbackReason = *fallbackReason
	if *peerEndpoint != "" {
		if *peerModel == "" || *peerReport == "" {
			fmt.Fprintln(os.Stderr, "peer-model and peer-report are required with peer-endpoint")
			return 2
		}
		if *pairBlock < 1 {
			fmt.Fprintln(os.Stderr, "pair-block must be at least one")
			return 2
		}
		if *peerProtocol == "" {
			*peerProtocol = *protocol
		}
		if *peerAuth == "" {
			*peerAuth = defaultAuth(*peerProtocol)
		}
		config.peer = targetConfig{
			endpoint: *peerEndpoint, model: *peerModel, protocol: *peerProtocol, auth: *peerAuth, key: peerKey,
		}
	}
	if config.peer.endpoint == "" {
		report, err := measure(config, key)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if err := writeReport(*reportPath, report); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		printReport(report)
		return 0
	}
	primary, peer, err := measurePaired(config, key)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := writeReport(config.reportPath, *primary); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := writeReport(config.peerReport, *peer); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	printReport(*primary.Peer)
	printReport(*primary)
	if primary.Paired != nil {
		fmt.Printf("paired: %d blocks of %d requests, mean delta %+.1f ms (90%% CI %+.1f..%+.1f), peer drift %.0f%%\n",
			primary.Paired.Blocks, primary.Paired.Block,
			primary.Paired.MeanDeltaMS, primary.Paired.MeanDeltaCI.Low, primary.Paired.MeanDeltaCI.High,
			primary.Paired.DriftRatio*100)
	}
	return 0
}

func defaultAuth(protocol string) string {
	switch protocol {
	case "messages":
		return "anthropic"
	case "gemini":
		return "gemini"
	default:
		return "bearer"
	}
}

func primaryTarget(config runConfig, key string) targetConfig {
	return targetConfig{
		endpoint: config.endpoint, model: config.model, protocol: config.protocol,
		auth: config.auth, key: key,
	}
}

// warmUp retries only transport failures: a refused or dropped connection says nothing about the
// scenario, while a measured request must still fail the run.
func warmUp(client *http.Client, config runConfig, target targetConfig, body []byte) result {
	var res result
	for attempt := 0; attempt < 5; attempt++ {
		res = call(client, config, target, body)
		if res.outcome.ok || (res.outcome.kind != "network" && res.outcome.kind != "timeout") {
			break
		}
		time.Sleep(time.Duration(attempt+1) * time.Second)
	}
	return res
}

func measure(config runConfig, key string) (loadReport, error) {
	target := primaryTarget(config, key)
	client, body := requestContext(config, target)
	for i := 0; i < config.warmup; i++ {
		res := warmUp(client, config, target, body)
		if !res.outcome.ok {
			return loadReport{}, fmt.Errorf("warm-up request %d failed after retries: %s %s", i+1, res.outcome.kind, res.outcome.detail)
		}
	}
	startedAt := time.Now()
	results, busy := runBatch(client, config, target, body, config.requests, config.concurrency, 0, 0)
	elapsed := time.Since(startedAt)
	return summarize(config, target, config.requests, startedAt, elapsed, busy, results, nil), nil
}

func measurePaired(config runConfig, key string) (*loadReport, *loadReport, error) {
	primary := primaryTarget(config, key)
	peer := config.peer
	primaryClient, primaryBody := requestContext(config, primary)
	peerClient, peerBody := requestContext(config, peer)

	for i := 0; i < config.warmup; i++ {
		for _, pair := range []struct {
			client *http.Client
			target targetConfig
			body   []byte
		}{{peerClient, peer, peerBody}, {primaryClient, primary, primaryBody}} {
			res := warmUp(pair.client, config, pair.target, pair.body)
			if !res.outcome.ok {
				return nil, nil, fmt.Errorf("warm-up request %d failed after retries: %s %s", i+1, res.outcome.kind, res.outcome.detail)
			}
		}
	}

	startedAt := time.Now()
	blockSize := config.pairBlock
	blocks := (config.requests + blockSize - 1) / blockSize
	primaryResults := make([]result, 0, config.requests)
	peerResults := make([]result, 0, config.requests)
	primaryBusy := time.Duration(0)
	peerBusy := time.Duration(0)
	remaining := config.requests
	for index := 0; index < blocks; index++ {
		count := blockSize
		if remaining < count {
			count = remaining
		}
		remaining -= count
		order := []int{1, 0}
		if index%2 == 1 {
			order = []int{0, 1}
		}
		for _, side := range order {
			if side == 1 {
				batch, busy := runBatch(peerClient, config, peer, peerBody, count, config.concurrency, index, 1)
				peerResults = append(peerResults, batch...)
				peerBusy += busy
				continue
			}
			batch, busy := runBatch(primaryClient, config, primary, primaryBody, count, config.concurrency, index, 0)
			primaryResults = append(primaryResults, batch...)
			primaryBusy += busy
		}
	}
	primarySpan := spanOf(primaryResults)
	peerSpan := spanOf(peerResults)
	primaryReport := summarize(config, primary, config.requests, startedAt, primarySpan, primaryBusy, primaryResults, nil)
	peerReport := summarize(config, peer, config.requests, startedAt, peerSpan, peerBusy, peerResults, nil)
	primaryReport.Paired = pairedStats(config, primaryResults, peerResults, &peerReport)
	primaryReport.Peer = &peerReport
	return &primaryReport, &peerReport, nil
}

func spanOf(results []result) time.Duration {
	if len(results) == 0 {
		return 0
	}
	first := results[0].started
	last := results[0].started.Add(results[0].latency)
	for _, res := range results[1:] {
		if res.started.Before(first) {
			first = res.started
		}
		if end := res.started.Add(res.latency); end.After(last) {
			last = end
		}
	}
	return last.Sub(first)
}

// runBatch runs count requests with at most limit concurrent workers. The worker count never
// exceeds the batch, so a small final block does not distort the concurrency of the run.
func runBatch(client *http.Client, config runConfig, target targetConfig, body []byte, count, limit, block, side int) ([]result, time.Duration) {
	workers := limit
	if count < workers {
		workers = count
	}
	jobs := make(chan int)
	results := make(chan result, count)
	var wg sync.WaitGroup
	wg.Add(workers)
	started := time.Now()
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for range jobs {
				res := call(client, config, target, body)
				res.block = block
				res.side = side
				results <- res
			}
		}()
	}
	for i := 0; i < count; i++ {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	close(results)
	busy := time.Since(started)
	collected := make([]result, 0, count)
	for res := range results {
		collected = append(collected, res)
	}
	return collected, busy
}

func requestContext(config runConfig, target targetConfig) (*http.Client, []byte) {
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns:          config.concurrency * 2,
		MaxIdleConnsPerHost:   config.concurrency,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
		ForceAttemptHTTP2:     true,
	}
	client := &http.Client{Transport: transport}
	body, err := json.Marshal(requestBody(config, target))
	if err != nil {
		panic(err)
	}
	return client, body
}

func endpointFor(config runConfig, target targetConfig) string {
	endpoint := strings.ReplaceAll(target.endpoint, "{model}", target.model)
	if target.protocol == "gemini" {
		if strings.HasSuffix(endpoint, "/") {
			endpoint = strings.TrimRight(endpoint, "/")
		}
		if !strings.Contains(endpoint, ":generateContent") && !strings.Contains(endpoint, ":streamGenerateContent") {
			action := ":generateContent"
			if config.stream {
				action = ":streamGenerateContent?alt=sse"
			}
			endpoint += "/" + target.model + action
		} else if config.stream && !strings.Contains(endpoint, "alt=sse") {
			separator := "?"
			if strings.Contains(endpoint, "?") {
				separator = "&"
			}
			endpoint += separator + "alt=sse"
		}
	}
	return endpoint
}

func toolParameters() map[string]any {
	return map[string]any{
		"type":       "object",
		"properties": map[string]any{"city": map[string]any{"type": "string"}},
		"required":   []string{"city"},
	}
}

func addToolRequest(config runConfig, body map[string]any, protocol string) {
	if config.workload != "tool-call" && config.workload != "tool-large" {
		return
	}
	switch protocol {
	case "responses":
		body["tools"] = []map[string]any{{
			"type": "function", "name": "get_weather",
			"description": "Get the current weather for a city", "parameters": toolParameters(),
		}}
		body["tool_choice"] = map[string]any{"type": "function", "name": "get_weather"}
	case "messages":
		body["tools"] = []map[string]any{{
			"name": "get_weather", "description": "Get the current weather for a city",
			"input_schema": toolParameters(),
		}}
		body["tool_choice"] = map[string]any{"type": "tool", "name": "get_weather"}
	case "gemini":
		body["tools"] = []map[string]any{{"functionDeclarations": []map[string]any{{
			"name": "get_weather", "description": "Get the current weather for a city",
			"parameters": toolParameters(),
		}}}}
		body["toolConfig"] = map[string]any{"functionCallingConfig": map[string]any{
			"mode": "ANY", "allowedFunctionNames": []string{"get_weather"},
		}}
	default:
		body["tools"] = []map[string]any{{"type": "function", "function": map[string]any{
			"name": "get_weather", "description": "Get the current weather for a city",
			"parameters": toolParameters(),
		}}}
		body["tool_choice"] = map[string]any{"type": "function", "function": map[string]any{"name": "get_weather"}}
	}
}

func requestBody(config runConfig, target targetConfig) map[string]any {
	switch target.protocol {
	case "responses":
		body := map[string]any{
			"model": target.model, "input": config.prompt, "max_output_tokens": config.maxTokens,
			"temperature": 0, "stream": config.stream,
		}
		if config.noThinking {
			body["reasoning"] = map[string]any{"effort": "none"}
		}
		addToolRequest(config, body, "responses")
		return body
	case "messages":
		body := map[string]any{
			"model": target.model, "max_tokens": config.maxTokens, "temperature": 0, "stream": config.stream,
			"messages": []map[string]string{{"role": "user", "content": config.prompt}},
		}
		if config.noThinking {
			body["thinking"] = map[string]any{"type": "disabled"}
		}
		addToolRequest(config, body, "messages")
		return body
	case "gemini":
		generationConfig := map[string]any{"maxOutputTokens": config.maxTokens, "temperature": 0}
		if config.noThinking {
			generationConfig["thinkingConfig"] = map[string]any{"thinkingBudget": 0}
		}
		body := map[string]any{
			"contents":         []map[string]any{{"role": "user", "parts": []map[string]string{{"text": config.prompt}}}},
			"generationConfig": generationConfig,
		}
		addToolRequest(config, body, "gemini")
		return body
	default:
		body := map[string]any{
			"model": target.model, "messages": []map[string]string{{"role": "user", "content": config.prompt}},
			"max_tokens": config.maxTokens, "temperature": 0, "stream": config.stream,
		}
		if config.noThinking {
			body["thinking"] = map[string]any{"type": "disabled"}
		}
		if config.stream {
			body["stream_options"] = map[string]bool{"include_usage": true}
		}
		addToolRequest(config, body, "chat")
		return body
	}
}

func hasToolCall(protocol string, payload map[string]any) bool {
	hasParis := func(value any) bool {
		raw, _ := json.Marshal(value)
		return strings.Contains(stringOf(value), "Paris") || strings.Contains(string(raw), "Paris")
	}
	switch protocol {
	case "responses":
		for _, value := range arrayOf(payload["output"]) {
			item := objectOf(value)
			if stringOf(item["type"]) == "function_call" && stringOf(item["name"]) == "get_weather" && hasParis(item["arguments"]) {
				return true
			}
		}
	case "messages":
		for _, value := range arrayOf(payload["content"]) {
			block := objectOf(value)
			if stringOf(block["type"]) == "tool_use" && stringOf(block["name"]) == "get_weather" && hasParis(block["input"]) {
				return true
			}
		}
	case "gemini":
		candidates := arrayOf(payload["candidates"])
		if len(candidates) == 0 {
			return false
		}
		for _, value := range arrayOf(objectOf(objectOf(candidates[0])["content"])["parts"]) {
			part := objectOf(value)
			call := objectOf(part["functionCall"])
			if stringOf(call["name"]) == "get_weather" && hasParis(call["args"]) {
				return true
			}
		}
	default:
		choices := arrayOf(payload["choices"])
		if len(choices) == 0 {
			return false
		}
		message := objectOf(objectOf(choices[0])["message"])
		for _, value := range arrayOf(message["tool_calls"]) {
			call := objectOf(value)
			function := objectOf(call["function"])
			if stringOf(function["name"]) == "get_weather" && hasParis(function["arguments"]) {
				return true
			}
		}
	}
	return false
}

func call(client *http.Client, config runConfig, target targetConfig, body []byte) result {
	ctx, cancel := context.WithTimeout(context.Background(), config.timeout)
	defer cancel()
	endpoint := endpointFor(config, target)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return result{started: time.Now(), outcome: outcome{kind: "request", detail: err.Error()}}
	}
	// A POST is not idempotent. Clearing GetBody stops net/http from silently replaying it on a
	// connection error, which would put a second gateway call behind one counted measurement.
	request.GetBody = nil
	switch target.auth {
	case "anthropic":
		request.Header.Set("x-api-key", target.key)
		request.Header.Set("anthropic-version", "2023-06-01")
	case "gemini":
		request.Header.Set("x-goog-api-key", target.key)
	default:
		request.Header.Set("Authorization", "Bearer "+target.key)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "safeagent-load/1")

	started := time.Now()
	response, err := client.Do(request)
	if err != nil {
		kind := "network"
		if errors.Is(err, context.DeadlineExceeded) {
			kind = "timeout"
		}
		return result{started: started, latency: time.Since(started), outcome: outcome{kind: kind, detail: err.Error()}}
	}
	defer response.Body.Close()

	parsed := outcome{status: response.StatusCode}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		parsed.kind = statusKind(response.StatusCode)
		parsed.detail = readError(response.Body)
		return result{started: started, latency: time.Since(started), outcome: parsed}
	}
	validatorStarted := time.Now()
	if config.stream {
		parsed = validateStream(target.protocol, response.Body, config.workload)
	} else {
		parsed = validateJSON(target.protocol, response.Body, config.workload)
	}
	parsed.status = response.StatusCode
	latency := time.Since(started)
	if parsed.firstToken == 0 {
		parsed.firstToken = latency
	} else {
		parsed.firstToken += validatorStarted.Sub(started)
	}
	return result{started: started, latency: latency, outcome: parsed}
}

func sanitizeEndpoint(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	query := parsed.Query()
	changed := false
	for _, key := range []string{"key", "api_key", "apikey", "token", "access_token"} {
		if query.Has(key) {
			query.Set(key, "REDACTED")
			changed = true
		}
	}
	if changed {
		parsed.RawQuery = query.Encode()
	}
	if parsed.User != nil {
		parsed.User = url.User("REDACTED")
	}
	return parsed.String()
}

func statusKind(status int) string {
	switch {
	case status == http.StatusTooManyRequests:
		return "http_429"
	case status >= 400 && status < 500:
		return "http_4xx"
	case status >= 500:
		return "http_5xx"
	default:
		return "http_other"
	}
}

func readError(body io.Reader) string {
	raw, _ := io.ReadAll(io.LimitReader(body, 1024))
	return compact(string(raw))
}

func compact(value string) string {
	value = strings.Join(strings.Fields(value), " ")
	if len(value) > maxErrorSample {
		return value[:maxErrorSample]
	}
	return value
}

func validateJSON(protocol string, body io.Reader, workload ...string) outcome {
	raw, err := io.ReadAll(io.LimitReader(body, maxBodyBytes))
	if err != nil {
		return outcome{kind: "network", detail: err.Error()}
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return outcome{kind: "protocol", detail: "invalid JSON: " + compact(err.Error())}
	}
	if failure, found := payload["error"]; found && failure != nil {
		return outcome{kind: "protocol", detail: compact("provider error: " + compact(fmt.Sprint(failure)))}
	}
	if len(workload) > 0 && workload[0] == "tool-call" && !hasToolCall(protocol, payload) {
		return outcome{kind: "protocol", detail: "response carried no get_weather tool call for Paris"}
	}
	switch protocol {
	// A well-formed completion with no visible text is a provider-side truncation (a reasoning
	// model that spent the cap before writing), not a transport or conversion fault, so it counts
	// as a successful sample and is reported separately.
	case "responses":
		usage := objectOf(payload["usage"])
		return outcome{
			ok: true, empty: textOfResponses(payload) == "",
			promptTokens: intOf(usage, "input_tokens"), completionTokens: intOf(usage, "output_tokens"),
		}
	case "messages":
		usage := objectOf(payload["usage"])
		return outcome{
			ok: true, empty: textOfMessages(payload) == "",
			promptTokens: intOf(usage, "input_tokens"), completionTokens: intOf(usage, "output_tokens"),
		}
	case "gemini":
		usage := objectOf(payload["usageMetadata"])
		return outcome{
			ok: true, empty: textOfGemini(payload) == "",
			promptTokens: intOf(usage, "promptTokenCount"), completionTokens: intOf(usage, "candidatesTokenCount"),
		}
	default:
		choices := arrayOf(payload["choices"])
		if len(choices) == 0 {
			return outcome{kind: "protocol", detail: "response has no choices"}
		}
		message := objectOf(objectOf(choices[0])["message"])
		usage := objectOf(payload["usage"])
		return outcome{
			ok: true, empty: strings.TrimSpace(stringOf(message["content"])) == "",
			promptTokens: intOf(usage, "prompt_tokens"), completionTokens: intOf(usage, "completion_tokens"),
		}
	}
}

func validateStream(protocol string, body io.Reader, workload ...string) outcome {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	started := time.Now()
	sawText := false
	sawTerminal := false
	toolName := ""
	toolArguments := ""
	firstToken := time.Duration(0)
	promptTokens := 0
	completionTokens := 0
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			sawTerminal = true
			break
		}
		var frame map[string]any
		if err := json.Unmarshal([]byte(data), &frame); err != nil {
			return outcome{kind: "protocol", detail: "invalid SSE JSON: " + compact(err.Error())}
		}
		if failure, found := frame["error"]; found && failure != nil {
			return outcome{kind: "protocol", detail: compact("provider error: " + compact(fmt.Sprint(failure)))}
		}
		text := ""
		switch protocol {
		case "responses":
			kind := stringOf(frame["type"])
			if kind == "response.output_text.delta" {
				text = stringOf(frame["delta"])
			}
			if kind == "response.completed" || kind == "response.incomplete" || kind == "response.failed" {
				sawTerminal = true
				response := objectOf(frame["response"])
				usage := objectOf(response["usage"])
				promptTokens = intOf(usage, "input_tokens")
				completionTokens = intOf(usage, "output_tokens")
			}
		case "messages":
			delta := objectOf(frame["delta"])
			if stringOf(delta["type"]) == "text_delta" {
				text = stringOf(delta["text"])
			}
			if stringOf(frame["type"]) == "message_start" {
				usage := objectOf(objectOf(frame["message"])["usage"])
				promptTokens = intOf(usage, "input_tokens")
			}
			if stringOf(frame["type"]) == "message_stop" {
				sawTerminal = true
			}
			if stringOf(frame["type"]) == "message_delta" {
				usage := objectOf(frame["usage"])
				if value := intOf(usage, "output_tokens"); value > 0 {
					completionTokens = value
				}
			}
		case "gemini":
			for _, value := range arrayOf(frame["candidates"]) {
				candidate := objectOf(value)
				if stringOf(candidate["finishReason"]) != "" {
					sawTerminal = true
				}
				for _, partValue := range arrayOf(objectOf(candidate["content"])["parts"]) {
					part := objectOf(partValue)
					if thought, _ := part["thought"].(bool); !thought {
						text += stringOf(part["text"])
					}
				}
			}
			usage := objectOf(frame["usageMetadata"])
			if value := intOf(usage, "promptTokenCount"); value > 0 {
				promptTokens = value
			}
			if value := intOf(usage, "candidatesTokenCount"); value > 0 {
				completionTokens = value
			}
		default:
			usage := objectOf(frame["usage"])
			if value := intOf(usage, "prompt_tokens"); value > 0 {
				promptTokens = value
			}
			if value := intOf(usage, "completion_tokens"); value > 0 {
				completionTokens = value
			}
			for _, value := range arrayOf(frame["choices"]) {
				choice := objectOf(value)
				delta := objectOf(choice["delta"])
				text += stringOf(delta["content"])
				for _, callValue := range arrayOf(delta["tool_calls"]) {
					call := objectOf(callValue)
					function := objectOf(call["function"])
					toolName += stringOf(function["name"])
					toolArguments += stringOf(function["arguments"])
				}
				if stringOf(choice["finish_reason"]) != "" {
					sawTerminal = true
				}
			}
		}
		if strings.TrimSpace(text) != "" {
			if !sawText {
				firstToken = time.Since(started)
			}
			sawText = true
		}
	}
	if err := scanner.Err(); err != nil {
		return outcome{kind: "network", detail: err.Error()}
	}
	if !sawTerminal {
		return outcome{kind: "protocol", detail: "stream has no terminal event"}
	}
	if len(workload) > 0 && workload[0] == "tool-large" {
		if toolName != "big" || len(toolArguments) < 150_000 {
			return outcome{kind: "protocol", detail: fmt.Sprintf("tool call incomplete: name=%q bytes=%d", toolName, len(toolArguments))}
		}
	}
	return outcome{ok: true, empty: !sawText, promptTokens: promptTokens, completionTokens: completionTokens, firstToken: firstToken}
}

func summarize(config runConfig, target targetConfig, expected int, startedAt time.Time, span, busy time.Duration, all []result, paired *pairedReport) loadReport {
	report := loadReport{
		Label: config.label, Workload: config.workload, Protocol: target.protocol, Auth: target.auth,
		Endpoint: sanitizeEndpoint(endpointFor(config, target)),
		Model:    target.model, Prompt: config.prompt, MaxTokens: config.maxTokens, Stream: config.stream,
		NoThinking: config.noThinking, Requests: expected, Concurrency: config.concurrency,
		EffectiveConcurrency: config.concurrency, FallbackReason: config.fallbackReason, Warmup: config.warmup,
		StartedAt: startedAt, DurationSeconds: round(span.Seconds(), 3),
		ErrorCounts: map[string]int{}, StatusCounts: map[string]int{}, ErrorSamples: map[string][]string{},
		Host:   hostInfo{OS: runtime.GOOS, Arch: runtime.GOARCH, NumCPU: runtime.NumCPU(), Go: runtime.Version()},
		Paired: paired,
	}
	latencies := make([]float64, 0, len(all))
	firstTokens := make([]float64, 0, len(all))
	first := make([]float64, 0, len(all))
	second := make([]float64, 0, len(all))
	mid := startedAt.Add(span / 2)
	for _, res := range all {
		if res.outcome.empty {
			report.EmptyText++
		}
		if res.outcome.status > 0 {
			report.StatusCounts[fmt.Sprint(res.outcome.status)]++
		}
		if !res.outcome.ok {
			report.Failed++
			report.ErrorCounts[res.outcome.kind]++
			if len(report.ErrorSamples[res.outcome.kind]) < 3 && res.outcome.detail != "" {
				report.ErrorSamples[res.outcome.kind] = append(report.ErrorSamples[res.outcome.kind], res.outcome.detail)
			}
			continue
		}
		report.Succeeded++
		report.Usage.PromptTokens += res.outcome.promptTokens
		report.Usage.CompletionTokens += res.outcome.completionTokens
		if res.outcome.promptTokens > 0 || res.outcome.completionTokens > 0 {
			report.UsageSamples++
		} else {
			report.UsageMissing++
		}
		ms := float64(res.latency) / float64(time.Millisecond)
		latencies = append(latencies, ms)
		firstTokens = append(firstTokens, float64(res.outcome.firstToken)/float64(time.Millisecond))
		if res.started.Before(mid) {
			first = append(first, ms)
		} else {
			second = append(second, ms)
		}
	}
	if len(all) > 0 {
		report.SuccessRate = round(float64(report.Succeeded)/float64(len(all)), 4)
	}
	if busy > 0 {
		report.ThroughputRPS = round(float64(report.Succeeded)/busy.Seconds(), 3)
		report.TokensPerSecond = round(float64(report.Usage.CompletionTokens)/busy.Seconds(), 3)
	}
	report.LatencyMS = latencyFor(latencies)
	report.FirstTokenMS = latencyFor(firstTokens)
	report.LatencyCV = dispersion(latencies)
	report.LatencyCI = latencyIntervalFor(latencies)
	report.FirstTokenCI = latencyIntervalFor(firstTokens)
	report.LatencySamplesMS = roundedSamples(latencies)
	report.FirstTokenSamplesMS = roundedSamples(firstTokens)
	report.FirstHalfP95MS = percentile(first, 95)
	report.SecondHalfP95MS = percentile(second, 95)
	return report
}

func roundedSamples(values []float64) []float64 {
	if len(values) == 0 {
		return nil
	}
	samples := make([]float64, len(values))
	for index, value := range values {
		samples[index] = round(value, 3)
	}
	return samples
}

func dispersion(values []float64) float64 {
	if len(values) < 2 {
		return 0
	}
	var sum float64
	for _, value := range values {
		sum += value
	}
	mean := sum / float64(len(values))
	if mean == 0 {
		return 0
	}
	var variance float64
	for _, value := range values {
		delta := value - mean
		variance += delta * delta
	}
	return round(math.Sqrt(variance/float64(len(values)))/mean, 4)
}

func latencyIntervalFor(values []float64) latencyInterval {
	return latencyInterval{
		Mean: intervalFor(values, meanOf),
		P50:  intervalFor(values, func(sample []float64) float64 { return percentile(sample, 50) }),
		P95:  intervalFor(values, func(sample []float64) float64 { return percentile(sample, 95) }),
		P99:  intervalFor(values, func(sample []float64) float64 { return percentile(sample, 99) }),
	}
}

func meanOf(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	var sum float64
	for _, value := range values {
		sum += value
	}
	return sum / float64(len(values))
}

// intervalFor resamples one sample with replacement and returns the 90 percent interval of the
// statistic, so the comparator can distinguish a changed gateway from provider noise.
func intervalFor(values []float64, statistic func([]float64) float64) interval {
	if len(values) == 0 {
		return interval{}
	}
	point := round(statistic(values), 3)
	if len(values) < 2 {
		return interval{Low: point, High: point}
	}
	random := rand.New(rand.NewSource(bootstrapSeed))
	resampled := make([]float64, bootstrapSamples)
	buffer := make([]float64, len(values))
	for index := 0; index < bootstrapSamples; index++ {
		for position := range buffer {
			buffer[position] = values[random.Intn(len(values))]
		}
		resampled[index] = statistic(buffer)
	}
	sort.Float64s(resampled)
	low := resampled[int(math.Floor(ciLow*float64(len(resampled))))]
	high := resampled[int(math.Ceil(ciHigh*float64(len(resampled))))-1]
	return interval{Low: round(low, 3), High: round(high, 3)}
}

func pairedStats(config runConfig, primary, peer []result, peerReport *loadReport) *pairedReport {
	if len(primary) == 0 || len(peer) == 0 {
		return nil
	}
	blocks := 0
	for _, res := range primary {
		if res.block+1 > blocks {
			blocks = res.block + 1
		}
	}
	primaryMeans := make([]float64, blocks)
	peerMeans := make([]float64, blocks)
	primaryCounts := make([]int, blocks)
	peerCounts := make([]int, blocks)
	for _, res := range primary {
		if !res.outcome.ok {
			continue
		}
		primaryMeans[res.block] += float64(res.latency) / float64(time.Millisecond)
		primaryCounts[res.block]++
	}
	for _, res := range peer {
		if !res.outcome.ok {
			continue
		}
		peerMeans[res.block] += float64(res.latency) / float64(time.Millisecond)
		peerCounts[res.block]++
	}
	deltas := make([]float64, 0, blocks)
	var deltaSum float64
	for block := 0; block < blocks; block++ {
		if primaryCounts[block] == 0 || peerCounts[block] == 0 {
			continue
		}
		delta := primaryMeans[block]/float64(primaryCounts[block]) - peerMeans[block]/float64(peerCounts[block])
		deltas = append(deltas, delta)
		deltaSum += delta
	}
	report := &pairedReport{Block: config.pairBlock, Blocks: blocks}
	if len(deltas) > 0 {
		report.MeanDeltaMS = round(deltaSum/float64(len(deltas)), 3)
		report.MeanDeltaCI = intervalFor(deltas, meanOf)
	}
	primaryLatencies := sampleLatencies(primary)
	peerLatencies := sampleLatencies(peer)
	report.P95DeltaMS = round(percentile(primaryLatencies, 95)-percentile(peerLatencies, 95), 3)
	report.P99DeltaMS = round(percentile(primaryLatencies, 99)-percentile(peerLatencies, 99), 3)
	report.PeerFirstHalfP95 = peerReport.FirstHalfP95MS
	report.PeerSecondHalfP95 = peerReport.SecondHalfP95MS
	if report.PeerFirstHalfP95 > 0 {
		report.DriftRatio = round(math.Abs(report.PeerSecondHalfP95-report.PeerFirstHalfP95)/report.PeerFirstHalfP95, 4)
	}
	return report
}

func sampleLatencies(results []result) []float64 {
	values := make([]float64, 0, len(results))
	for _, res := range results {
		if res.outcome.ok {
			values = append(values, float64(res.latency)/float64(time.Millisecond))
		}
	}
	return values
}

func latencyFor(values []float64) latency {
	if len(values) == 0 {
		return latency{}
	}
	sort.Float64s(values)
	mean := meanOf(values)
	var variance float64
	for _, value := range values {
		delta := value - mean
		variance += delta * delta
	}
	return latency{
		Mean:   round(mean, 2),
		Min:    round(values[0], 2),
		P50:    percentile(values, 50),
		P95:    percentile(values, 95),
		P99:    percentile(values, 99),
		Max:    round(values[len(values)-1], 2),
		StdDev: round(math.Sqrt(variance/float64(len(values))), 2),
	}
}

func percentile(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	index := int(math.Ceil(p/100*float64(len(sorted)))) - 1
	if index < 0 {
		index = 0
	}
	if index >= len(sorted) {
		index = len(sorted) - 1
	}
	return round(sorted[index], 2)
}

func round(value float64, places int) float64 {
	factor := math.Pow(10, float64(places))
	return math.Round(value*factor) / factor
}

func writeReport(path string, report loadReport) error {
	raw, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	return nil
}

type checkRecord struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail"`
}

func writeChecks(path string, checks []check) error {
	records := make([]checkRecord, 0, len(checks))
	for _, item := range checks {
		records = append(records, checkRecord{Name: item.name, Passed: item.pass, Detail: item.detail})
	}
	raw, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return fmt.Errorf("encode checks: %w", err)
	}
	if err := os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
		return fmt.Errorf("write checks: %w", err)
	}
	return nil
}

func printReport(report loadReport) {
	empty := ""
	if report.EmptyText > 0 {
		empty = fmt.Sprintf(", %d provider completions without text", report.EmptyText)
	}
	fmt.Printf("%s: %d/%d succeeded, p95 %.0f ms (CI %.0f..%.0f), first token p95 %.0f ms, %.2f req/s, errors %v%s\n",
		report.Label, report.Succeeded, report.Requests, report.LatencyMS.P95,
		report.LatencyCI.P95.Low, report.LatencyCI.P95.High, report.FirstTokenMS.P95,
		report.ThroughputRPS, report.ErrorCounts, empty)
}

func objectOf(value any) map[string]any {
	object, _ := value.(map[string]any)
	return object
}

func arrayOf(value any) []any {
	array, _ := value.([]any)
	return array
}

func stringOf(value any) string {
	text, _ := value.(string)
	return text
}

func intOf(object map[string]any, key string) int {
	if object == nil {
		return 0
	}
	switch value := object[key].(type) {
	case float64:
		return int(value)
	case int:
		return value
	}
	return 0
}

type thresholds struct {
	maxP95Ratio      float64
	maxP95AddMS      float64
	maxP99Ratio      float64
	maxP99AddMS      float64
	maxFirstTokenAdd float64
	minThroughput    float64
	maxErrorDeltaPct float64
	maxTokenDelta    float64
	tokenDeltaMin    int
	maxUsageMissing  float64
	ciSlack          float64
	maxDriftRatio    float64
	driftFloorMS     float64
	minRequests      int
	requireCI        bool
	requireUsage     bool
	requirePaired    bool
}

type check struct {
	name   string
	pass   bool
	detail string
}

func compare(args []string) int {
	fs := flag.NewFlagSet("compare", flag.ExitOnError)
	maxP95Ratio := fs.Float64("max-p95-ratio", 1.20, "candidate p95 divided by baseline p95")
	maxP95AddMS := fs.Float64("max-p95-add-ms", 100, "allowed p95 addition in milliseconds")
	maxP99Ratio := fs.Float64("max-p99-ratio", 1.50, "candidate p99 divided by baseline p99")
	maxP99AddMS := fs.Float64("max-p99-add-ms", 500, "allowed p99 addition in milliseconds")
	maxFirstTokenAdd := fs.Float64("max-first-token-add-ms", 250, "allowed first-token p95 addition in milliseconds")
	minThroughput := fs.Float64("min-throughput-ratio", 0.90, "candidate throughput divided by baseline")
	maxErrorDelta := fs.Float64("max-error-delta-pp", 0.5, "allowed error-rate increase in percentage points")
	maxTokenDelta := fs.Float64("max-token-delta-ratio", 0.15, "allowed relative difference in completion tokens")
	tokenDeltaMin := fs.Int("token-delta-min-tokens", 5, "absolute completion-token difference always tolerated")
	ciSlack := fs.Float64("ci-slack-ms", 100, "additional allowance for the upper confidence bound of the p95 difference")
	maxUsageMissing := fs.Float64("max-usage-missing-ratio", 0.0, "allowed share of responses without usage")
	maxDrift := fs.Float64("max-drift-ratio", 0.30, "allowed relative p95 drift between the halves of the baseline")
	driftFloor := fs.Float64("drift-floor-ms", 10, "absolute p95 drift below which the relative drift is ignored")
	minRequests := fs.Int("min-requests", 20, "smallest accepted sample size")
	requireCI := fs.Bool("require-ci", false, "fail when the p95 difference interval does not fit the budget")
	requireUsage := fs.Bool("require-usage", false, "fail when a response omits usage")
	requirePaired := fs.Bool("require-paired", false, "fail when the run was not interleaved")
	hardPerformance := fs.Bool("hard-performance", false, "fail on performance thresholds; without it only the quick checks count")
	checksPath := fs.String("checks", "", "write the evaluated checks as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 2 {
		fmt.Fprintln(os.Stderr, "usage: load compare [flags] baseline.json candidate.json")
		return 2
	}
	baseline, err := readReport(fs.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	candidate, err := readReport(fs.Arg(1))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	limit := thresholds{
		maxP95Ratio: *maxP95Ratio, maxP95AddMS: *maxP95AddMS,
		maxP99Ratio: *maxP99Ratio, maxP99AddMS: *maxP99AddMS,
		maxFirstTokenAdd: *maxFirstTokenAdd,
		minThroughput:    *minThroughput, maxErrorDeltaPct: *maxErrorDelta,
		maxTokenDelta: *maxTokenDelta, tokenDeltaMin: *tokenDeltaMin, maxUsageMissing: *maxUsageMissing, ciSlack: *ciSlack,
		maxDriftRatio: *maxDrift, driftFloorMS: *driftFloor, minRequests: *minRequests,
		requireCI: *requireCI, requireUsage: *requireUsage, requirePaired: *requirePaired,
	}
	checks := evaluate(baseline, candidate, limit)
	if *checksPath != "" {
		if err := writeChecks(*checksPath, checks); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
	}
	if !*hardPerformance {
		for index := range checks {
			switch checks[index].name {
			case "p95 latency", "p99 latency", "first token", "throughput", "baseline drift", "token comparability":
				checks[index].name += " (report)"
				checks[index].pass = true
				checks[index].detail = "informational at this sample size: " + checks[index].detail
			}
		}
	}
	fmt.Printf("performance smoke: %s -> %s\n", baseline.Label, candidate.Label)
	fmt.Printf("%-22s %10s %10s\n", "metric", "baseline", "gateway")
	fmt.Printf("%-22s %10d %10d\n", "succeeded/requests", baseline.Succeeded, candidate.Succeeded)
	fmt.Printf("%-22s %9.2f%% %9.2f%%\n", "error rate", (1-baseline.SuccessRate)*100, (1-candidate.SuccessRate)*100)
	fmt.Printf("%-22s %10.1f %10.1f\n", "p50 ms", baseline.LatencyMS.P50, candidate.LatencyMS.P50)
	fmt.Printf("%-22s %10.1f %10.1f\n", "p95 ms", baseline.LatencyMS.P95, candidate.LatencyMS.P95)
	fmt.Printf("%-22s %10.1f %10.1f\n", "p99 ms", baseline.LatencyMS.P99, candidate.LatencyMS.P99)
	fmt.Printf("%-22s %10.1f %10.1f\n", "first token p95", baseline.FirstTokenMS.P95, candidate.FirstTokenMS.P95)
	fmt.Printf("%-22s %10.2f %10.2f\n", "requests/s", baseline.ThroughputRPS, candidate.ThroughputRPS)
	fmt.Printf("%-22s %10d %10d\n", "completion tokens", baseline.Usage.CompletionTokens, candidate.Usage.CompletionTokens)
	if candidate.Paired != nil {
		fmt.Printf("paired mean delta %+.1f ms (90%% CI %+.1f..%+.1f), block count %d\n",
			candidate.Paired.MeanDeltaMS, candidate.Paired.MeanDeltaCI.Low, candidate.Paired.MeanDeltaCI.High,
			candidate.Paired.Blocks)
	}
	fmt.Println()
	status := 0
	for _, item := range checks {
		mark := "PASS"
		if !item.pass {
			mark = "FAIL"
			status = 1
		}
		fmt.Printf("%s %-22s %s\n", mark, item.name, item.detail)
	}
	return status
}

func evaluate(baseline, candidate loadReport, limit thresholds) []check {
	sameScenario := baseline.Protocol == candidate.Protocol &&
		baseline.Workload == candidate.Workload &&
		baseline.Stream == candidate.Stream &&
		baseline.Requests == candidate.Requests &&
		baseline.Concurrency == candidate.Concurrency &&
		baseline.Prompt == candidate.Prompt &&
		baseline.MaxTokens == candidate.MaxTokens &&
		baseline.NoThinking == candidate.NoThinking
	checks := []check{{
		name: "same scenario", pass: sameScenario,
		detail: fmt.Sprintf("protocol=%s stream=%t requests=%d concurrency=%d max_tokens=%d",
			candidate.Protocol, candidate.Stream, candidate.Requests, candidate.Concurrency, candidate.MaxTokens),
	}}
	checks = append(checks, check{
		name:   "sample size",
		pass:   candidate.Requests >= limit.minRequests,
		detail: fmt.Sprintf("%d requests (minimum %d)", candidate.Requests, limit.minRequests),
	})
	baselineErrorRate := 1 - baseline.SuccessRate
	candidateErrorRate := 1 - candidate.SuccessRate
	baselineValid := baselineErrorRate <= 0.01 && baseline.ErrorCounts["http_429"] == 0 && baseline.ErrorCounts["protocol"] == 0
	checks = append(checks, check{
		name: "baseline valid", pass: baselineValid,
		detail: fmt.Sprintf("error rate %.2f%%, 429 %d, protocol %d", baselineErrorRate*100, baseline.ErrorCounts["http_429"], baseline.ErrorCounts["protocol"]),
	})

	candidateClean := candidateErrorRate <= 0.01 && candidate.ErrorCounts["http_5xx"] == 0 && candidate.ErrorCounts["http_429"] == 0 && candidate.ErrorCounts["protocol"] == 0
	checks = append(checks, check{
		name: "gateway errors", pass: candidateClean,
		detail: fmt.Sprintf("error rate %.2f%%, 5xx %d, 429 %d, protocol %d", candidateErrorRate*100,
			candidate.ErrorCounts["http_5xx"], candidate.ErrorCounts["http_429"], candidate.ErrorCounts["protocol"]),
	})
	delta := candidateErrorRate - baselineErrorRate
	checks = append(checks, check{
		name: "error delta", pass: delta <= limit.maxErrorDeltaPct/100+1e-9,
		detail: fmt.Sprintf("%+.2f pp (limit %.2f pp)", delta*100, limit.maxErrorDeltaPct),
	})

	allowedP95Overhead := baseline.LatencyMS.P95*(limit.maxP95Ratio-1) + limit.maxP95AddMS
	p95Delta := candidate.LatencyMS.P95 - baseline.LatencyMS.P95
	p95Check := check{
		name: "p95 latency", pass: p95Delta <= allowedP95Overhead,
		detail: fmt.Sprintf("%+.1f ms (limit %+.1f ms)", p95Delta, allowedP95Overhead),
	}
	if len(baseline.LatencySamplesMS) >= 2 && len(candidate.LatencySamplesMS) >= 2 {
		if limit.requireCI {
			upper := differenceIntervalUpper(candidate.LatencySamplesMS, baseline.LatencySamplesMS, func(sample []float64) float64 { return percentile(sample, 95) })
			p95Check = check{
				name:   "p95 latency",
				pass:   upper <= allowedP95Overhead+limit.ciSlack,
				detail: fmt.Sprintf("%+.1f ms point, 90%% upper bound %+.1f ms (limit %+.1f ms + %.1f ms slack)", p95Delta, upper, allowedP95Overhead, limit.ciSlack),
			}
		}
	} else if limit.requireCI {
		p95Check = check{name: "p95 latency", pass: false, detail: "latency samples are missing"}
	}
	checks = append(checks, p95Check)

	allowedP99Overhead := baseline.LatencyMS.P99*(limit.maxP99Ratio-1) + limit.maxP99AddMS
	p99Delta := candidate.LatencyMS.P99 - baseline.LatencyMS.P99
	p99Check := check{
		name: "p99 latency", pass: p99Delta <= allowedP99Overhead,
		detail: fmt.Sprintf("%+.1f ms (limit %+.1f ms)", p99Delta, allowedP99Overhead),
	}
	if len(baseline.LatencySamplesMS) >= 2 && len(candidate.LatencySamplesMS) >= 2 {
		if limit.requireCI {
			upper := differenceIntervalUpper(candidate.LatencySamplesMS, baseline.LatencySamplesMS, func(sample []float64) float64 { return percentile(sample, 99) })
			p99Check = check{
				name:   "p99 latency",
				pass:   upper <= allowedP99Overhead+limit.ciSlack,
				detail: fmt.Sprintf("%+.1f ms point, 90%% upper bound %+.1f ms (limit %+.1f ms + %.1f ms slack)", p99Delta, upper, allowedP99Overhead, limit.ciSlack),
			}
		}
	} else if limit.requireCI {
		p99Check = check{name: "p99 latency", pass: false, detail: "latency samples are missing"}
	}
	checks = append(checks, p99Check)

	if baseline.FirstTokenMS.P95 > 0 && candidate.FirstTokenMS.P95 > 0 {
		ttftDelta := candidate.FirstTokenMS.P95 - baseline.FirstTokenMS.P95
		ttftCheck := check{
			name: "first token", pass: ttftDelta <= limit.maxFirstTokenAdd,
			detail: fmt.Sprintf("%+.1f ms (limit %+.1f ms)", ttftDelta, limit.maxFirstTokenAdd),
		}
		if len(baseline.FirstTokenSamplesMS) >= 2 && len(candidate.FirstTokenSamplesMS) >= 2 {
			if limit.requireCI {
				upper := differenceIntervalUpper(candidate.FirstTokenSamplesMS, baseline.FirstTokenSamplesMS, func(sample []float64) float64 { return percentile(sample, 95) })
				ttftCheck = check{
					name:   "first token",
					pass:   upper <= limit.maxFirstTokenAdd+limit.ciSlack,
					detail: fmt.Sprintf("%+.1f ms point, 90%% upper bound %+.1f ms (limit %+.1f ms + %.1f ms slack)", ttftDelta, upper, limit.maxFirstTokenAdd, limit.ciSlack),
				}
			}
		} else if limit.requireCI {
			ttftCheck = check{name: "first token", pass: false, detail: "first-token samples are missing"}
		}
		checks = append(checks, ttftCheck)
	} else {
		checks = append(checks, check{name: "first token", pass: true, detail: "not a streaming scenario"})
	}

	requiredThroughput := baseline.ThroughputRPS * limit.minThroughput
	checks = append(checks, check{
		name: "throughput", pass: candidate.ThroughputRPS >= requiredThroughput,
		detail: fmt.Sprintf("%.2f req/s (minimum %.2f)", candidate.ThroughputRPS, requiredThroughput),
	})

	usageMissingRatio := 0.0
	if total := candidate.Succeeded + candidate.UsageMissing; total > 0 {
		usageMissingRatio = float64(candidate.UsageMissing) / float64(total)
	}
	usageCheck := check{
		name: "usage coverage", pass: !limit.requireUsage || usageMissingRatio <= limit.maxUsageMissing,
		detail: fmt.Sprintf("%d without usage of %d (limit %.0f%%)", candidate.UsageMissing, candidate.Succeeded+candidate.UsageMissing, limit.maxUsageMissing*100),
	}
	checks = append(checks, usageCheck)

	tokenCheck := check{name: "token comparability", pass: true, detail: "usage unavailable"}
	if baseline.Usage.CompletionTokens > 0 && candidate.Usage.CompletionTokens > 0 {
		difference := math.Abs(float64(candidate.Usage.CompletionTokens - baseline.Usage.CompletionTokens))
		ratio := difference / float64(baseline.Usage.CompletionTokens)
		within := ratio <= limit.maxTokenDelta || difference <= float64(limit.tokenDeltaMin)
		tokenCheck = check{
			name:   "token comparability",
			pass:   within,
			detail: fmt.Sprintf("%d vs %d completion tokens (%.1f%% delta, limit %.0f%% or %d tokens)", candidate.Usage.CompletionTokens, baseline.Usage.CompletionTokens, ratio*100, limit.maxTokenDelta*100, limit.tokenDeltaMin),
		}
	}
	checks = append(checks, tokenCheck)

	driftCheck := check{name: "baseline drift", pass: true, detail: "unpaired run"}
	if candidate.Paired != nil {
		drift := candidate.Paired.DriftRatio
		absolute := math.Abs(candidate.Paired.PeerSecondHalfP95 - candidate.Paired.PeerFirstHalfP95)
		driftCheck = check{
			name:   "baseline drift",
			pass:   drift <= limit.maxDriftRatio || absolute <= limit.driftFloorMS,
			detail: fmt.Sprintf("%.0f%% absolute %.1f ms (limit %.0f%%, floor %.1f ms)", drift*100, absolute, limit.maxDriftRatio*100, limit.driftFloorMS),
		}
	} else if limit.requirePaired {
		driftCheck = check{name: "baseline drift", pass: false, detail: "the run was not interleaved"}
	}
	checks = append(checks, driftCheck)
	return checks
}

// differenceIntervalUpper returns the upper bound of the 90 percent interval of statistic(a) minus
// statistic(b), resampling both samples independently.
func differenceIntervalUpper(a, b []float64, statistic func([]float64) float64) float64 {
	if len(a) < 2 || len(b) < 2 {
		return statistic(a) - statistic(b)
	}
	random := rand.New(rand.NewSource(bootstrapSeed))
	bufferA := make([]float64, len(a))
	bufferB := make([]float64, len(b))
	differences := make([]float64, bootstrapSamples)
	for index := 0; index < bootstrapSamples; index++ {
		for position := range bufferA {
			bufferA[position] = a[random.Intn(len(a))]
		}
		for position := range bufferB {
			bufferB[position] = b[random.Intn(len(b))]
		}
		differences[index] = statistic(bufferA) - statistic(bufferB)
	}
	sort.Float64s(differences)
	return differences[int(math.Ceil(ciHigh*float64(len(differences))))-1]
}

func readReport(path string) (loadReport, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return loadReport{}, fmt.Errorf("read report: %w", err)
	}
	var report loadReport
	if err := json.Unmarshal(raw, &report); err != nil {
		return loadReport{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return report, nil
}

func textOfResponses(payload map[string]any) string {
	var text strings.Builder
	for _, value := range arrayOf(payload["output"]) {
		item := objectOf(value)
		for _, partValue := range arrayOf(item["content"]) {
			part := objectOf(partValue)
			if stringOf(part["type"]) == "output_text" {
				text.WriteString(stringOf(part["text"]))
			}
		}
	}
	return text.String()
}

func textOfMessages(payload map[string]any) string {
	var text strings.Builder
	for _, value := range arrayOf(payload["content"]) {
		block := objectOf(value)
		if stringOf(block["type"]) == "text" {
			text.WriteString(stringOf(block["text"]))
		}
	}
	return text.String()
}

func textOfGemini(payload map[string]any) string {
	var text strings.Builder
	for _, value := range arrayOf(payload["candidates"]) {
		candidate := objectOf(value)
		for _, partValue := range arrayOf(objectOf(candidate["content"])["parts"]) {
			part := objectOf(partValue)
			if thought, _ := part["thought"].(bool); !thought {
				text.WriteString(stringOf(part["text"]))
			}
		}
	}
	return text.String()
}
