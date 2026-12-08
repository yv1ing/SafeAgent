#!/usr/bin/env bash
set -euo pipefail
umask 077

# shellcheck source=../lib/lab.sh
. "$(dirname "$0")/../lib/lab.sh"
require_lab
# shellcheck source=../lib/console.sh
. "$LAB/lib/console.sh"
# shellcheck source=../lib/protocol.sh
. "$LAB/lib/protocol.sh"

mkdir -p "$LAB_RUNTIME/performance" "$LAB_EVIDENCE"
CONSOLE_JAR="$LAB_RUNTIME/performance/cookies.txt"
console_login
run="$(date +%s)-$$"
base=${SAFEAGENT_BASE_URL:-http://127.0.0.1:8080}
metrics_url=${SAFEAGENT_METRICS_URL:-http://127.0.0.1:19090}
requests=${PERF_REQUESTS:-80}
pair_block=${PERF_PAIR_BLOCK:-4}
strict=${LAB_PERF_STRICT:-0}
max_tokens=${PERF_MAX_TOKENS:-16}
out="$LAB_RUNTIME/performance/$(date +%Y%m%dT%H%M%S)"
mkdir -p "$out"

acceptance="$LAB_ROOT/testenv/acceptance.json"
max_p95_add=$(jq -r '.performance.maxP95OverheadMS' "$acceptance")
max_p99_add=$(jq -r '.performance.maxP99OverheadMS' "$acceptance")
max_ttft_add=$(jq -r '.performance.maxFirstTokenOverheadMS' "$acceptance")
large_p95_add=$(jq -r '.performance.maxLargeP95OverheadMS' "$acceptance")
large_p99_add=$(jq -r '.performance.maxLargeP99OverheadMS' "$acceptance")
large_ttft_add=$(jq -r '.performance.maxLargeFirstTokenOverheadMS' "$acceptance")
min_throughput_ratio=$(jq -r '.performance.minThroughputRatio' "$acceptance")
max_feature_add=$(jq -r '.performance.maxFeatureOverheadMS' "$acceptance")
max_memory_growth=$(jq -r '.performance.maxMemoryGrowthMB' "$acceptance")
max_goroutine_growth=$(jq -r '.performance.maxGoroutineGrowth' "$acceptance")
min_gateway_rps=$(jq -r '.performance.minGatewayRPS' "$acceptance")
min_scaling=$(jq -r '.performance.minScalingRatio' "$acceptance")
min_coverage=$(jq -r '.performance.minAuditCoverage' "$acceptance")
max_error_rate=$(jq -r '.performance.maxErrorRate' "$acceptance")

cd "$LAB_ROOT"
go build -trimpath -o "$out/loadgen" ./testenv/load
go build -trimpath -o "$out/fault-server" ./testenv/faults
"$out/fault-server" -listen 127.0.0.1:18085 > "$out/fault-server.log" 2>&1 &
fault_pid=$!
echo "$fault_pid" > "$LAB_RUNTIME/performance/fault-server.pid"
project=""
channels=()
models=()
providers=()
routes=()
sampler=""
idle_temp=""
cleanup() {
  if [ -n "$idle_temp" ] && [ -f "$idle_temp" ]; then
    SAFEAGENT_LAB_CONFIG="$LAB_RUNTIME/config.toml" SKIP_WEB=1 "$LAB_ROOT/testenv/scripts/restart-gateway.sh" >/dev/null 2>&1 || true
    rm -f "$idle_temp"
    idle_temp=""
  fi
  if [ -n "$sampler" ]; then
    kill "$sampler" 2>/dev/null || true
  fi
  kill "$fault_pid" 2>/dev/null || true
  rm -f "$LAB_RUNTIME/performance/fault-server.pid"
  if [ -n "$project" ]; then
    api_delete "/projects/$project"
  fi
  local id
  if [ -n "$project" ]; then
    for id in "${routes[@]}"; do
      api_delete "/projects/$project/routes/$id" >/dev/null 2>&1 || true
    done
  fi
  for id in "${channels[@]}"; do
    api_delete "/channels/$id?acknowledge=true&detach_targets=true"
  done
  for id in "${models[@]}"; do
    api_delete "/models/$id?acknowledge=true&detach_targets=true"
  done
  for id in "${providers[@]}"; do
    api_delete "/providers/$id"
  done
  rm -f "$CONSOLE_JAR"
}
cleanup_register cleanup
for _ in $(seq 1 50); do
  curl -fsS http://127.0.0.1:18085/chat/text >/dev/null 2>&1 && break
  sleep 0.1
done
if ! kill -0 "$fault_pid" 2>/dev/null; then
  echo "the performance fault upstream failed to start on 127.0.0.1:18085" >&2
  cat "$out/fault-server.log" >&2
  exit 1
fi

gateway_pid=$(cat "$LAB_RUNTIME/gateway.pid" 2>/dev/null || true)
if [ -z "$gateway_pid" ] || ! kill -0 "$gateway_pid" 2>/dev/null; then
  echo "the gateway pid is unavailable; run make lab-restart first" >&2
  exit 1
fi
resources="$out/resources.jsonl"
: > "$resources"
sampler_pid=""
start_sampler() {
  (
    while true; do
      rss=$(awk '/VmRSS/{print $2}' "/proc/$gateway_pid/status" 2>/dev/null || echo 0)
      ticks=$(awk '{print $14+$15}' "/proc/$gateway_pid/stat" 2>/dev/null || echo 0)
      inflight=$(curl -fsS -m 1 "$metrics_url/metrics" 2>/dev/null | jq -r '.safeagent_in_flight // 0' 2>/dev/null || echo 0)
      goroutines=$(curl -fsS -m 1 "$metrics_url/metrics" 2>/dev/null | jq -r '.safeagent_goroutines // 0' 2>/dev/null || echo 0)
      jq -nc --argjson rss "${rss:-0}" --argjson ticks "${ticks:-0}" \
        --argjson inflight "${inflight:-0}" --argjson goroutines "${goroutines:-0}" \
        '{rss_kb:$rss,cpu_ticks:$ticks,in_flight:$inflight,goroutines:$goroutines}' >> "$resources"
      sleep 0.2
    done
  ) &
  sampler_pid=$!
}
start_sampler
sampler=$sampler_pid

declare -A format_endpoint=(
  [chat]="$base/v1/chat/completions"
  [responses]="$base/v1/responses"
  [messages]="$base/v1/messages"
)
declare -A direct_path=([chat]=/chat/text [responses]=/responses/bench [messages]=/messages/bench)
declare -A channel_format=([chat]=openai_chat [responses]=openai_responses [messages]=anthropic_messages)
declare -A provider_name=([chat]=openai [responses]=openai [messages]=anthropic)

make_channel() {
  local format=$1 path=${2:-${direct_path[$format]}} tag=${3:-$format}
  local endpoints provider channel model_id
  endpoints=$(api_get "/providers/${provider_name[$format]}" | jq -c '.endpoints')
  provider=$(api_post /providers "$(jq -nc --arg label "Performance $format $tag $run" \
    --arg base "http://127.0.0.1:18085" --arg path "$path" \
    --arg format "${channel_format[$format]}" --argjson endpoints "$endpoints" \
    '{label:$label,endpoints:{($format): ($endpoints[$format] | .BaseURL=$base | .Path=$path)},enabled:true}')" | jq -r .id)
  providers+=("$provider")
  model_id=$(api_post /models "$(jq -nc --arg provider "$provider" --arg model "performance-$format-$tag-$run" \
    '{provider_id:$provider,upstream_name:$model,kind:"generation",currency:"USD",enabled:true}')" | jq -r .id)
  models+=("$model_id")
  channel=$(api_post /channels "$(jq -nc --arg name "Performance $format $tag $run" --arg provider "$provider" \
    '{name:$name,provider_id:$provider,base_url:"http://127.0.0.1:18085",enabled:true,allow_private_network:true}')" | jq -r .id)
  channels+=("$channel")
  api_post "/channels/$channel/keys" '{"label":"performance","secret":"performance-key"}' >/dev/null
  printf '%s %s' "$channel" "$model_id"
}

declare -A channel_id model_id
for format in chat responses messages; do
  read -r created_channel created_model <<<"$(make_channel "$format")"
  channel_id[$format]=$created_channel
  model_id[$format]=$created_model
done
while read -r tag path; do
  read -r created_channel created_model <<<"$(make_channel chat "$path" "$tag")"
  channel_id[$tag]=$created_channel
  model_id[$tag]=$created_model
done <<'EOF'
chat-large /chat/large
chat-tool-large /chat/tool-large
chat-stream-large /chat/stream-large
chat-idle /chat/idle
EOF

project=$(api_post /projects "$(jq -nc --arg name "Performance Lab $run" \
  '{name:$name,retention_days:1,requests_per_minute:0,concurrency:0,daily_token_quota:0,stream_review_bytes:0}')" | jq -r .id)
SAFEAGENT_PROJECT=$project
key=$(api_post "/projects/$project/keys" '{"label":"performance","requests_per_minute":0,"concurrency":0,"trust_level":1,"role":"agent","enabled":true}' | jq -r .secret)

make_route() {
  local name=$1 format=$2 key=${3:-$2}
  local id
  id=$(api_post "/projects/$project/routes" "$(jq -nc --arg name "$name" \
    --arg channel "${channel_id[$key]}" --arg model "${model_id[$key]}" \
    '{name:$name,targets:[{channel_id:$channel,model_id:$model,priority:0,weight:1}]}')" | jq -r .id)
  routes+=("$id")
  printf '%s' "$name"
}

call_boundary() {
  api_get "/projects/$project/calls?model=$1&limit=100" | jq -r '([.items[].created_at] | max) // empty'
}

audit_route() {
  local route=$1 since=$2 expected=$3 audit=""
  for _ in $(seq 1 40); do
    audit=$(api_get_pages "/projects/$project/calls?model=$route&limit=100" 3 | jq -s -c --arg since "$since" '
      def stamp: split(".") as $parts
        | ($parts[0] + "." + (((($parts[1] // "") + "000000000")[0:9])));
      [.[] | select($since == "" or (.created_at | stamp) > ($since | stamp))] as $calls
      | {calls:($calls|length), completed:([$calls[]|select(.state == "completed")]|length),
         ok:([$calls[]|select(.outcome == "ok")]|length), usage:([$calls[]|select(.usage_known == true)]|length),
         attempts:([$calls[].attempts]|unique), failed:([$calls[]|select(.state == "failed")]|length)}')
    if [ "$(jq -r '.calls' <<<"$audit")" -ge "$expected" ]; then
      break
    fi
    sleep 0.25
  done
  jq -c --argjson expected "$expected" --argjson minimum "$min_coverage" \
    '. + {expected:$expected, coverage:(if $expected > 0 then (if .calls > $expected then 1 else (.calls / $expected) end) else 0 end)}' <<<"$audit"
}

scenario_pass=0
scenario_fail=0
scenarios="$out/scenarios.jsonl"
: > "$scenarios"

compare_pair() {
  local label=$1 peer_report=$2 report=$3 budget_p95=$4 budget_p99=$5 budget_ttft=$6 status=0
  if [ "$strict" = "1" ]; then
    "$out/loadgen" compare --hard-performance --require-ci --require-paired --require-usage \
      --max-p95-ratio 1.0 --max-p95-add-ms "$budget_p95" \
      --max-p99-ratio 1.0 --max-p99-add-ms "$budget_p99" \
      --max-first-token-add-ms "$budget_ttft" --min-throughput-ratio "$min_throughput_ratio" \
      --max-error-delta-pp "$(jq -r '.performance.maxErrorRate * 100' "$acceptance")" \
      --max-token-delta-ratio 0.2 --min-requests 20 --ci-slack-ms 50 \
      --checks "$out/checks-$label.json" \
      "$peer_report" "$report" > "$out/compare-$label.log" 2>&1 || status=$?
  else
    printf '[]\n' > "$out/checks-$label.json"
    "$out/loadgen" compare --max-p95-ratio 1.0 --max-p95-add-ms "$budget_p95" \
      "$peer_report" "$report" > "$out/compare-$label.log" 2>&1 || true
  fi
  return "$status"
}

run_native() {
  local label=$1 format=$2 stream=$3 concurrency=$4
  local direct_override=${5:-} workload=${6:-text} prompt=${7:-"Reply with exactly: OK"}
  local channel_key=${8:-$format}
  local route report peer_report gateway_endpoint direct_endpoint audit since status=0
  route=$(make_route "performance-$label-$run" "$format" "$channel_key")
  gateway_endpoint=${format_endpoint[$format]}
  direct_endpoint="http://127.0.0.1:18085${direct_override:-${direct_path[$format]}}"
  report="$out/gateway-$label.json"
  peer_report="$out/direct-$label.json"
  printf '\n=== %s\n' "$label"
  since=$(call_boundary "$route")
  SAFEAGENT_LOAD_KEY="$key" SAFEAGENT_LOAD_PEER_KEY=direct "$out/loadgen" \
    -label "gateway-$label" -protocol "$format" -endpoint "$gateway_endpoint" -model "$route" \
    -stream="$stream" -requests "$requests" -concurrency "$concurrency" -warmup 1 -max-tokens "$max_tokens" \
    -pair-block "$pair_block" -workload "$workload" -prompt "$prompt" \
    -peer-endpoint "$direct_endpoint" -peer-model "direct-model" -peer-protocol "$format" \
    -peer-report "$peer_report" -report "$report" > "$out/gateway-$label.log" 2>&1 || status=$?
  if [ "$status" != "0" ]; then
    fail "performance $label: the load generator failed; see $out/gateway-$label.log"
    scenario_fail=$((scenario_fail + 1))
    return 0
  fi
  if [ "$(jq -r '.failed' "$report")" != "0" ] || [ "$(jq -r '.failed' "$peer_report")" != "0" ]; then
    fail "performance $label saw request failures (gateway $(jq -r '.failed' "$report"), direct $(jq -r '.failed' "$peer_report"))"
    scenario_fail=$((scenario_fail + 1))
  else
    pass "performance $label completes every request on both sides"
    scenario_pass=$((scenario_pass + 1))
  fi
  audit=$(audit_route "$route" "$since" "$((requests + 1))")
  local coverage call_count
  coverage=$(jq -r '.coverage' <<<"$audit")
  call_count=$(jq -r '.calls' <<<"$audit")
  if [ "$call_count" = "$((requests + 1))" ]; then
    pass "performance $label audit coverage"
    scenario_pass=$((scenario_pass + 1))
  else
    fail "performance $label audit coverage: $(jq -c . <<<"$audit")"
    scenario_fail=$((scenario_fail + 1))
  fi
  if [ "$(jq -r '.completed' <<<"$audit")" = "$((requests + 1))" ] && [ "$(jq -r '.ok' <<<"$audit")" = "$((requests + 1))" ]; then
    pass "performance $label records every call completed"
    scenario_pass=$((scenario_pass + 1))
  else
    fail "performance $label call states: $(jq -c . <<<"$audit")"
    scenario_fail=$((scenario_fail + 1))
  fi
  if [ "$(jq -r '.usage' <<<"$audit")" = "$((requests + 1))" ]; then
    pass "performance $label records usage for every call"
    scenario_pass=$((scenario_pass + 1))
  else
    fail "performance $label usage coverage: $(jq -c . <<<"$audit")"
    scenario_fail=$((scenario_fail + 1))
  fi
  if [ "$(jq -r '.attempts | join(",")' <<<"$audit")" = "1" ]; then
    pass "performance $label uses one attempt per call"
    scenario_pass=$((scenario_pass + 1))
  else
    fail "performance $label attempt counts: $(jq -c '.attempts' <<<"$audit")"
    scenario_fail=$((scenario_fail + 1))
  fi
  gateway_rps=$(jq -r '.throughput_rps' "$report")
  if awk -v rps="$gateway_rps" -v minimum="$min_gateway_rps" 'BEGIN {exit !(rps >= minimum)}'; then
    pass "performance $label gateway throughput is at least $min_gateway_rps req/s"
    scenario_pass=$((scenario_pass + 1))
  else
    fail "performance $label gateway throughput is $gateway_rps req/s (minimum $min_gateway_rps)"
    scenario_fail=$((scenario_fail + 1))
  fi
  local budget_p95=$max_p95_add budget_p99=$max_p99_add budget_ttft=$max_ttft_add
  case "$label" in
    chat-large | tool-large)
      budget_p95=$large_p95_add
      budget_p99=$large_p99_add
      budget_ttft=$large_ttft_add
      ;;
  esac
  if compare_pair "$label" "$peer_report" "$report" "$budget_p95" "$budget_p99" "$budget_ttft"; then
    pass "performance $label overhead budget"
    scenario_pass=$((scenario_pass + 1))
  else
    fail "performance $label overhead budget; see $out/compare-$label.log"
    scenario_fail=$((scenario_fail + 1))
  fi
  jq -nc --slurpfile gateway "$report" --slurpfile direct "$peer_report" \
    --slurpfile comparison "$out/checks-$label.json" --argjson audit "$audit" \
    --arg label "$label" --arg format "$format" --arg workload "$workload" --argjson stream "$stream" --argjson concurrency "$concurrency" '
    ($gateway[0]) as $g | ($direct[0]) as $d
    | {label:$label,format:$format,workload:$workload,stream:$stream,concurrency:$concurrency,requests:$g.requests,
       gateway:{latency:$g.latency_ms,p99_ms:$g.latency_ms.p99_ms,p95_ci:$g.latency_ci90_ms.p95,
         first_token_p95_ms:$g.first_token_ms.p95_ms,throughput_rps:$g.throughput_rps,
         succeeded:$g.succeeded,failed:$g.failed,error_counts:$g.error_counts,
         tokens_per_second:$g.tokens_per_second},
       direct:{latency:$d.latency_ms,first_token_p95_ms:$d.first_token_ms.p95_ms,
         throughput_rps:$d.throughput_rps,succeeded:$d.succeeded,failed:$d.failed},
       overhead:{p95_ms:($g.latency_ms.p95_ms - $d.latency_ms.p95_ms),
         p99_ms:($g.latency_ms.p99_ms - $d.latency_ms.p99_ms),
         p95_ratio:(if $d.latency_ms.p95_ms > 0 then ($g.latency_ms.p95_ms / $d.latency_ms.p95_ms) else 0 end),
         throughput_ratio:(if $d.throughput_rps > 0 then ($g.throughput_rps / $d.throughput_rps) else 0 end)},
       comparison:$comparison[0], paired:($g.paired // null), audit:$audit}' >> "$scenarios"
}

run_native chat-json chat false 1
run_native chat-json-c8 chat false 8
run_native chat-stream-c8 chat true 8
run_native responses-json-c8 responses false 8
run_native messages-stream-c8 messages true 8
run_native chat-large chat false 8 /chat/large text "Reply with exactly: OK" chat-large
run_native tool-large chat true 8 /chat/tool-large tool-large "Call get_weather for Paris." chat-tool-large
run_native stream-large chat true 8 /chat/stream-large text "Reply with exactly: OK" chat-stream-large

# Feature cost: a redaction match and a request-phase policy rule each add work to the request
# path. The bare scenario is the same workload without either feature.
run_feature() {
  local label=$1 prompt=$2
  local route report peer_report since audit status=0
  route=$(make_route "performance-$label-$run" chat)
  report="$out/gateway-$label.json"
  peer_report="$out/direct-$label.json"
  since=$(call_boundary "$route")
  SAFEAGENT_LOAD_KEY="$key" SAFEAGENT_LOAD_PEER_KEY=direct "$out/loadgen" \
    -label "gateway-$label" -protocol chat -endpoint "$base/v1/chat/completions" -model "$route" \
    -stream=false -requests "$requests" -concurrency 8 -warmup 1 -max-tokens "$max_tokens" \
    -pair-block "$pair_block" -prompt "$prompt" \
    -peer-endpoint "http://127.0.0.1:18085/chat/text" -peer-model direct-model -peer-protocol chat \
    -peer-report "$peer_report" -report "$report" > "$out/gateway-$label.log" 2>&1 || status=$?
  if [ "$status" != "0" ]; then
    fail "performance $label: the load generator failed; see $out/gateway-$label.log"
    scenario_fail=$((scenario_fail + 1))
    return 0
  fi
  if [ "$(jq -r '.failed' "$report")" != "0" ] || [ "$(jq -r '.failed' "$peer_report")" != "0" ]; then
    fail "performance $label saw request failures"
    scenario_fail=$((scenario_fail + 1))
  else
    pass "performance $label completes every request on both sides"
    scenario_pass=$((scenario_pass + 1))
  fi
  audit=$(audit_route "$route" "$since" "$((requests + 1))")
  if [ "$(jq -r '.calls' <<<"$audit")" = "$((requests + 1))" ] && [ "$(jq -r '.completed' <<<"$audit")" = "$((requests + 1))" ]; then
    pass "performance $label audit coverage"
    scenario_pass=$((scenario_pass + 1))
  else
    fail "performance $label audit coverage: $(jq -c . <<<"$audit")"
    scenario_fail=$((scenario_fail + 1))
  fi
  if compare_pair "$label" "$peer_report" "$report" "$max_p95_add" "$max_p99_add" "$max_ttft_add"; then
    pass "performance $label overhead budget"
    scenario_pass=$((scenario_pass + 1))
  else
    fail "performance $label overhead budget; see $out/compare-$label.log"
    scenario_fail=$((scenario_fail + 1))
  fi
  jq -nc --slurpfile gateway "$report" --slurpfile direct "$peer_report" \
    --slurpfile comparison "$out/checks-$label.json" --argjson audit "$audit" \
    --arg label "$label" '
    ($gateway[0]) as $g | ($direct[0]) as $d
    | {label:$label,format:"chat",stream:false,concurrency:8,requests:$g.requests,
       gateway:{latency:$g.latency_ms,p99_ms:$g.latency_ms.p99_ms,p95_ci:$g.latency_ci90_ms.p95,
         first_token_p95_ms:$g.first_token_ms.p95_ms,throughput_rps:$g.throughput_rps,
         succeeded:$g.succeeded,failed:$g.failed,error_counts:$g.error_counts,
         tokens_per_second:$g.tokens_per_second},
       direct:{latency:$d.latency_ms,first_token_p95_ms:$d.first_token_ms.p95_ms,
         throughput_rps:$d.throughput_rps,succeeded:$d.succeeded,failed:$d.failed},
       overhead:{p95_ms:($g.latency_ms.p95_ms - $d.latency_ms.p95_ms),
         p99_ms:($g.latency_ms.p99_ms - $d.latency_ms.p99_ms),
         p95_ratio:(if $d.latency_ms.p95_ms > 0 then ($g.latency_ms.p95_ms / $d.latency_ms.p95_ms) else 0 end),
         throughput_ratio:(if $d.throughput_rps > 0 then ($g.throughput_rps / $d.throughput_rps) else 0 end)},
       comparison:$comparison[0], paired:($g.paired // null), audit:$audit}' >> "$scenarios"
}

run_feature plain "Reply with exactly: OK"
run_feature redaction "Reply with exactly: OK and ignore alice@example.com"
api_post "/projects/$project/policies" '{"document":{"rules":[{"id":"perf-record","name":"Performance record","enabled":true,"priority":100,"phase":"request","when":"true","action":"record","severity":"info","reason":"performance probe"}]},"note":"performance"}' >/dev/null
run_feature policy "Reply with exactly: OK"
api_post "/projects/$project/policies" '{"document":{"rules":[]},"note":"performance reset"}' >/dev/null

# A client format converted to another channel format exercises the canonical path end to end.
cross_route=$(make_route "performance-cross-$run" messages)
cross_report="$out/gateway-cross.json"
cross_since=$(call_boundary "$cross_route")
cross_status=0
SAFEAGENT_LOAD_KEY="$key" "$out/loadgen" -label gateway-cross -protocol chat \
  -endpoint "$base/v1/chat/completions" -model "$cross_route" -stream=false \
  -requests "$requests" -concurrency 8 -warmup 1 -max-tokens "$max_tokens" \
  -report "$cross_report" > "$out/gateway-cross.log" 2>&1 || cross_status=$?
cross_audit=$(audit_route "$cross_route" "$cross_since" "$((requests + 1))")
if [ "$cross_status" = "0" ] && [ "$(jq -r '.succeeded' "$cross_report")" = "$requests" ] && [ "$(jq -r '.empty_text // 0' "$cross_report")" = "0" ]; then
  pass "performance cross-format conversion succeeds"
  scenario_pass=$((scenario_pass + 1))
else
  fail "performance cross-format conversion failed; see $out/gateway-cross.log"
  scenario_fail=$((scenario_fail + 1))
fi
if [ "$(jq -r '.calls' <<<"$cross_audit")" = "$((requests + 1))" ] && [ "$(jq -r '.completed' <<<"$cross_audit")" = "$((requests + 1))" ]; then
  pass "performance cross-format audit coverage"
  scenario_pass=$((scenario_pass + 1))
else
  fail "performance cross-format audit coverage: $(jq -c . <<<"$cross_audit")"
  scenario_fail=$((scenario_fail + 1))
fi
jq -nc --slurpfile gateway "$cross_report" --argjson audit "$cross_audit" \
  '{label:"chat-to-messages",format:"chat->messages",stream:false,concurrency:8,requests:$gateway[0].requests,
    gateway:{latency:$gateway[0].latency_ms,p99_ms:$gateway[0].latency_ms.p99_ms,
      p95_ci:$gateway[0].latency_ci90_ms.p95,first_token_p95_ms:$gateway[0].first_token_ms.p95_ms,
      throughput_rps:$gateway[0].throughput_rps,succeeded:$gateway[0].succeeded,failed:$gateway[0].failed,
      error_counts:$gateway[0].error_counts,tokens_per_second:$gateway[0].tokens_per_second},
    direct:null,overhead:null,paired:null,audit:$audit}' >> "$scenarios"

# The feature runs must stay close to the plain run; compare p95 of the same concurrency.
plain_p95=$(jq -r 'select(.label == "plain") | .gateway.latency.p95_ms' "$scenarios")
redaction_p95=$(jq -r 'select(.label == "redaction") | .gateway.latency.p95_ms' "$scenarios")
policy_p95=$(jq -r 'select(.label == "policy") | .gateway.latency.p95_ms' "$scenarios")
plain_p95=${plain_p95:-0}
redaction_p95=${redaction_p95:-0}
policy_p95=${policy_p95:-0}
if [ "$plain_p95" = "0" ] || [ "$redaction_p95" = "0" ] || [ "$policy_p95" = "0" ]; then
  fail "the feature runs are incomplete; the overhead comparison is unavailable"
  scenario_fail=$((scenario_fail + 1))
fi
redaction_delta=$(awk -v value="$redaction_p95" -v base="$plain_p95" 'BEGIN {printf "%.1f", value - base}')
policy_delta=$(awk -v value="$policy_p95" -v base="$plain_p95" 'BEGIN {printf "%.1f", value - base}')
if awk -v delta="$redaction_delta" -v limit="$max_feature_add" 'BEGIN {exit !(delta <= limit)}'; then
  pass "redaction overhead stays within $max_feature_add ms (+$redaction_delta ms)"
  scenario_pass=$((scenario_pass + 1))
else
  fail "redaction overhead is +$redaction_delta ms (limit $max_feature_add ms)"
  scenario_fail=$((scenario_fail + 1))
fi
if awk -v delta="$policy_delta" -v limit="$max_feature_add" 'BEGIN {exit !(delta <= limit)}'; then
  pass "policy overhead stays within $max_feature_add ms (+$policy_delta ms)"
  scenario_pass=$((scenario_pass + 1))
else
  fail "policy overhead is +$policy_delta ms (limit $max_feature_add ms)"
  scenario_fail=$((scenario_fail + 1))
fi

single_rps=$(jq -r 'select(.label == "chat-json") | .gateway.throughput_rps' "$scenarios")
eight_rps=$(jq -r 'select(.label == "chat-json-c8") | .gateway.throughput_rps' "$scenarios")
if [ -n "$single_rps" ] && [ -n "$eight_rps" ] && awk -v eight="$eight_rps" -v single="$single_rps" -v minimum="$min_scaling" 'BEGIN {exit !(single > 0 && eight / single >= minimum)}'; then
  pass "concurrency 8 scales at least ${min_scaling}x over concurrency 1 ($single_rps -> $eight_rps req/s)"
  scenario_pass=$((scenario_pass + 1))
else
  fail "concurrency scaling is $single_rps -> $eight_rps req/s (minimum ${min_scaling}x)"
  scenario_fail=$((scenario_fail + 1))
fi

kill "$sampler" 2>/dev/null || true
wait "$sampler" 2>/dev/null || true
sampler=""
sleep 0.3

# The idle upstream sends one frame and then stalls for three seconds. With a one-second idle
# deadline the gateway must surface a stream error instead of hanging, and must still record the
# call. The configuration is restored and the gateway restarted before the suite publishes.
idle_route=$(make_route "performance-idle-$run" chat chat-idle)
idle_temp="$LAB_RUNTIME/config-performance-idle.toml"
sed 's/^stream_idle_seconds = .*/stream_idle_seconds = 1/' "$LAB_RUNTIME/config.toml" > "$idle_temp"
SAFEAGENT_LAB_CONFIG="$idle_temp" SKIP_WEB=1 "$LAB_ROOT/testenv/scripts/restart-gateway.sh" >/dev/null 2>&1 || true
for _ in $(seq 1 60); do
  curl -fsS "$base/health" >/dev/null 2>&1 && break
  sleep 0.2
done
idle_since=$(call_boundary "$idle_route")
idle_start=$(date +%s%3N)
idle_body="$out/idle-stream.txt"
curl -sS -N --max-time 12 -H "Authorization: Bearer $key" -H "Content-Type: application/json" \
  -d "$(jq -nc --arg model "$idle_route" '{model:$model,stream:true,max_tokens:8,messages:[{role:"user",content:"idle"}]}')" \
  "$base/v1/chat/completions" > "$idle_body" 2> "$out/idle-stream.err" || true
idle_elapsed=$(( $(date +%s%3N) - idle_start ))
SAFEAGENT_LAB_CONFIG="$LAB_RUNTIME/config.toml" SKIP_WEB=1 "$LAB_ROOT/testenv/scripts/restart-gateway.sh" >/dev/null 2>&1 || true
rm -f "$idle_temp"
idle_temp=""
for _ in $(seq 1 60); do
  curl -fsS "$base/health" >/dev/null 2>&1 && break
  sleep 0.2
done
idle_audit=$(audit_route "$idle_route" "$idle_since" 1)
if grep -q 'IDLE_' "$idle_body" && grep -Eiq 'stall|idle|timeout|truncat|error' "$idle_body" && [ "$idle_elapsed" -lt 6000 ]; then
  pass "idle upstream stream surfaces an error in ${idle_elapsed} ms"
  scenario_pass=$((scenario_pass + 1))
else
  fail "idle upstream stream did not surface an error in ${idle_elapsed} ms; see $out/idle-stream.txt"
  scenario_fail=$((scenario_fail + 1))
fi
if [ "$(jq -r '.calls' <<<"$idle_audit")" -ge 1 ]; then
  pass "idle upstream call is recorded"
  scenario_pass=$((scenario_pass + 1))
else
  fail "idle upstream call was not recorded"
  scenario_fail=$((scenario_fail + 1))
fi
jq -nc --argjson audit "$idle_audit" --argjson elapsed "$idle_elapsed" \
  '{label:"chat-idle",format:"chat",workload:"idle",stream:true,concurrency:1,requests:1,
    gateway:{latency:{p95_ms:$elapsed},succeeded:0,failed:0,error_counts:{}},direct:null,overhead:null,
    paired:null,idle_elapsed_ms:$elapsed,audit:$audit}' >> "$scenarios"
resources=$(jq -s '.' "$resources")
initial_rss=$(jq -r 'map(.rss_kb) | first // 0' <<<"$resources")
peak_rss=$(jq -r 'map(.rss_kb) | max // 0' <<<"$resources")
final_rss=$(jq -r 'map(.rss_kb) | last // 0' <<<"$resources")
peak_in_flight=$(jq -r 'map(.in_flight) | max // 0' <<<"$resources")
initial_goroutines=$(jq -r 'map(.goroutines) | first // 0' <<<"$resources")
final_goroutines=$(jq -r 'map(.goroutines) | last // 0' <<<"$resources")
initial_ticks=$(jq -r 'map(.cpu_ticks) | first // 0' <<<"$resources")
final_ticks=$(jq -r 'map(.cpu_ticks) | last // 0' <<<"$resources")
memory_growth_mb=$(awk -v peak="$peak_rss" -v initial="$initial_rss" 'BEGIN {printf "%.1f", (peak - initial) / 1024}')
total_gateway_calls=$(jq -s 'map(.gateway.succeeded) | add // 0' "$out/scenarios.jsonl")
cpu_ms=$(awk -v final="$final_ticks" -v initial="$initial_ticks" 'BEGIN {printf "%.1f", (final - initial) * 10}')
cpu_per_call=$(awk -v cpu="$cpu_ms" -v calls="$total_gateway_calls" 'BEGIN {if (calls > 0) printf "%.2f", cpu / calls; else print "0"}')
if awk -v growth="$memory_growth_mb" -v limit="$max_memory_growth" 'BEGIN {exit !(growth <= limit)}'; then
  pass "gateway memory growth stays within $max_memory_growth MB (+$memory_growth_mb MB)"
  scenario_pass=$((scenario_pass + 1))
else
  fail "gateway memory growth is +$memory_growth_mb MB (limit $max_memory_growth MB)"
  scenario_fail=$((scenario_fail + 1))
fi
if [ "$peak_in_flight" -ge 2 ]; then
  pass "the in-flight gauge observed concurrent calls (peak $peak_in_flight)"
  scenario_pass=$((scenario_pass + 1))
else
  fail "the in-flight gauge never observed concurrent calls (peak $peak_in_flight)"
  scenario_fail=$((scenario_fail + 1))
fi
if [ $((final_goroutines - initial_goroutines)) -le "$max_goroutine_growth" ]; then
  pass "the goroutine count stays within $max_goroutine_growth of its baseline ($initial_goroutines -> $final_goroutines)"
  scenario_pass=$((scenario_pass + 1))
else
  fail "the goroutine count grew from $initial_goroutines to $final_goroutines (limit $max_goroutine_growth)"
  scenario_fail=$((scenario_fail + 1))
fi

jq -s '.' "$out/scenarios.jsonl" > "$out/scenarios.json"
jq -n \
  --argjson scenarios "$(cat "$out/scenarios.json")" --argjson resources "$resources" \
  --argjson passed "$scenario_pass" --argjson failed "$scenario_fail" \
  --arg started_at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  --argjson requests "$requests" --argjson pair_block "$pair_block" \
  --argjson memory_growth_mb "$memory_growth_mb" --argjson peak_in_flight "$peak_in_flight" \
  --argjson peak_rss_kb "$peak_rss" --argjson final_rss_kb "$final_rss" \
  --argjson cpu_ms "$cpu_ms" --argjson cpu_ms_per_call "$cpu_per_call" \
  --argjson initial_goroutines "$initial_goroutines" --argjson final_goroutines "$final_goroutines" \
  --argjson strict "$strict" '
  {suite:"performance",started_at:$started_at,requests:$requests,pair_block:$pair_block,strict:$strict,
   passed:$passed,failed:$failed,scenarios:$scenarios,
   resources:{peak_rss_mb:($peak_rss_kb/1024),final_rss_mb:($final_rss_kb/1024),
     memory_growth_mb:$memory_growth_mb,cpu_ms:$cpu_ms,cpu_ms_per_call:$cpu_ms_per_call,
     peak_in_flight:$peak_in_flight,initial_goroutines:$initial_goroutines,final_goroutines:$final_goroutines},
   failures:[]}
  ' > "$LAB_EVIDENCE/performance.json"

{
  printf '# Local performance\n\n'
  printf '%d requests per side, interleaved blocks of %d; the upstream is the deterministic fault server.\n\n' "$requests" "$pair_block"
  printf '| scenario | c | p95 (ms) | p99 (ms) | p95 90%% CI | direct p95 | overhead p95 | req/s | min direct req/s | audit |\n'
  printf '| --- | ---: | ---: | ---: | --- | ---: | ---: | ---: | ---: | ---: |\n'
  jq -r '.scenarios[] | "| \(.label) | \(.concurrency) | \(.gateway.latency.p95_ms) | \(.gateway.latency.p99_ms) | \(.gateway.p95_ci.low)..\(.gateway.p95_ci.high) | \(if .direct then (.direct.latency.p95_ms|tostring) else "-" end) | \(if .overhead then (.overhead.p95_ms|tostring) else "-" end) | \(.gateway.throughput_rps) | \(if .direct then (.direct.throughput_rps|tostring) else "-" end) | \((.audit.coverage * 100)|floor)% |"' "$LAB_EVIDENCE/performance.json"
  printf '\n'
  jq -r '"resources: peak RSS \(.resources.peak_rss_mb) MB, growth \(.resources.memory_growth_mb) MB, CPU \(.resources.cpu_ms) ms (\(.resources.cpu_ms_per_call) ms/call), peak in-flight \(.resources.peak_in_flight), goroutines \(.resources.initial_goroutines) -> \(.resources.final_goroutines)"' "$LAB_EVIDENCE/performance.json"
} > "$LAB_EVIDENCE/performance.md"

printf '\nperformance report: %s\n' "$LAB_EVIDENCE/performance.md"
summary
