<h1 align="center">SafeAgent</h1>

<p align="center"><strong>Make every agent task auditable, controllable, and verifiable</strong></p>

<p align="center"><a href="README_zh.md">中文</a> · English</p>

SafeAgent is a self-hosted security gateway for controlling agent behavior, positioned between agent clients and model providers. One intermediate data model converts among Chat Completions, Responses, Anthropic Messages and Gemini in both directions and in streaming mode, and applies the project’s redaction rules before forwarding requests. Rule-based policy reviews messages, tool calls and delegations online and can intervene before a risky action runs. The gateway models work by task: it reconstructs model requests, tool calls, delegations and other events into a traceable, replayable ledger, then uses a rule engine and an optional decision model to judge whether long-running, long-chain behavior carries a security risk.

<p align="center"><img src="docs/human/assets/console-session.png" alt="Codex session timeline and tool call details" width="860"></p>

---

## Design background

Agent systems commonly run into three problems in production:

- **Model interfaces** differ in field names and tool call formats. Maintaining an adapter for each provider adds work for application teams.
- Prompts and tool results can contain customer records, internal identifiers or credentials. Forwarding them unchanged may **expose sensitive data** to a provider.
- **Tracing agent behavior** gets harder across sessions. Each action may be permitted even when the combined effect exceeds the agent’s authority.

## Core capabilities

SafeAgent uses one intermediate model to perform protocol conversion, redaction, security checks and task analysis in a single request flow.

1. At the gateway ingress and egress it encodes and decodes Chat Completions, Responses, Anthropic Messages and Gemini, so any two formats can be paired for bidirectional streaming conversion.
2. The gateway replaces sensitive values matched by project rules with descriptive placeholders. When a placeholder appears in the response, the gateway restores the value using the mapping for that call.
3. The gateway captures model requests, tool calls, execution results, delegations and other behavior events into a traceable, replayable ledger, then assesses complex combined actions with a rule engine and an optional decision model.

## Behavior modeling

SafeAgent models work as tasks and requires no client changes: each agent execution owns one hash-linked event chain whose checkpoints are signed, covering model requests, tool calls, execution results, context assembly, delegation and tool-result attribution, and each task owns one signed authority chain for approvals, capability grants and delegations. The task aggregates those chains, so a resumed task, a parallel subagent and an unobserved tool call remain distinguishable. Each model or tool call forms an action interval in an instance, and the content origins, data flows, authorization relations and delegation edges among events constitute the object of security analysis.

Within the same project and agent key, reviewers can trace tool inputs and authorization across sessions. The console shows related calls when a tool argument matches a distinctive value in an earlier tool result. A match alone cannot merge tasks or transfer authorization.

Each event records what happened and the semantics a security judgment needs. Content is marked with the trust level and confidentiality of its source, and actions are marked with the objects they may affect. The gateway computes content origins, the permission scope of actions, outstanding obligations, and capture coverage along the event chain, and checks for security risks such as whether untrusted content enters an action that changes external state without approval, whether private content flows to a public destination, and whether task delegation expands the scope of authority.

Online gates take events and their relations as input and make a decision on each model request, pending tool call, and response about to leave the gateway. The findings, decisions, and evidence produced by the checks all point to specific events and their input content references, so a risk judgment can be traced back to a specific state transfer.

## How it works

```mermaid
flowchart TB
    Client["Agent client"] -->|"Model request"| Auth["Authentication and request classification"]
    Auth --> Redact["Sensitive information replacement"]
    Redact --> Ingress["Ingress check<br/>rules and detection"]
    Ingress --> Route["Route selection and protocol conversion"]
    Route -->|"Upstream request"| Provider["Model provider"]

    Provider -->|"Response"| Stream["Response handling<br/>text and tool routing"]
    Stream -->|"Text and reasoning"| Release["Release check<br/>value restoration and content checks"]
    Stream -->|"Complete tool call"| Action["Action check<br/>policy, approval, and decision model"]

    Action -->|"Released tool call"| Tool["Agent-side tool execution"]
    Tool -->|"Tool result"| Ingress
    Release -->|"Response"| Client

    Auth -.-> Ledger[("Task ledger")]
    Redact -.-> Ledger
    Ingress -.-> Ledger
    Route -.-> Ledger
    Stream -.-> Ledger
    Action -.-> Ledger
    Release -.-> Ledger
```

