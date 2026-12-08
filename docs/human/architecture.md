# Architecture design

[中文](architecture_zh.md) · English

SafeAgent sits between agent clients and model services and provides a single entry point for an agent's model calls and tool calls. It accepts requests in four formats—Chat Completions, Responses, Anthropic Messages, and Gemini—and forwards each request using the protocol of the upstream channel. It replaces sensitive information before a request leaves the gateway, restores the original values before a response returns to the client, runs project policy before a tool call executes, and records the whole task as a verifiable event chain. The gateway, console, and evidence tools read the same event record, so an audit reaches conclusions that correspond to the decisions made while the request was processed.

## Design approach

The architecture addresses one central question: when an agent's behavior spans many model calls, tool calls, and context changes, how can a security decision have enough context and still be reviewable afterwards? A single request shows only a local view, while a complete task is much heavier than an ordinary request log. The system therefore separates a data plane, a control plane, and an evidence plane, and lets all three share one task record.

<!-- prettier-ignore -->
| Plane          | Responsibility                                                           | Key constraint                                                             |
| -------------- | ------------------------------------------------------------------------ | -------------------------------------------------------------------------- |
| Data plane     | authentication, redaction, online checks, routing, conversion, streaming | decisions on the request path must be explainable and blockable            |
| Control plane  | providers, channels, models, routes, keys, policy, approvals, members    | changes must be traceable and affect later decisions                       |
| Evidence plane | event append, state, checkpoints, offline evidence bundles               | records must be tamper-evident and verifiable without the gateway database |

Four principles guide the design. First, the ledger is the only authoritative record: calls, findings, states, and summaries are generated from events, and the console and evidence tools do not maintain a second set of conclusions. Second, control happens inside the gateway boundary, so policy internals stay hidden from the agent and policy remains independent of any agent framework. Third, security judgments rest on explicit state transfers: content origin, capabilities, obligations, and approval relations are written into events rather than inferred from timestamps or log text. Fourth, deterministic checks produce reproducible conclusions, an optional decision model may only add restrictions and never remove an existing block, and when policy or a detector is unavailable the system either fails closed or records a gap according to whether a blocking rule exists.

## System components

```mermaid
flowchart LR
    Clients["Agent clients"] --> Gateway["Gateway"]
    Console["Operator console"] --> Gateway
    Gateway --> Providers["Model providers"]
    Gateway --> Ledger[("Task ledger")]
    Console --> Ledger
    Ledger --> Evidence["Evidence tools"]
    Evidence --> Console
```

- The **gateway** is the data plane. It authenticates and classifies requests, performs reversible redaction, runs checks at ingress, action, and release, resolves routes, and forwards requests using the target channel protocol; streaming responses, tool holding, termination, and cancellation are also handled here. The gateway appends the events of each call to the task ledger.
- The **console** is the control plane. It maintains providers, channels, models, routes, agent keys, policy, approvals, and members, and displays calls, tasks, findings, and risk. Policy edits, approval actions, and configuration changes leave an operation record.
- The **task ledger** is the main part of the evidence plane. It appends one signed chain per agent instance, keeps observations, context changes, model and tool actions, approvals, delegation and tool results, and maintains instance state, a separate task authority state, plus the task aggregate, coverage and checkpoints derived from events.
- The **evidence tools** export execution and authority events, content references, relations, policy version, approvals, and checkpoints from the ledger, then recompute hashes, Merkle roots, and signatures without the gateway database to complete offline verification.

The gateway, console, and ledger writes run in one service process, with PostgreSQL as the only durable store; console assets ship with the binary, which reduces the number of components to operate.

## Trust boundary

The gateway constitutes the trust boundary. Configuration, policy, the ledger, and the console are managed by the operator. Agents, model services, tool output, and tool descriptions lie outside the boundary and are treated as untrusted data. Caller identity is determined by the authenticated agent key; other request metadata is used only for display and detection and does not establish identity. Projects and agent keys bound what a caller can reach; an agent key's role and trust level are attributes that project policy and the decision model read, and console queries and operations are narrowed by project membership and the administrator flag.

