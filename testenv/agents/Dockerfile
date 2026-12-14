FROM node:24-bookworm-slim

ARG NPM_REGISTRY=https://registry.npmjs.org
ARG CLAUDE_CODE_VERSION=2.1.346
ARG CODEX_VERSION=0.177.4
ARG PI_VERSION=1.10.0
ARG AGY_VERSION=1.5.30
ARG AGY_MANIFEST_BASE=https://antigravity-cli-auto-updater-974169037036.us-central1.run.app

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl fd-find git jq procps ripgrep \
    && rm -rf /var/lib/apt/lists/*

RUN npm config set registry "$NPM_REGISTRY" \
    && npm install --global --no-fund --no-audit --dangerously-allow-all-scripts \
    @anthropic-ai/claude-code@${CLAUDE_CODE_VERSION} \
    @openai/codex@${CODEX_VERSION} \
    @earendil-works/pi-coding-agent@${PI_VERSION}

# The Antigravity CLI ships as a native binary whose manifest advertises only the latest build, so
# the version is pinned by rejecting any manifest that no longer matches AGY_VERSION.
RUN set -eux; \
    case "$(uname -m)" in \
      x86_64) platform=linux_amd64 ;; \
      aarch64) platform=linux_arm64 ;; \
      *) echo "unsupported architecture $(uname -m)" >&2; exit 1 ;; \
    esac; \
    manifest=$(curl -fsSL "${AGY_MANIFEST_BASE}/manifests/${platform}.json"); \
    test "$(printf '%s' "$manifest" | jq -r .version)" = "${AGY_VERSION}"; \
    curl -fsSL -o /tmp/agy.tar.gz "$(printf '%s' "$manifest" | jq -r .url)"; \
    printf '%s  /tmp/agy.tar.gz\n' "$(printf '%s' "$manifest" | jq -er .sha512)" | sha512sum -c -; \
    tar -xzf /tmp/agy.tar.gz -C /tmp antigravity; \
    install -m 0755 /tmp/antigravity /usr/local/bin/agy; \
    rm -rf /tmp/agy.tar.gz /tmp/antigravity

COPY config/fd.sh /usr/local/bin/fd
COPY config/codex.toml /home/node/.codex/config.toml
RUN chmod +x /usr/local/bin/fd \
    && mkdir -p /home/node/.pi/agent /home/node/.cache /home/node/.config /home/node/.local \
    && printf '#!/bin/sh\nprintf "claude "\nclaude --version\nprintf "codex "\ncodex --version\nprintf "agy "\nagy --version\nprintf "pi "\npi --version\nnpm ls -g --depth=0\n' > /usr/local/bin/agent-versions \
    && chmod +x /usr/local/bin/agent-versions \
    && chmod -R 0777 /home/node

WORKDIR /workspace
