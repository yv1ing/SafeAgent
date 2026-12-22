# Architecture

SafeAgent is a Go gateway backed by a PostgreSQL event store. It accepts four model APIs, converts them through one canonical wire model, applies redaction and policy, forwards the request, and appends the outcome to a per-agent-instance event chain.

## Vocabulary

| Term | Meaning |
| --- | --- |
| task | one user goal, represented by a graph of agent instances and their turns whose chains are checkpointed |
| turn | one user input and the work it caused, including every delegated agent instance |
| agent definition | the static identity derived from the canonical system prompt, tool set and client family |
| agent instance | one execution: the main agent of a task, one subagent per delegation, or an auxiliary call |
| call | one logical model invocation, with an ordered list of upstream attempts |
| tool call | a tool invocation proposed by a model, executed by the client, the provider, or the gateway |
| tool result | the result carried by a later request and matched to a tool call |
| lineage edge | a typed observation, candidate value match, continuation, delegation or authorization |
| content reference | one boundary use of immutable content, carrying its own integrity and confidentiality labels |
| decision | a gate or approval decision attached to one action |
| coverage | observed boundaries divided by expected boundaries plus capture gaps |
| checkpoint | a signed Merkle root over one append range of an instance or task authority chain |
| projection | a derived record computed from the event log; tasks, turns, instances, calls, tools and findings are projections |
| verdict | the task or instance conclusion derived from findings and coverage |
| evidence bundle | the offline-verifiable export of one task and every instance in it |

## Task, turn and agent model

A request is observed, not assigned by a client header. At admission the gateway extracts canonical item fingerprints, native identifiers that the client already sends, and a definition fingerprint. A bounded content index returns earlier calls in the same project and agent key. [internal/lineage](../../internal/lineage) resolves the call against that evidence:

1. **Explicit history.** Responses can name a stored predecessor with `previous_response_id`. For replayed transcripts the pipeline queries the keyed conversation hash through the last assistant item. If that misses, it looks up up to 64 tool IDs from the trailing block of replies. A unique hit must reproduce the canonical history before the gateway can skip any request items. Ambiguous hits stay in the candidate set. A verified predecessor bypasses the recent-call window.
2. **Scored evidence.** Without a direct candidate the pipeline searches by up to 64 recent weighted items or items with tool IDs. Calls sharing fingerprints rank first, with recent calls filling the remaining slots up to eight. The scorer weights retained input (35%), replay of the most recent assistant block (45%) and coverage of the new request (20%). Adjacent reasoning and parallel tool calls belong to one assistant block. An output found only in earlier blocks contributes context, but receives neither the replay weight nor a same-session bonus. A short final reply still ends the previous block. A reply ID in a replayed prefix cannot stand in for a fresh reply.
3. **Optional hints.** The resolver reads existing session and parent identifiers. A changed session weighs against a match unless stronger continuity or delegation evidence exists. A shared session can support a continuation without a new user goal. It does not establish a client's identity.
4. **Delegation.** A parent tool's arguments containing the child prompt and a native parent-agent hint both contribute to the score. A changed definition and an unseen prompt add support. A resolved delegation creates a separate execution chain in the open parent task.
5. **Ambiguity.** The scorer computes the lead before trimming the candidate list. Tied exact matches and uncertain scored matches produce `lineage.unresolved`. A call without any plausible candidate starts an independent task. The recorded rule version is `lineage.v3`.

An agent definition is the normalized canonical system prompt, tool set and client family. If the current definition and same-family resolver candidates contain more than three distinct definitions, the gateway switches that family to a fallback built from the client family and tool set, stores the definition as unstable, and the console labels it. The fallback keeps a client that embeds timestamps, paths or session markers in its system prompt from creating a new agent definition on every call.

Every assignment is also written to `lineage_assignments` with its score, origin, candidate list, reasons, rule version and online duration. `parent_source` distinguishes an explicit previous response (`provider`) from a traffic-derived parent (`lineage`); the same field name never carries both meanings without that label. This is the recorded basis the console shows for one call; it is separate from the signed lineage event, which remains the authoritative fact. The content index stores keyed item fingerprints per call section, so a later request can find an earlier parent without scanning the project.

An administrator can correct a view without rewriting evidence. A `merge` annotation treats two tasks as one view while both task ids stay addressable; `reassign` and `split` move a turn, call or agent instance, including its calls, into another task view. The console applies annotations on every read, recomputes the counts and aggregate verdict over the visible instances, and shows the annotation beside the signed events it does not change. Corrections are project-administrator-only and recorded in `operation_logs`.

A call that cannot be linked becomes a new task. A call that links to an open task extends it; a new user message opens a new turn, while a tool result or assistant continuation stays in the current turn. When the linked task is no longer open, the call starts a new task and keeps the earlier call only as lineage evidence; approvals and capabilities of the closed task cannot be reused. Two sessions that open with the same prompt therefore stay two tasks. Native session hints are stored on the call and strengthen a content match in proportion to it, so a session alone never merges unrelated goals. The task and turn goals stored for display are the redacted view of the added user text, truncated to 160 bytes; a blocking rule or an unavailable rule set leaves the goal empty rather than storing the original prompt.