The gateway derives tasks and agent instances from request content and native identifiers the client already sends; dedicated headers are optional. The inference never crosses a project or an agent key, and a client identifier is only evidence, never identity. Tool descriptions, model output, and tool results may all carry instructions or sensitive content, so they are labeled, checked, and redacted after entering the gateway; being produced by a model or a tool is not a reason to trust them.

## Request processing

The request path has four stages: admission, checking, forwarding, and release. Admission establishes the caller, protocol format, and call purpose. Checking performs redaction and ingress checks. Forwarding resolves the route and hands the request to the target channel. Release restores sensitive values and then reviews the response before the client encoding is written. A tool call returned by the upstream also passes the action check: it reaches the agent side only when the gate releases it, or when a later retry consumes an approval; a blocked call is dropped.

```mermaid
sequenceDiagram
    participant Client as Agent client
    participant Gateway as Gateway
    participant Provider as Model provider
    participant Tool as Agent-side tool

    Client->>Gateway: model request
    Gateway->>Gateway: authentication, classification, redaction, ingress check
    Gateway->>Provider: forward using channel protocol
    Provider-->>Gateway: text and tool calls
    Gateway->>Gateway: action check, release check
    Gateway-->>Client: response and complete tool call
    Client->>Tool: execute tool
    Tool-->>Client: tool result
    Client->>Gateway: next request with tool result
    Gateway->>Gateway: ingress check of new tool result
    Gateway->>Provider: next model request
```

1. The gateway verifies the agent key, decodes the request, and classifies the call by endpoint, purpose, and lane.
2. The gateway replaces sensitive information in the request and records the origin and trust level of each replacement, along with the objects the content may flow to.
3. The ingress check performs deterministic checks and applies project policy. New tool results attached to the request are checked before they reach the model provider.
4. The gateway resolves the public model name to a route and reserves quota when the call is permitted to continue.
5. The gateway rewrites the request for the target channel protocol and forwards it. A complete tool call is held in the gateway until the action check releases it, blocks it, or refers it for approval.
6. Sensitive values are restored before the release check, which runs before the response leaves the gateway; content is written only when it is released. The action and its result are appended to the task and become the basis for later audit and verification.

## Data protection

After a request reaches the gateway, detectors identify sensitive data items according to the project's redaction rules and replace matched content with a unique identifier that carries semantic meaning. The model can still understand what the content refers to, while the original value does not leave the gateway boundary. When the response returns, the gateway restores the original content from the mapping table saved for that call, and the client does not observe the replacement. The mapping is scoped to one call and is not shared across calls, so one call's replacement cannot affect another call's restoration.

Redaction changes the text the model sees; the gateway keeps the original values as sensitive data for restoration and audit. Placeholders must remain meaningful to the model, so they reveal the type or role of the content. Policy sees the target value visible to the caller, so a rule never acts on an original value the caller cannot see. The console shows redaction counts, findings, and content-reference metadata; decrypted content is administrator-only, and an evidence bundle carries decrypted content that must be protected after export.

If sensitive content appears in a position that cannot be rewritten safely, such as a structured field or a fixed position inside tool arguments, the gateway blocks the request instead of forwarding the original value. A redaction failure is treated as a failure, not as a reason to send the original value upstream and restore it later.

## Protocol conversion

The four protocols differ in field definitions, stream termination, and tool-call semantics. SafeAgent maps all of them to one intermediate model, and redaction, policy, audit, and streaming operate on that model. Adding a client protocol therefore does not change how security checks are implemented.

```mermaid
flowchart LR
    Chat["Chat Completions"] --> Canon["Unified intermediate model"]
    Responses["Responses"] --> Canon
    Messages["Anthropic Messages"] --> Canon
    Gemini["Gemini"] --> Canon
    Canon --> UpChat["Chat Completions channel"]
    Canon --> UpResponses["Responses channel"]
    Canon --> UpMessages["Anthropic Messages channel"]
    Canon --> UpGemini["Gemini channel"]
```

