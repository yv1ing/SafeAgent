# SafeAgent code guide

This guide covers the implementation. [docs/human](../human) describes the product and its architecture.

## Project positioning

SafeAgent is a self-hosted security gateway for agent behavior. It sits between agent clients and model providers and supports four model APIs: Chat Completions, Responses, Anthropic Messages, and Gemini. A request is decoded into one canonical wire model, redacted, checked at the ingress, routed to a provider channel, and encoded in that channel's protocol. The gateway restores masked values before the release check. Streaming review covers the configured preview window. A complete tool call is held in the gateway until the action gate releases it, blocks it, or refers it for approval.

The gateway also derives the **task** and **agent** structure from the traffic itself. It does not require a client header, an SDK, or a harness. A task is one user goal. A turn is one user input. An agent instance is one execution: the main agent of a task, one subagent per delegation, or an auxiliary call. Each agent instance owns one hash-linked event chain backed by signed checkpoints, and each task owns one authority chain over approvals, capability grants and delegations. The console reads the same record: calls, tool calls, findings, states, and verdicts are derived views.

For an investigation begin with a concrete action or result. The console exposes task-local input and downstream slices plus a bounded trajectory across recorded tasks. A repeated value can prompt review but cannot assign a task, transfer approval or certify that a tool ran. All links come from existing protocol traffic within one project and agent key. The gateway has no access to the client filesystem, local tool runtime or subsequent external jobs.

The gateway and console are written in Go. PostgreSQL 17 is the only durable store, and a single process owns a database at a time. The console is a React application that is compiled into the server binary with the `embedded` build tag.

SafeAgent provides a visible, verifiable record of what crossed which boundary, which agent performed it, and which deterministic control produced a decision. It does not claim formal safety, complete capture, or the absence of prompt injection.

## Why the task is the unit

A gateway observes individual requests and responses. That view cannot explain why an agent acted on turn 700, whether compaction removed a constraint, or whether one subagent closed another agent's tool call. These questions concern **state transfers** across the working context, tool results, delegated agents, memory, the environment, and the inference server.

SafeAgent therefore treats one user goal as a task and one agent execution as an instance. A call is an interval within an instance, and a state transfer is the atomic audit event. The event log is authoritative; tasks, turns, instances, calls, tools, decisions, findings, edges and verdicts are projections rebuilt from it.

The online pipeline reads the current state and appends its decisions. The console displays the recorded events. Reviewers can verify an exported bundle offline against a trusted public key.

## System map

```mermaid
flowchart TB
    Client["agent client"] --> Transport["transport/gateway"]
    Browser["console browser"] --> ConsoleTransport["transport/console"]
    Transport --> Pipeline["pipeline"]
    Pipeline --> Lineage["lineage"]
    Pipeline --> LLM["llm: model, codec, provider, stream"]
    Pipeline --> Redact["redact"]
    Pipeline --> Guard["policy, threat, state, decision"]
    Pipeline --> Storage["storage/repository"]
    ConsoleTransport --> Service["service: access, console, control, guard"]
    Service --> Storage
    Storage --> PG[("PostgreSQL 17")]
    Commands["cmd/safeagent evidence commands"] --> Storage
```

A generation request is authenticated, decoded, classified, assigned to a task/turn/agent instance by the lineage engine, redacted, checked at ingress, routed, checked at action and release, and appended to the instance chain. Approvals, capability grants and delegations append to the task authority chain in the same transaction. `repository.Append` writes both chains, reduces instance and authority state, and updates the projections. The console and the evidence commands read those records back.

## Core constraints

