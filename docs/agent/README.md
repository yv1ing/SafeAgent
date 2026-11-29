# SafeAgent code guide

This directory is the implementation guide for SafeAgent. It is written for engineers and coding agents who will change the repository, and it assumes no prior context. Product-level documentation lives in [docs/human](../human); this guide describes the code that exists at HEAD.

## Project positioning

SafeAgent is a self-hosted security gateway for agent behavior. It sits between agent clients and model providers and exposes one endpoint for four model APIs: Chat Completions, Responses, Anthropic Messages, and Gemini. A request is decoded into one canonical wire model, redacted, checked at the ingress, routed to a provider channel, and encoded in that channel's protocol. The response is checked again, the original values are restored, and only then does it reach the client. A complete tool call is held in the gateway until the action gate releases it, blocks it, or refers it for approval.

One delegated task is one **trajectory**. The gateway appends events for model requests, tool calls, context assembly and compaction, memory reads and writes, delegation, approvals, rollbacks, and control changes. The event chain is signed and checkpointed, and any trajectory can be exported as an offline-verifiable evidence bundle. The console reads the same record; calls, findings, states, and summaries are derived views.

The gateway and console are written in Go. PostgreSQL 17 is the only durable store, and a single process owns a database at a time. The console is a React application that is compiled into the server binary with the `embedded` build tag.

The project claims a visible, verifiable record of what crossed which boundary and which deterministic control produced a decision. It does not claim formal safety, complete capture, or the absence of prompt injection.

## Why the trajectory is the unit

A gateway observes individual requests and responses. That view cannot explain why an agent acted on turn 700, whether compaction removed a constraint, or whether a rollback left inference state alive. These questions concern **state transfers** across the working context, session history, memory, the environment, and the inference server.

SafeAgent therefore treats one delegated task as a trajectory. A call is an interval within the trajectory, and a state transfer is the atomic audit event. The event log is authoritative; calls, findings, states, edges, and summaries are projections rebuilt from it.

The same record serves three consumers. The online pipeline reads state to make gate decisions and appends the decisions it made. The console reads the record to explain what happened and to manage the configuration that shapes future decisions. The evidence commands read the record to prove, without the database, that a trajectory was not modified after it was written.

## System map

```mermaid
flowchart TB
    Client["agent client"] --> Transport["transport/gateway"]
    Browser["console browser"] --> ConsoleTransport["transport/console"]
    Transport --> Pipeline["pipeline"]
    Pipeline --> LLM["llm: model, codec, provider, stream"]
    Pipeline --> Redact["redact"]
    Pipeline --> Guard["policy, threat, state, decision"]
    Pipeline --> Storage["storage/repository"]
    ConsoleTransport --> Service["service: access, console, control, guard"]
    Service --> Storage
    Storage --> PG[("PostgreSQL 17")]
    Harness["harness SDK"] --> Storage
    Commands["cmd/safeagent evidence commands"] --> Storage
```

A generation request is authenticated, decoded, classified, redacted, checked at ingress, routed, checked at action and release, and appended to the event log. `repository.Append` writes the events, reduces state, and updates the projections in one transaction. The console, the harness SDK, and the evidence commands read those records back.

## Core constraints

<!-- prettier-ignore -->
| Constraint                  | Consequence                                                                                                                                         |
| --------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------- |
| One write model             | `trajectory_events` is authoritative; `segments` and `blobs` are the content it references. Edges, state, calls, findings, and summaries are rebuilt from events. Checkpoints are derived at append time and are not rebuilt. |
| One state per trajectory    | `trajectory_states` is a deterministic reduction of the event range. Rebuilding projections from events is safe.                                    |
| A call is an interval       | `action.proposed` opens it; `action.executed` or a terminal `gate.decision` closes it.                                                              |
| Explicit lineage            | `edges` connects content, tool actions, and authorization. Consumers do not infer causality from timestamps.                                         |
| Visible completeness        | A trajectory below its coverage threshold cannot be `safe`, and a capture gap is a finding.                                                          |
| Recorder has no signing key | The gateway assigns sequence numbers and signs chains and checkpoints. The harness can append state transfers, not authorization or approval events. |
| One process per database    | A PostgreSQL advisory lock is held for the process lifetime. A second instance refuses to start.                                                    |
| No migration path           | A different schema fingerprint is refused at startup. The database must be recreated.                                                               |
| The instance key is the root of trust | It authenticates chains and bundles and seals stored secrets. It is never written to the database; losing it makes existing data unverifiable. |

## Package layout

