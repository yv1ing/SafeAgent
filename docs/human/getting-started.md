# Getting started

[中文](getting-started_zh.md) · English

This guide starts from a checkout and walks through gateway startup, console initialization and the first agent request.

## Prerequisites

Running with Docker needs only Docker Engine. Building from source additionally needs Go 1.27.5 or newer, Node.js 22 or newer, GNU Make, and a PostgreSQL 17 instance with the database created in advance.

## Configuration

Copy the example configuration:

```sh
cp config.example.toml config.toml
```

Generate the encryption key with `openssl rand -base64 32` and set it as `encryption_key`. Generate the signing pair with `openssl genpkey -algorithm ED25519 -out signing.pem` and `openssl pkey -in signing.pem -pubout -out signing.pub`; point `signing_key_file` and `signing_public_file` at those files, and set `signing_key_id` to the identifier written into checkpoints. Follow either the Docker or the source section below for the remaining values.

> `encryption_key` must be a standard base64 encoding of 32 bytes. It encrypts stored credentials and content. The Ed25519 private key signs checkpoints and evidence bundles; it must not be group or world readable. Back up both: a lost encryption key makes stored content unreadable, and a lost signing key prevents new attestations under that identity, while an existing bundle still verifies against the public key it carries.

Set `secure_cookies` to `false` only when the console is accessed over plain HTTP; other environments should use HTTPS and keep the default `true`.

## Run with Docker

Running with Docker starts PostgreSQL and the gateway together.

Set these values in `config.toml`:

```toml
listen = "0.0.0.0:8080"
database_url = "postgres://safeagent:change-me@postgres:5432/safeagent?sslmode=disable"
secure_cookies = false
```

The compose file publishes port 8080 on all interfaces; change the database password in `docker-compose.prod.yml` and `database_url` before starting the stack. Mount the signing files into the container at the configured paths and make them readable by the container user, while the private key stays owner-only.

Start the stack:

```sh
docker compose -f docker-compose.prod.yml up -d
```

Stop the stack with `docker compose -f docker-compose.prod.yml down`.

## Build from source

Install dependencies:

```sh
make deps
```

When running locally, keep the example's loopback `listen` and `database_url`, and set `secure_cookies = false` for plain HTTP.

Build and start the gateway:

```sh
make build
build/bin/safeagent -config config.toml serve
```

## Initialize the console

On the first start against an empty database, the service initializes the schema and prints the administrator account and password once. With Docker, run `docker compose -f docker-compose.prod.yml logs safeagent` to see it. The console is at <http://127.0.0.1:8080/console/>.

Sign in, change the password as prompted, and create a project. A new project enables all built-in redaction detectors and starts with an empty policy.

Providers, channels, and models are global configuration. Routes, keys, policy, and redaction rules belong to a project.

## Connect a provider

On the Providers page, select a preset provider or add a custom one with its base address and API key, then run model discovery and import the returned models. The wizard creates the provider, channel, credentials, and models; credentials are encrypted and only the last few characters are shown afterwards.

If the endpoint is on a private network, allow private-network access on the channel.

## Create a route

Create a route on the project's Model routes page. The route name is the value agents send in the `model` field. Each target selects one channel and one model and has a priority and weight. A lower priority value is tried first; within one priority, a target that supports the client's protocol is preferred, and the remaining targets are chosen by weight.

All targets in a route must use the same model type, and the route prefers a target that supports the client protocol.

## Issue a key and point an agent at the gateway

Issue a key on the project's Agent keys page. The full key is displayed once.

| Agent protocol     | Base URL                   | Key location                        |
| ------------------ | -------------------------- | ----------------------------------- |
| Chat Completions   | `http://127.0.0.1:8080/v1` | `Authorization: Bearer <key>`       |
| Responses          | `http://127.0.0.1:8080/v1` | `Authorization: Bearer <key>`       |
| Anthropic Messages | `http://127.0.0.1:8080`    | `x-api-key: <key>`                  |
| Gemini             | `http://127.0.0.1:8080`    | `x-goog-api-key: <key>`, or `?key=` |

Most clients support a custom base URL, so Claude Code, Codex, the agy CLI, and a plain HTTP client can use the same endpoint. No client change is required: the gateway derives tasks and agent instances from request content and optional native identifiers that the client already sends.

## Send the first request

```sh
curl http://127.0.0.1:8080/v1/chat/completions \
  -H "Authorization: Bearer <agent-key>" \
  -H "Content-Type: application/json" \
  -d '{"model":"public-model","messages":[{"role":"user","content":"hello"}]}'
```

The request appears on the project's Calls and Tasks pages; the task detail shows coverage, findings, and the event timeline. Sending a prompt containing an e-mail address verifies redaction: the upstream sees a placeholder, the client sees the original value, and the task records one redacted value.

## Next steps

- [Architecture design](architecture.md): request processing, protocol conversion, tasks, and evidence.
- [Related research](landscape.md): related systems, papers, and standards.
- [Test evaluation](../../README.md): acceptance results and metrics.