| Constraint | Consequence |
| --- | --- |
| Two authoritative chains | `agent_events` records execution and observation; `task_events` records approvals, capability grants and consumption, and delegations. `content_objects` and `content_refs` are the immutable content those events reference. Tasks, turns, instances, edges, states, calls, tools, decisions, findings and authority projections are rebuilt from the chains. Checkpoints are derived at append time and are not rebuilt. |
| One chain per agent instance | Every agent instance owns one `agent_events` chain, and every task owns one `task_events` authority chain. There is no chain per task over execution events. `agent_instance_states` is a deterministic reduction of one instance chain; a task is an aggregate over its instances and is never stored in the reducer. |
| A task is inferred | The lineage engine combines exact provider links, content fingerprints and optional native hints. Ambiguity is explicit: `lineage.unresolved` keeps candidates instead of guessing. The online decision is recorded in `lineage_assignments`, and the content index is bounded. |
| Corrections do not rewrite evidence | Administrator annotations merge, split or reassign only the read-time task view. Signed events, online assignments and stored ownership stay unchanged. |
| A call is an interval | `model.call.proposed` opens it; `model.call.executed` closes it. A tool call is closed by `tool.call.executed`, `tool.call.unobserved`, or a terminal gate decision. |
| Explicit lineage | `lineage_edges` connects content, tool actions, delegation and authorization. Consumers do not infer causality from timestamps. |
| Visible completeness | An instance or task below its coverage threshold cannot be `safe`, and a capture gap is a finding. |
| Recorder has the signing key | Only the gateway assigns sequence numbers, hashes events, and signs range checkpoints and evidence manifests. |
| One process per database | A PostgreSQL advisory lock is held for the process lifetime. A second instance refuses to start. |
| No migration path | A different schema fingerprint is refused at startup. The database must be recreated. |
| Two keys anchor the record | The 32-byte encryption key seals stored secrets and content objects; the Ed25519 signing key attests event ranges and evidence manifests. Neither is stored in the database. Losing the encryption key makes stored content unreadable, and losing the signing key prevents new attestations under that identity; an existing bundle still verifies against the public key it carries. |

## Package layout

```text
cmd/safeagent                serve, keygen, schema, openapi, version, verify-task, export-bundle, verify-bundle
cmd/securitycheck            fails a release when govulncheck reports a symbol-reachable vulnerability
cmd/docsgen                  renders the reference tables under docs/agent/reference and checks them for staleness
internal/classify            call classification: operation, purpose, purpose source and lane
internal/lineage             deterministic task, turn, agent-definition and agent-instance resolution
internal/ledger              event types, payloads, canonical keyless hashing and the per-instance chain
internal/state               per-instance reducer: labels, capability effects, actions, coverage and risk
internal/authority           task authority reducer: approvals, signed capability tokens and delegations
internal/ifc                 information-flow labels, provenance, taint and provenance spans
internal/capability          signed capability tokens, constraints, attenuation and authorization
internal/threat              findings, detectors, invariants and the threat catalogue
internal/threat/builtin      schema, content and flow detectors
internal/policy              ordered CEL policy and phase compilation
internal/decision            semantic decision-model boundary and client
internal/evidence            signed Merkle checkpoints, task bundle build and offline verification
internal/pipeline            admission, lineage assignment, gates, routing, streaming, settlement and append
internal/observation         protocol-neutral items, targets, trust and locators
internal/llm                 canonical wire model, four codecs, providers and stream engine
internal/redact              reversible masking and value identities
internal/storage/entity      bun row types
internal/storage/projection  pure projection rules shared by store and tests
internal/storage/repository  PostgreSQL store, schema baseline, append transaction and queries
internal/service             access, console, control and decision-model guard use cases
internal/transport           gateway and console HTTP transports
internal/platform            configuration, limits, metrics, netguard, routing, signing and secure storage
internal/app                 composition root, bootstrap and process lifecycle
internal/testkit             in-memory fixtures importable only from tests
web                          React console, OpenAPI document and generated client
testenv                      acceptance lab: protocol matrix, agent CLIs, browser and benchmarks
```

Dependencies point from transport to service to storage, with the pipeline below the transports and the domain libraries (`classify`, `lineage`, `ledger`, `state`, `authority`, `ifc`, `capability`, `threat`, `policy`, `decision`, `evidence`, `observation`, `redact`, and `llm/*`) below service and pipeline. [internal/app/architecture_test.go](../../internal/app/architecture_test.go) is the executable version of this rule.

## Working in the repository

```sh
make deps                                  # locked Go modules and frontend dependencies
openssl rand -base64 32                    # paste into encryption_key
openssl genpkey -algorithm ED25519 -out signing.pem
openssl pkey -in signing.pem -pubout -out signing.pub
cp config.example.toml config.toml         # set database_url, encryption_key and the signing paths
make build                                 # build/bin/safeagent with the console embedded
build/bin/safeagent -config config.toml serve
```