Streaming conversion has to decide when the first content may be sent, when review is required, how a tool call is held, and how termination and cancellation are handled. Before the first forwardable content appears, a failed upstream request can still switch to another target; after that point, a failure can only become a protocol error returned to the client. Text and reasoning are streamed normally, while a complete tool call is released or discarded as a whole after the policy decision. When stream review is enabled, the leading text passes the response check before it is sent to the client; content after that window is not release-reviewed, so policy must be designed with that bound in mind.

Cross-protocol conversion inevitably loses information. When the target protocol lacks core semantics, the gateway rejects the request before calling the upstream; when only secondary information is lost, the call records a degraded item. Traffic already in the target format is forwarded as is. Redaction, history expansion, or compatibility rewriting returns the request to the intermediate encoding. Protocol capability differences are described by provider endpoints and model types, and routing prefers a target that supports the client protocol instead of guessing capability on the request path.

## Model supply and routing

Model supply is global configuration. A provider describes protocol endpoints, capabilities, and model discovery; a channel configures a base address, credentials, request headers, and limits for a provider; a model records the upstream name, type, and price. Routes belong to a project and map a public model name and optional aliases to a set of targets, each combining a channel and a model.

```mermaid
flowchart LR
    Provider["Provider"] --> Channel["Channel"]
    Channel --> Model["Model"]
    Alias["Route alias"] --> Route["Route"]
    Route --> Target["Target"]
    Target --> Channel
    Target --> Model
```

Targets are tried in ascending priority, preferring one that supports the client protocol and otherwise selecting by weight. A failure before the upstream returns anything is retried within the attempt budget and then switches targets; a policy block does not. Authentication failures and rate limits cool down the affected credential, and conversion failures may try a target compatible with another protocol. Before a channel or model is deleted, the system shows the affected routes; routes that depend on the object enter a degraded state and continue to serve requests instead of failing immediately.

The supply graph is kept separate from the task record: configuration changes are written as control events, and model and policy versions are saved with events. Reviewing a task later can therefore show which route and model were used and which policy version constrained the call, instead of reconstructing the past from current configuration.

## Behavior tasks

SafeAgent models one user goal as a task and one agent execution as an instance. A task runs from its first turn to its close and records observations, context changes, model and tool actions, approvals, delegation and tool results. Events are organized by boundary, and each boundary corresponds to a class of state transfer that needs audit. The console places turns, agent instances, model calls and tool calls on one timeline. If the automatic grouping is wrong, an administrator can merge tasks or move one turn, call or agent instance to another task; the correction changes only what the console shows, while the signed record stays as it was, and the two are displayed together.

<!-- prettier-ignore -->
| Boundary | Representative events                                                  | Security purpose                                                       |
| -------- | ---------------------------------------------------------------------- | ---------------------------------------------------------------------- |
| root     | task start and end                                                     | define task scope and lifecycle                                  |
| ingress  | observations, new tool results                                         | check content entering the model                                       |
| context  | context assembly                                                       | explain what context a decision was given                              |
| action   | action proposal, authorization, execution, approval, delegation        | control model and tool actions before execution                        |
| lineage  | delegation spawn and return, unresolved lineage                        | check capability return and keep ambiguous attribution visible          |
| control  | tool, policy, and model changes, response deletion                     | explain the configuration and collection environment behind a decision |

From these events the system maintains content labels, capabilities, obligations, coverage, and risk, and produces a traceable finding when an event violates an established security constraint. The ingress, action, and release checks review requests entering the gateway, pending tool calls, and responses about to leave the gateway, respectively; delegated task results and unobserved tool calls are recorded by the event chain itself. Coverage is computed from observed boundaries, expected boundaries, and capture gaps, and a task below the threshold cannot be judged safe.

