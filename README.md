<h1 align="center">SafeAgent</h1>

<p align="center"><strong>Make every agent behavior task auditable, controllable, and verifiable</strong></p>

<p align="center"><a href="README_zh.md">中文</a> · English</p>

SafeAgent is a self-hosted security gateway for controlling agent behavior, positioned between agent clients and model providers. One intermediate data model converts among Chat Completions, Responses, Anthropic Messages and Gemini in both directions and in streaming mode, and redacts sensitive data as it passes through, so the data stays inside the gateway instead of reaching the provider. Rule-based policy reviews messages, tool calls and delegations online and can intervene before a risky action runs. The gateway models work by task: it reconstructs model requests, tool calls, delegations and other events into a traceable, replayable ledger, then uses a rule engine and an optional decision model to judge whether long-running, long-chain behavior carries a security risk.

<p align="center"><img src="docs/human/assets/console-trajectory.png" alt="Trajectory detail with the event timeline, findings and capture coverage" width="860"></p>

---

## Design background

Agent systems commonly run into three problems in production:

- **Model interface differences**: Model providers' API formats differ widely in field definitions, tool calling and other areas. Every new model service a product integrates requires another set of adapters, so system maintenance overhead keeps growing.
- **Sensitive information exposure**: User prompts, tool-call results and other content may contain sensitive information such as customer records, internal identifiers or system credentials. Without a data boundary, that information leaks to model providers and data security cannot be guaranteed.
- **Behavior that is difficult to trace**: In long-running, long-chain tasks, individual agent actions are often legitimate, but it is hard to tell whether the substantive consequences of combined actions, or of actions accumulated across sessions, remain legitimate. The boundary of agent behavior becomes blurred.

## Core capabilities

SafeAgent uses one intermediate model to perform protocol conversion, redaction, security checks and task analysis in a single request flow.

1. At the gateway ingress and egress it encodes and decodes Chat Completions, Responses, Anthropic Messages and Gemini, so any two formats can be paired for bidirectional streaming conversion.
2. When a request arrives, detectors apply rules to the original messages and replace each match with a unique, semantically meaningful identifier. The model still understands the reference while the sensitive value stays inside the gateway; when the response returns, the mapping table restores the original value. The client sees no difference.
3. The gateway captures model requests, tool calls, execution results, delegations and other behavior events into a traceable, replayable ledger, then assesses complex combined actions with a rule engine and an optional decision model.

## Behavior modeling

SafeAgent models work as tasks and requires no client changes: each agent execution owns one hash-linked event chain whose checkpoints are signed, covering model requests, tool calls, execution results, context assembly, delegation and tool-result attribution, and each task owns one signed authority chain for approvals, capability grants and delegations. The task aggregates those chains, so a resumed task, a parallel subagent and an unobserved tool call remain distinguishable. Each model or tool call forms an action interval in an instance, and the content origins, data flows, authorization relations and delegation edges among events constitute the object of security analysis.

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

Docker Engine is required.

Copy the example configuration. In `config.toml`, set `listen` to `0.0.0.0:8080`, point `database_url` at `postgres`, set `encryption_key` to the output of `openssl rand -base64 32`, and configure the Ed25519 signing pair: `signing_key_file` and `signing_public_file` name the key files mounted into the container, and `signing_key_id` is the identity written into checkpoints. Set `secure_cookies = false` for the plain-HTTP console:

```sh
cp config.example.toml config.toml
docker compose -f docker-compose.prod.yml up -d
```

To view the gateway log:

```sh
docker compose -f docker-compose.prod.yml logs safeagent
```

### Build from source

- Go ≥ 1.27.5
- Node.js ≥ 22
- GNU Make
- PostgreSQL 17

Run the following commands in order:

```sh
make deps
cp config.example.toml config.toml   # fill in database_url, encryption_key and the signing keys
make build
build/bin/safeagent -config config.toml serve
```

On first start, the system initializes the database and outputs a random initial administrator password in the log. Open <http://127.0.0.1:8080/console/> and complete the administrator setup. Once you have connected a provider, created a route, and issued an agent key in the console, the agent can access models through the gateway address.

The complete procedure is described in [Getting started](docs/human/getting-started.md).

## Test evaluation

Acceptance ran on a single 8-vCPU Linux host using the lab in `testenv/`. The upstream is DeepSeek on three channels (Chat Completions, Responses and Anthropic Messages, all with `deepseek-flash`). Four agent CLIs (Claude Code 2.1.341, Codex 0.175.0, agy CLI 1.5.28 and Pi 1.9.0) cover the four protocol formats.

| Result | Value |
| --- | --- |
| Required suites | 19/19 passed; the benchmark and audit suites were rerun separately (51/51 checks and 15,440 verified tasks) |
| Protocol matrix | 697 checks in 24 units: 575 passed, 122 optional skips, 0 failed |
| Agent CLIs | 20 routes, 35 tools and 44 scenarios passed; all required checks passed, with 4 optional tools and 4 optional scenarios skipped |
| Performance benchmark | 12 native scenarios × 300 requests and 24 cross-format cells × 60 requests; 5,112 gateway calls, no fallbacks |
| Local performance | 13 scenarios; every p95/p99, first-token, throughput, scaling, memory and goroutine budget passed; 3.25× scaling from c1 to c8 |
| Evidence | 15,440 tasks verified, 0 in progress, 0 failed; 19 browser pages, 100 traffic calls, 0 failures |

