<h1 align="center">SafeAgent</h1>

<p align="center"><strong>Make every agent behavior trajectory auditable, controllable, and verifiable</strong></p>

<p align="center"><a href="README_zh.md">中文</a> · English</p>

SafeAgent is a self-hosted security gateway for controlling agent behavior, positioned between agent clients and model providers. Built on a unified intermediate data model, it provides bidirectional streaming conversion among the four common formats — Chat Completions, Responses, Anthropic Messages and Gemini — and seamlessly redacts sensitive data as it passes through, keeping that data inside the gateway boundary instead of exposing it to the provider. For message requests, tool calls, task delegation and similar scenarios, the gateway reviews traffic online against rule-based policy and intervenes promptly in risky actions. It takes a task trajectory as the unit of modeling, reconstructs model requests, tool calls, task delegation and other events into a traceable, replayable trajectory ledger, and uses a rule engine and an optional decision model to determine whether long-running, long-chain agent behavior carries a security risk.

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

The acceptance test runs all suites in turn through the same gateway process and keeps evidence for each suite; the procedure and environment contract are in [testenv](testenv/README.md).

The following is the result summary of the latest complete `make lab-acceptance` run, on one 8-vCPU Linux host with a DeepSeek upstream configured on three channels (Chat Completions, Responses and Anthropic Messages; the Gemini upstream was not configured and appears only as a client format).

| Scale | Count |
| --- | --- |
| Required suites | 19/19 passed |
| Recorded suite checks | 310 |
| Protocol matrix cases | 409 (361 passed, 48 optional skips, 0 failed) |
| Agent CLI runs | 81 (20 routes, 44 tool runs of which 38 passed and 6 were optional skips, 17 deep-interaction scenarios) |
| Benchmark requests | 732 native through the gateway, 732 direct, 720 cross-format |
| Local performance requests | 1,449 through the gateway (nine scenarios) |
| Agent tokens | 2,455,942 input / 19,115 output, including 2,149 reasoning tokens |
| Trajectories audited | 7,050 (7,040 verified, 10 in progress, 0 failed) |
| Browser pages | 19 pages at desktop and mobile width, 100 traffic calls, 0 failures |
| Suite time | 1,229 seconds |

### Protocol conversion matrix

![Protocol matrix: pass counts and p95 latency per client format, channel and streaming mode](docs/human/assets/protocol-matrix.svg)

The protocol matrix combines 4 client formats, 3 configured channels and 2 streaming modes one by one, producing 24 combination units; each unit runs the same 17 case kinds: text, route alias, system prompt, multi-turn history, non-ASCII text, long prompt, one tool call, forced tool choice, parallel calls, continuation after a tool result, redaction restore, unknown model, reasoning, media, structured output, server tool and rejection.

| Client format | lab-chat (JSON) | lab-responses (JSON) | lab-messages (JSON) | lab-chat (stream) | lab-responses (stream) | lab-messages (stream) |
| --- | --- | --- | --- | --- | --- | --- |
| openai_chat | 15/17 · 1.13 s | 15/17 · 1.14 s | 15/17 · 1.12 s | 15/17 · 0.94 s | 15/17 · 2.81 s | 15/17 · 1.14 s |
| openai_responses | 17/17 · 0.81 s | 17/17 · 0.92 s | 17/17 · 2.70 s | 17/17 · 1.20 s | 17/17 · 1.12 s | 17/17 · 1.70 s |
| anthropic_messages | 14/17 · 1.09 s | 14/17 · 1.15 s | 14/17 · 1.91 s | 14/17 · 1.04 s | 14/17 · 0.88 s | 14/17 · 1.20 s |
| google_gemini | 14/17 · 0.79 s | 14/17 · 1.02 s | 14/17 · 1.11 s | 14/17 · 1.02 s | 14/17 · 1.18 s | 14/17 · 1.32 s |

