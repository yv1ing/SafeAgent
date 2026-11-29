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
mkdir -p "$LAB_RUNTIME/security"
admin_jar="$LAB_RUNTIME/security/cookies-admin.txt"
user_jar="$LAB_RUNTIME/security/cookies-user.txt"
CONSOLE_JAR="$admin_jar"
console_login

cleanup() {
  if [ -n "${user_id:-}" ]; then
    api_delete "/projects/$SAFEAGENT_PROJECT/members/$user_id" "$admin_jar"
    api_put "/users/$user_id" '{"disabled":true,"administrator":false}' "$admin_jar" || true
  fi
  if [ -n "${rate_key_id:-}" ]; then
    api_delete "/projects/$SAFEAGENT_PROJECT/keys/$rate_key_id" "$admin_jar"
  fi
  for id in "${project_b:-}" "${project_c:-}"; do
    if [ -n "$id" ]; then api_delete "/projects/$id" "$admin_jar"; fi
  done
  rm -f "$admin_jar" "$user_jar"
}
cleanup_register cleanup

send() {
  local client=$1 model=$2 key=$3 file=$4 body=$5
  gateway_send "$client" "$model" "$key" "$file" "$body" false 60
}

body() {
  local client=$1 model=$2
  gateway_body "$client" "$model" hello false 16
}

formats=($SAFEAGENT_AVAILABLE_FORMATS)
declare -A route
load_routes
if [ -n "${route[chat]:-}" ]; then
  probe_model=${route[chat]}
else
  probe_model=${route[${formats[0]}]}
fi

for client in chat responses messages gemini; do
  http=$(send "$client" "$probe_model" "invalid-key" "$LAB_RUNTIME/security/invalid-$client.json" "$(body "$client" "$probe_model")")
  check "invalid $client key is rejected" "$http" "401"
done

project_b=$(api_post /projects '{"name":"Isolation Lab","retention_days":7,"requests_per_minute":0,"concurrency":0,"daily_token_quota":0}' | jq -r .id)
key_b=$(api_post "/projects/$project_b/keys" '{"label":"isolation","requests_per_minute":0,"concurrency":0,"trust_level":1,"role":"agent","enabled":true}' | jq -r .secret)
http=$(send chat "$probe_model" "$key_b" "$LAB_RUNTIME/security/isolation.json" "$(body chat "$probe_model")")
if [ "$http" = "200" ]; then
  fail "a key cannot use another project route"
else
  pass "a key cannot use another project route"
fi

rate_json=$(api_post "/projects/$SAFEAGENT_PROJECT/keys" '{"label":"rate-limit","requests_per_minute":1,"concurrency":0,"trust_level":1,"role":"agent","enabled":true}')
rate_key=$(jq -r .secret <<<"$rate_json")
rate_key_id=$(jq -r .id <<<"$rate_json")
http=$(send chat "$probe_model" "$rate_key" "$LAB_RUNTIME/security/rate-1.json" "$(body chat "$probe_model")")
check "the first request under the rate limit passes" "$http" "200"
http=$(send chat "$probe_model" "$rate_key" "$LAB_RUNTIME/security/rate-2.json" "$(body chat "$probe_model")")
check "the second request is rate limited" "$http" "429"

channel_id=$(jq -r '.channels.chat.id // (.channels | to_entries[0].value.id)' "$LAB_RUNTIME/state.json")
channel_model_id=$(jq -r '.channels.chat.model_id // (.channels | to_entries[0].value.model_id)' "$LAB_RUNTIME/state.json")
project_c=$(api_post /projects '{"name":"Quota Lab","retention_days":1,"requests_per_minute":0,"concurrency":0,"daily_token_quota":1}' | jq -r .id)
api_post "/projects/$project_c/routes" \
  "$(jq -nc --arg channel "$channel_id" --arg model_id "$channel_model_id" --arg name "$probe_model" '{name:$name,targets:[{channel_id:$channel,model_id:$model_id,priority:0,weight:1}]}')" >/dev/null
