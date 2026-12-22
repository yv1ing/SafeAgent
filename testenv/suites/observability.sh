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

mkdir -p "$LAB_RUNTIME/observability"
CONSOLE_JAR="$LAB_RUNTIME/observability/cookies.txt"
console_login
run="$(date +%s)-$$"
metrics_url=${SAFEAGENT_METRICS_URL:-http://127.0.0.1:19090}

metrics_get() {
  curl -fsS -m 5 "$metrics_url/metrics"
}

counter() {
  metrics_get | jq -r --arg name "$1" '.[$name] // 0'
}

cd "$LAB_ROOT"
go build -trimpath -o "$LAB_RUNTIME/observability/fault-server" ./testenv/faults
"$LAB_RUNTIME/observability/fault-server" -listen 127.0.0.1:18082 > "$LAB_RUNTIME/observability/fault-server.log" 2>&1 &
fault_pid=$!
echo "$fault_pid" > "$LAB_RUNTIME/observability/fault-server.pid"

project=""
channels=()
models=()
providers=()
cleanup() {
  kill "$fault_pid" 2>/dev/null || true
  rm -f "$LAB_RUNTIME/observability/fault-server.pid"
  if [ -n "$project" ]; then
    api_delete "/projects/$project"
  fi
  local id
  for id in "${channels[@]}"; do
    api_delete "/channels/$id?acknowledge=true&detach_targets=true"
  done
  for id in "${models[@]}"; do
    api_delete "/models/$id?acknowledge=true&detach_targets=true"
  done
  for id in "${providers[@]}"; do
    api_delete "/providers/$id?acknowledge=true"
  done
  rm -f "$CONSOLE_JAR"
}
cleanup_register cleanup

for _ in $(seq 1 50); do
  curl -fsS http://127.0.0.1:18082/chat/text >/dev/null 2>&1 && break
  sleep 0.1
done
if ! kill -0 "$fault_pid" 2>/dev/null; then
  echo "the observability fault upstream failed to start on 127.0.0.1:18082" >&2
  cat "$LAB_RUNTIME/observability/fault-server.log" >&2
  exit 1
fi

if ! metrics_get >/dev/null 2>&1; then
  fail "the metrics listener is reachable at $metrics_url"
  summary
  exit 1
fi
pass "the metrics listener answers at $metrics_url"

metrics=$(metrics_get)
for name in safeagent_calls_total safeagent_blocked_total safeagent_gate_decisions_total \
  safeagent_audit_failures_total safeagent_upstream_attempts_total \
  safeagent_lineage_assignments_total safeagent_lineage_resolved_total \
  safeagent_lineage_unresolved_total safeagent_lineage_corrections_total \
  safeagent_lineage_resolution_nanoseconds_total safeagent_in_flight safeagent_goroutines; do
  if jq -e --arg name "$name" 'has($name)' <<<"$metrics" >/dev/null; then
    pass "the metrics listener exposes $name"
  else
    fail "the metrics listener does not expose $name"
  fi
done
check "the metrics listener exposes the Go runtime memstats" "$(jq -r 'has("memstats")' <<<"$metrics")" "true"
check "the metrics listener is not served on the API port" \
  "$(curl -sS -o /dev/null -w '%{http_code}' "${SAFEAGENT_BASE_URL:-http://127.0.0.1:8080}/metrics")" "404"

endpoints=$(api_get /providers/openai | jq -c '.endpoints')
make_target() {
  local label=$1 path=$2 model=$3
  local provider channel model_id
  provider=$(api_post /providers "$(jq -nc --arg label "$label $run" \
    --arg base "http://127.0.0.1:18082" --arg path "$path" --argjson endpoints "$endpoints" \
    '{label:$label,endpoints:{openai_chat:($endpoints.openai_chat | .BaseURL=$base | .Path=$path)},enabled:true}')" | jq -r .id)
  providers+=("$provider")
  model_id=$(api_post /models "$(jq -nc --arg provider "$provider" --arg model "$model" \
    '{provider_id:$provider,upstream_name:$model,kind:"generation",currency:"USD",enabled:true}')" | jq -r .id)
  models+=("$model_id")
  channel=$(api_post /channels "$(jq -nc --arg name "Observability $label $run" --arg provider "$provider" \
    '{name:$name,provider_id:$provider,base_url:"http://127.0.0.1:18082",enabled:true,allow_private_network:true}')" | jq -r .id)
  channels+=("$channel")
  api_post "/channels/$channel/keys" '{"label":"observability","secret":"observability-key"}' >/dev/null
  printf '%s %s\n' "$channel" "$model_id"
}

read -r fail_channel fail_model <<<"$(make_target "Fail" /chat/fail "observability-fail-$run")"
read -r text_channel text_model <<<"$(make_target "Text" /chat/text "observability-text-$run")"

project=$(api_post /projects "$(jq -nc --arg name "Observability Lab $run" \
  '{name:$name,retention_days:1,requests_per_minute:0,concurrency:0,daily_token_quota:0}')" | jq -r .id)
SAFEAGENT_PROJECT=$project
route="observability-$run"
api_post "/projects/$project/routes" "$(jq -nc --arg name "$route" \
  --argjson first "$(jq -nc --arg channel "$fail_channel" --arg model "$fail_model" '{channel_id:$channel,model_id:$model,priority:0,weight:1}')" \
  --argjson second "$(jq -nc --arg channel "$text_channel" --arg model "$text_model" '{channel_id:$channel,model_id:$model,priority:1,weight:1}')" \
  '{name:$name,targets:[$first,$second]}')" >/dev/null
key=$(api_post "/projects/$project/keys" '{"label":"observability","requests_per_minute":0,"concurrency":0,"trust_level":1,"role":"agent","enabled":true}' | jq -r .secret)

body=$(jq -nc --arg model "$route" '{model:$model,stream:true,max_tokens:16,messages:[{role:"user",content:"hello"}]}')

calls_before=$(counter safeagent_calls_total)
attempts_before=$(counter safeagent_upstream_attempts_total)
blocked_before=$(counter safeagent_blocked_total)
decisions_before=$(counter safeagent_gate_decisions_total)
audit_before=$(counter safeagent_audit_failures_total)
http=$(gateway_send chat "$route" "$key" "$LAB_RUNTIME/observability/failover.json" "$body" true 60 -D "$LAB_RUNTIME/observability/failover.headers")
if [ "$http" = "200" ] && grep -q "FAULT_OK" "$LAB_RUNTIME/observability/failover.json"; then
  pass "a successful failover call is answered"
else
  fail "observability probe call: HTTP $http $(head -c 200 "$LAB_RUNTIME/observability/failover.json")"
fi
attempts=$(api_get "/projects/$project/calls?limit=10" | jq -r '.items[0].attempts // 0')
check "the call records the failover attempts" "$attempts" "2"
check "upstream attempt metric delta" "$(( $(counter safeagent_upstream_attempts_total) - attempts_before ))" "2"
check "call metric delta" "$(( $(counter safeagent_calls_total) - calls_before ))" "1"
request_id=$(sed -n 's/^[Xx]-[Ss]afeagent-[Rr]equest-[Ii]d: //p' "$LAB_RUNTIME/observability/failover.headers" | tr -d '\r' | head -1)
if [ -n "$request_id" ]; then
  pass "the gateway response carries a request id"
else
  fail "the gateway response has no X-SafeAgent-Request-ID header"
fi
check "the gateway response carries nosniff" "$(sed -n 's/^[Xx]-[Cc]ontent-[Tt]ype-[Oo]ptions: //p' "$LAB_RUNTIME/observability/failover.headers" | tr -d '\r' | head -1)" "nosniff"
check "the gateway response forbids framing" "$(sed -n 's/^[Xx]-[Ff]rame-[Oo]ptions: //p' "$LAB_RUNTIME/observability/failover.headers" | tr -d '\r' | head -1)" "DENY"

# A policy block settles as a blocked call, so both the decision and the terminal block counters move.
policy_save "$project" '{"document":{"rules":[{"id":"observability-block","name":"Observability block","enabled":true,"priority":100,"phase":"request","when":"true","action":"block","severity":"info","reason":"observability probe"}]},"note":"observability"}' >/dev/null
block_body=$(jq -nc --arg model "$route" '{model:$model,stream:false,max_tokens:16,messages:[{role:"user",content:"blocked"}]}')
http=$(gateway_send chat "$route" "$key" "$LAB_RUNTIME/observability/blocked.json" "$block_body" false 60)
check "the policy probe is refused" "$http" "403"
if grep -q "request_blocked" "$LAB_RUNTIME/observability/blocked.json"; then
  pass "the refusal reports request_blocked"
else
  fail "the refusal is missing request_blocked: $(head -c 200 "$LAB_RUNTIME/observability/blocked.json")"
fi
check "the blocked call metric delta" "$(( $(counter safeagent_blocked_total) - blocked_before ))" "1"
check "the gate decision metric delta" "$(( $(counter safeagent_gate_decisions_total) - decisions_before ))" "1"
blocked_state=$(api_get "/projects/$project/calls?limit=10" | jq -r '.items[0] | "\(.state)/\(.outcome)"')
check "the blocked call is recorded completed with a blocked outcome" "$blocked_state" "completed/blocked"
policy_save "$project" '{"document":{"rules":[]},"note":"observability reset"}' >/dev/null

for _ in $(seq 1 30); do
  [ "$(counter safeagent_in_flight)" = "0" ] && break
  sleep 0.2
done
check "the in-flight gauge returns to zero" "$(counter safeagent_in_flight)" "0"
check "no audit failure was recorded" "$(( $(counter safeagent_audit_failures_total) - audit_before ))" "0"
if [ "$(counter safeagent_goroutines)" -gt 0 ]; then
  pass "the goroutine gauge is populated"
else
  fail "the goroutine gauge is zero"
fi

openapi=$(curl -sS -o "$LAB_RUNTIME/observability/openapi.json" -w '%{http_code}' "${SAFEAGENT_BASE_URL:-http://127.0.0.1:8080}/console/api/openapi.json")
check "the OpenAPI document is readable without a session" "$openapi" "200"
if jq -e '.paths | has("/console/api/projects")' "$LAB_RUNTIME/observability/openapi.json" >/dev/null; then
  pass "the OpenAPI document lists the console API"
else
  fail "the OpenAPI document does not list /console/api/projects"
fi
unknown=$(curl -sS -o "$LAB_RUNTIME/observability/unknown.json" -w '%{http_code}' "${SAFEAGENT_BASE_URL:-http://127.0.0.1:8080}/console/api/not-a-route")
check "an unknown console API path returns 404" "$unknown" "404"
check "an unknown console API path returns a JSON code" "$(jq -r '.code // empty' "$LAB_RUNTIME/observability/unknown.json")" "not_found"

headers=$(curl -sS -D - -o /dev/null "${SAFEAGENT_BASE_URL:-http://127.0.0.1:8080}/console/api/openapi.json")
if grep -qi '^Cache-Control: no-store' <<<"$headers"; then
  pass "console API responses are not cached"
else
  fail "console API responses lack Cache-Control: no-store"
fi
if grep -qi '^Referrer-Policy: no-referrer' <<<"$headers"; then
  pass "console API responses set a referrer policy"
else
  fail "console API responses lack Referrer-Policy: no-referrer"
fi

health=$(curl -sS -o "$LAB_RUNTIME/observability/health.json" -w '%{http_code}' "${SAFEAGENT_BASE_URL:-http://127.0.0.1:8080}/health")
check "the health endpoint answers" "$health" "200"
check "the health payload reports ok" "$(jq -r '.status // empty' "$LAB_RUNTIME/observability/health.json")" "ok"

summary
