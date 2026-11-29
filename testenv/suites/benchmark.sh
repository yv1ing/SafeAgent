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
requests=${LOAD_REQUESTS:-50}
concurrency=${LOAD_CONCURRENCY:-2}
warmup=${LOAD_WARMUP:-1}
max_tokens=${LOAD_MAX_TOKENS:-256}
cross_requests=${LOAD_CROSS_REQUESTS:-10}
strict=${LAB_BENCH_STRICT:-0}
started=$(date +%s%3N)
max_p95_ratio=$(jq -r '.benchmark.maxP95OverheadRatio' "$LAB_ROOT/testenv/acceptance.json")
max_p95_add_ms=$(jq -r '.benchmark.maxP95OverheadMS' "$LAB_ROOT/testenv/acceptance.json")
min_throughput_ratio=$(jq -r '.benchmark.minThroughputRatio' "$LAB_ROOT/testenv/acceptance.json")
min_audit_coverage=$(jq -r '.benchmark.minAuditCoverage' "$LAB_ROOT/testenv/acceptance.json")
max_error_delta_pp=$(jq -r '.benchmark.maxErrorRate * 100' "$LAB_ROOT/testenv/acceptance.json")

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

measure() {
  local label=$1 protocol=$2 endpoint=$3 model=$4 stream=$5 key=$6 report=$7 count=$8 no_thinking=${9:-1}
  local status=0
  SAFEAGENT_LOAD_KEY="$key" "$out/loadgen" \
    -label "$label" -protocol "$protocol" -endpoint "$endpoint" -model "$model" -stream="$stream" \
    -requests "$count" -concurrency "$concurrency" -warmup "$warmup" \
    -max-tokens "$max_tokens" -no-thinking="$no_thinking" -report "$report" || status=$?
  return "$status"
}

call_ids_for() {
  local model=$1
  api_get "/projects/$SAFEAGENT_PROJECT/calls?model=$model&limit=100" | jq -c '[.items[].id]'
}

