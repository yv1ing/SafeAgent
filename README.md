<h1 align="center">SafeAgent</h1>

<p align="center"><strong>Make every agent behavior task auditable, controllable, and verifiable</strong></p>

<p align="center"><a href="README_zh.md">中文</a> · English</p>

SafeAgent is a self-hosted security gateway for controlling agent behavior, positioned between agent clients and model providers. Built on a unified intermediate data model, it provides bidirectional streaming conversion among the four common formats — Chat Completions, Responses, Anthropic Messages and Gemini — and seamlessly redacts sensitive data as it passes through, keeping that data inside the gateway boundary instead of exposing it to the provider. For message requests, tool calls, task delegation and similar scenarios, the gateway reviews traffic online against rule-based policy and intervenes promptly in risky actions. It takes a task as the unit of modeling, reconstructs model requests, tool calls, task delegation and other events into a traceable, replayable task ledger, and uses a rule engine and an optional decision model to determine whether long-running, long-chain agent behavior carries a security risk.

<p align="center"><img src="docs/human/assets/console-trajectory.png" alt="Trajectory detail with the event timeline, findings and capture coverage" width="860"></p>

---

## Design background

Agent application systems commonly face the following three problems when they enter production:

- **Model interface differences**: Model providers' API formats differ widely in field definitions, tool calling and other areas. Every new model service a product integrates requires another set of adapters, so system maintenance overhead keeps growing.
- **Sensitive information exposure**: User prompts, tool-call results and other content may contain sensitive information such as customer records, internal identifiers or system credentials. Without a data boundary, that information leaks to model providers and data security cannot be guaranteed.
- **Behavior that is difficult to trace**: In long-running, long-chain tasks, individual agent actions are often legitimate, but it is hard to tell whether the substantive consequences of combined actions, or of actions accumulated across sessions, remain legitimate. The boundary of agent behavior is blurred.

## Core capabilities

SafeAgent includes a unified intermediate data model and completes protocol conversion, data redaction, security checks, and task analysis within the same request processing flow.

1. The unified intermediate data model encodes and decodes Chat Completions, Responses, Anthropic Messages, and Gemini at the gateway ingress and egress, so the four formats can be paired in any combination for bidirectional streaming conversion.
2. When a client request reaches the gateway, detectors apply rules to the original messages and identify sensitive data items. Matched content is replaced with a unique, semantically meaningful identifier, so the model can understand the content while sensitive information is not exposed. When the response returns, the original content is restored from the mapping table. The redaction process is completely transparent to the client.
3. The gateway includes a fine-grained event capture mechanism that accurately identifies agent behavior events such as model requests, tool calls, execution results, and task delegation, and builds a traceable, replayable task ledger. It supports risk assessment of complex combined actions through a rule engine and an optional decision model.

## Behavior modeling

SafeAgent uses a task as the unit of modeling. It derives the task graph from traffic without client changes: each agent execution owns one signed event chain covering model requests, tool calls, execution results, context assembly, delegation, approvals and tool-result attribution. The task aggregates those chains, so a resumed task, a parallel subagent and an unobserved tool call remain distinguishable. Each model or tool call forms an action interval in an instance, and the content origins, data flows, authorization relations and delegation edges among events constitute the object of security analysis.

Each event records the behavior itself and also carries the semantics used for security judgments. Content is marked with the trust level and confidentiality of its source, and actions are marked with the objects they may affect. The gateway computes content origins, the permission scope of actions, outstanding obligations, and capture coverage along the event chain, and checks for security risks such as whether untrusted content enters an action that changes external state without approval, whether private content flows to a public destination, and whether task delegation expands the scope of authority.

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
    Stream -->|"Text and reasoning"| Release["Release check<br/>content check and value restoration"]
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

After the model provider returns a response, the gateway performs the release check on the response's text content, tool calls and other parts, and decides whether to allow or block the response based on detection results and project policy. If the check passes, the gateway restores the original content from the redaction mapping table for that call and then sends the content to the client. A complete tool call is held in the gateway until the action check decides whether to release, block, or refer it for approval. A tool call approved for release is dispatched and executed on the agent side, and its result re-enters the ingress check as new input. Only after the result passes the ingress check does it enter the next round of model calls.

## Quick start

### Run with Docker

- Docker Engine

Copy the example configuration. In `config.toml`, set `listen` to `0.0.0.0:8080`, point `database_url` at `postgres`, generate `instance_key` with `openssl rand -base64 32`, and set `secure_cookies = false` for the plain-HTTP console:

```sh
cp config.example.toml config.toml
docker compose -f docker-compose.prod.yml up -d
```