The event chain is hashed in order, a checkpoint signs a Merkle root over an event range, and chained checkpoints let a verifier detect whether the task was rewritten. The console reads task state, coverage and gaps, the event timeline, calls, findings, and content references from the ledger; every finding points to a specific event and its input content references, so a risk judgment can be traced back to one state transfer. The evidence tools build a bundle from the same ledger and verify it without the gateway database.

## Operational behavior

Runtime behavior values continuity for the client and visibility for failures. Different failures occur at different stages, and the system handles them differently.

<!-- prettier-ignore -->
| Situation                                 | Behavior                                                                                   | Design intent                                                 |
| ----------------------------------------- | ------------------------------------------------------------------------------------------ | ------------------------------------------------------------- |
| Upstream fails before any content         | retry the same target while attempts remain, then switch; the client sees a continuous response | preserve availability while retry is still possible           |
| Upstream fails after content              | end with a protocol error and do not switch targets                                        | avoid duplicate output and partial streams                    |
| Client disconnects                        | stop writing, cancel the upstream request, record the partial response and cancellation    | avoid wasted work and keep the facts that occurred            |
| Policy or detector unavailable            | refuse the call when that phase has a blocking rule; otherwise record the gap and continue | choose between fail-closed and availability by project policy |
| Quota exhausted                           | reject new calls; finish started calls according to policy                                 | keep limits predictable and avoid unbounded queuing           |
| Task write fails                    | block calls that require the record before continuing                                      | keep decisions and records from diverging                     |
| Configuration references a deleted object | emit a warning, degrade the affected routes, and continue serving                          | configuration changes do not interrupt live traffic           |
| Release check blocks                      | end with a protocol error and do not send unchecked content to the client                  | complete the last control before content leaves the gateway   |

## Scope

SafeAgent is deployed on infrastructure owned by the operator. Agents access models through a single address, and the task ledger remains in the local environment. The gateway observes only the traffic and state transfers that actually reach it; coverage depends on where recorders are deployed. Tool execution that bypasses the gateway and side effects in the host environment are outside the record; the console shows an unobserved tool call instead of guessing its result.

The gateway guarantees that behavior within the boundary is recorded, verifiable, and blockable by project policy. Model output correctness and the occurrence of prompt injection remain outside that guarantee. Endpoint security, sandboxing, and model safety training sit outside the gateway's scope. Before deployment, an operator needs to establish which traffic passes through the gateway, how far the observed lineage evidence reaches, and how much risk the project accepts when coverage is insufficient.

## Evolution roadmap

<!-- prettier-ignore -->
| Area                 | Current limit                                                                                 | Improvement                                                                                         | Expected effect                                     |
| -------------------- | --------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------- | --------------------------------------------------- |
| Observation coverage | only traffic through the gateway                                                              | a labelled lineage benchmark, recorder identity and signatures, coverage attestation                 | tasks cover more state transfers             |
| Policy engineering   | rules are written by people and expansion is hard to verify                                   | policy templates, diff and impact analysis, solver checks, approval for high-risk expansion         | lower maintenance cost and prevent silent expansion |
| Semantic capability  | deterministic checks cover known patterns; a model can only add a veto                        | bounded semantic checks, annotated tasks, confidence calibration                             | better detection of unknown risk                    |
| Scale and operations | single database for storage and query; long tasks are costly                           | partitioned storage, streaming projection, retention and archiving, SIEM export                     | support longer tasks and external audit integration |
| Evaluation           | mostly internal acceptance runs, with few cross-system or long-horizon adversarial benchmarks | a reproducible task-level benchmark, adversarial scenarios, published methods and raw results | compare security benefit against overhead           |

These directions do not change the basic structure of the data, control, and evidence planes, nor the deterministic-first principle. They fill in observation, policy, semantics, and scale within the existing boundary. SafeAgent does not promise formal safety; it promises that behavior within its boundary is recorded, verifiable, and blockable by policy.