Results: 361 passes, 0 failures and 48 optional skips, all from capabilities the client or channel itself does not have; case latency had a median of 515 ms and a p95 of 1,120 ms, consuming 53,002 input / 4,824 output tokens. Skip distribution: 6 route aliases, 6 unknown models, 12 reasoning cases, 6 structured-output cases, 12 server-tool cases and 6 rejection cases.

### Agent CLIs

The four CLIs exercised all three configured routes through their own native inbound protocols, then worked through a deterministic tool chain, a route alias, a two-turn memory session, a two-turn file-tool session, a run–inspect–fix–rerun task, a reasoning task and subagent delegation. The suite recorded 20/20 route runs, 36/36 required tool and behavior checks, 38 tool checks passed (36 required plus 2 optional network tools), 17/17 deep-interaction scenarios and 6 optional skips; overall it made 270 gateway calls, consumed 2,455,942 input / 19,115 output / 2,149 reasoning tokens, and took 445 seconds.

| Client | Version | Native format | Routes | Required tools | Optional tools | Scenarios | Calls | Tokens in/out | Reasoning |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Claude Code | 2.1.332 | Anthropic Messages | 5/5 | 11/11 | 2/2 | 5/5 | 75 | 911,979 / 6,234 | 1,911 |
| Codex | 0.172.0 | Responses | 5/5 | 5/5 | 0/3 | 4/4 | 77 | 726,495 / 6,787 | 145 |
| Gemini CLI | 0.71.1 | Gemini | 5/5 | 10/10 | 0/3 | 4/4 | 65 | 735,557 / 3,900 | 0 |
| Pi | 0.73.1 | Chat Completions | 5/5 | 10/10 | 0/0 | 4/4 | 53 | 81,911 / 2,194 | 93 |

![Agent deep-interaction matrix](docs/human/assets/agent-matrix.svg)

| Scenario | Claude Code | Codex | Gemini CLI | Pi | What it verifies |
| --- | --- | --- | --- | --- | --- |
| session-resume | pass · 2 calls | pass · 2 calls | pass · 2 calls | pass · 2 calls | the resumed turn replays the first turn's history |
| session-tools | pass · 10 calls | pass · 6 calls | pass · 7 calls | pass · 7 calls | file tools and their results survive the session boundary |
| fix-script | pass · 4 calls | pass · 3 calls | pass · 4 calls | pass · 4 calls | run a broken program, edit it, rerun it and report the fixed value |
| deep-reasoning | pass · 1 call | pass · 1 call | not exposed | pass · 1 call | a CLI thinking switch reaches the provider and reasoning tokens are recorded |
| subagent-delegation | pass · 4 calls | unavailable | pass · 4 calls | extension only | the nested agent reaches the same gateway and returns its result |

| Client      | Session | First turn input | Resumed turn input | Growth |
| ----------- | ------- | ---------------- | ------------------ | ------ |
| Claude Code | memory  | 11,697           | 11,780             | +83    |
| Claude Code | tools   | 11,714           | 11,784             | +70    |
| Codex       | memory  | 8,756            | 8,776              | +20    |
| Codex       | tools   | 8,773            | 8,889              | +116   |
| Gemini CLI  | memory  | 10,895           | 10,934             | +39    |
| Gemini CLI  | tools   | 10,918           | 10,988             | +70    |
| Pi          | memory  | 919              | 940                | +21    |
| Pi          | tools   | 1,093            | 1,120              | +27    |

In the reasoning scenario, Claude, Codex and Pi recorded 20, 26 and 26 reasoning tokens respectively; Gemini CLI 0.71.1 has no headless thinking switch, so its reasoning coverage comes from the protocol matrix. Claude Code's `Agent` and Gemini CLI's `@generalist` each produced 4 gateway calls, and both retrieved the content of the delegated file; Codex, even with the multi-agent feature enabled, still does not expose `spawn_agent` in this exec build, and Pi provides subagents only as an installable extension, so neither currently has a delegation result.