audit_for() {
  local model=$1 before=$2
  api_get "/projects/$SAFEAGENT_PROJECT/calls?model=$model&limit=100" | jq -c --argjson before "$before" '
    def pct(p): . as $values
      | if ($values | length) == 0 then 0
        else (($values | length) * p / 100 | ceil - 1) as $index
          | $values[([$index, 0] | max)]
        end;
    [.items[] | select((.id as $id | $before | index($id)) == null)] as $calls
    | {
        calls: ($calls | length),
        completed: ([$calls[] | select(.state == "completed")] | length),
        failed: ([$calls[] | select(.state == "failed")] | length),
        blocked: ([$calls[] | select(.outcome == "blocked" or .outcome == "rejected")] | length),
        usage_known: (($calls | length) > 0 and ([$calls[].usage_known] | all)),
        input_tokens: ([$calls[].input_tokens] | add // 0),
        output_tokens: ([$calls[].output_tokens] | add // 0),
        duration_p50_ms: ([$calls[].duration_ms] | sort | pct(50)),
        duration_p95_ms: ([$calls[].duration_ms] | sort | pct(95)),
        first_token_p95_ms: ([$calls[].first_token_ms | select(. > 0)] | sort | pct(95))
      }'
}

wait_audit() {
  local model=$1 before=$2 expected=$3 audit=""
  for _ in $(seq 1 40); do
    audit=$(audit_for "$model" "$before")
    if [ "$(jq -r '.calls' <<<"$audit")" -ge "$expected" ]; then
      printf '%s' "$audit"
      return 0
    fi
    sleep 0.25
  done
  printf '%s' "$audit"
}

scenario_checks() {
  local baseline=$1 gateway=$2 audit=$3 label=$4
  jq -n --slurpfile baseline "$baseline" --slurpfile gateway "$gateway" --argjson audit "$audit" \
    --arg label "$label" '
    ($baseline[0]) as $b | ($gateway[0]) as $g
    | ($b.success_rate) as $bs | ($g.success_rate) as $gs
    | (1 - $bs) as $berr | (1 - $gs) as $gerr
    | (($g.latency_ms.p95_ms / (if $b.latency_ms.p95_ms > 0 then $b.latency_ms.p95_ms else 1 end))) as $p95ratio
    | (($g.throughput_rps / (if $b.throughput_rps > 0 then $b.throughput_rps else 1 end))) as $throughputratio
    | {
        label:$label,
        requests:$b.requests,concurrency:$b.concurrency,warmup:$b.warmup,max_tokens:$b.max_tokens,
        baseline:{latency:$b.latency_ms,first_token:$b.first_token_ms,throughput_rps:$b.throughput_rps,tokens_per_second:$b.tokens_per_second,success_rate:$bs,error_rate:$berr,usage:$b.usage},
        gateway:{latency:$g.latency_ms,first_token:$g.first_token_ms,throughput_rps:$g.throughput_rps,tokens_per_second:$g.tokens_per_second,success_rate:$gs,error_rate:$gerr,usage:$g.usage,failed:$g.failed,empty_text:$g.empty_text},
        overhead:{p95_ms:($g.latency_ms.p95_ms - $b.latency_ms.p95_ms),p95_ratio:$p95ratio,ttft_p95_ms:($g.first_token_ms.p95_ms - $b.first_token_ms.p95_ms),throughput_ratio:$throughputratio},
        audit:($audit + {expected:($b.requests + $b.warmup),coverage:(if ($audit.calls) >= ($b.requests + $b.warmup) then 1 else (($audit.calls) / ($b.requests + $b.warmup)) end)})
      }'
}

scenarios="$out/scenarios.jsonl"
crossings="$out/cross.jsonl"
: > "$scenarios"
: > "$crossings"
failures=0
bench_passed=0
bench_failed=0

printf 'benchmark: %d requests per native run, concurrency %d, warm-up %d, max tokens %d; %d cross requests\n' \
  "$requests" "$concurrency" "$warmup" "$max_tokens" "$cross_requests"

formats=($SAFEAGENT_AVAILABLE_FORMATS)
declare -A route
load_routes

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
    measure "baseline-$name" "$format" "$direct_url" "$direct_model" "$stream" "$direct_key" "$baseline" "$requests" "$no_thinking"
    before=$(call_ids_for "$route_name")
    measure "gateway-$name" "$format" "$(gateway_endpoint "$format" "$route_name" "$stream")" "$route_name" "$stream" "$SAFEAGENT_MATRIX_KEY" "$gateway" "$requests" "$no_thinking"
    audit=$(wait_audit "$route_name" "$before" "$((requests + warmup))")
    result=$(scenario_checks "$baseline" "$gateway" "$audit" "$name")
    jq -c --arg format "$format" --argjson stream "$stream" '. + {format:$format,stream:$stream}' <<<"$result" >> "$scenarios"
    coverage=$(jq -r '.audit.coverage' <<<"$result")
    if awk -v coverage="$coverage" -v minimum="$min_audit_coverage" 'BEGIN {exit !(coverage >= minimum)}'; then
      pass "benchmark $name audit coverage"
      bench_passed=$((bench_passed + 1))
    else
      fail "benchmark $name audit coverage: $(jq -c '.audit' <<<"$result")"
      bench_failed=$((bench_failed + 1))
    fi
    if [ "$strict" = "1" ]; then
      if "$out/loadgen" compare --hard-performance \
        --max-p95-ratio "$max_p95_ratio" --max-p95-add-ms "$max_p95_add_ms" \
        --min-throughput-ratio "$min_throughput_ratio" --max-error-delta-pp "$max_error_delta_pp" \
        "$baseline" "$gateway" >> "$out/compare-$name.log" 2>&1; then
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
      measure "$label" "$client" "$(gateway_endpoint "$client" "$route_name" "$stream")" "$route_name" "$stream" "$SAFEAGENT_MATRIX_KEY" "$report" "$cross_requests" "$no_thinking"
      if jq -e '.failed == 0 and .succeeded == .requests' "$report" >/dev/null; then
        pass "cross $client->$format $([ "$stream" = "true" ] && echo stream || echo json)"
        bench_passed=$((bench_passed + 1))
        jq -c --arg label "$label" --arg client "$client" --arg format "$format" --argjson stream "$stream" \
          '{label:$label,client:$client,format:$format,stream:$stream,succeeded:.succeeded,failed:.failed,requests:.requests,latency:.latency_ms,first_token:.first_token_ms,throughput_rps:.throughput_rps}' \
          "$report" >> "$crossings"
      else
        fail "cross $client->$format $([ "$stream" = "true" ] && echo stream || echo json): $(jq -c '{succeeded,failed,error_counts}' "$report")"
        bench_failed=$((bench_failed + 1))
      fi
    done
  done
done

duration=$(( $(date +%s%3N) - started ))
{ jq -s '.' "$scenarios"; } > "$out/scenarios.json"
{ jq -s '.' "$crossings"; } > "$out/cross.json"
jq -n --argjson scenarios "$(cat "$out/scenarios.json")" --argjson cross "$(cat "$out/cross.json")" \
  --arg started_at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" --argjson duration "$duration" \
  --argjson requests "$requests" --argjson concurrency "$concurrency" --argjson warmup "$warmup" \
  --argjson max_tokens "$max_tokens" --argjson passed "$bench_passed" --argjson failed "$bench_failed" \
  --argjson min_coverage "$min_audit_coverage" \
  --slurpfile first "$out/gateway-${formats[0]}-json.json" '
  {suite:"benchmark",started_at:$started_at,duration_ms:$duration,
   requests:$requests,concurrency:$concurrency,warmup:$warmup,max_tokens:$max_tokens,
   host:($first[0].host // {}),passed:$passed,failed:$failed,
   scenarios:$scenarios,cross:$cross,
   failures:[$scenarios[] | select(.audit.coverage < $min_coverage) | "\(.label): audit coverage \(.audit.coverage)"]}
  ' > "$LAB_EVIDENCE/benchmark.json"

{
  printf '# Benchmark\n\n'
  printf '%d requests, concurrency %d, warm-up %d, max tokens %d.\n\n' "$requests" "$concurrency" "$warmup" "$max_tokens"
  printf '| scenario | p50 | p95 | p99 | TTFT p95 | req/s | baseline p95 | overhead | audit |\n'
  printf '| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |\n'
  jq -r '.scenarios[] | "| \(.label) | \(.gateway.latency.p50_ms) | \(.gateway.latency.p95_ms) | \(.gateway.latency.p99_ms) | \(.gateway.first_token.p95_ms) | \(.gateway.throughput_rps) | \(.baseline.latency.p95_ms) | \(.overhead.p95_ms) | \((.audit.coverage * 100) | floor)% |"' "$LAB_EVIDENCE/benchmark.json"
  printf '\n'
  printf 'cross-format samples: %d\n' "$(jq '.cross | length' "$LAB_EVIDENCE/benchmark.json")"
} > "$LAB_EVIDENCE/benchmark.md"

printf '\nbenchmark report: %s\n' "$LAB_EVIDENCE/benchmark.md"
summary