To view the gateway log:

```sh
docker compose -f docker-compose.prod.yml logs safeagent
```

### Build from source

- Go ≥ 1.27.4
- Node.js ≥ 22
- GNU Make
- PostgreSQL 17

Run the following commands in order:

```sh
make deps
cp config.example.toml config.toml   # fill in database_url and instance_key
make build
build/bin/safeagent -config config.toml serve
```

On first start, the system initializes the database and outputs a random initial administrator password in the log. Open <http://127.0.0.1:8080/console/> and complete the administrator setup. Once you have connected a provider, created a route, and issued an agent key in the console, the agent can access models through the gateway address.

The complete procedure is described in [Getting started](docs/human/getting-started.md).

## Test evaluation

Acceptance ran on a single 8-vCPU Linux host against testenv. The upstream uses DeepSeek with three channels (Chat Completions, Responses and Anthropic Messages, all using `deepseek-flash`). The four Agent CLIs (Claude Code 2.1.337, Codex 0.174.0, Gemini CLI 0.72.1 and Pi 1.8.0) cover the four protocol formats.

| Result | Value |
| --- | --- |
| Required suites | 19/19 passed, and the aggregate report accepted |
| Protocol matrix | 697 checks in 24 units: 576 passed, 121 optional skips, 0 failed |
| Agent CLIs | 20 routes, 38 tools and 44 scenarios passed; all required checks passed, with 6 optional tools and 5 optional scenarios skipped |
| Performance benchmark | 12 native scenarios × 300 requests and 24 cross-format cells × 60 requests; 5,112 gateway calls, all on the primary path |
| Local performance | 13 scenarios; every p95/p99, first-token, throughput, scaling, memory and goroutine budget passed; 3.38× scaling from c1 to c8 |
| Evidence | 6,151 tasks verified, 54 in progress, 0 failed; 19 browser pages, 100 traffic calls, 0 failures |

### Protocol conversion matrix

The matrix combines 4 client formats, 3 channels and 2 streaming modes into 24 units. Each unit runs the same 29 checks covering text, history, tools, redaction, usage, caching, reasoning, long context, streaming boundaries, media, structured output and errors.

| Client format | lab-chat (JSON) | lab-responses (JSON) | lab-messages (JSON) | lab-chat (stream) | lab-responses (stream) | lab-messages (stream) |
| --- | --- | --- | --- | --- | --- | --- |
| openai_chat | 24/29 | 23/29 | 24/29 | 25/29 | 24/29 | 25/29 |
| openai_responses | 24/29 | 24/29 | 26/29 | 25/29 | 26/29 | 27/29 |
| anthropic_messages | 24/29 | 24/29 | 25/29 | 26/29 | 24/29 | 26/29 |
| google_gemini | 22/29 | 20/29 | 21/29 | 22/29 | 21/29 | 23/29 |

All cases passed. The 121 skips are capabilities the client or channel does not expose, mainly cache markers, server tools and reasoning replay.

### Agent CLIs

The four CLIs exercised every configured route through their native protocols and completed deep scenarios covering MCP, skills, commands, hooks, structured output, images, parallel tools, reasoning continuity, subagents and a 16-turn long session. All required checks passed. All four long sessions met the 16-turn threshold and the suite's peak and cumulative input requirements, and the compaction coverage threshold passed.

| Client | Version | Native format | Routes | Tools | Scenarios |
| --- | --- | --- | --- | --- | --- |
| Claude Code | 2.1.337 | Anthropic Messages | 5/5 | 13 passed | 13 passed, 1 skipped |
| Codex | 0.174.0 | Responses | 5/5 | 5 passed, 3 skipped | 9 passed, 2 skipped |
| Gemini CLI | 0.72.1 | Gemini | 5/5 | 10 passed, 3 skipped | 11 passed, 2 skipped |
| Pi | 1.8.0 | Chat Completions | 5/5 | 10 passed | 11 passed |

The optional skips record capabilities the client does not expose; their reasons are stored in the agent evidence.

### Performance benchmark

The benchmark alternates direct and gateway calls within each round. Every native scenario ran 300 measured requests at concurrency 8, with 2 warmups, a 512-token output cap and blocks of 8; the 12 scenarios cover text JSON, text streaming, long context and tool calls across the three channels. Cross-format sampling ran each client format against each channel format 60 times in both modes.