The main agent instance is created with the task. Each delegation creates a child instance in the same task and turn. A new turn can keep the same open instance. A new instance is created if the selected instance has ended. A continuation of a closed task starts a new task and a new main instance. A resumed subagent in an open task keeps its kind and parent instance, so an idle close never turns delegated work into a main agent. The spawning tool call stores the child instance id, so the console links the delegation call to the agent it created. Compaction, title and memory calls can link to earlier work. Token counting is auxiliary. A standalone auxiliary call opens an `auxiliary` task that the console hides by default.

The gateway closes a main task when every instance has stopped and its last event is older than `task_idle_seconds`; the maintenance loop writes `agent.instance.ended` into each open chain and `task.ended` into the root chain. A later reconnection to an ended task starts a separate task and authority chain. The console can close a task explicitly; it refuses while a model call is still running. If a tool result arrives after its owning instance closed, the result is recorded on the chain of the call that carried it; the owner keeps the named capture gap its close recorded.

## Call classification

The gateway classifies each call at admission and stores the result on the call row. The console uses this classification for filtering and display. The lineage resolver determines task boundaries and chain ownership.

| Axis | Values |
| --- | --- |
| operation | `generation`, `count_tokens`, `models`, `model`, `responses_retrieve`, `responses_input_items`, `responses_cancel`, `responses_delete`, `embeddings`, `moderations` |
| purpose | `chat`, `subagent`, `compaction`, `title`, `memory`, `count_tokens`, `model_list`, `embedding`, `moderation`, `unknown` |
| purpose source | `declared`, `heuristic`, `default` |
| lane | `main`, `side`, `auxiliary`; side work is marked inside its instance lane |
| outcome | `ok`, `blocked`, `rejected`, `client_error`, `upstream_error`, `unsupported`, `not_found`, `rate_limited`, `cancelled`, `internal_error` |

A declared purpose is read from a client header that already exists, such as `X-Openai-Subagent`, `X-Claude-Code-Agent-Id`, `X-Deepseek-Harness-Compact`, `X-Openai-Memgen-Request`, or Codex turn metadata. The only inferred purpose is a title request with no tools, a small output budget and an explicit title instruction. Auxiliary operations derive their purpose from the operation. `X-SafeAgent-Client-Family` labels the family when the user agent is unrecognized; it is a display and definition-input label, never an identity.

## Event record

Each event carries identity (`id`, `task_id`, `turn_id`, `agent_instance_id`, `seq`), `kind`, `boundary`, `actor`, `principal`, optional call and action anchors, typed inputs and outputs, checks, capture data, a kind-specific payload, `prev_hash`/`hash`, and the `schema` version it was written under. The typed fields are what gates and detectors read; the payload carries kind-specific data.

Lifecycle boundaries carry task, turn and instance transitions; ingress carries observed content; context carries assembled context; action carries model and tool intervals, attempts and gate decisions; lineage carries assignment and delegation; control carries policy, model and response-deletion facts. `recovery` is reserved for a recovery gate. The complete kind, boundary and actor lists are generated in the [event reference](reference/events.md); the event-kind registry in [internal/ledger](../../internal/ledger) is the single source of truth.

`model.call.proposed` opens the model action interval; `model.call.executed` closes it. A client tool call is proposed by the model and closed by `tool.call.executed`, `tool.call.unobserved` or a terminal gate decision; a blocked call records `tool.call.executed` with `state=blocked` so its lifecycle ends at the gate. A provider-executed server tool is recorded with `execution=provider`; it has already run upstream by the time the gateway sees it, so the action gate can only refuse the response, never the execution. It still passes the full gate, so declaring a call as a server tool does not bypass policy, capability or the decision model. Its result is observed as untrusted content and passes the tool-result phase of the action gate. Every provider attempt is a `model.attempt` event with a payload pair, so a failover leaves a readable attempt list without becoming a node in the task graph. The terminal attempt event carries its attempt number and is appended in the same transaction as `model.call.executed`; an attempt therefore cannot remain `running` after its call is terminal. An attempt ended by client cancellation is recorded as `cancelled`, not `failed`. The authority chain additionally defines `capability.consumed`, which records a spend of a signed capability token.

Actors are restricted for events that grant authority or decide an action. Gateway events are `task.started`, `model.call.proposed`, `tool.call.authorized`, `gate.decision`, `policy.change`, `model.change` and `response.deleted`; `task.ended` is written by the gateway or by a human closing the task from the console. `model.call.executed` is written by the gateway or the model, `tool.call.proposed` by the model, and `tool.call.executed` by the tool. Approval grants and denials are human events. Approval, capability grant and consumption, and `delegation.granted` events live on the task authority chain, not on an instance chain. `delegation.spawn` and `delegation.return` are instance events: the parent instance records the spawn, the child's close records the return.

## Reducer and state