Model requests initiated by agent clients are forwarded through the gateway. After a request reaches the gateway, the gateway verifies the agent key and classifies the request, identifies sensitive information in it, replaces matched content with a unique, semantically meaningful identifier, and then performs the ingress check. The ingress check reviews the request messages, tool definitions and call arguments, and newly attached tool results, decides whether to block or allow the request based on project policy and detection results, and records the check result. After the request passes the ingress check, the gateway resolves the route based on the public model name, converts the request to the protocol used by the target channel, and forwards it to the model provider.

The gateway restores masked values before the release check. When stream review is enabled, it covers the initial text within the review window. The gateway holds each tool call until the arguments are complete and the action check passes. The client executes the tool and reports its result in a subsequent request, which passes through the ingress check.

## Quick start

### Run with Docker

```sh
cp config.example.toml config.toml
```

In `config.toml`, set `listen` to `0.0.0.0:8080` and the host in `database_url` to `postgres`. Follow [Getting started](docs/human/getting-started.md) to configure the database password, encryption key and signing key paths inside the container. Set `secure_cookies = false` only for local HTTP access.

```sh
docker compose -f docker-compose.prod.yml up -d
docker compose -f docker-compose.prod.yml logs safeagent
```

### Build from source

- Go ≥ 1.27.5
- Node.js ≥ 22
- GNU Make
- PostgreSQL 17

```sh
make deps
cp config.example.toml config.toml   # fill in database_url, encryption_key and the signing keys
make build
build/bin/safeagent -config config.toml serve
```

On first start, the system initializes the database and outputs a random initial administrator password in the log. Open <http://127.0.0.1:8080/console/> and complete the administrator setup. Once you have connected a provider, created a route, and issued an agent key in the console, the agent can access models through the gateway address.

## Test evaluation

Acceptance ran on 14 December 2026 using the lab in `testenv/`. The upstream is DeepSeek on three channels (Chat Completions, Responses and Anthropic Messages, all with `deepseek-flash`). Four agent CLIs (Claude Code 2.1.346, Codex 0.177.4, agy CLI 1.5.30 and Pi 1.10.0) cover the four protocol formats.

| Result | Value |
| --- | --- |
| Required suites | 19/19 passed |
| Protocol matrix | 697 checks across 24 units and one call classification check, with 575 passes, 122 optional skips and 0 failures |
| Agent CLIs | 20 routes, 34 tools and 44 scenarios passed; all required checks passed, with 5 optional tools and 4 optional scenarios skipped |
| Performance benchmark | 12 native scenarios × 300 requests and 24 cross-format cells × 60 requests; 5,112 gateway calls, no fallbacks |
| Local performance | All 75 checks across 13 scenarios passed |
| Evidence | All 7,140 tasks verified after closure. Browser tests covered 19 pages and 100 calls |

### Protocol conversion matrix

The matrix combines 4 client formats, 3 channels and 2 streaming modes into 24 units. Each unit runs the same 29 checks covering text, history, tools, redaction, usage, caching, reasoning, long context, streaming boundaries, media, structured output and errors.