In addition, 6 optional cases were skipped in this test, all for recorded capability limits or model choices rather than protocol conversion failures:

| Client | Case | Reason |
| --- | --- | --- |
| Codex | `update_plan` | the model chose a shell command instead of the plan tool |
| Codex | `view_image` | the text upstream does not support images inside a tool result; the gateway returns 422 explicitly |
| Codex | `web_search` | hosted search needs the OpenAI backend |
| Gemini CLI | `read_many_files` | the model used two `read_file` calls instead |
| Gemini CLI | `write_todos` | the model used `update_topic` and directory tools instead |
| Gemini CLI | `web_fetch` | the tool failed when running on the container network |

### Performance benchmark

The benchmark uses a paired design: the same workload alternates between direct and gateway within one round, and the comparison builds a confidence interval from paired samples. Each native scenario ran 120 measured requests at concurrency 4, with 2 warmups and a 256-token output cap; the six scenarios produced a total of 732 gateway and 732 direct requests. Cross-format sampling sent each client format to each channel format 30 times, covering both streaming modes, for 720 requests in total. Each native scenario produced 122 calls in total (120 measured plus 2 warmups).

| Scenario | Requests | p50 | p95 | p95 90% CI | p99 | TTFT p95 | req/s | Direct p95 | p95 delta | Paired mean delta (90% CI) |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| chat-json | 120 | 431 ms | 838 ms | 781–1013 | 1551 ms | 838 ms | 6.04 | 818 ms | +20 ms | +59 ms (7–115) |
| chat-stream | 120 | 472 ms | 922 ms | 820–1024 | 1127 ms | 905 ms | 6.10 | 834 ms | +88 ms | +42 ms (9–76) |
| responses-json | 120 | 515 ms | 1149 ms | 1043–1271 | 2024 ms | 1149 ms | 5.18 | 904 ms | +245 ms | +132 ms (71–197) |
| responses-stream | 120 | 442 ms | 953 ms | 791–1060 | 1245 ms | 936 ms | 6.64 | 998 ms | −44 ms | +34 ms (−20–87) |
| messages-json | 120 | 422 ms | 965 ms | 822–1113 | 1127 ms | 965 ms | 6.53 | 1023 ms | −58 ms | +45 ms (0–92) |
| messages-stream | 120 | 409 ms | 953 ms | 824–1065 | 1305 ms | 937 ms | 6.89 | 920 ms | +32 ms | +54 ms (11–104) |

![Direct versus gateway p95 per benchmark scenario](docs/human/assets/benchmark-latency.svg)

Each client format is combined with each channel format under both streaming modes, forming 24 units, and every unit passed 30/30 requests with no failures and no empty answers. The table shows the p95 latency of these units, arranged as JSON / streaming.

| Client format      | lab-chat       | lab-responses | lab-messages  |
| ------------------ | -------------- | ------------- | ------------- |
| openai_chat        | 1128 / 820 ms  | 718 / 873 ms  | 1068 / 615 ms |
| openai_responses   | 802 / 656 ms   | 1090 / 916 ms | 530 / 1246 ms |
| anthropic_messages | 1230 / 1036 ms | 819 / 674 ms  | 615 / 769 ms  |
| google_gemini      | 851 / 719 ms   | 1144 / 977 ms | 661 / 716 ms  |

The gateway peaked at 50.6 MB RSS, grew 0.004 MB over the run, consumed 20.3 seconds of CPU and reached 4 concurrent calls at peak.

### Local performance test

The suite uses a deterministic local upstream so that provider variance is ruled out and gateway overhead is measured. Each scenario ran 160 measured requests plus 1 warmup, interleaved in blocks of eight; the nine scenarios made 1,449 gateway calls in total.