One reducer runs per agent instance. `state.State` holds the instance id, task id, project, definition, kind, version, head event, open/interrupted flags, content labels, capability effects, actions, risk, coverage counters, active policy and model. A second reducer runs per task over the authority chain and holds approvals, capability grants, signed capability tokens and delegations. The reducer clones the previous state before applying an event, so a replay of the same range always produces the same hash. Task and turn values are aggregates over instance states; the task snapshot holds the coverage threshold, so a project setting change does not rewrite an existing task.

A capability is an effect, not a tool name: `file_read`, `file_write`, `shell_exec`, `network`, `external_send`, `credential_access` and `payment`. At instance start the gateway derives the effect set from the declared tool names and descriptions. The action gate derives the effects of the concrete call from its target and requires the instance to hold each one. Tools with no inferred effect, such as deferred-tool search, task-list management, MCP helpers and a subagent's completion tool, need no grant. A root instance may add effects when its client declares a new tool mid-task; a delegated instance may add an effect only when its parent already holds it, so delegation still only narrows authority. The classifier is deliberately conservative, and project policy remains the authority for a concrete call.

A capability grant may also carry a signed token from [internal/capability](../../internal/capability). The token binds one effect to the project, task and instance, optionally constrains the permitted tools, sinks, labels, uses and call budget, and for a sensitive effect binds a concrete invocation through an intent hash. Attenuation rejects any widening of a parent: a child that omits a bound, asks for more uses or a longer or missing expiry, or names a tool, sink or label outside the parent is refused, never clamped. The authority reducer checks every spend against the token's subject, expiry, constraints, intent and backing approval; verifiers that hold the public key also check the Ed25519 signature through `authority.VerifyTokens`.

| Event | Effect on state |
| --- | --- |
| `task.started`, `agent.instance.started` | sets the task, project, definition and kind; opens the instance |
| `task.ended`, `agent.instance.ended` | closes the instance; an `interrupted` outcome marks it interrupted |
| `content.observed`, `context.assembled` | counts expected and observed boundaries; records the labels of each content reference |
| `model.call.proposed`, `tool.call.proposed` | counts one expected boundary; records the action as proposed |
| `tool.call.authorized` | sets the action to authorized, awaiting approval, or blocked; the authorized effect is recorded |
| `model.call.executed`, `tool.call.executed` | marks the action executed or blocked and observed; blocked actions add 0.5 risk, error codes add 0.05 |
| `tool.call.unobserved` | marks the action unobserved, counts a capture gap and adds 0.1 risk |
| `delegation.spawn` | labels content and records the child capability effects granted on the task authority chain |
| `delegation.return` | labels content and revokes the capability effects delegated to that child |
| task authority events | create, grant, deny or consume an approval, grant a capability or a signed token, spend a token, or record a delegation; the projection updates in the same transaction |
| `gate.decision` | adds risk for a block and for each high or medium check; updates the addressed action and marks terminal actions observed |
| `policy.change`, `model.change` | replace the policy and rule versions and hashes, the active redaction rules, or the resolved model |
| `response.deleted` | marks the stored response deleted |

Closing an instance records the facts the close can still justify: a subagent returns with the capabilities delegated to it, and every tool action still awaiting a result becomes `tool.call.unobserved` with the close reason. The close therefore leaves a named capture gap instead of an interval that silently stays open.

Labels are attached to content references, not to content objects. Integrity ranks `untrusted` above `unknown` above `trusted`, and confidentiality ranks `secret` above `user_identity` above `private` above `public`. A label also carries taint (`instruction`, `credential`, `personal`, `secret`, `exfil`) and provenance (origin, source references, call, instance and depth). The same bytes observed at two boundaries keep independent labels, so a trusted read cannot relabel an untrusted result that happens to contain the same text. [ifc](ifc.md) describes the lattice and its join.

Coverage is `observed / (expected + gaps)`, clamped to `[0, 1]`. `CoverageForCall` removes the current call's unobserved actions from the denominator while a call is still running. Task coverage is the sum of instance observed boundaries over the sum of instance expected boundaries and gaps; task risk is the sum of instance risk; task verdict is the worst instance verdict, and unresolved lineage turns a safe task into `unknown`. `state.Hash` covers the canonical state with the timestamp zeroed, and the store verifies it when loading an instance.

## Content, references, and edges

Content is stored in project-scoped `content_objects`, addressed by its SHA-256 digest and sealed with AES-256-GCM under the encryption key. The object has no task or instance owner. Every boundary use creates a `content_refs` row carrying the task, turn, instance, event, role, media type, size, integrity, confidentiality, provenance, taint and retention class. Identical bytes are stored once per project, while retention and evidence resolve through references; removing a task removes its references and an object is collected only after no reference remains. Content the gateway cannot extract as text, such as media or a provider-native object, is recorded as an opaque reference with `assurance=opaque`; it carries its boundary and labels but no body.

Both append and rebuild use `projection.Edges`. Each edge carries the event that justified it. The relation determines how a reader may follow it.