| Client format | lab-chat (JSON) | lab-responses (JSON) | lab-messages (JSON) | lab-chat (stream) | lab-responses (stream) | lab-messages (stream) |
| --- | --- | --- | --- | --- | --- | --- |
| openai_chat | 24/29 | 23/29 | 25/29 | 26/29 | 24/29 | 25/29 |
| openai_responses | 24/29 | 24/29 | 26/29 | 26/29 | 25/29 | 26/29 |
| anthropic_messages | 24/29 | 24/29 | 24/29 | 26/29 | 25/29 | 25/29 |
| google_gemini | 21/29 | 20/29 | 21/29 | 23/29 | 21/29 | 22/29 |

All executed cases passed. The 122 skips are capabilities the client or channel does not expose, mainly cache markers, server tools and reasoning replay.

![Protocol coverage and p95 case duration including retries per client, channel and streaming mode](docs/human/assets/protocol-matrix.svg)

### Agent CLIs

The four CLIs exercised every configured route through their native protocols, then ran the deep scenarios each client supports: MCP tools, skills, commands, hooks, structured output, images, parallel tools, reasoning continuity, subagents and a 16-turn long session. All required checks passed. Every long session reached 16 turns and met the peak and cumulative input requirements, and compaction coverage passed on the required clients. Five optional tools and four optional scenarios were skipped.

| Client      | Version | Native format      | Routes | Required tools | Scenarios |
| ----------- | ------- | ------------------ | ------ | -------------- | --------- |
| Claude Code | 2.1.346 | Anthropic Messages | 5/5    | 11             | 14/14     |
| Codex       | 0.177.4 | Responses          | 5/5    | 5              | 9/11      |
| agy CLI     | 1.5.30  | Gemini             | 5/5    | 7              | 11/12     |
| Pi          | 1.10.0  | Chat Completions   | 5/5    | 10             | 10/11     |

The four long sessions produced 165 generations, 160 of which linked to a predecessor. All 96 tool proposals matched client-reported results. A separate cross-session test used six requests to check links, authorization isolation and evidence across three tasks.

![Agent capability coverage per CLI](docs/human/assets/agent-matrix.svg)

### Performance benchmark

The benchmark alternates direct and gateway calls within each block. Every native scenario ran 300 measured requests at concurrency 8, with 2 warmups, a 512-token output cap and blocks of 8; the 12 scenarios cover text JSON, text streaming, long context and tool calls across the three channels. Cross-format sampling ran each client format against each channel format 60 times in both modes.

| Format | Text JSON p95 | Text stream p95 | Long-context p95 | Tool-call p95 | p95 delta | Direct p95 | Concurrency |
| --- | --- | --- | --- | --- | --- | --- | --- |
| chat | 950 ms | 1,120 ms | 1,346 ms | 1,285 ms | +21 to +175 ms | 921–1,325 ms | 8 |
| responses | 1,131 ms | 1,147 ms | 1,285 ms | 1,340 ms | −17 to +187 ms | 1,116–1,153 ms | 8 |
| messages | 1,258 ms | 1,195 ms | 1,309 ms | 1,332 ms | +89 to +259 ms | 999–1,229 ms | 8 |

![Direct versus gateway p95 per benchmark scenario](docs/human/assets/benchmark-latency.svg)

All 3,600 measured requests on each side succeeded. The gateway recorded all 5,112 calls, including warm-ups and cross-format requests; each appears exactly once and completed with usage. All 1,440 measurements across the 24 cross-format combinations returned nonempty text. None of the 36 benchmark groups required a retry or a reduction in concurrency.

### Local performance

The deterministic local upstream passed all 75 checks across 13 scenarios. For non-streaming Chat Completions, gateway throughput rose from 11.22 to 34.40 requests per second as concurrency increased from one to eight.

The table below shows the previous local benchmark for comparison.

