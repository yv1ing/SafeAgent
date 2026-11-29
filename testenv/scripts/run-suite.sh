#!/usr/bin/env bash
# Runs one Node or browser acceptance suite with the lab environment loaded.
set -euo pipefail

# shellcheck source=../lib/lab.sh
. "$(dirname "$0")/../lib/lab.sh"
require_lab

case "${1:-}" in
  protocol) exec node "$LAB/protocol/matrix.mjs" ;;
  auxiliary) exec node "$LAB/protocol/auxiliary.mjs" ;;
  trajectory) exec node "$LAB/protocol/trajectory.mjs" ;;
  browser)
    lab_compose build browser
    status=0
    lab_compose run --rm browser || status=$?
    mkdir -p "$LAB_EVIDENCE"
    cp "$LAB_RUNTIME/screenshots/report.json" "$LAB_EVIDENCE/browser.json" 2>/dev/null || true
    exit "$status"
    ;;
  *)
    echo "usage: $0 {protocol|auxiliary|trajectory|browser}" >&2
    exit 2
    ;;
esac
