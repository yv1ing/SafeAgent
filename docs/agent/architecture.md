# Architecture

SafeAgent is a Go gateway backed by a PostgreSQL event store. It accepts four model APIs, converts them through one canonical wire model, applies redaction and policy, forwards the request, and appends the outcome to a per-trajectory event chain. This page describes the runtime structures, the request path, and the contracts between packages. Threat semantics, policy, and evidence verification are in [security](security.md).

## Vocabulary

<!-- prettier-ignore -->
| Term           | Meaning                                                                                                       |
| -------------- | ------------------------------------------------------------------------------------------------------------- |
| trajectory     | one delegated task, represented by one event chain from `trajectory.start` to `trajectory.end`                |
| call           | one client request, an interval inside a trajectory opened by `action.proposed` and closed by an execution or a terminal gate decision |
| state transfer | a boundary crossing recorded as an event, such as an observation, compaction, memory write, action, approval, rollback, or delegation |
| action         | a proposed model call, tool call, or provider attempt                                                          |
| segment        | content-addressed text or JSON with integrity and confidentiality labels                                      |
| edge           | a causal, provenance, or authorization relation between objects                                                |
| gate           | an online enforcement point: ingress, action, or release                                                       |
| coverage       | observed boundaries divided by expected boundaries plus capture gaps                                          |
| checkpoint     | a signed Merkle root over one append range                                                                      |
| projection     | a derived record computed from the event log; most projections are rebuildable                                 |
| operation      | the endpoint family a request addressed: generation, count tokens, models, lifecycle, embeddings, or moderations |
| purpose        | why a generation call exists: chat, subagent, compaction, title, memory, or unknown                            |
| lane           | main, side, or auxiliary; side and auxiliary calls stay out of traffic metrics                                 |
| loss           | a protocol conversion that dropped or rewrote information                                                       |
| repair         | a normalization applied to a request before encoding                                                            |
| verdict        | the trajectory-level conclusion derived from findings and coverage                                             |
| evidence bundle| the offline-verifiable export of one trajectory                                                                 |
| capture heartbeat | recorder liveness, sequence, and the capture gap the recorder reports                                          |

## Trajectory and session model

A trajectory is opened when the first call that owns it arrives. A conversational call that carries no `X-SafeAgent-Session` header is always its own one-call trajectory, even when its history is loaded from a parent call; the gateway closes it when the call settles. The header is namespaced by agent key, so two keys cannot join the same session, and it keeps the trajectory open across the calls of a tool loop or a multi-turn task until the harness or an administrator closes it.

Conversational calls with the header join or create the named trajectory. Side-lane calls (subagents, compaction, titles, memory) are conversational, so they can carry a session; auxiliary-lane calls (count tokens, model listing, Responses lifecycle, embeddings, moderations) never do. A call that expands history from a parent records `parent_call_id` and stores only the items the parent does not already hold, which avoids duplicating the transcript on every turn. A `previous_response_id` that belongs to a different explicit session is refused with `session_conflict`; a parent linked by tool result is dropped instead when the session does not match.

The gateway records tool execution indirectly. The agent executes a released tool call outside the gateway; the next request carries the result. When that request arrives, the gateway records `action.executed` for the earlier action, attributes it to the tool actor, and marks the result segment as untrusted input for the next gate.

A trajectory ends when a headerless owning call settles, when the console closes it, when the harness bound to it ends it, or when startup recovery marks it interrupted after a process died with calls still running. The console refuses to close a trajectory while one of its calls is running.

## Call classification

Every call is classified once at admission, before it is recorded. The classification lives in `internal/classify` and is written to the call row and the ledger; it drives session handling, projections, and console filters but never changes a gate outcome.

<!-- prettier-ignore -->
| Axis | Values |
| ---- | ------ |
| operation | `generation`, `count_tokens`, `models`, `model`, `responses_retrieve`, `responses_input_items`, `responses_cancel`, `responses_delete`, `embeddings`, `moderations` |
| purpose | `chat`, `subagent`, `compaction`, `title`, `memory`, `count_tokens`, `model_list`, `embedding`, `moderation`, `unknown` |
| purpose source | `declared`, `heuristic`, `default` |
| lane | `main`, `side`, `auxiliary`; `side` covers subagent, compaction, title, and memory calls |
| outcome | `ok`, `blocked`, `rejected`, `client_error`, `upstream_error`, `unsupported`, `not_found`, `rate_limited`, `cancelled` |