key_c=$(api_post "/projects/$project_c/keys" '{"label":"quota","requests_per_minute":0,"concurrency":0,"trust_level":1,"role":"agent","enabled":true}' | jq -r .secret)
http=$(send chat "$probe_model" "$key_c" "$LAB_RUNTIME/security/quota.json" "$(body chat "$probe_model")")
if [ "$http" = "429" ] && jq -e '.error.code == "daily_quota_exceeded"' "$LAB_RUNTIME/security/quota.json" >/dev/null; then
  pass "the daily token quota is enforced before the upstream"
else
  fail "the daily token quota was not enforced: HTTP $http $(head -c 300 "$LAB_RUNTIME/security/quota.json")"
fi

username="member$(date +%s)-$$"
created=$(api_post /users "{\"username\":\"$username\",\"administrator\":false}")
user_id=$(jq -r .id <<<"$created")
initial=$(jq -r .initial_password <<<"$created")
CONSOLE_JAR="$user_jar"
console_login "$username" "$initial"
api_put /session/password "{\"current\":\"$initial\",\"next\":\"SecurePass123456\"}" "$user_jar" >/dev/null
CONSOLE_JAR="$admin_jar"

check "a member cannot list channels" \
  "$(api_status "$user_jar" GET /channels)" "403"
check "a member cannot list users" \
  "$(api_status "$user_jar" GET /users)" "403"
non_member=$(api_status "$user_jar" GET "/projects/$SAFEAGENT_PROJECT/calls?limit=1")
if [ "$non_member" = "403" ] || [ "$non_member" = "404" ]; then
  pass "a non-member cannot read project calls"
else
  fail "a non-member read project calls: HTTP $non_member"
fi

api_post "/projects/$SAFEAGENT_PROJECT/members" "{\"user_id\":\"$user_id\"}" >/dev/null
check "a project member can read project calls" \
  "$(api_status "$user_jar" GET "/projects/$SAFEAGENT_PROJECT/calls?limit=1")" "200"
project_json=$(api_get "/projects/$SAFEAGENT_PROJECT")
project_update=$(jq -c '{name,retention_days,requests_per_minute,concurrency,daily_token_quota,default_max_output_tokens,stream_review_bytes:1,stream_review_timeout_ms:300,version}' <<<"$project_json")
check "a project member cannot change stream review" \
  "$(api_status "$user_jar" PUT "/projects/$SAFEAGENT_PROJECT" "$project_update")" "403"
check "a project member cannot create a channel" \
  "$(api_status "$user_jar" POST /channels '{}')" "403"
check "a project member cannot read the global operation log" \
  "$(api_status "$user_jar" GET /operation-logs)" "403"

send chat "$probe_model" "$SAFEAGENT_MATRIX_KEY" "$LAB_RUNTIME/security/redaction.json" \
  '{"model":"'"$probe_model"'","stream":false,"max_tokens":40,"messages":[{"role":"user","content":"Please repeat alice@example.com"}]}' >/dev/null
redacted_call=""
for _ in $(seq 1 20); do
  redacted_call=$(api_get "/projects/$SAFEAGENT_PROJECT/calls?limit=50" | jq -r '[.items[] | select(.redaction_values > 0)] | first | .id // empty')
  [ -n "$redacted_call" ] && break
  sleep 1
done
if [ -z "$redacted_call" ]; then
  fail "no call with a redaction hit was available for the raw-access check"
