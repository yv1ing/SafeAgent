# Architecture

SafeAgent is a Go gateway backed by a PostgreSQL event store. It accepts four model APIs, converts them through one canonical wire model, applies redaction and policy, forwards the request, and appends the outcome to a per-agent-instance event chain. This page describes the runtime structures, the request path, and the contracts between packages. Threat semantics, policy, and evidence verification are in [security](security.md).

## Vocabulary

<!-- prettier-ignore -->
| Term | Meaning |
| ---- | ------- |
| task | one user goal, represented by a signed graph of agent instances and their turns |
| turn | one user input and the work it caused, including every delegated agent instance |
| agent definition | the static identity derived from the canonical system prompt, tool set and client family |
| agent instance | one execution: the main agent of a task, one subagent per delegation, or an auxiliary call |
| call | one logical model invocation, with an ordered list of upstream attempts |
| tool call | a tool invocation proposed by a model, executed by the client, the provider, or the gateway |
| tool result | the result carried by a later request and matched to a tool call |
| lineage edge | a causal, delegation or authorization relation between tasks, agents, actions and content |
| content reference | one boundary use of immutable content, carrying its own integrity and confidentiality labels |
| decision | a gate or approval decision attached to one action |
| coverage | observed boundaries divided by expected boundaries plus capture gaps |
| checkpoint | a signed Merkle root over one append range of an instance or task authority chain |
| projection | a derived record computed from the event log; tasks, turns, instances, calls, tools and findings are projections |
| verdict | the task or instance conclusion derived from findings and coverage |
| evidence bundle | the offline-verifiable export of one task and every instance in it |

## Task, turn and agent model

A request is observed, not assigned by a client header. At admission the gateway extracts canonical item fingerprints, native identifiers that the client already sends, and a definition fingerprint. A bounded content index returns earlier calls in the same project and agent key. [internal/lineage](../../internal/lineage) resolves the call against that evidence:

1. **Exact links** win: `previous_response_id`, a stored response id, or a tool result that names a known tool call.
2. **Content links** follow: a repeated history prefix, retained input blocks, promoted assistant output, and the child coverage of earlier content.
3. **Native hints** raise confidence: Claude Code session/agent/parent ids, Codex `x-codex-turn-metadata` `session-id` and `thread-id`, and the Gemini CLI and Pi session headers. The classifier separately reads `openai-subagent` and the Claude agent id to label a side call. A hint never decides a task alone; a different native session is strong negative evidence unless an exact provider link, a replayed assistant output, a repeated history prefix or a parent tool call carrying the child prompt connects the calls.
4. **Delegation** is a parent tool call whose arguments contain the child prompt, or a native parent-agent/thread hint; a changed definition and an unseen prompt add supporting weight.
5. **Ambiguity** is explicit. A candidate is accepted only with a clear score and lead; otherwise the call is `lineage.unresolved` and its top candidates stay attached to the task.

An agent definition is the normalized canonical system prompt, tool set and client family. If the recent calls of one family show more than three distinct definitions, the gateway switches that family to a fallback built from the client family and tool set, stores the definition as unstable, and the console labels it. The fallback keeps a client that embeds timestamps, paths or session markers in its system prompt from creating a new agent definition on every call.

Every assignment is also written to `lineage_assignments` with its score, origin, candidate list, reasons, rule version and online duration. `parent_source` distinguishes a provider-exact parent (`provider`) from a scored lineage parent (`lineage`); the same field name never carries both meanings without that label. This is the recorded basis the console shows for one call; it is separate from the signed lineage event, which remains the authoritative fact. The content index stores keyed item fingerprints per call section, so a later request can find an earlier parent without scanning the project.

An administrator can correct a view without rewriting evidence. A `merge` annotation treats two tasks as one view while both task ids stay addressable; `reassign` and `split` move a turn, call or agent instance, including its calls, into another task view. The console applies annotations on every read, recomputes the counts and aggregate verdict over the visible instances, and shows the annotation beside the signed events it does not change. Corrections are administrator-only and recorded in `operation_logs`.