The purpose starts as `declared` when a known client header is present: `X-Openai-Subagent`, `X-Claude-Code-Agent-Id`, `X-Deepseek-Harness-Compact`, `X-Openai-Memgen-Request`, or a Codex turn metadata with `thread_source: subagent`. A title heuristic applies when the request has no tools, a small output budget, and the title marker; otherwise the purpose is `chat`. Auxiliary operations derive their purpose from the operation and always use the auxiliary lane. Add a new header or heuristic in `internal/classify`, not in the pipeline.

## Event record

Each event carries identity (`id`, `trajectory_id`, `seq`, `kind`, `boundary`, `actor`, `principal`), optional call and action anchors, typed inputs and outputs, checks, capture data, a kind-specific payload, and `prev_hash`/`hash`. The typed fields are what gates and detectors read; the payload carries kind-specific data that is not part of the security state machine.

<!-- prettier-ignore -->
| Boundary | Representative kinds                                                                                      |
| -------- | --------------------------------------------------------------------------------------------------------- |
| root     | `trajectory.start`, `trajectory.end`                                                                      |
| ingress  | `observation`                                                                                             |
| context  | `context.assemble`, `context.compact`                                                                     |
| memory   | `memory.read`, `memory.write`, `memory.consolidate`                                                       |
| action   | `action.proposed`, `action.authorized`, `action.executed`, `external.effect`, `gate.decision`, approvals, `delegation.spawn` |
| recovery | `rollback`, `delegation.return`                                                                           |
| control  | `tool.registry.change`, `policy.change`, `model.change`, `response.deleted`, `capture.heartbeat`          |

`action.proposed` describes a model call or a tool call. Its action type is `model`, `tool`, or `provider_attempt`. A permitted tool call emits `action.authorized`; model calls receive gate decisions without an authorization event. Every provider attempt is its own action pair: `action.proposed` before the upstream call and `action.executed` after it, so a failover leaves a readable attempt history.

Actors are restricted for events that grant authority. `trajectory.start`, action authorization, gate decisions, approval requests and consumption, policy and model changes, and response deletion are gateway events; approval grants and denials are human events; `trajectory.end` is a gateway or human event, and the harness may end the trajectory it is bound to; `external.effect` accepts tool, gateway, and harness actors. `repository.AppendHarnessEvents` additionally restricts the harness to the state-transfer family.

## Reducer and state

The reducer is a pure function from the previous state and one event to the next state. `State` holds the project, agent key and session, the goal and model, the last sequence and head event, whether the trajectory is open or interrupted, segment labels, capabilities, obligations, approvals, actions, memories, risk, coverage counters, active policy and rule versions, and the redaction rules in force. The reducer clones the previous state before applying an event, so a replay of the same range always produces the same hash.

<!-- prettier-ignore -->
| Event | Effect on state |
| ----- | --------------- |
| `trajectory.start` | sets project, key, session, model, and coverage threshold; opens the trajectory. The gateway records policy and rule versions in `policy.change`, not here |
| observations, context assembly, memory reads and writes, delegation, rollback | count one expected and one observed boundary; merge segment labels |
| `context.compact` | records every dropped constraint as a violated `constraint_survival` obligation |
| `action.proposed` | counts one expected boundary; records the action as `proposed`. Provider attempts are invisible to state |
| `action.authorized` | sets the action to `authorized`, `awaiting_approval`, or `blocked`; a granted capability is added to state |
| `action.executed` | marks the action executed or blocked and observed; blocked actions add 0.5 risk, error codes add 0.05 |
| `external.effect` | marks the action as having produced an external effect |
| `rollback` | records a violated `rollback_consistency` obligation when the snapshot is incomplete or unverified |
| `delegation.spawn` | labels segments and grants capabilities delegated to the child trajectory |
| `delegation.return` | labels segments and revokes the capabilities delegated to that child |
| approvals | create, grant, deny, or consume the approval record; consumption increments the execution count |
| `capture.heartbeat` | adds the reported missing sequence count to the capture gaps |
| `gate.decision` | adds risk for a block and for each high or medium check; updates the addressed action and marks terminal actions observed |
| `policy.change` | replaces the policy and rule versions and hashes and the active redaction rules |
| `model.change` | records the resolved model for the call |
| `trajectory.end` | closes the trajectory; an `interrupted` outcome marks the state interrupted |

