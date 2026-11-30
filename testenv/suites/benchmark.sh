#!/usr/bin/env bash
set -euo pipefail
umask 077

# shellcheck source=../lib/lab.sh
. "$(dirname "$0")/../lib/lab.sh"
require_lab
# shellcheck source=../lib/console.sh
. "$LAB/lib/console.sh"

base=${SAFEAGENT_BASE_URL:-http://127.0.0.1:8080}
out="$LAB_RUNTIME/benchmark/$(date +%Y%m%dT%H%M%S)"
mkdir -p "$LAB_RUNTIME/benchmark"
CONSOLE_JAR="$LAB_RUNTIME/benchmark/cookies.txt"
console_login
requests=${LOAD_REQUESTS:-50}
concurrency=${LOAD_CONCURRENCY:-2}
warmup=${LOAD_WARMUP:-1}
max_tokens=${LOAD_MAX_TOKENS:-256}
pair_block=${LOAD_PAIR_BLOCK:-5}
cross_requests=${LOAD_CROSS_REQUESTS:-10}
strict=${LAB_BENCH_STRICT:-0}
started=$(date +%s%3N)

acceptance="$LAB_ROOT/testenv/acceptance.json"
max_p95_ratio=$(jq -r '.benchmark.maxP95OverheadRatio' "$acceptance")
max_p95_add_ms=$(jq -r '.benchmark.maxP95OverheadMS' "$acceptance")
max_p99_ratio=$(jq -r '.benchmark.maxP99OverheadRatio' "$acceptance")
max_p99_add_ms=$(jq -r '.benchmark.maxP99OverheadMS' "$acceptance")
max_ttft_add_ms=$(jq -r '.benchmark.maxFirstTokenOverheadMS' "$acceptance")
min_throughput_ratio=$(jq -r '.benchmark.minThroughputRatio' "$acceptance")
min_audit_coverage=$(jq -r '.benchmark.minAuditCoverage' "$acceptance")
max_error_rate=$(jq -r '.benchmark.maxErrorRate' "$acceptance")
max_error_delta_pp=$(awk -v rate="$max_error_rate" 'BEGIN {printf "%.4f", rate * 100}')
max_token_delta=$(jq -r '.benchmark.maxTokenDeltaRatio' "$acceptance")
max_usage_missing=$(jq -r '.benchmark.maxUsageMissingRatio' "$acceptance")
max_drift=$(jq -r '.benchmark.maxBaselineDriftRatio' "$acceptance")
min_requests=$(jq -r '.benchmark.minRequests' "$acceptance")
metrics_url=${SAFEAGENT_METRICS_URL:-http://127.0.0.1:19090}

if ! curl -fsS "$base/health" >/dev/null; then
  echo "the gateway is not healthy at $base; run make lab-setup or make lab-restart" >&2
  exit 1
fi

mkdir -p "$out" "$LAB_EVIDENCE"
cd "$LAB_ROOT"
export GOFLAGS="${GOFLAGS:--buildvcs=false}"
go build -trimpath -o "$out/loadgen" ./testenv/load

gateway_endpoint() {
  local format=$1 route=$2 stream=$3
  case "$format" in
    chat) printf '%s' "$base/v1/chat/completions" ;;
    responses) printf '%s' "$base/v1/responses" ;;
    messages) printf '%s' "$base/v1/messages" ;;
    gemini)
      if [ "$stream" = "true" ]; then
        printf '%s' "$base/v1beta/models/$route:streamGenerateContent?alt=sse"
      else
        printf '%s' "$base/v1beta/models/$route:generateContent"
      fi
      ;;
  esac
}

call_boundary() {
  local model=$1
  api_get "/projects/$SAFEAGENT_PROJECT/calls?model=$model&limit=1" | jq -r '.items[0].created_at // empty'
}