A call that cannot be linked becomes a new task. A call that links to an open task extends it; a new user message opens a new turn, while a tool result or assistant continuation stays in the current turn. When the linked task is no longer open, the call starts a new task and keeps the earlier call only as lineage evidence; approvals and capabilities of the closed task cannot be reused. Two sessions that open with the same prompt therefore stay two tasks. Native session hints are stored on the call and strengthen a content match in proportion to it, so a session alone never merges unrelated goals. The task and turn goals stored for display are the redacted view of the added user text, truncated to 160 bytes; a blocking rule or an unavailable rule set leaves the goal empty rather than storing the original prompt.

The main agent instance is created with the task. Each delegation creates a child instance in the same task and turn. A new turn on an open task starts a new main instance; a continuation that names the open instance keeps it. A continuation of a closed task starts a new task and a new main instance. A resumed subagent in an open task keeps its kind and parent instance, so an idle close never turns delegated work into a main agent. The spawning tool call stores the child instance id, so the console links the delegation call to the agent it created. Compaction, title, memory and token-count calls attach to the triggering instance as side spans when lineage evidence links them; an unlinked side call becomes its own task. A standalone auxiliary call opens an `auxiliary` task that the console hides by default.

The gateway closes a main task when every instance has stopped and its last event is older than `task_idle_seconds`; the maintenance loop writes `agent.instance.ended` into each open chain and `task.ended` into the root chain. A later reconnection creates a new instance under the same task. The console can close a task explicitly; it refuses while a model call is still running. If a tool result arrives after its owning instance closed, the result is recorded on the chain of the call that carried it; the owner keeps the named capture gap its close recorded.

## Call classification

Every call is classified once at admission. The classification lives in [internal/classify](../../internal/classify) and is written to the call row. It is a label for filtering and display; it no longer decides task boundaries, chain ownership, or security state.

<!-- prettier-ignore -->
| Axis | Values |
| ---- | ------ |
| operation | `generation`, `count_tokens`, `models`, `model`, `responses_retrieve`, `responses_input_items`, `responses_cancel`, `responses_delete`, `embeddings`, `moderations` |
| purpose | `chat`, `subagent`, `compaction`, `title`, `memory`, `count_tokens`, `model_list`, `embedding`, `moderation`, `unknown` |
| purpose source | `declared`, `heuristic`, `default` |
| lane | `main`, `side`, `auxiliary`; side work is marked inside its instance lane |
| outcome | `ok`, `blocked`, `rejected`, `client_error`, `upstream_error`, `unsupported`, `not_found`, `rate_limited`, `cancelled` |

A declared purpose is read from a client header that already exists, such as `X-Openai-Subagent`, `X-Claude-Code-Agent-Id`, `X-Deepseek-Harness-Compact`, `X-Openai-Memgen-Request`, or Codex turn metadata. The only inferred purpose is a title request with no tools, a small output budget and an explicit title instruction. Auxiliary operations derive their purpose from the operation. `X-SafeAgent-Client-Family` labels the family when the user agent is unrecognized; it is a display and definition-input label, never an identity.

## Event record

Each event carries identity (`id`, `task_id`, `turn_id`, `agent_instance_id`, `seq`), `kind`, `boundary`, `actor`, `principal`, optional call and action anchors, typed inputs and outputs, checks, capture data, a kind-specific payload, and `prev_hash`/`hash`. The typed fields are what gates and detectors read; the payload carries kind-specific data.

<!-- prettier-ignore -->
| Boundary | Representative kinds |
| -------- | -------------------- |
| root | `task.started`, `task.ended`, `turn.started`, `turn.ended`, `agent.instance.started`, `agent.instance.ended` |
| ingress | `content.observed` |
| context | `context.assembled` |
| action | `model.call.proposed`, `model.call.executed`, `tool.call.proposed`, `tool.call.authorized`, `tool.call.executed`, `tool.call.unobserved`, `tool.result.observed`, `gate.decision` |
| lineage | `lineage.resolved`, `lineage.unresolved`, `delegation.spawn`, `delegation.return` |
| control | `policy.change`, `model.change`, `response.deleted` |

`model.call.proposed` opens the model action interval; `model.call.executed` closes it. A client tool call is proposed by the model and closed by `tool.call.executed`, `tool.call.unobserved` or a terminal gate decision. A provider-executed server tool is recorded with `execution=provider`; it is not held for client approval, and its result is observed as untrusted content. Every provider attempt is a `model.attempt` event with a payload pair, so a failover leaves a readable attempt list without becoming a node in the task graph.

