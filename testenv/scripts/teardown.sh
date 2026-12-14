#!/usr/bin/env bash
set -euo pipefail

# shellcheck source=../lib/lab.sh
. "$(dirname "$0")/../lib/lab.sh"
lab_env

stop_lab_process "$LAB_RUNTIME/gateway.pid"
for pidfile in "$LAB_RUNTIME"/*/fault-server.pid; do
  [ -f "$pidfile" ] && stop_lab_process "$pidfile"
done

down=(down --volumes --remove-orphans)
if [ "${PURGE:-0}" = "1" ]; then
  down+=(--rmi local)
fi
lab_compose --profile agents --profile browser "${down[@]}"

rm -rf "$LAB_RUNTIME"
printf 'acceptance lab stopped; generated runtime files removed; evidence in %s is preserved\n' "$LAB_EVIDENCE"