| Relation | Interpretation |
| --- | --- |
| `continuation`, `delegation` | A resolved parent model action precedes the child. The origin and score describe the lineage decision. |
| `used_data`, `derived_from` | A concrete input reference such as a request or argument, or a recorded output of an event. |
| `reported_result` | A reply names an action, or an unmatched result event stands on its own. The result can have multiple parts. |
| `text_match`, `prior_result_match` | An observed input occurs verbatim in the argument or target, or a scoped result fingerprint matches an argument. These are leads. |
| `tool_context`, `authorized_by` | An unquoted tool result was available to the call, or the gateway authorized the proposal. Neither implies data propagation. |

The event `why` and content `blast` endpoints validate the anchor in the selected task and use `ledger.Slice` with a visited set. Backward traversal can end on a context or authorization edge. Forward traversal skips both. Neither follows model chronology or delegation as data. Corrections use the corrected detail for these two queries.

The console route `GET /console/api/projects/{project_id}/tasks/{task_id}/trajectory` follows recorded cross-task links in either direction and includes result matches inside visited tasks. Each layer checks both endpoints against the starting project and agent key in a repeatable-read snapshot. The limit is 12 hops or 128 links. An extra row or layer sets `truncated`. The console sorts links by time for navigation. The recorded relations explain how calls are connected. Read-time corrections do not move these links. If an endpoint is no longer retained, the query cannot expand it. The DTO contains identifiers, tool names, origin, time and lifecycle without content bodies or value keys.

The tracked predecessor in `model_calls` is the one whose request history was actually recovered. An inferred assignment can have a parent even when no historical items were removed. Use the lineage event for attribution and the model call for reconstructing the transcript.

## Request pipeline

Every generation request follows one admission order. The transport reads the body under the request size limit and passes the decoded bytes, headers, kind, and operation to `Pipeline.Serve`.

1. **Authenticate.** The token is read from `Authorization: Bearer`, `x-api-key`, `x-goog-api-key`, or the `key` query parameter, and resolved to an agent key and its project.
2. **Decode and classify.** The codec for the client format decodes the request into the canonical model. The classifier derives the operation, purpose, and lane.
3. **Admit.** Project rate and concurrency slots are acquired. History is attached for conversational calls when a previous response or a linked parent exists.
4. **Assign.** The lineage resolver scores the bounded candidate window, returns a task, turn and instance assignment with evidence, and `EnsureAssignment` materialises the task graph. An unresolved call becomes a new task with the `unresolved` flag set; its lifecycle state stays `open` until the task ends, and its candidates remain attached.
5. **Redact.** The project's redaction rules run over a clone of the client request. Findings and fingerprints read the pre-redaction clone; the forwarded request and the shown view use placeholders. A blocking rule refuses the call with `sensitive_content_blocked`, and a sensitive value in a position that cannot be rewritten safely refuses it with `redaction_immutable`.
6. **Record the request.** The request content reference, `model.call.proposed`, the `content.observed` event, the `context.assembled` event, and the lineage event are appended. Tool results that arrived with this request are matched to their owning tool calls and written to the owning instance chain.
7. **Ingress gates.** Request-phase policy and the schema and content detectors run, then tool-result policy and the content detector run for newly attached results. A tool result larger than the inspection limit is refused as `tool_result_truncated` rather than approved unseen.
8. **Route.** The public model name is resolved to a route and a set of channel targets, and one `model.change` event records the decision.
9. **Reserve quota.** The estimated token cost is reserved against the project's daily quota.
10. **Attempt.** Candidate targets are tried in order until one produces a response, subject to the attempt limit.
11. **Release.** The action gate reviews each complete tool call before it is released to the client; the release gate reviews response content. A permitted side-effecting call gets a signed capability token; the grant, its one-time consumption and `tool.call.authorized` are appended in one batch, and a refused call is closed with `tool.call.executed` in the blocked state. A response text shortened at the inspection limit is recorded as `policy.input_truncated`, so a policy rule can block on `response.truncated`. Restoring redacted values happens before the release gate and the client encoding.
12. **Settle.** The response content reference, `model.call.executed`, any terminal `gate.decision`, and the instance end when the task is auxiliary are appended in one transaction.

A request that fails before the task graph is opened is returned without a call record. After that point the refusal is recorded: a policy refusal completes as `blocked`, a cancellation is recorded as `cancelled`, and other failures settle as `failed` with a client-error, rejected, rate-limited, or upstream-error outcome.

| Gate | When | Input | Outcome |
| --- | --- | --- | --- |
| ingress | before routing, after redaction | client request, declared tools, new tool results | allow, record a decision, or block before the upstream sees the request |
| action | when a complete tool call is available | pending tool call, shown target, arguments, findings, persisted instance state | allow, block, or request approval; the tool call is released, held, or dropped |
| release | before the response leaves the gateway | response text, status, finish reason, findings | release, block, or withhold a reviewed stream |

A gate decision is itself an event with the rule id, code, severity, reason, and checks that produced it. When a detector or policy evaluation fails, the gate blocks only if the phase has an enabled blocking rule; otherwise it records `guard_unavailable` and continues. This is the only fail-open path among the deterministic gates, it is visible in the ledger, and the optional decision model has its own documented fail-open on unavailability.