```text
cmd/safeagent            serve, schema, openapi, verify-trajectory, export-bundle, verify-bundle
cmd/securitycheck        fails a release when govulncheck reports a symbol-reachable vulnerability
cmd/docsgen              renders the reference tables under docs/agent/reference and checks them for staleness
internal/classify        call classification: operation, purpose, purpose source and lane
internal/trajectory      event types, payloads, canonical hashing and the chain
internal/state           reducer, labels, capabilities, obligations, approvals, coverage, risk
internal/threat          findings, detectors, invariants and the threat catalogue
internal/threat/builtin  schema, content and flow detectors
internal/policy          ordered CEL policy and phase compilation
internal/decision        semantic decision-model boundary and client
internal/evidence        Merkle checkpoints, bundle build and offline verification
internal/harness         state-transfer SDK used by an agent harness
internal/pipeline        admission, gates, routing, streaming, settlement and append
internal/observation     protocol-neutral items, targets, trust and locators
internal/llm             canonical wire model, four codecs, providers and stream engine
internal/redact          reversible masking and value identities
internal/storage/entity  bun row types
internal/storage/projection  pure projection rules shared by store and tests
internal/storage/repository  PostgreSQL store, schema baseline, append transaction and queries
internal/service         access, console, control and decision-model guard use cases
internal/transport       gateway and console HTTP transports
internal/platform        configuration, limits, metrics, netguard, routing, cryptography
internal/app             composition root, bootstrap and process lifecycle
internal/testkit         in-memory fixtures importable only from tests
web                      React console, OpenAPI document and generated client
testenv                  acceptance lab: protocol matrix, agent CLIs, browser and benchmarks
```

Dependencies point from transport to service to storage, with the pipeline below the transports and the domain libraries (`classify`, `trajectory`, `state`, `threat`, `policy`, `decision`, `evidence`, `harness`, `observation`, `redact`, and `llm/*`) below service and pipeline. [internal/app/architecture_test.go](../../internal/app/architecture_test.go) is the executable version of this rule.

## Working in the repository

```sh
make deps                                  # locked Go modules and frontend dependencies
cp config.example.toml config.toml         # fill in database_url and a 32-byte instance_key
make build                                 # build/bin/safeagent with the console embedded
build/bin/safeagent -config config.toml serve
```

On first start the server initializes the schema, prints a generated administrator password once to stdout, and serves the console at `/console/`. `make verify` runs the static checks and the test suite. [engineering](engineering.md) documents every target, the configuration keys, the test layers, and the acceptance lab.

A local loop that needs no model provider:

```sh
docker compose -f docker-compose.dev.yml up -d postgres
cp config.example.toml config.toml        # set instance_key and the dev database_url
make test                                 # unit tests need no database
make build && make run                    # then check GET /health and the console
```

The acceptance lab additionally needs Docker, at least one real upstream, and a direct endpoint per configured format for the benchmark; it is not a substitute for the unit tests.

Before changing documentation, keep these rules in mind: `docs/agent` is English, aligned with the code, and ends with a `## Related` section; `docs/human` is bilingual with matching section counts; backticked repository paths and `make` targets are checked by [internal/app/docs_test.go](../../internal/app/docs_test.go). Run `make format` before handing off.

## Reading paths

<!-- prettier-ignore -->
| Task                       | Read                                                                                      |
| -------------------------- | ----------------------------------------------------------------------------------------- |
| Onboarding                 | this page → [architecture](architecture.md) → [engineering](engineering.md)               |
| Gateway behavior           | [architecture](architecture.md) → [security](security.md) → [engineering](engineering.md) |
| Control plane or console   | [architecture](architecture.md) → [engineering](engineering.md)                           |
| Security work              | [architecture](architecture.md) → [security](security.md)                                 |
| Build, test, or acceptance | [engineering](engineering.md)                                                             |
| Storage, audit, or evidence| [architecture](architecture.md) → [security](security.md)                                 |

## Document map

<!-- prettier-ignore -->
| Page                             | Content                                                                                    |
| -------------------------------- | ------------------------------------------------------------------------------------------ |
| [architecture](architecture.md)  | trajectory model, reducer, pipeline and gates, protocol conversion, supply, storage        |
| [security](security.md)          | trust boundary, invariants, detectors, findings, policy, approvals, redaction and evidence |
| [engineering](engineering.md)    | toolchain, configuration, commands, tests, package rules, acceptance lab, current status   |
| [reference](reference/events.md) | generated tables for event kinds, finding codes, console errors, and the console API       |

The acceptance lab manual lives in [testenv/README.md](../../testenv/README.md); the engineering page points at it rather than repeating its content. The pages under [reference](reference/events.md) are generated by `cmd/docsgen`, so they cannot drift from the code; `make contract` fails when one is stale.

## Provenance and limits

The trajectory ledger, the state-transfer taxonomy, and the evidence bundle follow [Securing and Auditing Long-Horizon LLM Agents](https://arxiv.org/abs/2611.23346). The three finding axes come from AgentDoG; deterministic tool and destination checks are adapted from AgentGuard. The implementation lives in `internal/trajectory`, `internal/state`, `internal/threat`, and `internal/evidence`.

Coverage depends on where the recorder sits. A deployment that does not route an agent through the gateway has no record of that agent. The deterministic controls are rule-based: they detect known shapes and enforce declared sinks, not arbitrary intent. The optional decision model can add a veto to an allowed tool call; it cannot make an insecure action safe.

## Related

- [architecture](architecture.md)
- [security](security.md)
- [engineering](engineering.md)
- [Human documentation](../human)