| Format | Text JSON p95 | Text stream p95 | Long-context p95 | Tool-call p95 | p95 delta | Direct p95 | Concurrency |
| --- | --- | --- | --- | --- | --- | --- | --- |
| chat | 1,091 ms | 1,001 ms | 1,151 ms | 1,252 ms | −76 to +171 ms | 921–1,127 ms | 8 |
| responses | 1,079 ms | 1,002 ms | 1,132 ms | 1,199 ms | +64 to +192 ms | 887–1,054 ms | 8 |
| messages | 996 ms | 1,082 ms | 1,121 ms | 1,257 ms | +88 to +223 ms | 859–1,103 ms | 8 |

![Direct versus gateway p95 per benchmark scenario](docs/human/assets/benchmark-latency.svg)

All 24 cross-format cells passed 60/60 requests, each returning a non-empty answer, at p95 between 813 and 1,120 ms. Each native scenario accounted for every measured and warm-up call. The run comprised 3,600 native requests, 3,600 direct requests and 1,440 cross-format requests, for 5,112 gateway calls including warm-ups; every scenario used its primary target and completed on the first attempt. The gateway peaked at 53 MB RSS, grew 11 MB, used 166 seconds of CPU and reached 8 concurrent calls; the run took 1,073 seconds and consumed 1,926,900 input and 36,900 output tokens.

### Local performance

The local suite runs 13 scenarios against a deterministic fault upstream. Strict mode gates p95, p99 and first-token overhead on the 90 percent upper confidence bound of the difference plus 50 ms of sampling slack; the table shows the point estimates.

| Scenario | c | p95 | p99 | p95 90% CI | Direct p95 | Overhead p95 | req/s |
| --- | --: | --: | --: | --- | --: | --: | --: |
| chat-json | 1 | 108.0 ms | 122.1 ms | 104.3–111.2 ms | 0.6 ms | 107.4 ms | 10.2 |
| chat-json-c8 | 8 | 119.4 ms | 140.9 ms | 115.1–132.2 ms | 0.9 ms | 118.5 ms | 34.4 |
| chat-stream-c8 | 8 | 120.0 ms | 123.5 ms | 117.1–122.9 ms | 1.2 ms | 118.8 ms | 34.2 |
| responses-json-c8 | 8 | 123.2 ms | 129.6 ms | 121.1–128.3 ms | 0.9 ms | 122.2 ms | 33.9 |
| messages-stream-c8 | 8 | 123.6 ms | 124.8 ms | 122.2–124.7 ms | 1.1 ms | 122.5 ms | 33.4 |
| chat-large | 8 | 159.5 ms | 181.5 ms | 151.6–162.2 ms | 3.9 ms | 155.6 ms | 26.4 |
| tool-large | 8 | 249.8 ms | 292.8 ms | 241.9–271.1 ms | 6.9 ms | 242.9 ms | 16.6 |
| stream-large | 8 | 131.8 ms | 143.9 ms | 130.5–138.2 ms | 2.0 ms | 129.8 ms | 31.0 |
| plain | 8 | 128.5 ms | 162.0 ms | 123.0–161.9 ms | 0.9 ms | 127.6 ms | 32.4 |
| redaction | 8 | 122.0 ms | 126.8 ms | 119.9–124.3 ms | 0.9 ms | 121.1 ms | 33.6 |
| policy | 8 | 124.8 ms | 152.4 ms | 123.0–127.6 ms | 1.1 ms | 123.6 ms | 32.4 |
| chat-to-messages | 8 | 169.9 ms | 232.6 ms | 141.0–219.2 ms | − | − | 56.9 |
| chat-idle | 1 | 1,205 ms | − | − | − | − | − |

Concurrency 8 scaled 3.38 times over concurrency 1. The redaction and policy paths stayed within the 30 ms feature budget, and the idle upstream surfaced its error in 1,205 ms. Gateway memory growth was 38.1 MB and goroutine growth was 26 (11 to 37), within the 128 MB and 128 goroutine limits; peak RSS was 68.4 MB.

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

<!-- prettier-ignore -->
| Document                                          | Contents                                                                                |
| ------------------------------------------------- | --------------------------------------------------------------------------------------- |
| [Getting started](docs/human/getting-started.md)  | Start the gateway; configure a provider, route, and agent key                           |
| [Architecture design](docs/human/architecture.md) | Trust boundary, request processing, protocol conversion, model supply, and tasks |
| [Related research](docs/human/landscape.md)       | AxonHub, magpie, Sub2API, related papers, and standards                                 |
| [Development guide](docs/agent/README.md)         | Code map, core constraints, and engineering workflow                                    |

## Acknowledgments

Thanks to the [Linux.do](https://linux.do/) website and its community for their support in project development and communication.

## License

[Apache License 2.0](LICENSE)