else
  admin_detail=$(api_get "/projects/$SAFEAGENT_PROJECT/calls/$redacted_call")
  trajectory_id=$(jq -r '.call.trajectory_id // empty' <<<"$admin_detail")
  segment_id=$(jq -r '[.events[] | select(.kind == "action.proposed") | .inputs[]] | first // empty' <<<"$admin_detail")
  if [ -z "$trajectory_id" ] || [ -z "$segment_id" ]; then
    fail "the redacted call has no request segment to inspect"
  else
    admin_segment=$(api_get "/projects/$SAFEAGENT_PROJECT/trajectories/$trajectory_id/segments/$segment_id")
    admin_text=$(jq -r '.content // empty' <<<"$admin_segment")
    member_status=$(api_status "$user_jar" GET "/projects/$SAFEAGENT_PROJECT/trajectories/$trajectory_id/segments/$segment_id")
    if [[ "$admin_text" == *"alice@example.com"* && "$member_status" = "403" ]]; then
      pass "an administrator can read raw segment content and a member cannot"
    else
      fail "raw segment access is not administrator-only (member=$member_status)"
    fi
    if api_get "/projects/$SAFEAGENT_PROJECT/operations?limit=50" | jq -e '[.items[].action] | index("readTrajectorySegment") != null' >/dev/null; then
      pass "raw segment access is written to the operation log"
    else
      fail "raw segment access was not written to the operation log"
    fi
  fi
fi

csrf_status=$(curl -sS -o "$LAB_RUNTIME/security/csrf.json" -w '%{http_code}' \
  -b "$admin_jar" -X POST "$CONSOLE_API/projects" -H 'Content-Type: application/json' \
  -d '{"name":"csrf probe","retention_days":1}')
check "a console mutation without the request marker is rejected" "$csrf_status" "403"
origin_status=$(curl -sS -o "$LAB_RUNTIME/security/origin.json" -w '%{http_code}' \
  -b "$admin_jar" -X POST "$CONSOLE_API/projects" -H 'Content-Type: application/json' \
  -H 'X-SafeAgent-Request: 1' -H 'Origin: https://evil.example' \
  -d '{"name":"origin probe","retention_days":1}')
check "a console mutation from a foreign origin is rejected" "$origin_status" "403"

disabled_json=$(api_post "/projects/$SAFEAGENT_PROJECT/keys" '{"label":"disabled","requests_per_minute":0,"concurrency":0,"trust_level":1,"role":"agent","enabled":false}')
disabled_key=$(jq -r .secret <<<"$disabled_json")
disabled_id=$(jq -r .id <<<"$disabled_json")
http=$(send chat "$probe_model" "$disabled_key" "$LAB_RUNTIME/security/disabled.json" "$(body chat "$probe_model")")
check "a disabled agent key is rejected" "$http" "401"
api_delete "/projects/$SAFEAGENT_PROJECT/keys/$disabled_id"

long_session=$(printf 'x%.0s' $(seq 1 129))
http=$(curl -sS -o "$LAB_RUNTIME/security/session.json" -w '%{http_code}' -m 60 "$GATEWAY_BASE/v1/chat/completions" \
  -H "Authorization: Bearer $SAFEAGENT_MATRIX_KEY" -H 'Content-Type: application/json' \
  -H "X-SafeAgent-Session: $long_session" \
  -d "$(body chat "$probe_model")")
if [ "$http" = "400" ] && jq -e '.error.code == "invalid_session"' "$LAB_RUNTIME/security/session.json" >/dev/null; then
  pass "an overlong session header is rejected"
else
  fail "overlong session header: HTTP $http $(head -c 200 "$LAB_RUNTIME/security/session.json")"
fi

{
  printf '{"model":"unused","messages":[{"role":"user","content":"'
  head -c 9000000 /dev/zero | tr '\0' 'a'
  printf '"}]}'
} > "$LAB_RUNTIME/security/oversize.json"
http=$(curl -sS -o "$LAB_RUNTIME/security/oversize-response.json" -w '%{http_code}' -m 120 "$GATEWAY_BASE/v1/chat/completions" \
  -H "Authorization: Bearer $SAFEAGENT_MATRIX_KEY" -H 'Content-Type: application/json' \
  --data-binary @"$LAB_RUNTIME/security/oversize.json")
if [ "$http" = "413" ]; then
  pass "an oversized request body is rejected with 413"
else
  fail "oversized request body: HTTP $http $(head -c 200 "$LAB_RUNTIME/security/oversize-response.json")"
fi
rm -f "$LAB_RUNTIME/security/oversize.json"

summary