### Protocol conversion matrix

The matrix combines 4 client formats, 3 channels and 2 streaming modes into 24 units. Each unit runs the same 29 checks covering text, history, tools, redaction, usage, caching, reasoning, long context, streaming boundaries, media, structured output and errors.

| Client format | lab-chat (JSON) | lab-responses (JSON) | lab-messages (JSON) | lab-chat (stream) | lab-responses (stream) | lab-messages (stream) |
| --- | --- | --- | --- | --- | --- | --- |
| openai_chat | 24/29 | 23/29 | 24/29 | 26/29 | 25/29 | 25/29 |
| openai_responses | 24/29 | 24/29 | 25/29 | 25/29 | 25/29 | 27/29 |
| anthropic_messages | 24/29 | 23/29 | 25/29 | 26/29 | 24/29 | 26/29 |
| google_gemini | 21/29 | 21/29 | 21/29 | 23/29 | 21/29 | 22/29 |

All cases passed. The 122 skips are capabilities the client or channel does not expose, mainly cache markers, server tools and reasoning replay.

![Protocol coverage and gateway p95 latency per client, channel and streaming mode](docs/human/assets/protocol-matrix.svg)

### Agent CLIs

The four CLIs exercised every configured route through their native protocols, then ran the deep scenarios each client supports: MCP tools, skills, commands, hooks, structured output, images, parallel tools, reasoning continuity, subagents and a 16-turn long session. All required checks passed. Every long session reached 16 turns and met the peak and cumulative input requirements, and compaction coverage passed on the required clients. Four optional tools and four optional scenarios were skipped.

| Client | Version | Native format | Routes | Required tools | Optional tools | Scenarios |
| --- | --- | --- | --- | --- | --- | --- |
| Claude Code | 2.1.341 | Anthropic Messages | 5/5 | 11 | 2/2 | 14/14 |
| Codex | 0.175.0 | Responses | 5/5 | 5 | 0/3 | 8/11 |
| agy CLI | 1.5.28 | Gemini | 5/5 | 7 | 0/1 | 11/12 |
| Pi | 1.9.0 | Chat Completions | 5/5 | 10 | – | 11/11 |

The optional tools and scenarios that did not run are capabilities the client does not expose; their reasons are stored in the agent evidence.

![Agent capability coverage per CLI](docs/human/assets/agent-matrix.svg)

### Performance benchmark

The benchmark alternates direct and gateway calls within each block. Every native scenario ran 300 measured requests at concurrency 8, with 2 warmups, a 512-token output cap and blocks of 8; the 12 scenarios cover text JSON, text streaming, long context and tool calls across the three channels. Cross-format sampling ran each client format against each channel format 60 times in both modes.

| Format | Text JSON p95 | Text stream p95 | Long-context p95 | Tool-call p95 | p95 delta | Direct p95 | Concurrency |
| --- | --- | --- | --- | --- | --- | --- | --- |
| chat | 841 ms | 880 ms | 1,029 ms | 1,120 ms | +99 to +172 ms | 708–1,016 ms | 8 |
| responses | 925 ms | 1,104 ms | 1,128 ms | 1,104 ms | +62 to +136 ms | 863–1,036 ms | 8 |
| messages | 934 ms | 851 ms | 1,029 ms | 1,195 ms | +20 to +249 ms | 775–946 ms | 8 |

![Direct versus gateway p95 per benchmark scenario](docs/human/assets/benchmark-latency.svg)

All 24 cross-format cells passed all 60 requests, each returning a non-empty answer, at p95 between 693 and 989 ms. The audit accounted for every measured request and warm-up. The run made 5,112 gateway calls: 3,600 measured native requests, 1,440 cross-format requests and 72 warm-ups. Each native request was paired with a direct call; 3,599 direct calls succeeded, within the 1% error budget, and every gateway call succeeded. One responses long-context scenario missed its first-token and p95 budget on the first pass and passed the recorded latency retry, which the suite reports rather than hides. The gateway peaked at 51 MB RSS, grew 13 MB, used 203 seconds of CPU and reached 8 concurrent calls; the run took 1,018 seconds and consumed 1,926,900 input and 36,900 output tokens.

### Local performance

The local suite runs 13 scenarios against a deterministic fault upstream. Strict mode gates p95, p99 and first-token overhead on the 90 percent upper confidence bound of the difference plus 50 ms of sampling slack; the table shows the point estimates.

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

Concurrency 8 scaled 3.25 times over concurrency 1. The redaction and policy paths stayed within the 30 ms feature budget, and the idle upstream surfaced its error in 1,193 ms. Gateway memory growth was 40.1 MB and goroutine growth was 14 (12 to 26), within the 128 MB and 128 goroutine limits; peak RSS was 89.1 MB.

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