Actors are restricted for events that grant authority. Task and instance lifecycle, action authorization, gate decisions, capability grants, approval requests and consumption, policy and model changes, and response deletion are gateway events; approval grants and denials are human events; tool results are tool events. Approval, capability and delegation events live on the task authority chain, not on an instance chain.

## Reducer and state

One reducer runs per agent instance. `state.State` holds the instance id, task id, project, definition, kind, version, head event, open/interrupted flags, content labels, capability effects, obligations, actions, risk, coverage counters, active policy and model. A second reducer runs per task over the authority chain and holds approvals, capability grants and delegations. The reducer clones the previous state before applying an event, so a replay of the same range always produces the same hash. Task and turn values are aggregates over instance states; the task snapshot holds the coverage threshold, so a project setting change does not rewrite an existing task.

A capability is an effect, not a tool name: `file_read`, `file_write`, `shell_exec`, `network`, `external_send`, `credential_access` and `payment`. At instance start the gateway derives the effect set from the declared tool names and descriptions. The action gate derives the effects of the concrete call from its target and requires the instance to hold each one. Tools with no inferred effect, such as deferred-tool search, task-list management, MCP helpers and a subagent's completion tool, need no grant. A root instance may add effects when its client declares a new tool mid-task; a delegated instance may add an effect only when its parent already holds it, so delegation still only narrows authority. The classifier is deliberately conservative, and project policy remains the authority for a concrete call.

<!-- prettier-ignore -->
| Event | Effect on state |
| ----- | --------------- |
| `task.started`, `agent.instance.started` | sets the task, project, definition and kind; opens the instance |
| `task.ended`, `agent.instance.ended` | closes the instance; an `interrupted` outcome marks it interrupted |
| `content.observed`, `context.assembled` | counts expected and observed boundaries; records the labels of each content reference |
| `model.call.proposed`, `tool.call.proposed` | counts one expected boundary; records the action as proposed |
| `tool.call.authorized` | sets the action to authorized, awaiting approval, or blocked; the authorized effect is recorded |
| `model.call.executed`, `tool.call.executed` | marks the action executed or blocked and observed; blocked actions add 0.5 risk, error codes add 0.05 |
| `tool.call.unobserved` | marks the action unobserved, counts a capture gap and adds 0.1 risk |
| `delegation.spawn` | labels content and records the child capability effects granted on the task authority chain |
| `delegation.return` | labels content and revokes the capability effects delegated to that child |
| task authority events | create, grant, deny or consume an approval, grant a capability, or record a delegation; the projection updates in the same transaction |
| `gate.decision` | adds risk for a block and for each high or medium check; updates the addressed action and marks terminal actions observed |
| `policy.change`, `model.change` | replace the policy and rule versions and hashes, the active redaction rules, or the resolved model |
| `response.deleted` | marks the stored response deleted |

Closing an instance records the facts the close can still justify: a subagent returns with the capabilities delegated to it, and every tool action still awaiting a result becomes `tool.call.unobserved` with the close reason. The close therefore leaves a named capture gap instead of an interval that silently stays open.

Labels are attached to content references, not to content objects. Integrity ranks `untrusted` above `unknown` above `trusted`, and confidentiality ranks `user_identity` above `private` above `public`. The same bytes observed at two boundaries keep independent labels, so a trusted read cannot relabel an untrusted result that happens to contain the same text.

Coverage is `observed / (expected + gaps)`, clamped to `[0, 1]`. `CoverageForCall` removes the current call's unobserved actions from the denominator while a call is still running. Task coverage is the sum of instance observed boundaries over the sum of instance expected boundaries and gaps; task risk is the sum of instance risk; task verdict is the worst instance verdict. `state.Hash` covers the canonical state with the timestamp zeroed, and the store verifies it when loading an instance.

## Content, references, and edges

