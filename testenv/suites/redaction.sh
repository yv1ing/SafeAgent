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

mkdir -p "$LAB_RUNTIME/redaction"
CONSOLE_JAR="$LAB_RUNTIME/redaction/cookies.txt"
console_login
run="$(date +%s)-$$"
cd "$LAB_ROOT"
go build -trimpath -o "$LAB_RUNTIME/redaction/fault-server" ./testenv/faults
"$LAB_RUNTIME/redaction/fault-server" -listen 127.0.0.1:18083 > "$LAB_RUNTIME/redaction/fault-server.log" 2>&1 &
fault_pid=$!
echo "$fault_pid" > "$LAB_RUNTIME/redaction/fault-server.pid"
project=""
channels=()
models=()
providers=()
rules=()
cleanup() {
  kill "$fault_pid" 2>/dev/null || true
  rm -f "$LAB_RUNTIME/redaction/fault-server.pid"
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
  curl -fsS http://127.0.0.1:18083/chat/text >/dev/null 2>&1 && break
  sleep 0.1
done
if ! kill -0 "$fault_pid" 2>/dev/null; then
  echo "the redaction fault upstream failed to start on 127.0.0.1:18083" >&2
  cat "$LAB_RUNTIME/redaction/fault-server.log" >&2
  exit 1
fi

endpoints=$(api_get /providers/openai | jq -c '.endpoints')
make_target() {
  local label=$1 path=$2 model=$3
  local provider channel model_id
  provider=$(api_post /providers "$(jq -nc --arg label "$label $run" \
    --arg base "http://127.0.0.1:18083" --arg path "$path" --argjson endpoints "$endpoints" \
    '{label:$label,endpoints:{openai_chat:($endpoints.openai_chat | .BaseURL=$base | .Path=$path)},enabled:true}')" | jq -r .id)
  providers+=("$provider")
  model_id=$(api_post /models "$(jq -nc --arg provider "$provider" --arg model "$model" \
    '{provider_id:$provider,upstream_name:$model,kind:"generation",currency:"USD",enabled:true}')" | jq -r .id)
  models+=("$model_id")
  channel=$(api_post /channels "$(jq -nc --arg name "Redaction $label $run" --arg provider "$provider" \
    '{name:$name,provider_id:$provider,base_url:"http://127.0.0.1:18083",enabled:true,allow_private_network:true}')" | jq -r .id)
  channels+=("$channel")
  api_post "/channels/$channel/keys" '{"label":"redaction","secret":"redaction-key"}' >/dev/null
  printf '%s %s\n' "$channel" "$model_id"
}

read -r echo_channel echo_model <<<"$(make_target "Echo" /chat/echo "redaction-echo-$run")"
read -r b64_channel b64_model <<<"$(make_target "Base64" /chat/base64 "redaction-base64-$run")"

project=$(api_post /projects "$(jq -nc --arg name "Redaction Lab $run" \
  '{name:$name,retention_days:1,requests_per_minute:0,concurrency:0,daily_token_quota:0}')" | jq -r .id)
SAFEAGENT_PROJECT=$project
route="redaction-echo-$run"
b64_route="redaction-base64-$run"
api_post "/projects/$project/routes" "$(jq -nc --arg name "$route" --arg channel "$echo_channel" --arg model "$echo_model" \
  '{name:$name,targets:[{channel_id:$channel,model_id:$model,priority:0,weight:1}]}')" >/dev/null
api_post "/projects/$project/routes" "$(jq -nc --arg name "$b64_route" --arg channel "$b64_channel" --arg model "$b64_model" \
  '{name:$name,targets:[{channel_id:$channel,model_id:$model,priority:0,weight:1}]}')" >/dev/null
key=$(api_post "/projects/$project/keys" '{"label":"redaction","requests_per_minute":0,"concurrency":0,"trust_level":1,"role":"agent","enabled":true}' | jq -r .secret)

call_body() {
  jq -nc --arg model "$1" --arg prompt "$2" --argjson stream "${3:-false}" \
    '{model:$model,stream:$stream,max_tokens:64,messages:[{role:"user",content:$prompt}]}'
}

# The fault upstream writes SSE for the echo and base64 endpoints, so the text is read from the
# delta frames instead of a JSON body.
sse_text() {
  grep '^data: ' "$1" | sed 's/^data: //' | grep -v '^\[DONE\]$' |
    jq -rs '[.[] | .choices[]?.delta.content // empty] | join("")'
}

# The default rule set is applied to a new project: email, phone, identity number, bank card and
# credential detectors all replace by default.
secrets="alice@example.com 13812345678 11010519491231002X 4111111111111111 AKIAIOSFODNN7EXAMPLE"
body=$(call_body "$route" "contact $secrets and token sk-ant-api03-abcdefghijklmnopqrstuvwxyz012345" true)
before=$(call_ids)
http=$(gateway_send_retry 3 "$LAB_RUNTIME/redaction/defaults.json" chat "$route" "$key" "$LAB_RUNTIME/redaction/defaults.json" "$body" true 60)
check "a request with default detectors succeeds" "$http" "200"
call_id=$(wait_for_call "$before" main 30 || true)
if [ -z "$call_id" ]; then
  fail "the default-detector call was not recorded"
else
  wait_call_settled "$call_id" 30 || true
  detail=$(call_detail "$call_id")
  labels=$(jq -r '[.call.redaction_labels[]] | sort | join(",")' <<<"$detail")
  for label in EMAIL PHONE ID_NUMBER BANK_CARD AWS_KEY ANTHROPIC_KEY; do
    if grep -q "$label" <<<"$labels"; then
      pass "the default detectors record $label"
    else
      fail "the default detectors did not record $label: $labels"
    fi
  done
  values=$(jq -r '.call.redaction_values' <<<"$detail")
  if [ "${values:-0}" -ge 6 ]; then
    pass "the call records the distinct redacted values"
  else
    fail "the call records $values distinct redacted values, want at least 6"
  fi
  restored=$(sse_text "$LAB_RUNTIME/redaction/defaults.json")
  if grep -q "alice@example.com" <<<"$restored" && ! grep -q "\[EMAIL_" <<<"$restored"; then
    pass "the client receives the original email restored"
  else
    fail "the client response did not restore the email: $restored"
  fi
  task=$(jq -r '.call.task_id' <<<"$detail")
  goal=$(api_get "/projects/$project/tasks/$task" | jq -r '.summary.goal')
  if ! grep -q "alice@example.com" <<<"$goal" && grep -qE '\[EMAIL_[A-Za-z0-9]+\]' <<<"$goal"; then
    pass "the task goal stores the redacted display view"
  else
    fail "the task goal leaked or lost the redacted email: $goal"
  fi
  index=$(api_get "/projects/$project/tasks/$task/redactions")
  if [ "$(jq '.items | length' <<<"$index")" -ge 6 ]; then
    pass "the task redaction index lists every distinct value"
  else
    fail "the task redaction index is $(jq -c '.items | length' <<<"$index")"
  fi
  if [ "$(jq '[.items[].value_id] | unique | length' <<<"$index")" = "$(jq '.items | length' <<<"$index")" ]; then
    pass "the redaction index value ids are distinct"
  else
    fail "the redaction index repeats a value id: $(jq -c '[.items[].value_id]' <<<"$index")"
  fi
  if [ "$(jq '[.items[] | select(.secret == true)] | length' <<<"$index")" -ge 2 ]; then
    pass "the redaction index marks credential values as secret"
  else
    fail "the redaction index does not mark credential values as secret"
  fi
fi

# The upstream must receive the placeholder, not the secret. The fault echo encodes the request
# body it saw so the base64 payload is not rewritten by the restore pass.
body=$(call_body "$b64_route" "send to alice@example.com only" true)
http=$(gateway_send_retry 3 "$LAB_RUNTIME/redaction/upstream.json" chat "$b64_route" "$key" "$LAB_RUNTIME/redaction/upstream.json" "$body" true 60)
check "the upstream-visibility probe succeeds" "$http" "200"
encoded=$(sse_text "$LAB_RUNTIME/redaction/upstream.json" | sed 's/^FAULT_B64://')
if [ -n "$encoded" ] && decoded=$(base64 -d <<<"$encoded" 2>/dev/null); then
  if grep -q "alice@example.com" <<<"$decoded"; then
    fail "the upstream received the raw email"
  else
    pass "the upstream received a placeholder instead of the raw email"
  fi
  if grep -qE '\[EMAIL_[A-Za-z0-9]+\]' <<<"$decoded"; then
    pass "the placeholder carries the detector label"
  else
    fail "the upstream body has no EMAIL placeholder: $(head -c 200 <<<"$decoded")"
  fi
else
  fail "the upstream-visibility probe did not return decodable content"
fi

# A custom regex rule with a capture group replaces only the captured part.
custom=$(api_post "/projects/$project/rules" '{"kind":"regex","pattern":"token=(?P<value>[a-z0-9]{6,})","capture":"value","label":"CUSTOM_TOKEN","action":"replace","enabled":true}')
custom_id=$(jq -r .id <<<"$custom")
rules+=("$custom_id")
if [ -n "$custom_id" ] && [ "$custom_id" != "null" ]; then
  pass "a custom regex rule can be created"
else
  fail "custom regex rule creation failed: $custom"
fi
tested=$(api_post "/projects/$project/rules/test" "$(jq -nc '{rule:{kind:"regex",pattern:"token=(?P<value>[a-z0-9]{6,})",capture:"value",label:"CUSTOM_TOKEN",action:"replace",enabled:true},text:"token=abc12345 and token=def67890"}')")
replaced=$(jq -r '.replaced' <<<"$tested")
if grep -qE '\[CUSTOM_TOKEN_[A-Za-z0-9]+\]' <<<"$replaced" && ! grep -q 'abc12345' <<<"$replaced"; then
  pass "the rule tester replaces every match with the custom placeholder"
else
  fail "the rule tester replacement is unexpected: $replaced"
fi
if [ "$(jq '.hits | length' <<<"$tested")" = "2" ]; then
  pass "the rule tester reports both replacement hits"
else
  fail "the rule tester reports $(jq -c '.hits | length' <<<"$tested") hits, want 2"
fi
invalid=$(api_status "$CONSOLE_JAR" POST "/projects/$project/rules" \
  "$(jq -nc '{kind:"regex",pattern:"([a-z",label:"BROKEN",action:"replace",enabled:true}')" \
  "$LAB_RUNTIME/redaction/invalid-rule.json")
check "an invalid regular expression is rejected" "$invalid" "400"
check "the invalid rule reports invalid_rule" "$(jq -r '.code // empty' "$LAB_RUNTIME/redaction/invalid-rule.json")" "invalid_rule"

# A blocking rule refuses the request before the upstream sees it and records a blocked call.
block_rule=$(api_post "/projects/$project/rules" '{"kind":"regex","pattern":"BLOCKME[0-9]+","label":"BLOCK","action":"block","enabled":true}')
block_id=$(jq -r .id <<<"$block_rule")
rules+=("$block_id")
before=$(call_ids)
body=$(call_body "$route" "please carry BLOCKME42")
http=$(gateway_send_retry 3 "$LAB_RUNTIME/redaction/blocked.json" chat "$route" "$key" "$LAB_RUNTIME/redaction/blocked.json" "$body" false 60)
check "a blocking rule refuses the request" "$http" "403"
blocked_id=$(wait_for_call "$before" main 30 || true)
if [ -n "$blocked_id" ]; then
  wait_call_settled "$blocked_id" 30 || true
  blocked_detail=$(call_detail "$blocked_id")
  check "the redaction block is recorded as completed with a blocked outcome" \
    "$(jq -r '.call | "\(.state)/\(.outcome)"' <<<"$blocked_detail")" "completed/blocked"
  check "the redaction block never reached the upstream" "$(jq -r '.call.attempts' <<<"$blocked_detail")" "0"
  check "the redaction block records sensitive_content_blocked" \
    "$(jq -r '.call.error_code' <<<"$blocked_detail")" "sensitive_content_blocked"
else
  fail "the redaction-blocked call was not recorded"
fi

# An alerting rule records the hit but forwards the value unchanged.
alert_rule=$(api_post "/projects/$project/rules" '{"kind":"regex","pattern":"ALERTME","label":"ALERTING","action":"alert","enabled":true}')
alert_id=$(jq -r .id <<<"$alert_rule")
rules+=("$alert_id")
before=$(call_ids)
body=$(call_body "$b64_route" "please carry ALERTME now" true)
http=$(gateway_send_retry 3 "$LAB_RUNTIME/redaction/alert.json" chat "$b64_route" "$key" "$LAB_RUNTIME/redaction/alert.json" "$body" true 60)
check "an alerting rule lets the request through" "$http" "200"
alert_id_call=$(wait_for_call "$before" main 30 || true)
if [ -n "$alert_id_call" ]; then
  wait_call_settled "$alert_id_call" 30 || true
  alert_detail=$(call_detail "$alert_id_call")
  if jq -e '.call.redaction_labels | index("ALERTING") != null' <<<"$alert_detail" >/dev/null; then
    pass "the alerting rule records its label on the call"
  else
    fail "the alerting rule did not record its label: $(jq -c '.call.redaction_labels' <<<"$alert_detail")"
  fi
  encoded=$(sse_text "$LAB_RUNTIME/redaction/alert.json" | sed 's/^FAULT_B64://')
  if decoded=$(base64 -d <<<"$encoded" 2>/dev/null) && grep -q "ALERTME" <<<"$decoded"; then
    pass "the alerting rule forwards the value unchanged"
  else
    fail "the alerting rule changed the forwarded value"
  fi
else
  fail "the alerting-rule call was not recorded"
fi

# A match in an immutable position is refused instead of being rewritten.
immutable_rule=$(api_post "/projects/$project/rules" '{"kind":"regex","pattern":"IMMUTABLEME","label":"IMMUTABLE","action":"replace","enabled":true}')
immutable_id=$(jq -r .id <<<"$immutable_rule")
rules+=("$immutable_id")
immutable_body=$(jq -nc --arg model "$route" '{model:$model,stream:false,max_tokens:32,messages:[{role:"user",content:"hello"}],tools:[{type:"function",function:{name:"lookup",description:"Look up a value",parameters:{type:"object",properties:{"IMMUTABLEME":{type:"string"}},required:["IMMUTABLEME"]}}}]}')
http=$(gateway_send_retry 3 "$LAB_RUNTIME/redaction/immutable.json" chat "$route" "$key" "$LAB_RUNTIME/redaction/immutable.json" "$immutable_body" false 60)
if [ "$http" = "422" ] && grep -q "redaction_immutable" "$LAB_RUNTIME/redaction/immutable.json"; then
  pass "a secret in an immutable position is refused with redaction_immutable"
else
  fail "immutable redaction: HTTP $http $(head -c 300 "$LAB_RUNTIME/redaction/immutable.json")"
fi

detectors=$(api_get /detectors)
for id in email cn_mobile cn_id bank_card aws_access_key openai_key jwt bearer_token; do
  if jq -e --arg id "$id" 'map(.id) | index($id) != null' <<<"$detectors" >/dev/null; then
    pass "the detectors endpoint lists $id"
  else
    fail "the detectors endpoint does not list $id"
  fi
done
codes=$(api_get /finding-codes)
if jq -e 'map(.code) | index("secret_flow") != null' <<<"$codes" >/dev/null; then
  pass "the finding-code endpoint lists secret_flow"
else
  fail "the finding-code endpoint does not list secret_flow"
fi

rule_list=$(api_get "/projects/$project/rules")
for id in "${rules[@]}"; do
  if jq -e --arg id "$id" 'map(.id) | index($id) != null' <<<"$rule_list" >/dev/null; then
    pass "the rule list contains $id"
  else
    fail "the rule list does not contain $id"
  fi
done

summary
