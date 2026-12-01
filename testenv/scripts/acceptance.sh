#!/usr/bin/env bash
set -euo pipefail

# shellcheck source=../lib/lab.sh
. "$(dirname "$0")/../lib/lab.sh"
lab_env
rm -rf "$LAB_EVIDENCE"
mkdir -p "$LAB_EVIDENCE"
log="$LAB_EVIDENCE/acceptance.log"
: > "$log"
rm -rf "$LAB_EVIDENCE/results"
mkdir -p "$LAB_EVIDENCE/results"
: > "$LAB_EVIDENCE/results/suites.jsonl"
cd "$LAB_ROOT"

export LAB_RESULT_DIR="$LAB_EVIDENCE/results"
export LAB_BENCH_STRICT=1
export LAB_PERF_STRICT=1
suites_status=0

finish() {
  local report_status=0
  node "$LAB/report/main.mjs" || report_status=$?
  if [ "$suites_status" != "0" ] || [ "$report_status" != "0" ]; then
    printf '\nthe lab was kept for inspection; log: %s\n' "$log" >&2
    printf 'report: %s\n' "$LAB_EVIDENCE/report.md" >&2
    exit 1
  fi
  printf '\nacceptance passed; report: %s\n' "$LAB_EVIDENCE/report.md" | tee -a "$log"
  if [ "${KEEP_LAB:-0}" = "1" ]; then
    printf 'KEEP_LAB=1: leaving the lab running\n'
  else
    make lab-down
  fi
}
trap finish EXIT

if [ ! -f "$LAB_RUNTIME/env" ]; then
  if ! make lab-setup; then
    suites_status=1
    exit 1
  fi
fi
if ! curl -fsS -m 3 "${SAFEAGENT_BASE_URL:-http://127.0.0.1:8080}/health" >/dev/null 2>&1; then
  if ! SKIP_WEB=1 "$LAB/scripts/restart-gateway.sh"; then
    suites_status=1
    exit 1
  fi
fi

run() {
  local name=$1
  shift
  local started duration status
  started=$(date +%s%3N)
  printf '\n=== %s\n' "$name" | tee -a "$log"
  if LAB_SUITE="$name" "$@" 2>&1 | tee -a "$log"; then
    status=passed
    printf 'PASS %s\n' "$name" | tee -a "$log"
  else
    status=failed
    suites_status=1
    printf 'FAIL %s\n' "$name" | tee -a "$log"
  fi
  duration=$(( $(date +%s%3N) - started ))
  jq -nc --arg suite "$name" --arg status "$status" --argjson duration "$duration" \
    '{suite:$suite,status:$status,duration_ms:$duration}' >> "$LAB_EVIDENCE/results/suites.jsonl"
  if [ "$status" = "failed" ]; then
    return 1
  fi
}

run verify make verify || exit 1
run fixtures node "$LAB/agents/fixtures/selfcheck.mjs" || exit 1
run preflight node "$LAB/agents/preflight.mjs" || exit 1
run integration make lab-integration || exit 1
run control-plane make lab-control-plane || exit 1
run observability make lab-observability || exit 1
run protocol make lab-protocol || exit 1
run auxiliary make lab-auxiliary || exit 1
run agents make lab-agents || exit 1
run policy make lab-policy || exit 1
run redaction make lab-redaction || exit 1
run approval make lab-approval || exit 1
run decision make lab-decision || exit 1
run threat make lab-threat || exit 1
run security make lab-security || exit 1
run faults make lab-faults || exit 1
run trajectory make lab-trajectory || exit 1
run browser make lab-browser || exit 1
run performance make lab-performance || exit 1
run benchmark make lab-benchmark || exit 1
run audit make lab-audit || exit 1