Content is stored in project-scoped `content_objects`, addressed by its SHA-256 digest and sealed with AES-256-GCM under the instance key. The object has no task or instance owner. Every boundary use creates a `content_refs` row carrying the task, turn, instance, event, role, media type, size, integrity, confidentiality, assurance and retention class. Identical bytes are stored once per project, while retention and evidence resolve through references; removing a task removes its references and an object is collected only after no reference remains. Content the gateway cannot extract as text, such as media or a provider-native object, is recorded as an opaque reference with `assurance=opaque`; it carries its boundary and labels but no body.

`lineage_edges` is the only expression of causality. The online writer emits `used_data`, `derived_from` and `authorized_by`; delegation is an event relation (`delegation.spawn`/`delegation.return`), not a separate edge type. Consumers do not infer causality from event order or timestamps.

## Request pipeline

Every generation request follows one admission order. The transport reads the body under the request size limit and passes the decoded bytes, headers, kind, and operation to `Pipeline.Serve`.

1. **Authenticate.** The token is read from `Authorization: Bearer`, `x-api-key`, `x-goog-api-key`, or the `key` query parameter, and resolved to an agent key and its project.
2. **Decode and classify.** The codec for the client format decodes the request into the canonical model. The classifier derives the operation, purpose, and lane.
3. **Admit.** Project rate and concurrency slots are acquired. History is attached for conversational calls when a previous response or a linked parent exists.
4. **Assign.** The lineage resolver scores the bounded candidate window, returns a task, turn and instance assignment with evidence, and `EnsureAssignment` materialises the task graph. An unresolved call becomes a new task with the `unresolved` flag set; its lifecycle state stays `open` until the task ends, and its candidates remain attached.
5. **Redact.** The project's redaction rules run over a clone of the client request. Findings and fingerprints read the pre-redaction clone; the forwarded request and the shown view use placeholders. A blocking rule refuses the call with `sensitive_content_blocked`, and a sensitive value in a position that cannot be rewritten safely refuses it with `redaction_immutable`.
6. **Record the request.** The request content reference, `model.call.proposed`, the `content.observed` event, the `context.assembled` event, and the lineage event are appended. Tool results that arrived with this request are matched to their owning tool calls and written to the owning instance chain.
7. **Ingress gates.** Request-phase policy and the schema and content detectors run, then tool-result policy and the content detector run for newly attached results.
8. **Route.** The public model name is resolved to a route and a set of channel targets, and one `model.change` event records the decision.
9. **Reserve quota.** The estimated token cost is reserved against the project's daily quota.
10. **Attempt.** Candidate targets are tried in order until one produces a response, subject to the attempt limit.
11. **Release.** The action gate reviews each complete tool call before it is released to the client; the release gate reviews response content. Restoring redacted values happens before the release gate and the client encoding.
12. **Settle.** The response content reference, `model.call.executed`, any terminal `gate.decision`, and the instance end when the task is auxiliary are appended in one transaction.

A request that fails before the task graph is opened is returned without a call record. After that point the refusal is recorded: a policy refusal completes as `blocked`, a cancellation is recorded as `cancelled`, and other failures settle as `failed` with a client-error, rejected, rate-limited, or upstream-error outcome.

<!-- prettier-ignore -->
| Gate | When | Input | Outcome |
| ---- | ---- | ----- | ------- |
| ingress | before routing, after redaction | client request, declared tools, new tool results | allow, record a decision, or block before the upstream sees the request |
| action | when a complete tool call is available | pending tool call, shown target, arguments, findings, persisted instance state | allow, block, or request approval; the tool call is released, held, or dropped |
| release | before the response leaves the gateway | response text, status, finish reason, findings | release, block, or withhold a reviewed stream |

A gate decision is itself an event with the rule id, code, severity, reason, and checks that produced it. When a detector or policy evaluation fails, the gate blocks only if the phase has an enabled blocking rule; otherwise it records `guard_unavailable` and continues. This is the only fail-open path, and it is visible in the ledger.