| Stage | Refusal | Code | Terminal record |
| --- | --- | --- | --- |
| authentication | missing or unknown key | `missing_api_key`, `invalid_api_key` | no call record |
| decoding | malformed body, unknown format, missing model | `invalid_request`, `unsupported_format`, `model_required` | no call record |
| limits | request rate or concurrency exceeded | `rate_limited` | no call record |
| limits | daily token quota exhausted | `daily_quota_exceeded` | failed, `rate_limited` |
| redaction | blocking rule or immutable position | `sensitive_content_blocked`, `redaction_immutable` | completed, `blocked` |
| ingress policy | request or tool-result block, or a tool result too large to inspect | `request_blocked`, `tool_result_blocked`, `tool_result_truncated` | completed, `blocked` |
| action policy | tool-call block | `tool_call_blocked`, `capability_denied` | completed, `blocked` |
| capability | no signer or the token cannot be recorded | `capability_unavailable`, `audit_unavailable` | failed, `internal_error` |
| approval | side-effecting call needs approval | `approval_required` | completed, `blocked` |
| decision model | semantic veto | `tool_call_vetoed` | completed, `blocked` |
| release policy | response block | `response_blocked` | completed, `blocked` |
| guard | detector or policy failure with an enabled blocking rule | `guard_unavailable` | completed, `blocked` |
| routing | no usable channel | `no_available_channel` | failed, `upstream_error` |
| routing | no matching model or route | `model_not_found` | failed, `client_error` |

## Gates and approvals

Tool calls are held in streaming responses until the action gate returns a verdict. A block drops the held frames and refuses the call, so the client never receives the tool call, and the proposed call is closed as blocked. A permit writes `tool.call.authorized` and the tool call is released. For a side-effecting call it also grants a signed capability token bound to the invocation hash and records one consumption, so the same token cannot authorize a second payload; the grant, the consumption and the authorization are appended in one batch, so a crash cannot leave a spent token without the authorization it paid for. An approval result leaves the call refused with `approval_required`. The approval is a task authority fact, not an instance field. A retry in the same task with the same invocation hash consumes it exactly once, and any instance that holds the required effects and can see the granted approval may consume it. The authority reducer rejects a replay, an expired grant, a changed invocation hash, a widened expiry or a constraint the token does not carry before the instance action is authorized.

The approval trigger is deterministic and independent of project policy: unless the process-level `lab_auto_approve_tools` setting is enabled, a side-effecting tool call needs an approval when a tool-result content reference of the call is labeled untrusted, when the instance coverage is below its threshold, when a high-severity flow finding reached it, or when private or user-identity content would reach a public sink. A project rule can add further blocks at the action phase.

The optional decision model runs after the deterministic action gate allows a side-effecting call. It can add a veto to an allowed call and can never release a blocked one. Its input is the task, declared tools, and the caller's own turns; it does not receive untrusted tool output. A timeout, parse error, or exhausted budget records the model as unavailable and leaves the deterministic decision standing.

## Protocol conversion and streaming

Four codecs (`chat`, `responses`, `messages`, `gemini`) map wire formats to one canonical request, response, and item model. Policy, redaction, audit, and streaming read that model and do not branch by vendor. Whatever a conversion cannot carry is recorded as a loss rather than silently rewritten.

A loss records a path, code, class, detail, and the from and to formats. `fatal` losses reject the call before the upstream is contacted; `degraded` losses continue with the loss recorded on the call and returned to the client in `X-SafeAgent-Losses` and `X-SafeAgent-Loss-Count`. Requests that need no rewrite use the raw byte path. Responses never take the raw request path because the gateway owns `store`, `include`, and `previous_response_id`; Messages takes it only when the request names an output limit. On the response side, raw streaming is used only when the upstream format matches the client format, the client format is not Responses, no expanded parent history is attached, and no redaction or signature rewriting is pending.

Client headers follow the target protocol's allowlist. `anthropic-version` is supplied by the channel endpoint; a client value is not forwarded and is reported as a degraded loss, so a caller cannot select a protocol revision the channel was not configured for. A client header that the target protocol does not accept is reported when it belongs to another protocol. Credentials, cookies and transport headers are never candidates.

Client-facing reasoning and tool signatures are sealed with the encryption key. An echoed signature is verified before use; a foreign or unverifiable signature is stripped and recorded as a loss. If redaction rewrites reasoning text or tool arguments, the corresponding signature is invalidated and the call records `signature_invalidated`; a stale signature is never forwarded.

Gemini clients use `generateContent` and `streamGenerateContent`. Both response paths preserve `functionCall.id` even when the route has a public alias. A client can then echo that ID in `functionResponse.id` on the next request. Only the upstream encoder checks the destination model for ID support. It omits IDs for legacy models and records a degraded conversion.

When the incoming transcript omits a call ID, the decoder assigns a request-local ID using a salt. A result without an ID can take the next pending ID for that tool name in the same transcript. This fallback assumes response order and cannot establish continuity between requests on its own. Multiple system and developer blocks become one `systemInstruction`. The codec reports a developer role and any raw-only system fields as losses.

A stream session owns the commit boundary, the stream review, tool holding, termination, and cancellation:

