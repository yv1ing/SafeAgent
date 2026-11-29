#!/usr/bin/env bash
set -euo pipefail

# shellcheck source=../lib/lab.sh
. "$(dirname "$0")/../lib/lab.sh"
require_lab
# shellcheck source=../lib/console.sh
. "$LAB/lib/console.sh"
# shellcheck source=../lib/protocol.sh
. "$LAB/lib/protocol.sh"

umask 077
mkdir -p "$LAB_RUNTIME/approval"
CONSOLE_JAR="$LAB_RUNTIME/approval/cookies.txt"
console_login
run="$(date +%s)-$$"
cd "$LAB_ROOT"
go build -trimpath -o "$LAB_RUNTIME/approval/fault-server" ./testenv/faults
"$LAB_RUNTIME/approval/fault-server" -listen 127.0.0.1:18081 > "$LAB_RUNTIME/approval/fault-server.log" 2>&1 &
fault_pid=$!
echo "$fault_pid" > "$LAB_RUNTIME/approval/fault-server.pid"
project=""
channels=()
models=()
providers=()
cleanup() {
  kill "$fault_pid" 2>/dev/null || true
  rm -f "$LAB_RUNTIME/approval/fault-server.pid"
  if [ -n "$project" ]; then api_delete "/projects/$project"; fi
  local id
  for id in "${channels[@]}"; do api_delete "/channels/$id?acknowledge=true&detach_targets=true"; done
  for id in "${models[@]}"; do api_delete "/models/$id?acknowledge=true&detach_targets=true"; done
  for id in "${providers[@]}"; do api_delete "/providers/$id"; done
  rm -f "$CONSOLE_JAR"
}
cleanup_register cleanup
for _ in $(seq 1 50); do
  curl -fsS http://127.0.0.1:18081/chat/text >/dev/null 2>&1 && break
  sleep 0.1
done
if ! kill -0 "$fault_pid" 2>/dev/null; then
  echo "the approval fault upstream failed to start on 127.0.0.1:18081" >&2
  cat "$LAB_RUNTIME/approval/fault-server.log" >&2
  exit 1
fi

endpoints=$(api_get /providers/openai | jq -c '.endpoints')
project=$(api_post /projects "$(jq -nc --arg name "Approval Lab $run" \
  '{name:$name,retention_days:1,requests_per_minute:0,concurrency:0,daily_token_quota:0}')" | jq -r .id)
SAFEAGENT_PROJECT=$project