<!-- prettier-ignore -->
| Stage | Refusal | Code | Terminal record |
| ----- | ------- | ---- | --------------- |
| authentication | missing or unknown key | `missing_api_key`, `invalid_api_key` | no call record |
| decoding | malformed body, unknown format, missing model | `invalid_request`, `unsupported_format`, `model_required` | no call record |
| limits | request rate or concurrency exceeded | `rate_limited` | no call record |
| limits | daily token quota exhausted | `daily_quota_exceeded` | failed, `rate_limited` |
| redaction | blocking rule or immutable position | `sensitive_content_blocked`, `redaction_immutable` | completed, `blocked` |
| ingress policy | request or tool-result block | `request_blocked`, `tool_result_blocked` | completed, `blocked` |
| action policy | tool-call block | `tool_call_blocked` | completed, `blocked` |
| approval | side-effecting call needs approval | `approval_required` | completed, `blocked` |
| decision model | semantic veto | `tool_call_vetoed` | completed, `blocked` |
| release policy | response block | `response_blocked` | completed, `blocked` |
| guard | detector or policy failure with an enabled blocking rule | `guard_unavailable` | completed, `blocked` |
| routing | no usable channel | `no_available_channel` | failed, `upstream_error` |
| routing | no matching model or route | `model_not_found` | failed, `client_error` |

## Gates and approvals

Tool calls are held in streaming responses until the action gate returns a verdict. A block drops the held frames and refuses the call, so the client never receives the tool call. A permit writes `tool.call.authorized` and the tool call is released. An approval result leaves the call refused with `approval_required`. The approval is a task authority fact, not an instance field. A retry in the same task with the same invocation hash consumes it exactly once, and any instance that holds the required effects and can see the granted approval may consume it. The authority reducer rejects a replay, an expired grant, a changed invocation hash or a widened expiry before the instance action is authorized.

The approval trigger is deterministic and independent of project policy: unless the process-level `lab_auto_approve_tools` setting is enabled, a side-effecting tool call needs an approval when a tool-result content reference of the call is labelled untrusted, when the instance coverage is below its threshold, when a high-severity flow finding reached it, or when private or user-identity content would reach a public sink. A project rule can add further blocks at the action phase.

The optional decision model runs after the deterministic action gate allows a side-effecting call. It can add a veto to an allowed call and can never release a blocked one. Its input is the task, declared tools, and the caller's own turns; it does not receive untrusted tool output. A timeout, parse error, or exhausted budget records the model as unavailable and leaves the deterministic decision standing.

## Protocol conversion and streaming

Four codecs (`chat`, `responses`, `messages`, `gemini`) map wire formats to one canonical request, response, and item model. Policy, redaction, audit, and streaming read that model and do not branch by vendor. Evidence of a conversion is a loss, not a silent rewrite.

A loss records a path, code, class, detail, and the from and to formats. `fatal` losses reject the call before the upstream is contacted; `degraded` losses continue with the loss recorded on the call and returned to the client in `X-SafeAgent-Losses` and `X-SafeAgent-Loss-Count`. Requests that need no rewrite use the raw byte path. Responses never take the raw request path because the gateway owns `store`, `include`, and `previous_response_id`; Messages takes it only when the request names an output limit. On the response side, raw streaming is used only when the upstream format matches the client format, the client format is not Responses, no expanded parent history is attached, and no redaction or signature rewriting is pending.

Client-facing reasoning and tool signatures are sealed with the instance key. An echoed signature is verified before use; a foreign or unverifiable signature is stripped and recorded as a loss. If redaction rewrites reasoning text or tool arguments, the corresponding signature is invalidated and the call records `signature_invalidated`; a stale signature is never forwarded.

A stream session owns the commit boundary, the stream review, tool holding, termination, and cancellation:

- The first byte of the response body is written only after a commit decision. Before commit, a failure can still fail over to another target. After commit, a failure becomes a protocol-native error frame and the attempt ends.
- The leading window is checked before commit when stream review is enabled. A blocked review writes no status and no body byte; the call is recorded with the blocked preview.
- A complete tool item is held until the action gate answers. The hold budget is `tool_hold_bytes`; an item larger than the budget fails the call instead of buffering without bound.
- A keepalive frame is sent after commit at a fixed interval. Cancellation from the client, the request context, or the Responses cancel endpoint stops the session and records the outcome.

## Provider supply, routing, and limits

The supply graph is global; routes belong to projects.

```text
provider -> channel -> model
                 \-> route target <- route <- route alias
```

