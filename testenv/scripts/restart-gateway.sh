#!/usr/bin/env bash
set -euo pipefail

# shellcheck source=../lib/lab.sh
. "$(dirname "$0")/../lib/lab.sh"
config=${SAFEAGENT_LAB_CONFIG:-$LAB_RUNTIME/config.toml}
if [ ! -f "$config" ]; then
  echo "the lab configuration is missing; run make lab-setup first" >&2
  exit 1
fi
lab_env
base=${SAFEAGENT_BASE_URL:-http://127.0.0.1:8080}

if [ "${SKIP_WEB:-0}" != "1" ]; then
  ( cd "$LAB_ROOT" && npm --prefix web run build )
fi
( cd "$LAB_ROOT" && CGO_ENABLED=0 go build -trimpath -tags embedded -o build/bin/safeagent ./cmd/safeagent )

port=$(sed -n 's/^listen = ".*:\([0-9][0-9]*\)"/\1/p' "$config" 2>/dev/null | head -1)
if [ -f "$LAB_RUNTIME/gateway.pid" ] || [ -n "$(lab_gateway_pids)" ]; then
  stop_lab_gateway
  free_lab_port "${port:-8080}"
fi

cd "$LAB_ROOT"
start_gateway() {
  # The configuration path is absolute, so the process can start from the repository root; a failed
  # start leaves its reason in gateway.log next to the configuration it tried to load.
  setsid ./build/bin/safeagent -config "$config" serve >> "$LAB_RUNTIME/gateway.log" 2>&1 < /dev/null &
  local gateway_pid=$!
  disown "$gateway_pid" 2>/dev/null || true
  echo "$gateway_pid" > "$LAB_RUNTIME/gateway.pid"
  for _ in $(seq 1 50); do
    if ! kill -0 "$gateway_pid" 2>/dev/null; then
      return 1
    fi
    if curl -fsS -m 2 "$base/health" >/dev/null 2>&1; then
      return 0
    fi
    sleep 0.2
  done
  return 1
}

for _ in 1 2 3; do
  if start_gateway; then
    exit 0
  fi
  stop_lab_gateway
  sleep 2
done
echo "the gateway did not become healthy" >&2
tail -20 "$LAB_RUNTIME/gateway.log" >&2
exit 1