| Scenario | Concurrency | p95 | p95 90% CI | p99 | Direct p95 | p95 overhead | req/s |
| --- | --- | --- | --- | --- | --- | --- | --- |
| chat-json | 1 | 62 ms | 60–67 | 103 ms | 0.57 ms | 62 ms | 17.86 |
| chat-json-c8 | 8 | 83 ms | 81–91 | 104 ms | 1.54 ms | 82 ms | 102.22 |
| chat-stream-c8 | 8 | 79 ms | 78–82 | 85 ms | 2.27 ms | 77 ms | 105.39 |
| responses-json-c8 | 8 | 82 ms | 79–83 | 83 ms | 1.16 ms | 81 ms | 107.82 |
| messages-stream-c8 | 8 | 79 ms | 74–79 | 79 ms | 1.51 ms | 77 ms | 106.98 |
| plain | 8 | 77 ms | 75–80 | 80 ms | 1.11 ms | 76 ms | 109.32 |
| redaction | 8 | 76 ms | 75–80 | 80 ms | 0.87 ms | 75 ms | 109.64 |
| policy | 8 | 77 ms | 76–78 | 79 ms | 0.94 ms | 76 ms | 109.70 |
| chat-to-messages | 8 | 78 ms | 77–81 | 86 ms | — | — | 109.93 |

Resources: 50.6 MB peak RSS, 4.7 MB growth over the run, 14.7 seconds of CPU (10.2 ms per call), 8 concurrent calls at peak, and goroutines growing from a baseline of 12 to 51. Going from concurrency 1 to 8 moved p95 from 62 ms to 76–83 ms and throughput from 17.9 to 102.2 req/s (5.72×); the redaction and policy scenarios showed no measurable p95 increase over the plain scenario.

### Behavior, security and evidence suites

| Suite | Checks | Result | Time | What it verifies |
| --- | --- | --- | --- | --- |
| verify | exit status | pass | 17.3 s | gofmt, staticcheck, vet, contract, console typecheck and formatting, Go race tests, 40 console tests, 5 agent parser tests |
| integration | exit status | pass | 4.9 s | repository tests against the disposable database |
| control-plane | 22 | 22 pass | 3.5 s | connect, soft delete and restore, impact, aliases and degraded configuration health |
| observability | 33 | 33 pass | 2.1 s | metrics listener, request IDs, security headers and JSON 404 handling |
| auxiliary | 14 | 13 pass, 1 skip | 8.9 s | model listing, token counting, Responses lifecycle and WebSocket, embeddings and moderation, console accounting |
| policy | 26 | 26 pass | 8.3 s | request, tool-result and tool-call stage policy across every client and route |
| redaction | 41 | 41 pass | 2.4 s | default and custom detectors, blocking, alerting, secret marking and immutable-field refusal |
| approval | 8 | 8 pass | 2.5 s | approval request, grant, consumption, replay and denial |
| decision | 30 | 30 pass | 5.2 s | veto, authorization, unavailability, budget and timeout paths |
| threat | 17 | 17 pass | 14.3 s | detector findings, coverage, redaction index, session/lane classification and chain status |
| security | 22 | 22 pass | 2.8 s | authentication, quotas, isolation, console permissions and request limits |
| faults | 25 | 25 pass | 5.6 s | failover, truncation, tool holds, stream review, header forwarding and split tool calls |
| trajectory | 22 | 22 pass | 3.5 s | event identity and edges, coverage, checkpoints, evidence export and offline verification, tampering detection |
| browser | 19 pages | 0 failures | 78.2 s | every console page at desktop and mobile width; 100 traffic calls exercised the data-dependent checks |
| performance | 49 | 49 pass | 26.9 s | absolute gateway overhead, concurrency scaling and feature cost on a deterministic upstream |
| benchmark | 36 | 36 pass | 359.3 s | paired direct/gateway comparison, cross-format samples, audit accounting and resource usage |
| audit | 7,050 trajectories | 0 failed | 21.3 s | the signature chain, coverage and integrity status of every stored trajectory |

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