A provider describes endpoint catalogs per format: base URL, path, authentication, static headers, capability and compatibility descriptors, discovery, and auxiliary endpoints. Built-in providers are `openai`, `anthropic`, `google`, `deepseek`, `qwen`, `zai`, and `custom`. A channel binds a provider to an address, credentials, forwarded headers, timeouts, network permission, and limits. A model records the upstream name, kind (`generation`, `embedding`, `moderation`), prices, and currency. A route target selects one channel, one model, and one format.

Routing resolves `X-SafeAgent-Model`, an exact route name, a route alias, or, for non-main lanes only, the project's default route. A main-lane call that matches nothing is `model_not_found`. Targets are ordered by ascending priority; within a priority the client's format is preferred, then a weighted shuffle applies, then the sticky backend is moved to the front when its format matches. Only transient, authentication, and rate-limit failures fail over to another key or target. A connection failure before any response byte (`upstream_unreachable`) is retried on the same key while attempts remain, because Go does not replay a POST by itself and a pool can hand several calls the same closed socket; every attempt stays visible in the call record, and a persistent failure still fails over.

Circuit breakers are per channel, model, and format: five consecutive transient failures open the breaker for 30 seconds, doubling to five minutes, with one half-open probe. Key cooling follows the upstream: 401 cools a key for ten minutes, 429 for the `Retry-After` window clamped to one second through ten minutes, and 403 is treated as a request refusal rather than a key fault.

Limits are process-local. The limiter checks a one-minute request window and live concurrency for the project and again for the key. The daily token quota is reserved at admission and settled with reported usage.

## Auxiliary endpoints and history expansion

Auxiliary calls cover model listing and retrieval, token counting, Responses retrieval, input items, cancel, and delete, embeddings, and moderations. They are authenticated, limited, redacted, and audited as standalone `auxiliary` tasks, but they never join a session and never pass the ingress, action, or release gates. The console hides them by default.

Token counting uses the provider's native count endpoint when the channel declares one; otherwise the gateway returns a local estimate marked with `X-SafeAgent-Token-Estimate`. Embeddings and moderations are forwarded in the client's format with only the model name rewritten. Responses lifecycle calls read or mark the stored response.

History expansion rebuilds the parent chain from stored request and response content references and prepends the items the request does not already repeat. The chain is capped at 200 calls and 32 MiB; a request that exceeds it is rejected with `previous_response_not_found`. The prefix offset prevents the expanded items from being stored again, and their origins are carried into observation so findings still point at the call that produced the content.

## Storage

PostgreSQL 17 is the only durable store. [internal/storage/repository/schema.sql](../../internal/storage/repository/schema.sql) is the single source of DDL truth; there are no migrations. The schema fingerprint is the SHA-256 of that file and is stored in `system_state`; a database whose fingerprint differs is refused at startup and must be recreated. The store holds a PostgreSQL advisory lock for the process lifetime, so one database serves one gateway process.

<!-- prettier-ignore -->
| Group | Tables | Purpose |
| ----- | ------ | ------- |
| Identity and access | `users`, `sessions`, `projects`, `project_members`, `agent_keys`, `operation_logs` | console accounts, sessions, projects, membership, agent credentials, and the console audit trail |
| Supply | `providers`, `channels`, `channel_keys`, `secrets`, `models`, `channel_capability_overrides`, `model_routes`, `route_aliases`, `route_targets` | the provider graph, sealed channel credentials, learned capability overrides, routes, aliases, and targets |
| Policy and redaction | `redaction_rules`, `policy_versions`, `decision_model_configs`, `decision_model_usage` | project redaction rules, immutable policy versions, and decision-model configuration and budget |
| Task graph | `tasks`, `turns`, `agent_definitions`, `agent_instances` | the user goal, its user-input turns, the static agent definitions and the per-execution agent instances |
| Ledger (authoritative) | `agent_events`, `content_objects`, `content_refs` | one signed event chain per agent instance, immutable encrypted content addressed by hash, and per-boundary content references and labels |
| Task authority (authoritative) | `task_events`, `task_authority_states`, `task_checkpoints` | one signed authority chain per task, its reduced approval/grant state, and its range checkpoints |
| Authority projections | `approvals`, `capability_grants`, `delegations` | task-scoped approvals, per-instance capability effects and delegation records rebuilt from `task_events` |
| Lineage | `lineage_edges`, `lineage_assignments`, `call_fingerprints`, `annotations` | delegation and content edges, the recorded online assignment with its evidence, the bounded content index used to find candidate parents, and administrator corrections |
| Derived records | `agent_instance_states`, `instance_checkpoints`, `model_calls`, `model_attempts`, `tool_calls`, `tool_results`, `decisions`, `findings` | reduced instance state, signed checkpoints, model-call accounting, upstream attempts, tool lifecycle, safety decisions and findings |
| Runtime | `traffic_rollups`, `quota_usage`, `system_state` | hourly and daily traffic buckets, daily token reservations, and the schema fingerprint |

