#!/usr/bin/env bash
set -euo pipefail

# shellcheck source=../lib/lab.sh
. "$(dirname "$0")/../lib/lab.sh"
require_lab
# shellcheck source=../lib/console.sh
. "$LAB/lib/console.sh"
umask 077
mkdir -p "$LAB_RUNTIME/audit" "$LAB_EVIDENCE"

binary="$LAB_ROOT/build/bin/safeagent"
if [ ! -x "$binary" ]; then
  ( cd "$LAB_ROOT" && make build )
fi

report="$LAB_RUNTIME/audit/report.json"
status=0
"$binary" -config "$LAB_RUNTIME/config.toml" verify-trajectory -json > "$report" 2>"$LAB_RUNTIME/audit/error.log" || status=$?

total=$(jq 'length' "$report")
verified=$(jq '[.[] | select(.Report.status == "verified")] | length' "$report")
in_progress=$(jq '[.[] | select(.Report.status == "in_progress")] | length' "$report")
failed=$(jq '[.[] | select(.Report.status != "verified" and .Report.status != "in_progress")] | length' "$report")

jq --arg generated_at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" '
  . as $trajectories |
  {generated_at:$generated_at,
   total:($trajectories | length),
   verified:([$trajectories[] | select(.Report.status == "verified")] | length),
   in_progress:([$trajectories[] | select(.Report.status == "in_progress")] | length),
   failed:([$trajectories[] | select(.Report.status != "verified" and .Report.status != "in_progress")] | length),
   failures:([$trajectories[] | select(.Report.status != "verified" and .Report.status != "in_progress") | {trajectory_id:.TrajectoryID, status:.Report.status, error:.Report.error}]),
   trajectories:$trajectories}
' "$report" > "$LAB_EVIDENCE/audit.json"

if [ "$status" != "0" ] || [ "$failed" != "0" ]; then
  fail "trajectory chain audit: $failed of $total trajectories failed"
  jq -r '.[] | select(.Report.status != "verified" and .Report.status != "in_progress") | "  \(.TrajectoryID) \(.Report.status) \(.Report.error)"' "$report" >&2
else
  pass "trajectory chain audit: $verified verified, $in_progress in progress"
fi

summary
