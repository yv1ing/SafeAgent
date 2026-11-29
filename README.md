<h1 align="center">SafeAgent</h1>

<p align="center"><strong>Make every agent behavior trajectory auditable, controllable, and verifiable</strong></p>

<p align="center"><a href="README_zh.md">中文</a> · English</p>

SafeAgent is a self-hosted security gateway for governing agent behavior. It sits between agent clients and model providers. Based on a unified intermediate data model, the gateway performs bidirectional streaming conversion among Chat Completions, Responses, Anthropic Messages, and Gemini, and redacts sensitive information transparently as data flows through it. Sensitive information is kept within the gateway boundary and is not exposed to model providers. For message requests, tool calls, task delegation, and other scenarios, the gateway performs online review based on rule-based policy and intervenes promptly in risky actions. It models each delegated task as a trajectory, reconstructs model requests, tool calls, task delegation, and other events into a traceable, replayable behavior ledger, and uses a rule engine and an optional decision model to determine whether long-running, long-chain agent behavior presents a security risk.

---

## Design background

Agent application systems commonly face the following three problems when they enter production:

- **Model interface differences**: Model providers' APIs differ significantly in field definitions, tool-call semantics, and other aspects. Each new model service a business integrates requires an additional set of adapters, which continuously increases system maintenance overhead.
- **Sensitive information exposure**: User prompts, tool-call results, and other content may contain customer records, internal identifiers, system credentials, and other sensitive information. Without a data boundary, sensitive information will be exposed to model providers, and data security cannot be guaranteed.
- **Behavior that is difficult to trace**: In long-running, long-chain tasks, individual agent actions are often legitimate, but it is difficult to identify whether the substantive consequences of multiple combined actions, or of actions accumulated across sessions, remain legitimate. The boundary of agent behavior becomes unclear.

## Core capabilities

SafeAgent includes a unified intermediate data model and completes protocol conversion, data redaction, security checks, and trajectory analysis within the same request processing flow.

1. The unified intermediate data model encodes and decodes Chat Completions, Responses, Anthropic Messages, and Gemini at the gateway ingress and egress, so the four formats can be paired in any combination for bidirectional streaming conversion.
2. When a client request reaches the gateway, detectors match rules against the original messages and identify sensitive data items. Matched content is replaced with a unique identifier that carries semantic meaning, so the model can understand the content while sensitive information is not exposed. When the response returns, the original content is restored from the mapping table. The redaction process is completely transparent to the client.
3. The gateway includes a fine-grained event capture mechanism that accurately identifies agent behavior events such as model requests, tool calls, execution results, and task delegation, and builds a traceable, replayable behavior ledger. It supports risk assessment of complex combined actions through a rule engine and an optional decision model.

## Behavior modeling

SafeAgent uses a task trajectory as the unit of modeling and appends state-transfer events such as the agent's model requests, tool calls, execution results, context assembly and compaction, memory reads and writes, task delegation, approvals, and rollbacks to the same event chain, covering the complete process of the task from start to finish. Each model or tool call forms an action interval in the trajectory, and the content origins, data flows, and authorization relations among events constitute the object of security analysis.

Each event records the behavior itself and also carries the semantics used for security judgments. Content is marked with the trust level and confidentiality level of its source, and actions are marked with the objects they may affect. The gateway computes content origins, the permission scope of actions, outstanding obligations, and capture coverage along the event chain, and checks for security risks such as whether untrusted content enters an action that changes external state without approval, whether private content flows to a public destination, and whether task delegation expands the scope of authority.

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

Model requests initiated by agent clients are forwarded through the gateway. After a request reaches the gateway, the gateway performs agent key verification and request classification, identifies sensitive information in the request, replaces matched content with a unique identifier that carries semantic meaning, and then performs the ingress check. The ingress check reviews the request messages, tool definitions and call arguments, and newly attached tool results, decides whether to block or allow the request based on project policy and detection results, and records the check result. After the request passes the ingress check, the gateway resolves the route based on the public model name, converts the request to the protocol used by the target channel, and forwards it to the model provider.

After the model provider returns a response, the gateway performs the release check on the response's text content, tool calls, and related data, and decides whether to allow or block the response based on detection results and project policy. If the check passes, the gateway restores the original content from the redaction mapping table for that call and then sends the content to the client. A complete tool call is held in the gateway until the action check decides whether to release, block, or refer it for approval. A tool call approved for release is dispatched and executed on the agent side, and its result re-enters the ingress check as new input. Only after the result passes the ingress check does it enter the next round of model calls.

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

