#!/usr/bin/env bash
# Console API client, check counters and cleanup hooks shared by the acceptance suites.
# Source it after lab_env; CONSOLE_JAR names the cookie jar the requests use.

CONSOLE_BASE=${SAFEAGENT_BASE_URL:-http://127.0.0.1:8080}
CONSOLE_API="$CONSOLE_BASE/console/api"
CONSOLE_JAR=${CONSOLE_JAR:-"$LAB_RUNTIME/cookies-lab.txt"}
CONSOLE_MARKER=(-H 'Content-Type: application/json' -H 'X-SafeAgent-Request: 1' -H "Origin: $CONSOLE_BASE")
LAB_SUITE=${LAB_SUITE:-$(basename "${BASH_SOURCE[1]:-console}" .sh)}
LAB_RESULT_DIR=${LAB_RESULT_DIR:-"${LAB_EVIDENCE:-build/lab}/results"}

record_result() {
  local status=$1 name=$2 detail=${3:-}
  [ -n "$LAB_RESULT_DIR" ] || return 0
  mkdir -p "$LAB_RESULT_DIR"
  jq -nc \
    --arg suite "$LAB_SUITE" --arg status "$status" --arg name "$name" --arg detail "$detail" \
    --arg at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
    '{suite:$suite,status:$status,name:$name,detail:$detail,at:$at}' \
    >> "$LAB_RESULT_DIR/$LAB_SUITE.jsonl"
}

console_login() {
  local user=${1:-admin} password=${2:-${SAFEAGENT_ADMIN_PASSWORD:-}}
  umask 077
  curl -fsS -c "$CONSOLE_JAR" -X POST "$CONSOLE_API/session" "${CONSOLE_MARKER[@]}" \
    -d "$(jq -nc --arg user "$user" --arg password "$password" '{username:$user,password:$password}')" >/dev/null
}

api_request() {
  local jar=$1 method=$2 path=$3 body=${4:-}
  if [ "$method" = "GET" ]; then
    curl -fsS -b "$jar" "$CONSOLE_API$path"
  elif [ -n "$body" ]; then
    curl -fsS -b "$jar" "${CONSOLE_MARKER[@]}" -X "$method" "$CONSOLE_API$path" -d "$body"
  else
    curl -fsS -b "$jar" "${CONSOLE_MARKER[@]}" -X "$method" "$CONSOLE_API$path"
  fi
}

api_get() {
  api_request "${2:-$CONSOLE_JAR}" GET "$1"
}

# Follows the before/before_id cursor of a list endpoint and prints one item per line. The path must
# already carry its filter query (limit included); the cursor is appended with &.
api_get_pages() {
  local path=$1 max=${2:-50} page next query="" index skip=""
  for index in $(seq 1 "$max"); do
    page=$(api_get "$path$query") || return 1
    if [ -n "$skip" ]; then
      jq -c --arg skip "$skip" '.items[] | select(.id != $skip)' <<<"$page"
    else
      jq -c '.items[]' <<<"$page"
    fi
    next=$(jq -c '.next // empty' <<<"$page")
    [ -z "$next" ] && break
    skip=$(jq -r '.before_id' <<<"$next")
    query="&before=$(jq -rj '.before' <<<"$next" | jq -sRr @uri)&before_id=$skip"
  done
}

api_post() {
  api_request "${3:-$CONSOLE_JAR}" POST "$1" "$2"
}

api_put() {
  api_request "${3:-$CONSOLE_JAR}" PUT "$1" "$2"
}

api_delete() {
  api_request "${2:-$CONSOLE_JAR}" DELETE "$1" >/dev/null 2>&1 || true
}

api_status() {
  local jar=$1 method=$2 path=$3 body=${4:-} file=${5:-/dev/null}
  local args=(-sS -o "$file" -w '%{http_code}' -b "$jar" "${CONSOLE_MARKER[@]}" -X "$method" "$CONSOLE_API$path")
  if [ -n "$body" ]; then
    args+=(-d "$body")
  fi
  curl "${args[@]}"
}

api_delete_status() {
  api_status "${3:-$CONSOLE_JAR}" DELETE "$1" "" "$2"
}

LAB_APPROVER_USER=lab-approver
LAB_APPROVER_PASSWORD=LabApproverPass123456
LAB_APPROVER_JAR="$LAB_RUNTIME/approver-cookies.txt"

# A project policy change is a proposal, and the author cannot decide it. The lab keeps a second
# administrator account whose only job is to decide those proposals.
lab_approver() {
  local jar=$LAB_APPROVER_JAR
  if [ -s "$jar" ] && curl -fsS -b "$jar" "$CONSOLE_API/projects" >/dev/null 2>&1; then
    printf '%s' "$jar"
    return 0
  fi
  local created initial user_id
  if created=$(api_post /users "$(jq -nc --arg user "$LAB_APPROVER_USER" '{username:$user,administrator:true}')" 2>/dev/null); then
    initial=$(jq -r .initial_password <<<"$created")
  else
    user_id=$(api_get /users | jq -r --arg user "$LAB_APPROVER_USER" '.[] | select(.username == $user) | .id' | head -1)
    if [ -z "$user_id" ]; then
      echo "the lab approver account is unavailable" >&2
      return 1
    fi
    initial=$(api_post "/users/$user_id/password" '{}' | jq -r .initial_password)
  fi
  ( export CONSOLE_JAR="$jar"; console_login "$LAB_APPROVER_USER" "$initial" )
  api_put /session/password \
    "$(jq -nc --arg current "$initial" --arg next "$LAB_APPROVER_PASSWORD" '{current:$current,next:$next}')" "$jar" >/dev/null
  printf '%s' "$jar"
}

approve_policy_changes() {
  local project=$1 jar=${2:-} id
  if [ -z "$jar" ]; then
    jar=$(lab_approver) || return 1
  fi
  while IFS= read -r id; do
    [ -z "$id" ] && continue
    api_status "$jar" POST "/projects/$project/approvals/$id/grant" '{}' >/dev/null
  done < <(api_get "/projects/$project/approvals" "$jar" | jq -r '.[] | select(.kind == "policy.change") | .id')
}

policy_save() {
  local project=$1 body=$2
  api_post "/projects/$project/policies" "$body" >/dev/null
  approve_policy_changes "$project"
}

policy_rollback() {
  local project=$1 version=${2:-1}
  api_post "/projects/$project/policies/$version/rollback" '{}' >/dev/null
  approve_policy_changes "$project"
}

lab_status=0
lab_passed=0
lab_failed=0
lab_skipped=0

pass() {
  printf 'PASS %s\n' "$1"
  lab_passed=$((lab_passed + 1))
  record_result passed "$1" "${2:-}"
}

fail() {
  printf 'FAIL %s\n' "$1"
  lab_failed=$((lab_failed + 1))
  lab_status=1
  record_result failed "$1" "${2:-}"
}

skip() {
  printf 'SKIP %s%s\n' "$1" "${2:+: $2}"
  lab_skipped=$((lab_skipped + 1))
  record_result skipped "$1" "${2:-}"
}

check() {
  if [ "$2" = "$3" ]; then
    pass "$1"
  else
    fail "$1: got $2, want $3"
  fi
}

summary() {
  printf '\n%d passed, %d failed' "$lab_passed" "$lab_failed"
  if [ "$lab_skipped" -gt 0 ]; then
    printf ', %d skipped' "$lab_skipped"
  fi
  printf '\n'
  return "$lab_status"
}

cleanup_hooks=()

cleanup_run() {
  local hook
  for hook in "${cleanup_hooks[@]}"; do
    "$hook" || true
  done
}

cleanup_register() {
  cleanup_hooks+=("$1")
  trap cleanup_run EXIT
}