- The first byte of the response body is written only after a commit decision. Before commit, a failure can still fail over to another target. After commit, a failure becomes a protocol-native error frame and the attempt ends.
- The leading window is checked before commit when stream review is enabled. A blocked review writes no status and no body byte; the call is recorded with the blocked preview.
- A complete tool item is held until the action gate answers. The hold budget is `tool_hold_bytes`; an item larger than the budget fails the call instead of buffering without bound.
- A keepalive frame is sent after commit at a fixed interval; the Gemini protocol has no keepalive frame, so it is skipped there. Cancellation from the client, the request context, or the Responses cancel endpoint stops the session and records the outcome.

## Provider supply, routing, and limits

The supply graph is global; routes belong to projects.

```text
provider -> channel -> model
                 \-> route target <- route <- route alias
```

A provider describes endpoint catalogs per format: base URL, path, authentication, static headers, capability and compatibility descriptors, discovery, and auxiliary endpoints. Built-in providers are `openai`, `anthropic`, `google`, `deepseek`, `qwen`, `zai`, and `custom`. A channel binds a provider to an address, credentials, forwarded headers, timeouts, network permission, and limits. A model records the upstream name, kind (`generation`, `embedding`, `moderation`), prices, and currency. A route target selects one channel, one model, and one format.

Routing resolves `X-SafeAgent-Model`, an exact route name, a route alias, or, for non-main lanes only, the project's default route. A main-lane call that matches nothing is `model_not_found`. Targets are ordered by ascending priority; within a priority the client's format is preferred, then a weighted shuffle applies, then the sticky backend is moved to the front when its format matches. Only transient, authentication, and rate-limit failures fail over to another key or target. A conversion failure or an unsupported channel format also fails over, because another target with a different protocol may still represent the request. A connection failure before any response byte (`upstream_unreachable`) is retried on the same key while attempts remain, because Go does not replay a POST by itself and a pool can hand several calls the same closed socket; every attempt stays visible in the call record, and a persistent failure still fails over.

Circuit breakers are per channel, model, and format: five consecutive transient failures open the breaker for 30 seconds, doubling to five minutes, with one half-open probe. Key cooling follows the upstream: 401 cools a key for ten minutes, 429 for the `Retry-After` window clamped to one second through ten minutes, and 403 is treated as a request refusal rather than a key fault.

Limits are process-local. The limiter checks a one-minute request window and live concurrency for the project and again for the key. The daily token quota is reserved at admission and settled with reported usage.

## Auxiliary endpoints and history expansion

Auxiliary calls cover model listing and retrieval, token counting, Responses retrieval, input items, cancel, and delete, embeddings, and moderations. They are authenticated, limited, redacted, and audited as standalone `auxiliary` tasks, but they never join a conversation and never pass the ingress, action, or release gates. The console hides them by default.

Token counting uses the provider's native count endpoint when the channel declares one; otherwise the gateway returns a local estimate marked with `X-SafeAgent-Token-Estimate`. Embeddings and moderations are forwarded in the client's format with only the model name rewritten. Passthrough uses the same candidate order, circuit breakers and key failover as a completion, so a dead channel or an exhausted key does not end the request. Responses lifecycle calls read or mark the stored response.

History expansion reads up to 200 ancestors in depth order within one project and key, batch-loads their stored request and response references and prepends the items the request does not already repeat. The chain is capped at 200 calls and 32 MiB; an explicit previous-response request that exceeds it is rejected with `previous_response_not_found`. For a self-contained replay the pipeline keeps the full submitted request when it cannot verify the prefix. A database read error stops admission. The prefix offset prevents the expanded items from being stored again, and their origins are carried into observation so findings still point at the call that produced the content.

## Storage

PostgreSQL 17 is the only durable store. [internal/storage/repository/schema.sql](../../internal/storage/repository/schema.sql) is the single source of DDL truth; there are no migrations. The schema fingerprint is the SHA-256 of that file and is stored in `system_state`; a database whose fingerprint differs is refused at startup and must be recreated. The store holds a PostgreSQL advisory lock for the process lifetime, so one database serves one gateway process.

