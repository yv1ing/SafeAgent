<h1 align="center">SafeAgent</h1>

<p align="center"><strong>Make every agent behavior trajectory auditable, controllable, and verifiable</strong></p>

<p align="center"><a href="README_zh.md">中文</a> · English</p>

SafeAgent is a self-hosted security gateway for controlling agent behavior, positioned between agent clients and model providers. Built on a unified intermediate data model, it provides bidirectional streaming conversion among the four common formats — Chat Completions, Responses, Anthropic Messages and Gemini — and seamlessly redacts sensitive data as it passes through, keeping that data inside the gateway boundary instead of exposing it to the provider. For message requests, tool calls, task delegation and similar scenarios, the gateway reviews traffic online against rule-based policy and intervenes promptly in risky actions. It takes a task trajectory as the unit of modeling, reconstructs model requests, tool calls, task delegation and other events into a traceable, replayable trajectory ledger, and uses a rule engine and an optional decision model to determine whether long-running, long-chain agent behavior carries a security risk.

<p align="center"><img src="docs/human/assets/console-trajectory.png" alt="Trajectory detail with the event timeline, findings and capture coverage" width="860"></p>

---

## Design background

Agent application systems commonly face the following three problems when they enter production:

- **Model interface differences**: Model providers' API formats differ widely in field definitions, tool calling and other areas. Every new model service a product integrates requires another set of adapters, so system maintenance overhead keeps growing.
- **Sensitive information exposure**: User prompts, tool-call results and other content may contain sensitive information such as customer records, internal identifiers or system credentials. Without a data boundary, that information leaks to model providers and data security cannot be guaranteed.
- **Behavior that is difficult to trace**: In long-running, long-chain tasks, individual agent actions are often legitimate, but it is hard to tell whether the substantive consequences of combined actions, or of actions accumulated across sessions, remain legitimate. The boundary of agent behavior is blurred.

## Core capabilities

SafeAgent includes a unified intermediate data model and completes protocol conversion, data redaction, security checks, and trajectory analysis within the same request processing flow.

1. The unified intermediate data model encodes and decodes Chat Completions, Responses, Anthropic Messages, and Gemini at the gateway ingress and egress, so the four formats can be paired in any combination for bidirectional streaming conversion.
2. When a client request reaches the gateway, detectors apply rules to the original messages and identify sensitive data items. Matched content is replaced with a unique, semantically meaningful identifier, so the model can understand the content while sensitive information is not exposed. When the response returns, the original content is restored from the mapping table. The redaction process is completely transparent to the client.
3. The gateway includes a fine-grained event capture mechanism that accurately identifies agent behavior events such as model requests, tool calls, execution results, and task delegation, and builds a traceable, replayable trajectory ledger. It supports risk assessment of complex combined actions through a rule engine and an optional decision model.

## Behavior modeling

SafeAgent uses a task trajectory as the unit of modeling and appends state-transfer events such as the agent's model requests, tool calls, execution results, context assembly and compaction, memory reads and writes, task delegation, approvals, and rollbacks to the same event chain, covering the complete process of the task from start to finish. Each model or tool call forms an action interval in the trajectory, and the content origins, data flows, and authorization relations among events constitute the object of security analysis.

Each event records the behavior itself and also carries the semantics used for security judgments. Content is marked with the trust level and confidentiality of its source, and actions are marked with the objects they may affect. The gateway computes content origins, the permission scope of actions, outstanding obligations, and capture coverage along the event chain, and checks for security risks such as whether untrusted content enters an action that changes external state without approval, whether private content flows to a public destination, and whether task delegation expands the scope of authority.

Online gates take events and their relations as input and make a decision on each model request, pending tool call, and response about to leave the gateway. The findings, decisions, and evidence produced by the checks all point to specific events and their input segments, so a risk judgment can be traced back to a specific state transfer.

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

    Auth -.-> Ledger[("Trajectory ledger")]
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

The full suite ran on a single 8-vCPU Linux host against testenv. The upstream is DeepSeek with three channels (Chat Completions, Responses and Anthropic Messages, all using `deepseek-flash`); no Gemini upstream was configured. The four Agent CLIs (Claude Code, Codex, Gemini CLI and Pi) cover the four protocol formats.

| Result | Value |
| --- | --- |
| Required suites | 19/19 passed |
| Protocol matrix | 697 checks in 24 units: 576 passed, 121 optional skips, 0 failed; p50 908 ms, p95 2,177 ms |
| Agent CLIs | 113 runs (20 routes, 44 tools, 49 scenarios); 74/74 required checks; 492 calls; 14,676,928 / 58,767 tokens |
| Performance benchmark | 12 scenarios × 300 requests at concurrency 8; 5,112 gateway calls; 1 rate-limit fallback, 1 retry |
| Local performance | 13 scenarios, 961 requests; 71–213 ms p95 overhead; 3.83× scaling from c1 to c8 |
| Evidence | 17,319 trajectories audited, 0 failed; 19 browser pages, 100 traffic calls, 0 failures |

### Protocol conversion matrix

![Protocol matrix: pass counts and p95 latency per client format, channel and streaming mode](docs/human/assets/protocol-matrix.svg)

