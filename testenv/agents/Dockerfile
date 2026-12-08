FROM node:24-bookworm-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl fd-find git jq procps ripgrep \
    && rm -rf /var/lib/apt/lists/*

ARG NPM_REGISTRY=https://registry.npmjs.org
ARG CLAUDE_CODE_VERSION=2.1.337
ARG CODEX_VERSION=0.174.0
ARG GEMINI_CLI_VERSION=0.72.1
ARG PI_VERSION=1.8.0

RUN npm config set registry "$NPM_REGISTRY" \
    && npm install --global --no-fund --no-audit --dangerously-allow-all-scripts \
    @anthropic-ai/claude-code@${CLAUDE_CODE_VERSION} \
    @openai/codex@${CODEX_VERSION} \
    @google/gemini-cli@${GEMINI_CLI_VERSION} \
    @earendil-works/pi-coding-agent@${PI_VERSION}

COPY config/fd.sh /usr/local/bin/fd
COPY config/codex.toml /home/node/.codex/config.toml
COPY config/gemini-settings.json /home/node/.gemini/settings.json
RUN chmod +x /usr/local/bin/fd \
    && mkdir -p /home/node/.pi/agent /home/node/.cache /home/node/.config /home/node/.local \
    && printf '#!/bin/sh\nprintf "claude "\nclaude --version\nprintf "codex "\ncodex --version\nprintf "gemini "\ngemini --version\nprintf "pi "\npi --version\nnpm ls -g --depth=0\n' > /usr/local/bin/agent-versions \
    && chmod +x /usr/local/bin/agent-versions \
    && chmod -R 0777 /home/node

WORKDIR /workspace
