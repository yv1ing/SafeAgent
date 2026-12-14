#!/usr/bin/env bash
# Paths and environment shared by the acceptance lab. Source this file first.

LAB_LIB_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
LAB=$(cd "$LAB_LIB_DIR/.." && pwd)
LAB_ROOT=$(cd "$LAB/.." && pwd)
LAB_RUNTIME="$LAB/runtime"
LAB_EVIDENCE="$LAB_ROOT/build/lab"
LAB_COMPOSE=(docker compose -f "$LAB/docker-compose.yml")
LAB_FORMATS=(chat responses messages gemini)
export SAFEAGENT_LAB_FORMATS="${LAB_FORMATS[*]}"

lab_env() {
  local root=${1:-$LAB}
  if [ -f "$root/.env" ]; then
    # shellcheck disable=SC1091
    set -a; . "$root/.env"; set +a
  fi
  if [ -f "$root/runtime/env" ]; then
    # shellcheck disable=SC1091
    set -a; . "$root/runtime/env"; set +a
  fi
}

upstream() {
  local format=$1 suffix=$2
  local upper=${format^^}
  local specific="SAFEAGENT_UPSTREAM_${upper}_${suffix}"
  local value=${!specific:-}
  if [ -z "$value" ]; then
    case "$suffix" in
      KEY|MODEL|PROVIDER)
        local shared="SAFEAGENT_UPSTREAM_${suffix}"
        value=${!shared:-}
        ;;
    esac
  fi
  printf '%s' "$value"
}

load_routes() {
  local format upper variable
  route=()
  for format in ${SAFEAGENT_AVAILABLE_FORMATS:-}; do
    upper=${format^^}
    variable="SAFEAGENT_${upper}_ROUTE"
    route[$format]=${!variable:-}
  done
}

require_lab() {
  lab_env
  if [ ! -f "$LAB_RUNTIME/env" ]; then
    echo "the lab is not set up; run make lab-setup first" >&2
    exit 1
  fi
}

lab_compose() {
  "${LAB_COMPOSE[@]}" "$@"
}

stop_lab_process() {
  local pid_file=$1 pid executable
  [ -f "$pid_file" ] || return 0
  pid=$(cat "$pid_file")
  if ! [[ "$pid" =~ ^[1-9][0-9]+$ ]]; then
    echo "invalid lab pid file: $pid_file" >&2
    return 1
  fi
  if [ -e "/proc/$pid/exe" ]; then
    executable=$(readlink "/proc/$pid/exe")
    executable=${executable%" (deleted)"}
    if [ "$pid_file" = "$LAB_RUNTIME/gateway.pid" ]; then
      if [ "$executable" != "$LAB_ROOT/build/bin/safeagent" ] || ! grep -zFq "$LAB_RUNTIME/" "/proc/$pid/cmdline"; then
        echo "pid $pid does not belong to this lab gateway" >&2
        return 1
      fi
    elif [[ "$executable" != "${pid_file%/*}/fault-server" && "$executable" != "${pid_file%/*}/"*/fault-server ]]; then
      echo "pid $pid does not belong to this lab fault server" >&2
      return 1
    fi
    kill -TERM "$pid"
    for _ in $(seq 1 124); do
      [ -e "/proc/$pid/exe" ] || break
      sleep 0.25
    done
    if [ -e "/proc/$pid/exe" ]; then
      echo "lab process $pid did not stop" >&2
      return 1
    fi
  fi
  rm -f "$pid_file"
}