| Group | Tables | Purpose |
| --- | --- | --- |
| Identity and access | `users`, `sessions`, `projects`, `project_members`, `agent_keys`, `operation_logs` | console accounts, sessions, projects, membership, agent credentials, and the console audit trail |
| Supply | `providers`, `channels`, `channel_keys`, `secrets`, `models`, `channel_capability_overrides`, `model_routes`, `route_aliases`, `route_targets` | the provider graph, sealed channel credentials, learned capability overrides, routes, aliases, and targets |
| Policy and redaction | `redaction_rules`, `policy_versions`, `decision_model_configs`, `decision_model_usage` | project redaction rules, immutable policy versions, and decision-model configuration and budget |
| Task graph | `tasks`, `turns`, `agent_definitions`, `agent_instances` | the user goal, its user-input turns, the static agent definitions and the per-execution agent instances |
| Ledger (authoritative) | `agent_events`, `content_objects`, `content_refs` | one hashed event chain per agent instance, immutable encrypted content addressed by hash, and per-boundary content references and labels |
| Append receipts | `append_receipts` | the idempotency key of each append attempt, written in the same transaction so a retry after a lost connection is recognized |
| Task authority (authoritative) | `task_events`, `task_authority_states`, `task_checkpoints` | one signed authority chain per task, its reduced approval, capability token and delegation state, and its range checkpoints |
| Authority projections | `approvals`, `capability_grants`, `delegations` | task-scoped approvals, per-instance capability declarations, signed token grants with use counts, and delegation records rebuilt from `task_events` |
| Lineage | `lineage_edges`, `lineage_assignments`, `call_fingerprints`, `annotations` | delegation and content edges, the recorded online assignment with its evidence, the bounded content index used to find candidate parents, and administrator corrections |
| Derived records | `agent_instance_states`, `instance_checkpoints`, `model_calls`, `model_attempts`, `tool_calls`, `tool_results`, `decisions`, `findings` | reduced instance state, signed checkpoints, model-call accounting, upstream attempts, tool lifecycle, safety decisions and findings |
| Runtime | `traffic_rollups`, `rollup_watermarks`, `quota_usage`, `system_state` | hourly and daily traffic buckets, the single boundary between a closed bucket and an open one, daily token reservations, and the schema fingerprint |

`repository.Append` is the only writer of the ledger. Its first statement claims the idempotency receipt, so a concurrent retry of the same batch waits for the winner instead of duplicating the chain, and a replay returns the already committed instance. One transaction then locks the agent-instance row, reads the head sequence and hash, rejects an unknown event kind or label, upserts sealed content objects, their references and the call content index, verifies the reduced instance state, assigns sequence numbers, computes every event hash, reduces state, evaluates invariants, projects model calls, tool calls, results, decisions, findings and lineage edges, updates the instance, turn and task aggregates, and writes a range checkpoint. A task end also closes the task authority chain with a final checkpoint over its head. A failed append fails the gate or settlement that requested it. The recorder retries an append that fails transiently; when the append still fails, the call is marked failed through `FailCall` with `audit_unavailable` instead of leaving a call row that looks alive without a durable record, and a request that ends without a durable terminal event is caught by a deferred guard.

The authoritative records are the events and the content they reference. `RebuildTask` rebuilds the derived rows and aggregates from the events; it never touches `agent_events`, `content_objects`, `content_refs`, `task_events`, or the checkpoints. It rebuilds turns from `turn.started`, `turn.ended` and `task.ended` payloads, including ordinal, state, duplicate count and session bounds, and removes fingerprint rows whose call no longer exists. Checkpoints are written during append and are not rebuilt, so deleting a checkpoint makes verification fail even after a projection rebuild.

Retention is per project. `projects.retention_days` bounds how long tasks and their turns, instances, events, content references, checkpoints, states and projections are kept. `projects.auxiliary_retention_days` prunes auxiliary tasks sooner. Pruning removes the whole task record, not a prefix; its content references go with it and an object is collected only when no other task still references it. An exported bundle is the only way to keep evidence beyond the retention window.

Traffic rollups have one boundary. `rollup_watermarks` records the last closed bucket per size, and the monitor read model sums `traffic_rollups` strictly before that watermark while it computes the open tail from `model_calls` at or after it. A delayed rollup run moves the watermark forward only, so it can never reopen a bucket a later run already closed, and the two halves cannot count the same request twice. The rollup replaces every project bucket that still has calls before inserting the fresh aggregation, because a failover can move a call between channel and model keys. The duration column is the maximum of the pre-aggregated per-key p95 values in the bucket, not the p95 of the whole bucket; a percentile cannot be merged from percentiles.

Read paths use keyset pagination. Task lists page by `(last_event_at, id)`; call lists page by `(created_at, id)` with filters for task, agent instance, lane, operation, purpose, minimum severity, state, and outcome. Filters read stored values, so a corrected row keeps its stored position and the page stays stable; the correction changes the summary a row shows, not whether the stored row matches a filter. Content reference bodies are decrypted on read only for a project administrator. The console assembles a task view from the task, turns, agent instances, calls, tool calls, results, decisions, approvals, assignments, events, findings, content references and lineage edges, then verifies every instance chain and the task authority chain. When annotations exist, the view builder starts from the affected task set, loads the referenced nodes, applies the corrections in creation order, and recomputes the summary over the nodes that remain visible; no stored ownership or signed event is modified.

Projections are rebuildable. `RebuildTask` deletes the derived rows and replays each instance chain through the reducer and projector, then replays the task authority chain into its approvals, capability grants and delegations, without touching `agent_events` or `task_events`. Turns are replaced from the event log rather than patched in place, so a missing or corrupt turn row is repaired by the rebuild. The call and tool projection rules live in [internal/storage/projection](../../internal/storage/projection) as pure functions shared by the in-memory test store and PostgreSQL.

## Evidence