See testenv for the complete test environment configuration. The latest complete test run was completed on 2026-11-29. The upstream side covered Chat Completions, Responses, and Anthropic Messages (the Gemini protocol was skipped). All required suites passed.

<!-- prettier-ignore -->
| Test area               | Coverage                                                                                                                                                                                                                   | Result                                                                                |
| ----------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------- |
| Protocol conversion     | Bidirectional, streaming, and non-streaming conversion between four client formats and three upstream protocols, covering 14 case types such as text, tools, parallel calls, continuation, redaction, reasoning, and media | 297 passed, 0 failed; 40 skipped because the client or upstream does not support them |
| Agent CLI               | Native route checks and required built-in tools for four CLIs                                                                                                                                                              | 16 route checks and 24 required tools passed; 7 optional tools skipped                |
| Control plane           | Provider, channel, model, route, key, and configuration operations                                                                                                                                                         | 22 passed, 0 failed                                                                   |
| Auxiliary endpoints     | Model listing, health checks, and other auxiliary endpoints                                                                                                                                                                | 13 passed, 1 skipped                                                                  |
| Policy and approval     | Four-phase rules, approval binding, consumption, and replay checks                                                                                                                                                         | 26 policy and 8 approval checks passed                                                |
| Threat detection        | schema, content, and flow detection plus invariants                                                                                                                                                                        | 17 passed, 0 failed                                                                   |
| Security and faults     | Security controls, fault injection, and degradation behavior                                                                                                                                                               | 22 security and 22 fault checks passed                                                |
| Trajectory and evidence | Event chain, checkpoints, evidence bundles, and offline verification                                                                                                                                                       | 22 checks passed                                                                      |
| Trajectory audit        | Signature chains and integrity of stored trajectories                                                                                                                                                                      | Of 9,026 trajectories, 9,016 verified, 10 in progress, 0 failed                       |
| Console tests           | Console pages and traffic operations                                                                                                                                                                                       | 19 pages, 100 calls, 0 failures                                                       |
| Performance benchmark   | 6 scenarios, 50 requests per scenario                                                                                                                                                                                      | 36 metrics passed; 0 errors; 100% audit coverage                                      |

Each performance scenario ran 50 requests with concurrency 2 and one warm-up; direct and gateway runs were measured sequentially. p95 is a sample statistic used only for acceptance thresholds.

Across the six scenarios, gateway mean latency was higher than direct in every case (by about 17 to 107 ms), and throughput was 0.81 to 0.99 of the direct baseline. Negative p95 deltas mainly come from upstream tail jitter and do not mean the gateway is faster. The worst p95 was 1.29 times the direct baseline, and the maximum positive delta was 204.5 ms.

<!-- prettier-ignore -->
| Scenario         | Requests | Failed | p95 (ms) | Baseline p95 (ms) | p95 delta (ms) | Throughput (req/s) | Audit coverage |
| ---------------- | -------- | ------ | -------- | ----------------- | -------------- | ------------------ | -------------- |
| chat-json        | 50       | 0      | 755.1    | 907.5             | -152.4         | 3.62               | 100%           |
| chat-stream      | 50       | 0      | 818.5    | 757.5             | 61.0           | 4.04               | 100%           |
| responses-json   | 50       | 0      | 921.1    | 716.7             | 204.5          | 3.59               | 100%           |
| responses-stream | 50       | 0      | 818.7    | 1050.9            | -232.3         | 4.04               | 100%           |
| messages-json    | 50       | 0      | 709.6    | 1023.9            | -314.3         | 4.21               | 100%           |
| messages-stream  | 50       | 0      | 810.8    | 819.0             | -8.2           | 4.02               | 100%           |

## Documentation

<!-- prettier-ignore -->
| Document                                          | Contents                                                                                |
| ------------------------------------------------- | --------------------------------------------------------------------------------------- |
| [Getting started](docs/human/getting-started.md)  | Start the gateway; configure a provider, route, and agent key                           |
| [Architecture design](docs/human/architecture.md) | Trust boundary, request processing, protocol conversion, model supply, and trajectories |
| [Related research](docs/human/landscape.md)       | AxonHub, magpie, Sub2API, related papers, and standards                                 |
| [Development guide](docs/agent/README.md)         | Code map, core constraints, and engineering workflow                                    |

## License

[Apache License 2.0](LICENSE)