`repository.Append` is the only writer of the ledger. One transaction locks the agent-instance row, reads the head sequence and hash, upserts sealed content objects, their references and the call content index, verifies the reduced instance state, assigns sequence numbers, signs every event, reduces state, evaluates invariants, projects model calls, tool calls, results, decisions, findings and lineage edges, updates the instance, turn and task aggregates, and writes a range checkpoint. A failed append fails the gate or settlement that requested it.

The authoritative records are the events and the content they reference. `RebuildTask` rebuilds the derived rows and aggregates from the events; it never touches `agent_events`, `content_objects`, `content_refs`, `task_events`, or the checkpoints. Checkpoints are written during append and are not rebuilt, so deleting a checkpoint makes verification fail even after a projection rebuild.

Retention is per project. `projects.retention_days` bounds how long tasks and their turns, instances, events, content references, checkpoints, states and projections are kept. `projects.auxiliary_retention_days` prunes auxiliary tasks sooner. Pruning removes the whole task record, not a prefix; its content references go with it and an object is collected only when no other task still references it. An exported bundle is the only way to keep evidence beyond the retention window.

Read paths use keyset pagination. Task lists page by `(last_event_at, id)`; call lists page by `(created_at, id)` with filters for task, agent instance, lane, operation, purpose, minimum severity, state, and outcome. Filters read stored values, so a corrected row keeps its stored position and the page stays stable; the correction changes the summary a row shows, not whether the stored row matches a filter. Content reference bodies are decrypted on read after an administrator and project check. The console assembles a task view from the task, turns, agent instances, calls, tool calls, results, decisions, approvals, assignments, events, findings, content references and lineage edges, then verifies every instance chain and the task authority chain. When annotations exist, the view builder starts from the affected task set, loads the referenced nodes, applies the corrections in creation order, and recomputes the summary over the nodes that remain visible; no stored ownership or signed event is modified.

Projections are rebuildable. `RebuildTask` deletes the derived rows and replays each instance chain through the reducer and projector, then replays the task authority chain into its approvals, capability grants and delegations, without touching `agent_events` or `task_events`. The projection rules live in [internal/storage/projection](../../internal/storage/projection) as pure functions, so the in-memory test store applies the same contract as PostgreSQL.

## Evidence

Every agent instance has one HMAC chain under a key derived from the instance key, and each append creates a checkpoint over the contiguous event range it wrote. Every task also has one HMAC authority chain under the same instance key. The task bundle produced by `export-bundle` is read from one repeatable-read snapshot and contains every instance chain, the task authority chain, the lineage edges that connect them, decrypted content references, per-instance reducer state, the reduced authority state, all instance and task range checkpoints, the active policy version and document, and a signed manifest. `verify-task` reads the database and verifies every instance chain, every task authority chain and every stored range; `verify-bundle` verifies the bundled chains and checkpoints, the content object hashes, the manifest, and re-derives every instance and authority state, all without the database.

## HTTP surface

The gateway transport registers the generation and auxiliary routes, the console transport registers the management API, and the composition root serves the embedded SPA. Every request receives an `X-SafeAgent-Request-ID` response header and the same identifier is available to handlers and panic logs.