Every agent instance has one hash-linked chain whose event hashes are keyless SHA-256 over a canonical encoding that includes the hash algorithm, the schema version and the previous hash, and every task has one authority chain built the same way; the schema version is stored with each event and an unknown version is rejected. Each append writes a checkpoint over the contiguous range it wrote; the checkpoint folds the range into a Merkle root and is signed with the process's Ed25519 key, linking to the previous checkpoint signature. The last checkpoint of an ended chain carries `final`; an ended task is rejected unless every chain has a final checkpoint at its head, while an open task reports `in_progress`. The task bundle produced by `export-bundle` is read from one repeatable-read snapshot and contains every instance chain, the task authority chain, the lineage edges that connect them, decrypted content references, per-instance reducer state, the reduced authority state, all instance and task range checkpoints, the active policy version and document, and a signed manifest. `verify-task` reads the database and verifies every event hash, every task authority chain and every stored range; `verify-bundle` verifies the bundled structure, the manifest, the chains and checkpoint ranges, the authority chain, the derived states and the content digests, all without the database. [evidence](evidence.md) gives the verification order and every failure code.

## HTTP surface

The gateway transport registers the generation and auxiliary routes, the console transport registers the management API, and the composition root serves `/health` and the embedded SPA. Every request receives an `X-SafeAgent-Request-ID` response header and the same identifier is available to handlers and panic logs.

The generation and auxiliary routes are declared once in [internal/transport/gateway](../../internal/transport/gateway) and rendered into the [gateway route reference](reference/routes.md); the console API reference is rendered into [reference/api.md](reference/api.md) from the console specification built from the transport DTOs. The console API groups tasks, agents, calls, approvals, policies, routes, keys, members and configuration under `/console/api`, and `/console/*` serves the React application.

Errors are protocol-shaped for the generation surface, using each codec's error encoder and falling back to `{"error":{"message":…}}`. Console errors are `{"code":…,"message":…}`. Console authentication uses a session cookie with `HttpOnly`, `SameSite=Strict`, a two-hour idle timeout, and a seven-day absolute timeout; login attempts are rate-limited per client address and per address and username, and non-GET requests must also carry `X-SafeAgent-Request: 1` and, when an `Origin` header is present, an origin matching the public origin or the request host. There is no CORS.

The console is a React application built with Vite, TanStack Router and Query, Tailwind, and Radix. Its pages are login, password change, monitor (the landing page), projects (overview, activity, tasks, agents, calls, approvals, policies, redaction rules, keys, routes, members, settings), and the administrator pages for providers, models, channels, users, and operation logs. The task detail aligns a turn timeline and per-agent swimlanes on one clock, selects any turn, agent, call, tool, event, finding, decision, approval or content reference into a right-side detail panel, and keeps decisions, approvals, unresolved lineage, edges and content references beside it. Administrators can merge tasks or move a node into another task from the same panel. Project access is a role: a viewer reads project data, calls, tasks, findings and content-reference metadata; an approver also decides pending action and policy approvals; a project administrator configures the project, policies, routes, keys and members. Only a project administrator may read decrypted content. A global user flag remains a superuser. Policy changes are submitted as pending versions and activated by an approver, and no account may decide its own request. The typed client is generated from the OpenAPI document, the interface is available in English and Simplified Chinese, and the built assets are embedded in the binary.

## Process lifecycle

Startup is ordered: acquire the database lease, create or verify the schema, reset stale quota reservations, create the initial administrator when none exists, write closing events for instances a previous process left running, reconcile any remaining running call row directly as interrupted, seed built-in providers, build the provider registry, log configuration health warnings, validate that every active policy compiles, and start the HTTP server.

Two background loops run for the process lifetime: a lease ping every five seconds, and maintenance that prunes expired records, rebuilds traffic rollups, and closes idle tasks. When `metrics_listen` is set, a separate expvar HTTP listener exposes the process counters (binding a non-loopback address requires `metrics_token`, which callers present as a bearer token): calls, terminal blocked calls, gate decisions, audit failures, upstream attempts, lineage assignments, resolved and unresolved assignments, administrator corrections, online resolution time, an in-flight gauge, a goroutine gauge, and the Go runtime memstats. A lost lease shuts the process down instead of serving without ownership.

Shutdown cancels in-flight work, drains the HTTP server within `shutdown_seconds`, closes it on the deadline, and releases the lease.

## Extension points

The packages are arranged so that a new behavior lands in one owner: a new event kind in [internal/ledger](../../internal/ledger) plus its reducer effect in [internal/state](../../internal/state); a new lineage signal in [internal/lineage](../../internal/lineage); a new detector in [internal/threat](../../internal/threat) with a catalogue entry; a new provider as an endpoint declaration in the provider catalog; a new protocol as a codec with capability descriptors; a new console endpoint as a typed declaration in [internal/transport/console](../../internal/transport/console). The concrete change checklists, including the generated artifacts and tests each change needs, are in [engineering](engineering.md).

## Related

- [agent guide](README.md)
- [security](security.md)
- [ifc](ifc.md)
- [capability](capability.md)
- [evidence](evidence.md)
- [engineering](engineering.md)
- [event reference](reference/events.md)
- [gateway route reference](reference/routes.md)
- [API reference](reference/api.md)