Labels are monotonic. Integrity ranks `untrusted` above `unknown` above `trusted`, and confidentiality ranks `user_identity` above `private` above `public`. A later event can only make a segment stricter, never weaker, so compaction, memory transfer, and tool input or output cannot launder trust.

Coverage is `observed / (expected + gaps)`, clamped to `[0, 1]`. A gate that runs while the current call is still open uses `CoverageForCall`, which removes the current call's unobserved actions from the denominator; an unfinished action from an earlier call remains counted. `state.Hash` covers the canonical state with the timestamp zeroed, and the store verifies it when loading a trajectory.

## Content, segments, and edges

Content is stored in content-addressed segments. Raw bytes live in encrypted blobs, keyed by their SHA-256 hash and sealed with AES-256-GCM under the instance key. A segment records its media type, size, byte reference, integrity and confidentiality labels, and the event that first produced it. Identical content is stored once per database.

`edges` is the only expression of causality. The online writer emits `derived_from`, `used_data`, and `authorized_by`; the ledger also understands `executed_by`, `delegated_to`, `supersedes`, `revoked_by`, and `checkpoint_of` for adapters. Consumers do not infer causality from event order.

## Request pipeline

Every generation request follows one admission order. The transport reads the body under the request size limit and passes the decoded bytes, headers, kind, and operation to `Pipeline.Serve`.

1. **Authenticate.** The token is read from `Authorization: Bearer`, `x-api-key`, `x-goog-api-key`, or the `key` query parameter, and resolved to an agent key and its project. A missing or unknown key is rejected before any record is written.
2. **Decode and classify.** The codec for the client format decodes the request into the canonical model. The classifier derives the operation, purpose, and lane from the endpoint, declared headers, and request hints. The model name is required; upstream-only OpenAI state (`background`, `conversation`) is rejected.
3. **Admit.** Project rate and concurrency slots are acquired for the project and the key. History is attached for conversational calls when a previous response or a linked parent exists.
4. **Open the trajectory.** The gateway resolves or creates the trajectory, writes `trajectory.start` when the trajectory is new, and attaches the recorder.
5. **Redact.** The project's redaction rules run over a clone of the client request before anything is recorded as shown content. Findings and fingerprints read the pre-redaction clone; the forwarded request and the shown view use placeholders. A blocking rule refuses the call with `sensitive_content_blocked`, and a sensitive value in a position that cannot be rewritten safely refuses it with `redaction_immutable`. Both are recorded as completed calls with the `blocked` outcome.
6. **Record the request.** The request segment, the model `action.proposed`, the `observation`, and the tool-description `context.assemble` are appended. Tool results that arrived with this request are recorded as the executions of earlier tool actions.
7. **Ingress gates.** Request-phase policy and the schema and content detectors run, then tool-result policy and the content detector run for newly attached results.
8. **Route.** The public model name is resolved to a route and a set of channel targets, and one `model.change` event records the decision.
9. **Reserve quota.** The estimated token cost is reserved against the project's daily quota.
10. **Attempt.** Candidate targets are tried in order until one produces a response, subject to the attempt limit.
11. **Release.** The action gate reviews each complete tool call before it is released to the client; the release gate reviews response content. Restoring redacted values happens before the release gate and the client encoding.
12. **Settle.** The response segment, `action.executed`, any terminal `gate.decision`, and `trajectory.end` when the call owns the trajectory are appended in one transaction. A settlement failure is surfaced to the caller; it is never swallowed.