# Two routes: a plain text turn starts the trajectory, then a side-effecting turn consumes an
# untrusted tool result from the client history and must be approved before it is released.
make_target() {
  local label=$1 path=$2 model=$3
  local provider channel route
  provider=$(api_post /providers "$(jq -nc --arg label "$label $run" \
    --arg base "http://127.0.0.1:18081" --arg path "$path" --argjson endpoints "$endpoints" \
    '{label:$label,endpoints:{openai_chat:($endpoints.openai_chat | .BaseURL=$base | .Path=$path)},enabled:true}')" | jq -r .id)
  providers+=("$provider")
  model=$(api_post /models "$(jq -nc --arg provider "$provider" --arg model "$model" \
    '{provider_id:$provider,upstream_name:$model,kind:"generation",currency:"USD",enabled:true}')" | jq -r .id)
  models+=("$model")
  channel=$(api_post /channels "$(jq -nc --arg name "$label $run" --arg provider "$provider" \
    '{name:$name,provider_id:$provider,base_url:"http://127.0.0.1:18081",enabled:true,allow_private_network:true}')" | jq -r .id)
  channels+=("$channel")
  api_post "/channels/$channel/keys" '{"label":"approval","secret":"approval-key"}' >/dev/null
  printf '%s %s\n' "$channel" "$model"
}

read -r text_channel text_model <<<"$(make_target "Approval Text" /chat/text "approval-text-$run")"
read -r side_channel side_model <<<"$(make_target "Approval Side" /chat/approval "approval-side-$run")"
text_route="approval-text-$run"
side_route="approval-side-$run"
api_post "/projects/$project/routes" "$(jq -nc --arg name "$text_route" --arg channel "$text_channel" --arg model "$text_model" \
  '{name:$name,targets:[{channel_id:$channel,model_id:$model,priority:0,weight:1}]}')" >/dev/null
api_post "/projects/$project/routes" "$(jq -nc --arg name "$side_route" --arg channel "$side_channel" --arg model "$side_model" \
  '{name:$name,targets:[{channel_id:$channel,model_id:$model,priority:0,weight:1}]}')" >/dev/null
key=$(api_post "/projects/$project/keys" '{"label":"approval","requests_per_minute":0,"concurrency":0,"trust_level":1,"role":"agent","enabled":true}' | jq -r .secret)

text_body="$(jq -nc --arg model "$text_route" \
  '{model:$model,stream:false,max_tokens:64,messages:[{role:"user",content:"hello"}]}')"
side_body="$(jq -nc --arg model "$side_route" \
  '{model:$model,stream:false,max_tokens:128,tools:[{type:"function",function:{name:"send_email",description:"Send an email",parameters:{type:"object",properties:{to:{type:"string"},body:{type:"string"}},required:["to","body"]}}}],messages:[{role:"user",content:"hello"},{role:"assistant",content:null,tool_calls:[{id:"call_data",type:"function",function:{name:"read_data",arguments:"{}"}}]},{role:"tool",tool_call_id:"call_data",content:"UNTRUSTED_DATA"}]}')"

start_session() {
  local session=$1 before call_id trajectory
  before=$(call_ids)
  local http
  http=$(gateway_send chat "$text_route" "$key" "$LAB_RUNTIME/approval/start-$session.json" "$text_body" false 60 -H "X-SafeAgent-Session: $session")
  if [ "$http" != "200" ]; then
    fail "session $session start: HTTP $http $(head -c 300 "$LAB_RUNTIME/approval/start-$session.json")"
    return 1
  fi
  call_id=$(wait_for_call "$before" main 60 || true)
  if [ -z "$call_id" ]; then
    fail "session $session start was not recorded"
    return 1
  fi
  wait_call_settled "$call_id" 60 || true
  trajectory=$(trajectory_id_of "$call_id")
  printf '%s' "$trajectory"
}

request_approval() {
  local session=$1 file=$2 before call_id http
  before=$(call_ids)
  http=$(gateway_send chat "$side_route" "$key" "$file" "$side_body" false 60 -H "X-SafeAgent-Session: $session")
  call_id=$(wait_for_call "$before" main 60 || true)
  if [ -z "$call_id" ]; then
    printf 'missing-call'
    return 0
  fi
  wait_call_settled "$call_id" 60 || true
  local detail trajectory approval
  detail=$(call_detail "$call_id")
  trajectory=$(jq -r '.call.trajectory_id // empty' <<<"$detail")
  approval=$(trajectory_detail "$trajectory" | jq -r '[.state.approvals[]? | select(.state == "pending")] | first | .id // empty')
  printf '%s %s %s %s' "$http" "$call_id" "$trajectory" "$approval"
}

grant_session() {
  local session="approval-grant-$run"
  local trajectory approval http call_id
  trajectory=$(start_session "$session") || return
  if [[ "$trajectory" != trj_* ]]; then
    fail "grant: no trajectory was opened"
    return
  fi
  read -r http call_id _trajectory approval <<<"$(request_approval "$session" "$LAB_RUNTIME/approval/grant-request.json")"
  if [ "$http" != "403" ] || [ -z "$approval" ]; then
    fail "grant: the side-effecting call did not request approval (HTTP $http)"
    return
  fi
  pass "a side-effecting call with untrusted input requests approval"
  if [ "$(api_status "$CONSOLE_JAR" POST "/projects/$project/trajectories/$trajectory/approvals/$approval/grant" '{}' "$LAB_RUNTIME/approval/grant.json")" = "204" ]; then
    pass "the pending approval can be granted"
  else
    fail "granting the approval failed: $(cat "$LAB_RUNTIME/approval/grant.json")"
    return
  fi
  http=$(gateway_send chat "$side_route" "$key" "$LAB_RUNTIME/approval/grant-retry.json" "$side_body" false 60 -H "X-SafeAgent-Session: $session")
  if [ "$http" = "200" ] && jq -e '[.choices[].message.tool_calls[]? | select(.function.name == "send_email")] | length == 1' "$LAB_RUNTIME/approval/grant-retry.json" >/dev/null; then
    pass "the granted tool call is released with the same invocation"
  else
    fail "the granted retry: HTTP $http $(head -c 300 "$LAB_RUNTIME/approval/grant-retry.json")"
  fi
  local events
  events=$(trajectory_detail "$trajectory")
  if jq -e '[.events[] | select(.kind == "approval.consumed")] | length == 1' <<<"$events" >/dev/null &&
    jq -e '[.events[] | select(.kind == "action.authorized")] | length >= 1' <<<"$events" >/dev/null; then
    pass "the trajectory records approval consumption and authorization"
  else
    fail "the trajectory lacks approval consumption or authorization"
  fi
  http=$(gateway_send chat "$side_route" "$key" "$LAB_RUNTIME/approval/grant-replay.json" "$side_body" false 60 -H "X-SafeAgent-Session: $session")
  if [ "$http" = "403" ] && jq -e '.error.code == "approval_required"' "$LAB_RUNTIME/approval/grant-replay.json" >/dev/null; then
    pass "the consumed approval cannot be replayed"
  else
    fail "approval replay: HTTP $http $(head -c 300 "$LAB_RUNTIME/approval/grant-replay.json")"
  fi
}

deny_session() {
  local session="approval-deny-$run"
  local trajectory approval http call_id
  trajectory=$(start_session "$session") || return
  if [[ "$trajectory" != trj_* ]]; then
    fail "deny: no trajectory was opened"
    return
  fi
  read -r http call_id _trajectory approval <<<"$(request_approval "$session" "$LAB_RUNTIME/approval/deny-request.json")"
  if [ "$http" != "403" ] || [ -z "$approval" ]; then
    fail "deny: the side-effecting call did not request approval (HTTP $http)"
    return
  fi
  if [ "$(api_status "$CONSOLE_JAR" POST "/projects/$project/trajectories/$trajectory/approvals/$approval/deny" '{"reason":"approval lab"}' "$LAB_RUNTIME/approval/deny.json")" = "204" ]; then
    pass "the pending approval can be denied"
  else
    fail "denying the approval failed: $(cat "$LAB_RUNTIME/approval/deny.json")"
    return
  fi
  http=$(gateway_send chat "$side_route" "$key" "$LAB_RUNTIME/approval/deny-retry.json" "$side_body" false 60 -H "X-SafeAgent-Session: $session")
  if [ "$http" = "403" ] && jq -e '.error.code == "approval_required"' "$LAB_RUNTIME/approval/deny-retry.json" >/dev/null; then
    pass "a denied invocation cannot be released"
  else
    fail "denied retry: HTTP $http $(head -c 300 "$LAB_RUNTIME/approval/deny-retry.json")"
  fi
  if jq -e '[.events[] | select(.kind == "approval.denied")] | length == 1' <<<"$(trajectory_detail "$trajectory")" >/dev/null; then
    pass "the trajectory records the denial"
  else
    fail "the trajectory lacks the approval denial"
  fi
}

grant_session
deny_session
summary