| Scenario | c | p95 | p99 | p95 90% CI | Direct p95 | Overhead p95 | req/s |
| --- | --: | --: | --: | --- | --: | --: | --: |
| chat-json | 1 | 107.3 ms | 139.9 ms | 104.4–113.6 ms | 0.8 ms | 106.5 ms | 9.86 |
| chat-json-c8 | 8 | 126.3 ms | 133.3 ms | 124.4–128.5 ms | 0.8 ms | 125.4 ms | 32.03 |
| chat-stream-c8 | 8 | 123.5 ms | 143.7 ms | 122.5–130.1 ms | 1.8 ms | 121.7 ms | 32.70 |
| responses-json-c8 | 8 | 124.5 ms | 176.3 ms | 123.1–135.5 ms | 0.9 ms | 123.6 ms | 32.55 |
| messages-stream-c8 | 8 | 125.1 ms | 126.1 ms | 122.2–125.6 ms | 1.2 ms | 123.9 ms | 32.81 |
| chat-large | 8 | 206.3 ms | 219.3 ms | 203.7–219.3 ms | 4.1 ms | 202.1 ms | 19.83 |
| tool-large | 8 | 302.1 ms | 306.9 ms | 293.4–303.3 ms | 6.7 ms | 295.3 ms | 13.87 |
| stream-large | 8 | 133.8 ms | 138.8 ms | 131.8–138.5 ms | 2.1 ms | 131.8 ms | 30.50 |
| plain | 8 | 128.1 ms | 133.7 ms | 126.3–132.4 ms | 1.0 ms | 127.1 ms | 31.72 |
| redaction | 8 | 127.1 ms | 129.9 ms | 124.6–129.8 ms | 0.9 ms | 126.1 ms | 32.00 |
| policy | 8 | 131.5 ms | 145.4 ms | 128.0–137.9 ms | 1.1 ms | 130.4 ms | 31.12 |
| chat-to-messages | 8 | 175.8 ms | 223.0 ms | 149.1–201.2 ms | − | − | 55.84 |
| chat-idle | 1 | 1,193 ms | − | − | − | − | − |

In that benchmark, concurrency 8 scaled 3.25 times over concurrency 1. The redaction and policy paths stayed within the 30 ms feature budget, and the idle upstream surfaced its error in 1,193 ms. Gateway memory growth was 40.1 MB and goroutine growth was 14 (12 to 26), within the 128 MB and 128 goroutine limits; peak RSS was 89.1 MB.

## Screenshot examples

<table>
  <tr>
    <td align="center"><a href="docs/human/assets/console-monitor.png"><img src="docs/human/assets/console-monitor.png" width="480" alt="Monitor"></a></td>
    <td align="center"><a href="docs/human/assets/console-overview.png"><img src="docs/human/assets/console-overview.png" width="480" alt="Project overview"></a></td>
  </tr>
  <tr>
    <td align="center"><a href="docs/human/assets/console-calls.png"><img src="docs/human/assets/console-calls.png" width="480" alt="Calls"></a></td>
    <td align="center"><a href="docs/human/assets/console-call.png"><img src="docs/human/assets/console-call.png" width="480" alt="Call detail"></a></td>
  </tr>
  <tr>
    <td align="center"><a href="docs/human/assets/console-trajectory.png"><img src="docs/human/assets/console-trajectory.png" width="480" alt="Trajectory detail"></a></td>
    <td align="center"><a href="docs/human/assets/console-redaction.png"><img src="docs/human/assets/console-redaction.png" width="480" alt="Redaction rules"></a></td>
  </tr>
</table>

## Documentation links

| Document | Contents |
| --- | --- |
| [Getting started](docs/human/getting-started.md) | Start the gateway and configure a provider, route, and agent key |
| [Architecture design](docs/human/architecture.md) | Trust boundary, request processing, protocol conversion, model supply, and tasks |
| [Related research](docs/human/landscape.md) | AxonHub, magpie, Sub2API, related papers, and standards |
| [Development guide](docs/agent/README.md) | Code map, core constraints, and engineering workflow |

## Acknowledgments

Thanks to the [Linux.do](https://linux.do/) website and its community for their support in project development and communication.

## License

[Apache License 2.0](LICENSE)