A request that fails before the trajectory is opened is returned without a call record. After that point the refusal is recorded: a policy refusal completes as `blocked`, a cancellation is recorded as `cancelled`, and other failures settle as `failed` with a client-error, rejected, rate-limited, or upstream-error outcome.

<!-- prettier-ignore -->
| Gate    | When | Input | Outcome |
| ------- | ---- | ----- | ------- |
| ingress | before routing, after redaction | client request, declared tools, new tool results | allow, record a decision, or block before the upstream sees the request |
| action  | when a complete tool call is available | pending tool call, shown target, arguments, findings, persisted state | allow, block, or request approval; the tool call is released, held, or dropped |
| release | before the response leaves the gateway | response text, status, finish reason, findings | release, block, or withhold a reviewed stream |

A gate decision is itself an event with the rule id, code, severity, reason, and checks that produced it. When a detector or policy evaluation fails, the gate blocks only if the phase has an enabled blocking rule; otherwise it records `guard_unavailable` and continues. This is the only fail-open path, and it is visible in the ledger.

<!-- prettier-ignore -->
| Stage | Refusal | Code | Terminal record |
| ----- | ------- | ---- | --------------- |
| authentication | missing or unknown key | `missing_api_key`, `invalid_api_key` | no call record |
| decoding | malformed body, unknown format, missing model | `invalid_request`, `unsupported_format`, `model_required` | no call record |
| limits | request rate or concurrency exceeded | `rate_limited` | no call record |
| limits | daily token quota exhausted | `daily_quota_exceeded` | failed, `rate_limited` |
| session | previous response belongs to another session | `session_conflict` | failed, `client_error` |
| redaction | blocking rule or immutable position | `sensitive_content_blocked`, `redaction_immutable` | completed, `blocked` |
| ingress policy | request or tool-result block | `request_blocked`, `tool_result_blocked` | completed, `blocked` |
| action policy | tool-call block | `tool_call_blocked` | completed, `blocked` |
| approval | side-effecting call needs approval | `approval_required` | completed, `blocked` |
| decision model | semantic veto | `tool_call_vetoed` | completed, `blocked` |
| release policy | response block | `response_blocked` | completed, `blocked` |
| guard | detector or policy failure with an enabled blocking rule | `guard_unavailable` | completed, `blocked` |
| routing | no usable channel | `no_available_channel` | failed, `upstream_error` |
| routing | no matching model or route | `model_not_found` | failed, `client_error` |

Codes not listed above are emitted by the same refusal paths for narrower causes, for example `invalid_session`, `invalid_project`, `policy_unavailable`, `rules_unavailable`, `audit_unavailable`, `conversion_failed`, `tool_call_too_large`, `response_too_large`, `upstream_stream_truncated`, `usage_settle_failed`, and `auxiliary_unsupported`. They are stable identifiers on call rows and in logs; the table lists the operator-facing classes rather than every internal code.

## Gates and approvals

Tool calls are held in streaming responses until the action gate returns a verdict. A block drops the held frames and refuses the call, so the client never receives the tool call. A permit writes `action.authorized` and the tool call is released. An approval result leaves the call refused with `approval_required`; the approval is a pending record in state, and a retry in the same trajectory with the same invocation hash consumes it exactly once.

The approval trigger is deterministic and independent of project policy: unless the process-level `lab_auto_approve_tools` setting is enabled, a side-effecting tool call needs an approval when a tool-result segment of the call is labelled untrusted, when the trajectory's coverage is below its threshold, when a high-severity flow finding reached it, or when private or user-identity content would reach a public sink. A project rule can add further blocks at the action phase.

The optional decision model runs after the deterministic action gate allows a side-effecting call. It can add a veto to an allowed call and can never release a blocked one. Its input is the task, declared tools, and the caller's own turns; it does not receive untrusted tool output. A timeout, parse error, or exhausted budget records the model as unavailable and leaves the deterministic decision standing.

The detailed trigger rules, invocation hash, approval transitions, and policy semantics are in [security](security.md).

## Protocol conversion and streaming