audit_for() {
  local model=$1 since=$2
  api_get_pages "/projects/$SAFEAGENT_PROJECT/calls?model=$model&limit=100" 3 | jq -s -c --arg since "$since" '
    def stamp: split(".") as $parts
      | ($parts[0] + "." + (((($parts[1] // "") + "000000000")[0:9])));
    [.[] | select($since == "" or (.created_at | stamp) > ($since | stamp))] as $calls
    | {
        calls: ($calls | length),
        completed: ([$calls[] | select(.state == "completed")] | length),
        ok: ([$calls[] | select(.outcome == "ok")] | length),
        failed: ([$calls[] | select(.state == "failed")] | length),
        blocked: ([$calls[] | select(.outcome == "blocked" or .outcome == "rejected")] | length),
        usage: ([$calls[] | select(.usage_known == true)] | length),
        attempts: ([$calls[].attempts] | unique),
        input_tokens: ([$calls[].input_tokens] | add // 0),
        output_tokens: ([$calls[].output_tokens] | add // 0)
      }'
}

wait_audit() {
  local model=$1 since=$2 expected=$3 audit=""
  for _ in $(seq 1 40); do
    audit=$(audit_for "$model" "$since")
    if [ "$(jq -r '.calls' <<<"$audit")" -ge "$expected" ]; then
      break
    fi
    sleep 0.25
  done
  jq -c --argjson expected "$expected" \
    '. + {expected:$expected, coverage:(if $expected > 0 then (if .calls > $expected then 1 else (.calls / $expected) end) else 0 end)}' <<<"$audit"
}

# Resource sampling runs for the whole benchmark so growth and CPU per call are reported next to the
# latency comparison instead of being inferred from the host alone.
gateway_pid=$(cat "$LAB_RUNTIME/gateway.pid" 2>/dev/null || true)
resources="$out/resources.jsonl"
: > "$resources"
sampler=""
if [ -n "$gateway_pid" ] && kill -0 "$gateway_pid" 2>/dev/null; then
  (
    while true; do
      rss=$(awk '/VmRSS/{print $2}' "/proc/$gateway_pid/status" 2>/dev/null || echo 0)
      ticks=$(awk '{print $14+$15}' "/proc/$gateway_pid/stat" 2>/dev/null || echo 0)
      inflight=$(curl -fsS -m 1 "$metrics_url/metrics" 2>/dev/null | jq -r '.safeagent_in_flight // 0' 2>/dev/null || echo 0)
      goroutines=$(curl -fsS -m 1 "$metrics_url/metrics" 2>/dev/null | jq -r '.safeagent_goroutines // 0' 2>/dev/null || echo 0)
      jq -nc --argjson rss "${rss:-0}" --argjson ticks "${ticks:-0}" \
        --argjson inflight "${inflight:-0}" --argjson goroutines "${goroutines:-0}" \
        '{rss_kb:$rss,cpu_ticks:$ticks,in_flight:$inflight,goroutines:$goroutines}' >> "$resources"
      sleep 0.25
    done
  ) &
  sampler=$!
fi
stop_sampler() {
  if [ -n "$sampler" ]; then
    kill "$sampler" 2>/dev/null || true
    wait "$sampler" 2>/dev/null || true
    sampler=""
  fi
}
trap stop_sampler EXIT

scenarios="$out/scenarios.jsonl"
crossings="$out/cross.jsonl"
: > "$scenarios"
: > "$crossings"
bench_passed=0
bench_failed=0

printf 'benchmark: %d requests per native run, interleaved blocks of %d, concurrency %d, warm-up %d, max tokens %d; %d cross requests\n' \
  "$requests" "$pair_block" "$concurrency" "$warmup" "$max_tokens" "$cross_requests"

formats=($SAFEAGENT_AVAILABLE_FORMATS)
declare -A route
load_routes
if [ ${#formats[@]} -eq 0 ]; then
  echo "no provider format is configured; the benchmark needs at least one" >&2
  exit 1
fi

for format in "${formats[@]}"; do
  upper=${format^^}
  route_name=${route[$format]}
  direct_url=$(upstream "$format" ENDPOINT)
  if [ -z "$direct_url" ]; then
    echo "SAFEAGENT_UPSTREAM_${upper}_ENDPOINT is required for the direct baseline" >&2
    exit 1
  fi
  direct_model=$(upstream "$format" MODEL)
  direct_key=$(upstream "$format" KEY)
  no_thinking=$(upstream "$format" NO_THINKING)
  no_thinking=${no_thinking:-1}
  for stream in false true; do
    name=$format-$([ "$stream" = "true" ] && echo stream || echo json)
    baseline="$out/baseline-$name.json"
    gateway="$out/gateway-$name.json"
    printf '\n=== %s native\n' "$name"
    since=$(call_boundary "$route_name")
    status=0
    SAFEAGENT_LOAD_KEY="$SAFEAGENT_MATRIX_KEY" SAFEAGENT_LOAD_PEER_KEY="$direct_key" "$out/loadgen" \
      -label "gateway-$name" -protocol "$format" -endpoint "$(gateway_endpoint "$format" "$route_name" "$stream")" \
      -model "$route_name" -stream="$stream" -requests "$requests" -concurrency "$concurrency" -warmup "$warmup" \
      -max-tokens "$max_tokens" -no-thinking="$no_thinking" -pair-block "$pair_block" \
      -peer-endpoint "$direct_url" -peer-model "$direct_model" -peer-protocol "$format" \
      -peer-report "$baseline" -report "$gateway" > "$out/load-$name.log" 2>&1 || status=$?
    if [ "$status" != "0" ]; then
      fail "benchmark $name: the load generator failed; see $out/load-$name.log"
      bench_failed=$((bench_failed + 1))
      continue
    fi
    audit=$(wait_audit "$route_name" "$since" "$((requests + warmup))")
    result=$(jq -nc --slurpfile baseline "$baseline" --slurpfile gateway "$gateway" --argjson audit "$audit" \
      --arg label "$name" --arg format "$format" --argjson stream "$stream" \
      --argjson max_coverage "$min_audit_coverage" '
      ($baseline[0]) as $b | ($gateway[0]) as $g
      | {
          label:$label,format:$format,stream:$stream,
          requests:$b.requests,concurrency:$b.concurrency,warmup:$b.warmup,max_tokens:$b.max_tokens,
          baseline:{latency:$b.latency_ms,latency_ci:$b.latency_ci90_ms,first_token:$b.first_token_ms,
            throughput_rps:$b.throughput_rps,tokens_per_second:$b.tokens_per_second,
            success_rate:$b.success_rate,error_rate:(1 - $b.success_rate),usage:$b.usage,
            usage_missing:$b.usage_missing,error_counts:$b.error_counts},
          gateway:{latency:$g.latency_ms,latency_ci:$g.latency_ci90_ms,first_token:$g.first_token_ms,
            throughput_rps:$g.throughput_rps,tokens_per_second:$g.tokens_per_second,
            success_rate:$g.success_rate,error_rate:(1 - $g.success_rate),usage:$g.usage,
            usage_missing:$g.usage_missing,failed:$g.failed,empty_text:$g.empty_text,
            error_counts:$g.error_counts},
          overhead:{p95_ms:($g.latency_ms.p95_ms - $b.latency_ms.p95_ms),
            p95_ratio:(if $b.latency_ms.p95_ms > 0 then ($g.latency_ms.p95_ms / $b.latency_ms.p95_ms) else 0 end),
            p99_ms:($g.latency_ms.p99_ms - $b.latency_ms.p99_ms),
            p99_ratio:(if $b.latency_ms.p99_ms > 0 then ($g.latency_ms.p99_ms / $b.latency_ms.p99_ms) else 0 end),
            ttft_p95_ms:($g.first_token_ms.p95_ms - $b.first_token_ms.p95_ms),
            throughput_ratio:(if $b.throughput_rps > 0 then ($g.throughput_rps / $b.throughput_rps) else 0 end)},
          paired:($g.paired // null),
          audit:$audit
        }')
    jq -c <<<"$result" >> "$scenarios"

    failed_checks=()
    if [ "$(jq -r '.audit.calls' <<<"$result")" != "$((requests + warmup))" ]; then
      failed_checks+=("audit count $(jq -r '.audit.calls' <<<"$result")")
    fi
    if [ "$(jq -r '.audit.completed' <<<"$result")" != "$((requests + warmup))" ]; then
      failed_checks+=("completed $(jq -r '.audit.completed' <<<"$result")")
    fi
    if [ "$(jq -r '.audit.usage' <<<"$result")" != "$((requests + warmup))" ]; then
      failed_checks+=("usage $(jq -r '.audit.usage' <<<"$result")")
    fi
    if [ "$(jq -r '.audit.attempts | join(",")' <<<"$result")" != "1" ]; then
      failed_checks+=("attempts $(jq -c '.audit.attempts' <<<"$result")")
    fi
    if ! awk -v rate="$(jq -r '.gateway.error_rate' <<<"$result")" -v limit="$max_error_rate" 'BEGIN {exit !(rate <= limit)}'; then
      failed_checks+=("gateway error rate $(jq -r '.gateway.error_rate' <<<"$result")")
    fi
    if ! awk -v rate="$(jq -r '.baseline.error_rate' <<<"$result")" -v limit="$max_error_rate" 'BEGIN {exit !(rate <= limit)}'; then
      failed_checks+=("baseline error rate $(jq -r '.baseline.error_rate' <<<"$result")")
    fi
    if [ ${#failed_checks[@]} -eq 0 ]; then
      pass "benchmark $name audit coverage and request accounting"
      bench_passed=$((bench_passed + 1))
    else
      fail "benchmark $name audit: $(IFS=', '; echo "${failed_checks[*]}")"
      bench_failed=$((bench_failed + 1))
    fi
    if [ "$strict" = "1" ]; then
      status=0
      "$out/loadgen" compare --hard-performance --require-ci --require-paired --require-usage \
        --max-p95-ratio "$max_p95_ratio" --max-p95-add-ms "$max_p95_add_ms" \
        --max-p99-ratio "$max_p99_ratio" --max-p99-add-ms "$max_p99_add_ms" \
        --max-first-token-add-ms "$max_ttft_add_ms" \
        --min-throughput-ratio "$min_throughput_ratio" --max-error-delta-pp "$max_error_delta_pp" \
        --max-token-delta-ratio "$max_token_delta" --max-usage-missing-ratio "$max_usage_missing" \
        --max-drift-ratio "$max_drift" --min-requests "$min_requests" \
        "$baseline" "$gateway" >> "$out/compare-$name.log" 2>&1 || status=$?
      if [ "$status" = "0" ]; then
        pass "benchmark $name performance budget"
        bench_passed=$((bench_passed + 1))
      else
        fail "benchmark $name performance budget; see $out/compare-$name.log"
        bench_failed=$((bench_failed + 1))
      fi
    else
      "$out/loadgen" compare "$baseline" "$gateway" >> "$out/compare-$name.log" 2>&1 || true
    fi
  done
done

printf '\n=== cross-format sample\n'
for client in "${LAB_FORMATS[@]}"; do
  for format in "${formats[@]}"; do
    route_name=${route[$format]}
    no_thinking=$(upstream "$format" NO_THINKING)
    no_thinking=${no_thinking:-1}
    for stream in false true; do
      label=cross-$client-$format-$([ "$stream" = "true" ] && echo stream || echo json)
      report="$out/$label.json"
      status=0
      SAFEAGENT_LOAD_KEY="$SAFEAGENT_MATRIX_KEY" "$out/loadgen" \
        -label "$label" -protocol "$client" -endpoint "$(gateway_endpoint "$client" "$route_name" "$stream")" \
        -model "$route_name" -stream="$stream" -requests "$cross_requests" -concurrency "$concurrency" -warmup "$warmup" \
        -max-tokens "$max_tokens" -no-thinking="$no_thinking" -report "$report" > "$out/cross-$label.log" 2>&1 || status=$?
      if [ "$status" = "0" ] && jq -e --argjson n "$cross_requests" '.failed == 0 and .succeeded == $n and (.empty_text // 0) == 0' "$report" >/dev/null; then
        pass "cross $client->$format $([ "$stream" = "true" ] && echo stream || echo json)"
        bench_passed=$((bench_passed + 1))
        jq -c --arg label "$label" --arg client "$client" --arg format "$format" --argjson stream "$stream" \
          '{label:$label,client:$client,format:$format,stream:$stream,succeeded:.succeeded,failed:.failed,
            requests:.requests,latency:.latency_ms,first_token:.first_token_ms,
            latency_ci:.latency_ci90_ms,throughput_rps:.throughput_rps,empty_text:(.empty_text // 0)}' \
          "$report" >> "$crossings"
      else
        fail "cross $client->$format $([ "$stream" = "true" ] && echo stream || echo json): $(jq -c '{succeeded,failed,error_counts,empty_text}' "$report" 2>/dev/null || echo 'no report')"
        bench_failed=$((bench_failed + 1))
      fi
    done
  done
done

stop_sampler
sleep 0.3
host=$(jq -r '.host' "$out/gateway-$(echo "${formats[0]}")-json.json" 2>/dev/null || echo '{}')
duration=$(( $(date +%s%3N) - started ))
jq -s '.' "$scenarios" > "$out/scenarios.json"
{ jq -s '.' "$crossings"; } > "$out/cross.json"
jq -n --slurpfile scenario_file "$out/scenarios.json" --slurpfile cross_file "$out/cross.json" \
  --slurpfile resources_file "$resources" \
  --arg started_at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" --argjson duration "$duration" \
  --argjson requests "$requests" --argjson concurrency "$concurrency" --argjson warmup "$warmup" \
  --argjson pair_block "$pair_block" --argjson max_tokens "$max_tokens" \
  --argjson passed "$bench_passed" --argjson failed "$bench_failed" \
  --argjson min_coverage "$min_audit_coverage" --argjson host "$host" '
  ($scenario_file[0]) as $scenarios | ($cross_file[0]) as $cross | ($resources_file) as $resources |
  {suite:"benchmark",started_at:$started_at,duration_ms:$duration,
   requests:$requests,concurrency:$concurrency,warmup:$warmup,pair_block:$pair_block,max_tokens:$max_tokens,
   host:$host,passed:$passed,failed:$failed,scenarios:$scenarios,cross:$cross,
   resources:(if ($resources|length) > 0 then
     {peak_rss_mb:(([$resources[].rss_kb]|max)/1024),final_rss_mb:(([$resources[].rss_kb]|last)/1024),
      memory_growth_mb:((([$resources[].rss_kb]|max) - ($resources[0].rss_kb))/1024),
      cpu_ms:((([$resources[].cpu_ticks]|last) - $resources[0].cpu_ticks)*10),
      peak_in_flight:([$resources[].in_flight]|max),
      initial_goroutines:$resources[0].goroutines,final_goroutines:([$resources[].goroutines]|last)}
    else {} end),
   failures:([$scenarios[] | select(.audit.calls != .audit.expected) | "\(.label): audit \(.audit.calls)/\(.audit.expected)"] +
             [$scenarios[] | select(.gateway.failed > 0) | "\(.label): \(.gateway.failed) failed"])}
  ' > "$LAB_EVIDENCE/benchmark.json"

{
  printf '# Benchmark\n\n'
  printf '%d requests per native scenario, interleaved blocks of %d, concurrency %d, warm-up %d, max tokens %d.\n\n' \
    "$requests" "$pair_block" "$concurrency" "$warmup" "$max_tokens"
  printf '| scenario | p50 | p95 | p95 90%% CI | p99 | direct p95 | p95 delta | paired delta CI | TTFT p95 | req/s | direct req/s | audit |\n'
  printf '| --- | ---: | ---: | --- | ---: | ---: | ---: | --- | ---: | ---: | ---: | ---: |\n'
  jq -r '.scenarios[] | "| \(.label) | \(.gateway.latency.p50_ms) | \(.gateway.latency.p95_ms) | \(.gateway.latency_ci.p95.low)..\(.gateway.latency_ci.p95.high) | \(.gateway.latency.p99_ms) | \(.baseline.latency.p95_ms) | \(.overhead.p95_ms) | \(if .paired then "\(.paired.mean_delta_ms) (\(.paired.mean_delta_ci90.low)..\(.paired.mean_delta_ci90.high))" else "-" end) | \(.gateway.first_token.p95_ms) | \(.gateway.throughput_rps) | \(.baseline.throughput_rps) | \((.audit.coverage * 100) | floor)% |"' "$LAB_EVIDENCE/benchmark.json"
  printf '\n'
  printf 'resources: '
  jq -r '.resources | "peak RSS \(.peak_rss_mb | floor) MB, growth \(.memory_growth_mb | floor) MB, CPU \(.cpu_ms) ms, peak in-flight \(.peak_in_flight), goroutines \(.initial_goroutines) -> \(.final_goroutines)"' "$LAB_EVIDENCE/benchmark.json"
  printf '\ncross-format samples: %d\n' "$(jq '.cross | length' "$LAB_EVIDENCE/benchmark.json")"
} > "$LAB_EVIDENCE/benchmark.md"

printf '\nbenchmark report: %s\n' "$LAB_EVIDENCE/benchmark.md"
summary