The matrix combines 4 client formats, 3 channels and 2 streaming modes into 24 units. Each unit runs the same 29 checks covering text, history, tools, redaction, usage, caching, reasoning, long context, streaming boundaries, media, structured output and errors.

| Client format | lab-chat (JSON) | lab-responses (JSON) | lab-messages (JSON) | lab-chat (stream) | lab-responses (stream) | lab-messages (stream) |
| --- | --- | --- | --- | --- | --- | --- |
| openai_chat | 24/29 · 2.46 s | 25/29 · 1.50 s | 24/29 · 1.66 s | 24/29 · 1.58 s | 25/29 · 2.05 s | 25/29 · 1.84 s |
| openai_responses | 24/29 · 2.61 s | 25/29 · 1.45 s | 24/29 · 2.51 s | 26/29 · 1.48 s | 25/29 · 2.63 s | 26/29 · 1.69 s |
| anthropic_messages | 25/29 · 2.31 s | 25/29 · 1.52 s | 23/29 · 2.38 s | 24/29 · 1.75 s | 25/29 · 2.10 s | 26/29 · 2.03 s |
| google_gemini | 22/29 · 1.37 s | 22/29 · 1.75 s | 20/29 · 1.53 s | 21/29 · 2.02 s | 22/29 · 2.49 s | 23/29 · 1.38 s |

All skips come from capabilities the client or channel does not expose, mainly cache markers, server tools and reasoning replay. The measured cases recorded 429 conversion losses, including 126 dropped extras, 115 dropped fields, 95 synthesized item ids and 57 stripped or unverified signatures.

### Agent CLIs

The four CLIs exercised every configured route through their native protocols and completed deep scenarios covering MCP, skills, commands, hooks, structured output, images, parallel tools, reasoning continuity, subagents and a 16-turn long session. The suite recorded 20 routes, 74 required tool and scenario checks, 44 passing scenario runs, 5 optional scenario skips and 6 optional tool skips. One scenario passed after a retry.

| Client | Version | Native format | Routes | Required tools | Optional tools | Scenarios | Calls | Tokens in/out | Reasoning |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Claude Code | 2.1.333 | Anthropic Messages | 5/5 | 11/11 | 2/2 | 14/14 | 133 | 3,889,252 / 12,221 | 3,064 |
| Codex | 0.172.0 | Responses | 5/5 | 5/5 | 0/3 | 9/11 | 126 | 3,258,723 / 30,468 | 9,214 |
| Gemini CLI | 0.71.1 | Gemini | 5/5 | 10/10 | 0/3 | 10/13 | 113 | 3,724,427 / 9,581 | 1,313 |
| Pi | 1.7.0 | Chat Completions | 5/5 | 10/10 | 0/0 | 11/11 | 120 | 3,804,526 / 6,497 | 561 |

![Agent deep-interaction matrix](docs/human/assets/agent-matrix.svg)

The 16-turn sessions peaked at 269,744, 110,096, 132,789 and 146,634 input tokens for Claude, Codex, Gemini and Pi; all four compacted, and Claude, Codex and Pi forked the first eight markers. Codex exposes no headless skills or commands and keeps MCP and subagents feature-gated; Gemini has no headless fork or verified thinking switch; Pi has no commands, hooks or bundled subagents. The 11 optional skips are recorded with reasons in the agent evidence.

### Performance benchmark

The benchmark alternates direct and gateway calls within each round. Every native scenario ran 300 measured requests at concurrency 8, with 2 warmups, a 512-token output cap and blocks of 8; the 12 scenarios cover text JSON, text streaming, long context and tool calls across the three channels. Cross-format sampling ran each client format against each channel format 60 times in both modes.

| Format | Text JSON p95 | Text stream p95 | Long-context p95 | Tool-call p95 | p95 delta | Direct p95 | Concurrency |
| --- | --- | --- | --- | --- | --- | --- | --- |
| chat | 849 ms | 828 ms | 953 ms | 958 ms | +30 to +71 ms | 757–921 ms | 8 (1 retry) |
| responses | 806 ms | 829 ms | 917 ms | 1036 ms | −39 to +170 ms | 680–1075 ms | 8 |
| messages | 946 ms | 933 ms | 920 ms | 1064 ms | +38 to +178 ms | 819–908 ms | 4/8 (one 429 fallback) |

![Direct versus gateway p95 per benchmark scenario](docs/human/assets/benchmark-latency.svg)

Every cross-format unit passed 60/60 requests with no failures or empty answers; p95 ranged from 709 to 1,030 ms. All 12 native scenarios matched their measured plus warm-up call counts exactly. The gateway peaked at 51.1 MB RSS, grew 6.2 MB, used 100.1 seconds of CPU and reached 8 concurrent calls; the run took 1,106 seconds.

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
| [Architecture design](docs/human/architecture.md) | Trust boundary, request processing, protocol conversion, model supply, and trajectories |
| [Related research](docs/human/landscape.md)       | AxonHub, magpie, Sub2API, related papers, and standards                                 |
| [Development guide](docs/agent/README.md)         | Code map, core constraints, and engineering workflow                                    |

## Acknowledgments

Thanks to the [Linux.do](https://linux.do/) website and its community for their support in project development and communication.

## License

[Apache License 2.0](LICENSE)