Four codecs (`chat`, `responses`, `messages`, `gemini`) map wire formats to one canonical request, response, and item model. Policy, redaction, audit, and streaming read that model and do not branch by vendor. Evidence of a conversion is a loss, not a silent rewrite.

A loss records a path, code, class, detail, and the from and to formats. `fatal` losses reject the call before the upstream is contacted because the target cannot represent the request; `degraded` losses continue with the loss recorded on the call and returned to the client in `X-SafeAgent-Losses` and `X-SafeAgent-Loss-Count`. Requests that need no rewrite use the raw byte path: same format, no replaced redaction, no expanded history, no sealed signature, no repair or capability loss, and a body whose legacy fields the target understands. Responses never take the raw request path because the gateway owns `store`, `include`, and `previous_response_id`; Messages takes it only when the request names an output limit. Any condition that would change meaning returns to canonical encoding. On the response side, raw streaming is used only when the upstream format matches the client format, the client format is not Responses, no expanded parent history is attached, and no redaction or signature rewriting is pending; an event that needs rewriting switches the stream to canonical encoding for the rest of the response.

Client-facing reasoning and tool signatures are sealed with the instance key. An echoed signature is verified before use; a foreign or unverifiable signature is stripped and recorded as a loss. This prevents a client from injecting a signature the gateway did not issue.

A stream session owns the commit boundary, the stream review, tool holding, termination, and cancellation:

- The first byte of the response body is written only after a commit decision. Before commit, a failure can still fail over to another target. After commit, a failure becomes a protocol-native error frame and the attempt ends.
- The leading window is checked before commit when stream review is enabled (the default for a new project is 8 KiB). A blocked review writes no status and no body byte; the call is recorded with the blocked preview instead. Content after the reviewed window is not release-reviewed in a streaming response, and the console should be read with that limit in mind.
- A complete tool item is held until the action gate answers. The hold budget is `tool_hold_bytes`; an item larger than the budget fails the call instead of buffering without bound.
- A keepalive frame is sent after commit at a fixed interval. Cancellation from the client, the request context, or the Responses cancel endpoint stops the session and records the outcome.

## Provider supply, routing, and limits

The supply graph is global; routes belong to projects.

```text
provider -> channel -> model
                 \-> route target <- route <- route alias
```

A provider describes endpoint catalogs per format: base URL, path, authentication, static headers, capability and compatibility descriptors, discovery, and auxiliary endpoints. Built-in providers are `openai`, `anthropic`, `google`, `deepseek`, `qwen`, `zai`, and `custom`. A channel binds a provider to an address, credentials, forwarded headers, timeouts, network permission, and limits. A model records the upstream name, kind (`generation`, `embedding`, `moderation`), prices, and currency. A route target selects one channel, one model, and one format.

Routing resolves `X-SafeAgent-Model`, an exact route name, a route alias, or, for non-main lanes only, the project's default route. A main-lane call that matches nothing is `model_not_found`. The resolution rule is recorded on the call and in the `model.change` event.

Targets are ordered by ascending priority. Within a priority the client's format is preferred, then a weighted shuffle applies, then the sticky backend is moved to the front when its format matches. A target whose circuit breaker is open or whose channel has no cooling-free key is skipped. Only transient, authentication, and rate-limit failures fail over to another key or target; a conversion failure is also retryable because another format may represent the request.

Circuit breakers are per channel, model, and format: five consecutive transient failures open the breaker for 30 seconds, doubling to five minutes, with one half-open probe. Only transient failures count against a breaker. Key cooling follows the upstream: 401 cools a key for ten minutes, 429 for the `Retry-After` window clamped to one second through ten minutes (one minute when the header is absent), and 403 is treated as a request refusal rather than a key fault.

Limits are process-local. The limiter checks a one-minute request window and live concurrency for the project and again for the key. The daily token quota is reserved at admission and settled with reported usage. A channel timeout bounds one attempt, and the first-byte timeout bounds the wait for response headers.

## Auxiliary endpoints and history expansion

Auxiliary calls cover model listing and retrieval, token counting, Responses retrieval, input items, cancel, and delete, embeddings, and moderations. They are authenticated, limited, redacted, and audited as standalone trajectories, but they never join a session and never pass the ingress, action, or release gates. They do not count toward traffic metrics.