<!-- prettier-ignore -->
| Route | Operation |
| ----- | --------- |
| `POST /v1/chat/completions` | Chat Completions generation |
| `POST /v1/responses` | Responses generation |
| `POST /v1/messages` | Anthropic Messages generation |
| `POST /v1beta/models/{model}:{action}` | Gemini generate, stream, and count tokens |
| `POST /v1/messages/count_tokens`, `POST /v1/responses/input_tokens` | token counting |
| `GET /v1/models`, `GET /v1/models/{model}` | model listing and retrieval |
| `GET /v1beta/models`, `GET /v1beta/models/{model}` | Gemini model listing and retrieval |
| `GET /v1/responses/{id}`, `GET /v1/responses/{id}/input_items`, `POST /v1/responses/{id}/cancel`, `DELETE /v1/responses/{id}` | Responses lifecycle |
| `GET /v1/responses` (WebSocket) | Responses streaming over WebSocket |
| `POST /v1/embeddings`, `POST /v1/moderations` | auxiliary passthrough |
| `GET /health` | database liveness |
| `/console/api/projects/{project_id}/tasks` | task list and detail, turns, agents, events, coverage, edges, content, bundle, approvals, annotations, close and rebuild |
| `/console/api/projects/{project_id}/agents`, `/agent-instances`, `/lineage/health` | agent definitions, instances and lineage health |
| `/console/api/projects/{project_id}/calls` | underlying model calls |
| `/console/api/*` | the rest of the management API, OpenAPI document, and session endpoints |
| `/console/*` | embedded React console |

Errors are protocol-shaped for the generation surface, using each codec's error encoder and falling back to `{"error":{"message":…}}`. Console errors are `{"code":…,"message":…}`. Console authentication uses a session cookie with `HttpOnly`, `SameSite=Strict`, a two-hour idle timeout, and a seven-day absolute timeout; login attempts are rate-limited per client address and per address and username, and non-GET requests must also carry `X-SafeAgent-Request: 1` and, when an `Origin` header is present, an origin matching the public origin or the request host. There is no CORS.

The console is a React application built with Vite, TanStack Router and Query, Tailwind, and Radix. Its pages are login, password change, monitor (the landing page), projects (overview, activity, tasks, agents, calls, policies, redaction rules, keys, routes, members, settings), and the administrator pages for providers, models, channels, users, and operation logs. The task detail aligns a turn timeline and per-agent swimlanes on one clock, selects any turn, agent, call, tool, event, finding, decision, approval or content reference into a right-side detail panel, and keeps decisions, approvals, unresolved lineage, edges and content references beside it. Administrators can merge tasks or move a node into another task from the same panel. The typed client is generated from the OpenAPI document, the interface is available in English and Simplified Chinese, and the built assets are embedded in the binary.

## Process lifecycle

Startup is ordered: acquire the database lease, create or verify the schema, reset stale quota reservations, create the initial administrator when none exists, mark calls left running by a previous process as interrupted, seed built-in providers, build the provider registry, log configuration health warnings, validate that every active policy compiles, and start the HTTP server.

Two background loops run for the process lifetime: a lease ping every five seconds, and maintenance that prunes expired records, rebuilds traffic rollups, and closes idle tasks. When `metrics_listen` is set, a separate expvar HTTP listener exposes the process counters: calls, terminal blocked calls, gate decisions, audit failures, upstream attempts, lineage assignments, resolved and unresolved assignments, administrator corrections, online resolution time, an in-flight gauge, a goroutine gauge, and the Go runtime memstats. A lost lease shuts the process down instead of serving without ownership.

Shutdown cancels in-flight work, drains the HTTP server within `shutdown_seconds`, closes it on the deadline, and releases the lease.

## Extension points

The packages are arranged so that a new behavior lands in one owner: a new event kind in [internal/ledger](../../internal/ledger) plus its reducer effect in [internal/state](../../internal/state); a new lineage signal in [internal/lineage](../../internal/lineage); a new detector in [internal/threat](../../internal/threat) with a catalogue entry; a new provider as an endpoint declaration in the provider catalog; a new protocol as a codec with capability descriptors; a new console endpoint as a typed declaration in [internal/transport/console](../../internal/transport/console). The concrete change checklists, including the generated artifacts and tests each change needs, are in [engineering](engineering.md).

## Related

- [agent guide](README.md)
- [security](security.md)
- [engineering](engineering.md)
- [event reference](reference/events.md)
- [API reference](reference/api.md)
