# Getting started

[中文](getting-started_zh.md) · English

This guide takes a checkout through gateway startup, console initialization, and the first agent request.

## Prerequisites

Running with Docker needs only Docker Engine. Building from source additionally needs Go 1.27.4 or newer, Node.js 22 or newer, GNU Make, and a PostgreSQL 17 instance with the database created in advance.

## Configuration

Copy the example configuration:

```sh
cp config.example.toml config.toml
```

Generate the instance key with `openssl rand -base64 32` and set it here, then follow either the Docker or the source section below for the remaining values.

> `instance_key` must be a standard base64 encoding of 32 bytes. It signs task event chains and encrypts channel credentials. If it is lost, saved credentials and existing task chains cannot be recovered, so keep a separate backup.

Set `secure_cookies` to `false` only when the console is accessed over plain HTTP; other environments should use HTTPS and keep the default `true`.

## Run with Docker

Running with Docker starts PostgreSQL and the gateway together.

Set these values in `config.toml`:

```toml
listen = "0.0.0.0:8080"
database_url = "postgres://safeagent:change-me@postgres:5432/safeagent?sslmode=disable"
secure_cookies = false
```

The compose file publishes port 8080 on all interfaces; change the database password in `docker-compose.prod.yml` and `database_url` before starting the stack.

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

Sign in, change the password as prompted, and create a project. A new project enables the common redaction detectors and starts with an empty policy.

Providers, channels, and models are global configuration. Routes, keys, policy, and redaction rules belong to a project.

## Connect a provider

On the Providers page, select a preset provider or add a custom one with its base address and API key, then run model discovery and import the returned models. The wizard creates the provider, channel, credentials, and models; credentials are encrypted and only the last few characters are shown afterwards.

If the endpoint is on a private network, allow private-network access on the channel.

## Create a route

Create a route on the project's Model routes page. The route name is the value agents send in the `model` field. Each target selects one channel and one model and has a priority and weight. A lower priority value is tried first; within one priority, a target that supports the client's protocol is preferred, and the remaining targets are chosen by weight.

All targets in a route must use the same model type, and the route prefers a target that supports the client protocol.

## Issue a key and point an agent at the gateway

Issue a key on the project's Agent keys page. The full key is displayed once.

<!-- prettier-ignore -->
| Agent protocol     | Base URL                   | Key location                        |
| ------------------ | -------------------------- | ----------------------------------- |
| Chat Completions   | `http://127.0.0.1:8080/v1` | `Authorization: Bearer <key>`       |
| Responses          | `http://127.0.0.1:8080/v1` | `Authorization: Bearer <key>`       |
| Anthropic Messages | `http://127.0.0.1:8080`    | `x-api-key: <key>`                  |
| Gemini             | `http://127.0.0.1:8080`    | `x-goog-api-key: <key>`, or `?key=` |

Most clients support a custom base URL, so Claude Code, Codex, Gemini CLI, and a plain HTTP client can use the same endpoint. No client change is required: the gateway derives tasks and agent instances from request content and optional native identifiers that the client already sends.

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
- [Test evaluation](../../README.md): coverage and metrics from the latest complete run.