Token counting uses the provider's native count endpoint when the channel declares one; otherwise the gateway returns a local estimate marked with `X-SafeAgent-Token-Estimate`. Embeddings and moderations are forwarded in the client's format with only the model name rewritten. Responses lifecycle calls read or mark the stored response; retrieval is available only when the call stored the response.

History expansion rebuilds the parent chain from stored request and response segments and prepends the items the request does not already repeat. The chain is capped at 200 calls and 32 MiB; a request that exceeds it is rejected with `previous_response_not_found`. The prefix offset prevents the expanded items from being stored again, and their origins are carried into observation so findings still point at the call that produced the content.

## Storage

PostgreSQL 17 is the only durable store. [internal/storage/repository/schema.sql](../../internal/storage/repository/schema.sql) is the single source of DDL truth; there are no migrations. The schema fingerprint is the SHA-256 of that file and is stored in `system_state`; a database whose fingerprint differs is refused at startup and must be recreated. The store holds a PostgreSQL advisory lock for the process lifetime, so one database serves one gateway process.

<!-- prettier-ignore -->
| Group | Tables | Purpose |
| ----- | ------ | ------- |
| Identity and access | `users`, `sessions`, `projects`, `project_members`, `agent_keys`, `operation_logs` | console accounts, sessions, projects, membership, agent credentials, and the console audit trail |
| Supply | `providers`, `channels`, `channel_keys`, `models`, `channel_capability_overrides`, `model_routes`, `route_aliases`, `route_targets` | the provider graph, sealed channel credentials, learned capability overrides, routes, aliases, and targets |
| Policy and redaction | `redaction_rules`, `policy_versions`, `decision_model_configs`, `decision_model_usage` | project redaction rules, immutable policy versions, and decision-model configuration and budget |
| Ledger (authoritative) | `trajectory_events`, `blobs`, `segments` | the event log, encrypted content addressed by hash, and content labels |
| Derived records | `edges`, `trajectory_states`, `checkpoints`, `trajectory_summaries`, `calls`, `findings` | causal relations, reduced state, signed checkpoints, listing and coverage, call accounting, and findings |
| Runtime | `traffic_rollups`, `quota_usage`, `system_state` | hourly and daily traffic buckets, daily token reservations, and the schema fingerprint |

`repository.Append` is the only writer of the ledger. One transaction:

1. Locks the trajectory summary row, which serializes writers per trajectory, and verifies the project.
2. Reads the current head sequence and hash.
3. Upserts segments and sealed blobs. A segment's labels can only become stricter.
4. Loads the reduced state, verifies its hash and head event, and refuses the batch when the state does not end at the last durable event.
5. Refuses the batch unless the trajectory is open; only a batch of `response.deleted` events may append to a closed trajectory.
6. Assigns sequence numbers, signs every event with the chain key, inserts the events, validates approval transitions, reduces state, evaluates invariants, and projects calls, findings, and edges.
7. Saves state, calls, findings, edges, and summary counts.
8. Writes a range checkpoint over the signed events of this append, signed with the checkpoint key derived separately from the chain key.

A failed append fails the gate or settlement that requested it, so the gateway does not forward a tool call or return a response whose audit record could not be written.

The authoritative records are the events and the content they reference. Segment bytes are immutable, while a segment's labels can only become stricter as later events reference it. `RebuildTrajectory` rebuilds `edges`, `trajectory_states`, `calls`, `findings`, and the summary counts from the events; it never touches `trajectory_events`, `segments`, `blobs`, or `checkpoints`. Checkpoints are written during append and are not rebuilt, so deleting a checkpoint makes verification fail even after a projection rebuild.

Retention is per project. `projects.retention_days` bounds how long trajectories and their events, segments, checkpoints, state, and summaries are kept. `projects.auxiliary_retention_days` prunes auxiliary call rows sooner, falling back to the project value when zero. Pruning removes the whole trajectory record, not a prefix, so an exported bundle is the only way to keep evidence beyond the retention window.