On first start the server initializes the schema, prints a generated administrator password once to stdout, and serves the console at `/console/`. `make verify` runs the static checks and the test suite. [engineering](engineering.md) documents every target, the configuration keys, the test layers, and the acceptance lab.

A local loop that needs no model provider:

```sh
docker compose -f docker-compose.dev.yml up -d postgres
cp config.example.toml config.toml        # set encryption_key, signing paths and the dev database_url
make test                                 # unit tests need no database
make build && make run                    # then check GET /health and the console
```

The acceptance lab additionally needs Docker, at least one real upstream, and a direct endpoint per configured format for the benchmark; it is not a substitute for the unit tests.

Before changing documentation, keep these rules in mind: `docs/agent` is English, aligned with the code, and ends with a `## Related` section; `docs/human` is bilingual with matching section counts; backticked repository paths and `make` targets are checked by [internal/app/docs_test.go](../../internal/app/docs_test.go). Run `make format` before handing off.

## Reading paths

| Task | Read |
| --- | --- |
| Onboarding | this page → [architecture](architecture.md) → [engineering](engineering.md) |
| Research basis or related work | [research](research.md) → the cited paper or system → the named package |
| Gateway behavior | [architecture](architecture.md) → [security](security.md) → [engineering](engineering.md) |
| Task or agent lineage | [architecture](architecture.md) → `internal/lineage` → [engineering](engineering.md) |
| Information flow or labels | [ifc](ifc.md) → [architecture](architecture.md) → `internal/threat/builtin` |
| Capability or approval | [capability](capability.md) → [security](security.md) → `internal/authority` |
| Evidence or verification | [evidence](evidence.md) → [security](security.md) → `internal/evidence` |
| Control plane or console | [architecture](architecture.md) → [engineering](engineering.md) |
| Security work | [architecture](architecture.md) → [security](security.md) |
| Build, test, or acceptance | [engineering](engineering.md) |

## Document map

| Page | Content |
| --- | --- |
| [architecture](architecture.md) | task/agent model, lineage, reducer, pipeline and gates, protocol conversion, supply, storage |
| [security](security.md) | trust boundary, invariants, detectors, findings, policy, approvals, redaction and evidence |
| [ifc](ifc.md) | labels, provenance, taint, joins and provenance spans |
| [capability](capability.md) | signed tokens, constraints, intent binding, attenuation and consumption |
| [evidence](evidence.md) | keyless chains, signed checkpoints, bundle contents, verification order and failure modes |
| [engineering](engineering.md) | toolchain, configuration, commands, tests, package rules, acceptance lab, current status |
| [research](research.md) | research problem, paper-by-paper analysis, implementation mapping, limits and roadmap |
| [reference](reference/events.md) | generated tables for event kinds, finding codes, detectors, console errors, console API and gateway routes |

The acceptance lab manual lives in [testenv/README.md](../../testenv/README.md); the engineering page points at it rather than repeating its content. The pages under [reference](reference/events.md) are generated by `cmd/docsgen`, so they cannot drift from the code; `make contract` fails when one is stale.

## Provenance and limits

The research basis, each paper's problem and mechanism, and the mapping to current behavior are in [research](research.md). In summary, external observation and causal correlation follow AgentSight; exact-plus-inferred lineage and the explicit unresolved state follow the ContextSpy specification, with a project-specific native-session rule described there; the delegation-scoped information model follows _Observability for Delegated Execution in Agentic AI Systems_; task, turn and resumed-task boundaries draw on dialogue and session segmentation work; the three finding axes come from AgentDoG; deterministic tool and destination checks are adapted from AgentGuard and the least-privilege framing of Progent. The implementation lives in `internal/lineage`, `internal/ledger`, `internal/state`, `internal/threat`, and `internal/evidence`.

Coverage depends on where the recorder sits. A deployment that does not route an agent through the gateway has no record of that agent. The deterministic controls are rule-based: they detect known shapes and enforce declared sinks, not arbitrary intent. The optional decision model can add a veto to an allowed tool call; it cannot make an insecure action safe. Lineage resolution sees only the requests that reach the gateway; a client that sends no history, no provider link and no native hint becomes an independent task.

## Related

- [architecture](architecture.md)
- [security](security.md)
- [ifc](ifc.md)
- [capability](capability.md)
- [evidence](evidence.md)
- [engineering](engineering.md)
- [research](research.md)
- [Human documentation](../human)
