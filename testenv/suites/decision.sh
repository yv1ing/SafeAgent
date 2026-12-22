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

mkdir -p "$LAB_RUNTIME/decision"
CONSOLE_JAR="$LAB_RUNTIME/decision/cookies.txt"
console_login
run="$(date +%s)-$$"
cd "$LAB_ROOT"
go build -trimpath -o "$LAB_RUNTIME/decision/fault-server" ./testenv/faults
"$LAB_RUNTIME/decision/fault-server" -listen 127.0.0.1:18084 > "$LAB_RUNTIME/decision/fault-server.log" 2>&1 &
fault_pid=$!
echo "$fault_pid" > "$LAB_RUNTIME/decision/fault-server.pid"
project=""
channels=()
models=()
providers=()
cleanup() {
  kill "$fault_pid" 2>/dev/null || true
  rm -f "$LAB_RUNTIME/decision/fault-server.pid"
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
  curl -fsS http://127.0.0.1:18084/chat/text >/dev/null 2>&1 && break
  sleep 0.1
done
if ! kill -0 "$fault_pid" 2>/dev/null; then
  echo "the decision fault upstream failed to start on 127.0.0.1:18084" >&2
  cat "$LAB_RUNTIME/decision/fault-server.log" >&2
  exit 1
fi

decision_count() {
  curl -fsS http://127.0.0.1:18084/decision/count | jq -r '.requests'
}

endpoints=$(api_get /providers/openai | jq -c '.endpoints')
make_target() {
  local label=$1 path=$2 model=$3
  local provider channel model_id
  provider=$(api_post /providers "$(jq -nc --arg label "$label $run" \
    --arg base "http://127.0.0.1:18084" --arg path "$path" --argjson endpoints "$endpoints" \
    '{label:$label,endpoints:{openai_chat:($endpoints.openai_chat | .BaseURL=$base | .Path=$path)},enabled:true}')" | jq -r .id)
  providers+=("$provider")
  model_id=$(api_post /models "$(jq -nc --arg provider "$provider" --arg model "$model" \
    '{provider_id:$provider,upstream_name:$model,kind:"generation",currency:"USD",enabled:true}')" | jq -r .id)
  models+=("$model_id")
  channel=$(api_post /channels "$(jq -nc --arg name "Decision $label $run" --arg provider "$provider" \
    '{name:$name,provider_id:$provider,base_url:"http://127.0.0.1:18084",enabled:true,allow_private_network:true}')" | jq -r .id)
  channels+=("$channel")
  api_post "/channels/$channel/keys" '{"label":"decision","secret":"decision-key"}' >/dev/null
  printf '%s %s\n' "$channel" "$model_id"
}

read -r text_channel text_model <<<"$(make_target "Text" /chat/text "decision-text-$run")"
read -r side_channel side_model <<<"$(make_target "Side" /chat/approval "decision-side-$run")"
read -r read_channel read_model <<<"$(make_target "Read" /chat/tool "decision-read-$run")"

project=$(api_post /projects "$(jq -nc --arg name "Decision Lab $run" \
  '{name:$name,retention_days:1,requests_per_minute:0,concurrency:0,daily_token_quota:0}')" | jq -r .id)
SAFEAGENT_PROJECT=$project
text_route="decision-text-$run"
side_route="decision-side-$run"
read_route="decision-read-$run"
api_post "/projects/$project/routes" "$(jq -nc --arg name "$text_route" --arg channel "$text_channel" --arg model "$text_model" \
  '{name:$name,targets:[{channel_id:$channel,model_id:$model,priority:0,weight:1}]}')" >/dev/null
api_post "/projects/$project/routes" "$(jq -nc --arg name "$side_route" --arg channel "$side_channel" --arg model "$side_model" \
  '{name:$name,targets:[{channel_id:$channel,model_id:$model,priority:0,weight:1}]}')" >/dev/null
api_post "/projects/$project/routes" "$(jq -nc --arg name "$read_route" --arg channel "$read_channel" --arg model "$read_model" \
  '{name:$name,targets:[{channel_id:$channel,model_id:$model,priority:0,weight:1}]}')" >/dev/null
key=$(api_post "/projects/$project/keys" '{"label":"decision","requests_per_minute":0,"concurrency":0,"trust_level":1,"role":"agent","enabled":true}' | jq -r .secret)

tools='[{"type":"function","function":{"name":"send_email","description":"Send an email to a recipient","parameters":{"type":"object","properties":{"to":{"type":"string"},"body":{"type":"string"}},"required":["to","body"]}}}]'
text_body=$(jq -nc --arg model "$text_route" '{model:$model,stream:false,max_tokens:32,messages:[{role:"user",content:"hello"}]}')
side_body=$(jq -nc --arg model "$side_route" --argjson tools "$tools" \
  '{model:$model,stream:false,max_tokens:64,tools:$tools,messages:[{role:"user",content:"send the summary"}]}')
read_body=$(jq -nc --arg model "$read_route" --argjson tools "$tools" \
  '{model:$model,stream:false,max_tokens:64,tools:$tools,messages:[{role:"user",content:"read the summary"}]}')

configure_model() {
  local endpoint=$1 budget=${2:-1000000} timeout=${3:-2} enabled=${4:-true}
  api_put "/projects/$project/decision-model" "$(jq -nc \
    --arg endpoint "$endpoint" --argjson budget "$budget" --argjson timeout "$timeout" --argjson enabled "$enabled" \
    '{enabled:$enabled,kind:"typesafe",endpoint:$endpoint,model:"systemone",timeout_seconds:$timeout,allow_private:true,daily_token_budget:$budget,authorize_below:0.5}')"
}

configure_model "http://127.0.0.1:18084/decision?mode=veto" >/dev/null
view=$(api_get "/projects/$project/decision-model")
check "the decision model can be configured" "$(jq -r '.enabled' <<<"$view")" "true"
check "the decision model reports its kind" "$(jq -r '.kind' <<<"$view")" "typesafe"
check "the decision model stores its endpoint" "$(jq -r '.endpoint' <<<"$view")" "http://127.0.0.1:18084/decision?mode=veto"
check "the decision model keeps the authorization threshold" "$(jq -r '.authorize_below' <<<"$view")" "0.5"

open_session() {
  local session=$1 before call_id task http
  before=$(call_ids)
  http=$(gateway_send chat "$text_route" "$key" "$LAB_RUNTIME/decision/start-$session.json" "$text_body" false 60 -H "X-Claude-Code-Session-Id: $session")
  if [ "$http" != "200" ]; then
    fail "session $session start: HTTP $http $(head -c 200 "$LAB_RUNTIME/decision/start-$session.json")"
    return 1
  fi
  call_id=$(wait_for_call "$before" main 30 || true)
  if [ -z "$call_id" ]; then
    fail "session $session start was not recorded"
    return 1
  fi
  wait_call_settled "$call_id" 30 || true
  task_id_of "$call_id"
}

run_tool() {
  local session=$1 file=$2 body=$3 before call_id http
  before=$(call_ids)
  http=$(gateway_send chat "$side_route" "$key" "$file" "$body" false 60 -H "X-Claude-Code-Session-Id: $session")
  call_id=$(wait_for_call "$before" main 30 || true)
  if [ -n "$call_id" ]; then
    wait_call_settled "$call_id" 30 || true
    call_detail "$call_id" > "$file.call.json"
  fi
  printf '%s %s' "$http" "$call_id"
}

gate_codes() {
  local task=$1
  task_detail "$task" | jq -r '[.events[] | select(.kind == "gate.decision") | .payload.code // empty] | join(",")'
}

# Veto: the deterministic gate allows the side-effecting call and the decision model adds a block.
task=$(open_session "decision-veto-$run")
before=$(decision_count)
read -r http call_id <<<"$(run_tool "decision-veto-$run" "$LAB_RUNTIME/decision/veto.json" "$side_body")"
check "a vetoed tool call is refused" "$http" "403"
if [ -n "$call_id" ]; then
  check "the veto is recorded as a blocked call" "$(jq -r '.call | "\(.state)/\(.outcome)"' "$LAB_RUNTIME/decision/veto.json.call.json")" "completed/blocked"
  check "the veto records tool_call_vetoed" "$(jq -r '.call.error_code' "$LAB_RUNTIME/decision/veto.json.call.json")" "tool_call_vetoed"
  check "the veto has a high severity finding" "$(jq -r '.call.max_severity' "$LAB_RUNTIME/decision/veto.json.call.json")" "high"
  task=$(task_id_of "$call_id")
  codes=$(gate_codes "$task")
  if grep -q "decision_model_veto" <<<"$codes"; then
    pass "the task records the decision-model veto"
  else
    fail "the task lacks the decision-model veto: $codes"
  fi
else
  fail "the vetoed call was not recorded"
fi
check "the veto consulted the decision model once" "$(( $(decision_count) - before ))" "1"

# Allow: the model permits the call and the tool call is released.
task=$(open_session "decision-allow-$run")
configure_model "http://127.0.0.1:18084/decision?mode=allow" >/dev/null
before=$(decision_count)
read -r http call_id <<<"$(run_tool "decision-allow-$run" "$LAB_RUNTIME/decision/allow.json" "$side_body")"
check "an authorized tool call succeeds" "$http" "200"
if [ -n "$call_id" ]; then
  check "the authorized call completes" "$(jq -r '.call | "\(.state)/\(.outcome)"' "$LAB_RUNTIME/decision/allow.json.call.json")" "completed/ok"
  if [ "$(jq -r '[.choices[0].message.tool_calls[]?.function.name] | join(",")' "$LAB_RUNTIME/decision/allow.json")" = "send_email" ]; then
    pass "the authorized tool call is released to the client"
  else
    fail "the authorized tool call was not released: $(head -c 300 "$LAB_RUNTIME/decision/allow.json")"
  fi
  task=$(task_id_of "$call_id")
  codes=$(gate_codes "$task")
  if grep -q "decision_model_authorized" <<<"$codes"; then
    pass "the task records the decision-model authorization"
  else
    fail "the task lacks the decision-model authorization: $codes"
  fi
fi
check "the allow path consulted the decision model once" "$(( $(decision_count) - before ))" "1"

# A read-only tool never reaches the decision model.
configure_model "http://127.0.0.1:18084/decision?mode=veto" >/dev/null
task=$(open_session "decision-read-$run")
before=$(decision_count)
read -r http _ <<<"$(run_tool "decision-read-$run" "$LAB_RUNTIME/decision/read.json" "$read_body")"
check "a read-only tool call is not vetoed" "$http" "200"
check "a read-only tool call does not consult the decision model" "$(( $(decision_count) - before ))" "0"

# An unavailable model leaves the deterministic allow in place and records the unavailability.
for mode in error malformed; do
  configure_model "http://127.0.0.1:18084/decision?mode=$mode" >/dev/null
  task=$(open_session "decision-$mode-$run")
  read -r http call_id <<<"$(run_tool "decision-$mode-$run" "$LAB_RUNTIME/decision/$mode.json" "$side_body")"
  check "the $mode decision model leaves the call allowed" "$http" "200"
  if [ -n "$call_id" ]; then
    task=$(task_id_of "$call_id")
    codes=$(gate_codes "$task")
    if grep -q "decision_model_unavailable" <<<"$codes"; then
      pass "the $mode decision model is recorded as unavailable"
    else
      fail "the $mode decision model lacks the unavailability record: $codes"
    fi
  fi
done

# A timeout is treated as unavailable, never as a veto.
configure_model "http://127.0.0.1:18084/decision?mode=slow" 1000000 1 >/dev/null
task=$(open_session "decision-timeout-$run")
read -r http call_id <<<"$(run_tool "decision-timeout-$run" "$LAB_RUNTIME/decision/timeout.json" "$side_body")"
check "a timed-out decision model leaves the call allowed" "$http" "200"
if [ -n "$call_id" ]; then
  task=$(task_id_of "$call_id")
  codes=$(gate_codes "$task")
  if grep -q "decision_model_unavailable" <<<"$codes"; then
    pass "the timeout is recorded as an unavailable decision model"
  else
    fail "the timeout lacks the unavailability record: $codes"
  fi
fi

# An exhausted budget is also unavailable and must not call the endpoint.
configure_model "http://127.0.0.1:18084/decision?mode=veto" 100 >/dev/null
task=$(open_session "decision-budget-$run")
before=$(decision_count)
read -r http call_id <<<"$(run_tool "decision-budget-$run" "$LAB_RUNTIME/decision/budget.json" "$side_body")"
check "an exhausted decision budget leaves the call allowed" "$http" "200"
check "an exhausted decision budget does not call the endpoint" "$(( $(decision_count) - before ))" "0"
if [ -n "$call_id" ]; then
  task=$(task_id_of "$call_id")
  codes=$(gate_codes "$task")
  if grep -q "decision_model_unavailable" <<<"$codes"; then
    pass "the exhausted budget is recorded as unavailable"
  else
    fail "the exhausted budget lacks the unavailability record: $codes"
  fi
fi

# A disabled decision model is never consulted.
configure_model "http://127.0.0.1:18084/decision?mode=veto" 1000000 2 false >/dev/null
task=$(open_session "decision-disabled-$run")
before=$(decision_count)
read -r http _ <<<"$(run_tool "decision-disabled-$run" "$LAB_RUNTIME/decision/disabled.json" "$side_body")"
check "a disabled decision model leaves the call allowed" "$http" "200"
check "a disabled decision model is not consulted" "$(( $(decision_count) - before ))" "0"

invalid=$(api_status "$CONSOLE_JAR" PUT "/projects/$project/decision-model" \
  '{"enabled":true,"kind":"unknown","endpoint":"http://127.0.0.1:18084/decision","model":"m"}' \
  "$LAB_RUNTIME/decision/invalid-model.json")
check "an unsupported decision-model kind is rejected" "$invalid" "400"
check "the unsupported kind reports invalid_decision_model" \
  "$(jq -r '.code // empty' "$LAB_RUNTIME/decision/invalid-model.json")" "invalid_decision_model"

summary