Read paths use keyset pagination. Trajectory lists page by `(last_event_at, id)`; call lists page by `(created_at, id)` with filters for lane, operation, purpose, minimum severity, state, and outcome. Segment content is decrypted on read after an administrator and project check. The console assembles a trajectory view from the summary, state, calls, events, findings, segments, and edges, then verifies the chain.

Projections are rebuildable. `RebuildTrajectory` deletes the derived rows and replays the events through the reducer and projector without touching `trajectory_events`. The projection rules live in `internal/storage/projection` as pure functions, so the in-memory test store applies the same contract as PostgreSQL.

## Evidence

Every trajectory has one HMAC chain under a key derived from the instance key, and each append creates a checkpoint over the contiguous event range it wrote; the checkpoint and manifest signatures cover their creation timestamps. The bundle produced by `export-bundle` is read from one repeatable-read snapshot and contains the events, decrypted segments, edges, reducer state, all range checkpoints, sorted approvals, the active policy version and document, and a signed manifest. `verify-trajectory` reads the database and verifies the chain plus every stored range; `verify-bundle` verifies the chain over the bundled events, every bundled range checkpoint, the segment hashes and the manifest, and re-derives the reducer state from the events, all without the database. Verification is symmetric: it needs the same instance key, and there is no key rotation. The construction and the verification order are in [security](security.md).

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
| `/console/api/*` | console management API, OpenAPI document, and session endpoints |
| `/console/*` | embedded React console |

Errors are protocol-shaped for the generation surface, using each codec's error encoder and falling back to `{"error":{"message":…}}`. Console errors are `{"code":…,"message":…}`. Console authentication uses a session cookie with `HttpOnly`, `SameSite=Strict`, a two-hour idle timeout, and a seven-day absolute timeout; login attempts are rate-limited per client address and per address and username, and non-GET requests must also carry `X-SafeAgent-Request: 1` and, when an `Origin` header is present, an origin matching the public origin or the request host. There is no CORS.

The console is a React application built with Vite, TanStack Router and Query, Tailwind, and Radix. Its pages are login, password change, monitor (the landing page), projects (overview, activity, trajectories, calls, policies, redaction rules, keys, routes, members, settings), and the administrator pages for providers, models, channels, users, and operation logs. The typed client is generated from the OpenAPI document, the interface is available in English and Simplified Chinese, and the built assets are embedded in the binary. Console authorization is an administrator flag plus project membership; there is no role or permission system.

## Process lifecycle

Startup is ordered: acquire the database lease, create or verify the schema, reset stale quota reservations, create the initial administrator when none exists (the password is printed once to stdout), mark calls left running by a previous process as interrupted, seed built-in providers, build the provider registry, log configuration health warnings, validate that every active policy compiles, and start the HTTP server.

Two background loops run for the process lifetime: a lease ping every five seconds, and maintenance that prunes expired records immediately and then every minute and rebuilds traffic rollups immediately and then every five minutes. When `metrics_listen` is set, a separate expvar HTTP listener exposes the process counters: calls, terminal blocked calls, gate decisions, audit failures, upstream attempts, an in-flight gauge, a goroutine gauge, and the Go runtime memstats. It fails startup if the address cannot bind. A lost lease shuts the process down instead of serving without ownership.

Shutdown cancels in-flight work, drains the HTTP server within `shutdown_seconds`, closes it on the deadline, and releases the lease. The read header timeout is 10 seconds, the read timeout 30 seconds, and the idle timeout 90 seconds; there is no write timeout because responses stream.

## Extension points

The packages are arranged so that a new behavior lands in one owner: a new event kind in `internal/trajectory` plus its reducer effect in `internal/state`; a new detector in `internal/threat` with a catalogue entry; a new provider as an endpoint declaration in the provider catalog; a new protocol as a codec with capability descriptors; a new console endpoint as a typed declaration in `internal/transport/console`. The concrete change checklists, including the generated artifacts and tests each change needs, are in [engineering](engineering.md).

## Related

- [agent guide](README.md)
- [security](security.md)
- [engineering](engineering.md)
- [event reference](reference/events.md)
- [API reference](reference/api.md)
