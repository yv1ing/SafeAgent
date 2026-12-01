#!/usr/bin/env bash
set -euo pipefail

# shellcheck source=../lib/lab.sh
. "$(dirname "$0")/../lib/lab.sh"
require_lab
umask 077
cd "$LAB"
if ! docker image inspect safeagent-testenv-agents >/dev/null 2>&1; then
  lab_compose --profile agents build claude
fi

rm -f "$LAB_RUNTIME/gateway.pid"
agents_config="$LAB_RUNTIME/config-agents.toml"
cp "$LAB_RUNTIME/config.toml" "$agents_config"
printf '\nlab_auto_approve_tools = true\n' >> "$agents_config"

cleanup_agent_containers() {
  local ids
  ids=$(docker ps -aq --filter label=com.docker.compose.project=safeagent-testenv --filter label=com.docker.compose.oneoff=True 2>/dev/null || true)
  if [ -n "$ids" ]; then
    # shellcheck disable=SC2086
    docker rm -f $ids >/dev/null 2>&1 || true
  fi
}

restore() {
  cleanup_agent_containers
  if [ -f "$LAB_RUNTIME/config.toml" ]; then
    SAFEAGENT_LAB_CONFIG="$LAB_RUNTIME/config.toml" SKIP_WEB=1 "$LAB/scripts/restart-gateway.sh" >/dev/null 2>&1 || true
  fi
  rm -f "$agents_config"
}
trap restore EXIT

SAFEAGENT_LAB_CONFIG="$agents_config" SKIP_WEB=1 "$LAB/scripts/restart-gateway.sh" >/dev/null
export SAFEAGENT_AGENT_APPROVAL_MODE=lab_auto_approve
node "$LAB/agents/runner/index.mjs"
