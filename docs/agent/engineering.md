# Engineering

## Toolchain

- Go 1.27.5
- Node.js 22 or newer and npm
- GNU Make
- PostgreSQL 17 for integration tests and the acceptance lab
- Docker and `jq` for the acceptance lab
- `curl` and `openssl` for the lab setup

Additional pinned tools are fetched on demand: staticcheck v0.8.2, cyclonedx-gomod v1.9.0, and govulncheck v1.9.0. The agent CLIs used by the lab are pinned in `testenv/agents/Dockerfile`, and Playwright is pinned in the browser image.

`make deps` downloads the locked Go modules and installs the frontend dependencies with `npm ci --ignore-scripts`. Run it once after cloning.

## Configuration

The process reads one TOML file, `config.toml` by default, selected with `-config` or the `CONFIG` make variable. [config.example.toml](../../config.example.toml) is the documented starting point. The loader rejects unknown keys, so a removed setting fails at startup instead of being ignored.

| Key | Default | Meaning |
| --- | --- | --- |
| `database_url` | required | PostgreSQL connection string |
| `encryption_key` | required | 32 random bytes, standard base64. Seals channel and decision-model credentials and content objects, and keys placeholder and fingerprint HMACs. Never stored in the database |
| `signing_key_file` | required | PEM PKCS#8 Ed25519 private key. Signs task and instance checkpoints and evidence manifests; the file must not be group or world readable |
| `signing_public_file` | required | PEM Ed25519 public key; must match the private key |
| `signing_key_id` | required | identifier written into every checkpoint and manifest |
| `listen` | `127.0.0.1:8080` | HTTP listen address |
| `metrics_listen` | empty | optional expvar metrics listener on its own address; empty disables it. A non-loopback address requires `metrics_token`. The lab enables it on `127.0.0.1:19090` |
| `metrics_token` | empty | bearer token for the metrics listener; required when `metrics_listen` binds a non-loopback address |
| `secure_cookies` | `true` | mark the console session cookie Secure; disable only for plain-HTTP local work |
| `public_origin` | empty | absolute HTTP(S) origin behind a reverse proxy, used for the same-origin check |
| `trusted_proxies` | empty | IP addresses or CIDR ranges whose `X-Forwarded-For` is trusted |
| `max_request_bytes` | 8 MiB | request body limit, 1 KiB to 64 MiB |
| `max_response_bytes` | 32 MiB | non-streaming response limit, 1 KiB to 128 MiB |
| `max_stream_bytes` | 64 MiB | streamed response limit, 1 KiB to 128 MiB |
| `stream_idle_seconds` | 60 | upstream stream idle timeout, 1 to 600 seconds |
| `max_attempts` | 3 | provider attempts per call, 1 to 10 |
| `shutdown_seconds` | 30 | graceful drain budget, 1 to 600 seconds |
| `operation_log_days` | 365 | console operation log retention, 1 to 3650 days |
| `tool_hold_bytes` | 1 MiB | frames queued while a tool call waits for its verdict, 4 KiB to 64 MiB |
| `task_idle_seconds` | 300 | idle window before a main task is closed and its instances are ended, 1 to 86400 seconds |
| `lab_auto_approve_tools` | `false` | skips the approval requirement; set only by the lab runner |

The build example below generates both keys. Back up the encryption key and signing pair. Losing the encryption key makes stored credentials and content unreadable. A new signing key creates a new signing identity.

## Commands

| Command | Behavior |
| --- | --- |
| `make deps` | `go mod download` and `npm ci --ignore-scripts` for the console |
| `make generate` | regenerate `web/openapi.json`, the generated frontend client, and the `docs/agent/reference` tables |
| `make format` | gofmt, console Prettier, lab JavaScript Prettier, and documentation Prettier |
| `make check` | contract freshness, the `request<` hand-written client guard, staticcheck, gofmt, `go vet`, frontend types, and formatting; fails when the contract, the client, or a reference table is stale |
| `make contract` | render the OpenAPI document into `build/`, regenerate the client, and check the `docs/agent/reference` tables, then fail when any differs from the committed copy |
| `make staticcheck` | run staticcheck v0.8.2 |
| `make test` | Go race tests, frontend unit tests, and `testenv` tests for protocol clients, agent events, scripts, call accounting and reports |
| `make integration` | repository and pipeline integration tests against `SAFEAGENT_TEST_DATABASE` |
| `make verify` | `make check` followed by `make test` |
| `make build` | build `build/bin/safeagent` with the console embedded |
| `make release` | build static `build/release/safeagent_<version>_<os>_<arch>.tar.gz` archives and `checksums.txt` |
| `make run` | run the backend with `CONFIG`; serve the console from `web/dist` |
| `make web` | run the console dev server on `:5173`, proxying the API to `:8080` |
| `make dev` | run the backend and the console dev server together |
| `make security` | write dependency inventories, SBOMs, and vulnerability reports to `build/security` |
| `make clean` | remove `build` and `web/dist` |
| `make lab-setup` | build and start the disposable acceptance lab |
| `make lab-restart` | rebuild the console and binary, restart the lab gateway |
| `make lab-agents` | run the four agent CLIs through every configured route, the 16-turn long session, MCP, skills, commands, hooks, structured output, images, parallel tools, reasoning continuity and delegation |
| `make lab-preflight` | refresh the agent image from the pinned Dockerfile and record the CLI versions and required headless capabilities in `build/lab/capabilities.json` |
| `make lab-fixtures` | validate the MCP server, skills, commands, hooks, image and long-session fixtures without a gateway |
| `make lab-showcase` | capture the console example screenshots through the browser service |
| `make lab-protocol` | live client-by-channel protocol matrix |
| `make lab-auxiliary` | model listing, token counting, Responses lifecycle, embeddings, and WebSocket checks |
| `make lab-task` | cross-session links, tool loops, task isolation, projection rebuild, corrections and offline checks |
| `make lab-control-plane` | provider connect, soft delete and restore, impact, and degraded health |
| `make lab-observability` | metrics counters and gauges, request ids, security headers, OpenAPI and API 404 handling |
| `make lab-policy` | request, tool-call, and tool-result enforcement |
| `make lab-redaction` | default and custom detectors, blocking, alerting, immutable positions, restore, and the redaction index |
| `make lab-approval` | approval request, grant, single-use consumption, and deny flows |
| `make lab-decision` | decision-model veto, authorization, unavailability, timeout, budget, and disabled configuration |
| `make lab-threat` | detector findings, coverage, redaction index, and chain status |
| `make lab-security` | authentication, quotas, isolation, console permissions, and stream review |
| `make lab-faults` | failover, truncation, tool holds, audit projection, auxiliary mapping, and limits |
| `make lab-browser` | Playwright console acceptance suite |
| `make lab-integration` | repository and pipeline integration tests on a disposable lab database |
| `make lab-performance` | deterministic local overhead, concurrency scaling, feature cost, and gateway resources |
| `make lab-benchmark` | interleaved direct-versus-gateway benchmark across text, long-context and tool-call workloads with confidence intervals and exact audit accounting |
| `make lab-audit` | verify every stored task chain on the lab database |
| `make lab-report` | aggregate the latest results into `build/lab/report.{json,md}` |
| `make lab-acceptance` | run every suite in order, evaluate the criteria, and clean up on success |
| `make lab-down` | stop the lab and remove its containers, volume, and runtime files |

`make help` prints the same list.

| Variable | Effect |
| --- | --- |
| `CONFIG` | selects the configuration file |
| `SAFEAGENT_TEST_DATABASE` | points the integration tests at a PostgreSQL database |
| `FRESH=1` | recreates the lab database on setup |
| `PURGE=1` | also removes local lab images on teardown |
| `KEEP_LAB=1` | skips teardown after a successful acceptance run; a failed run always keeps the lab |
| `SKIP_WEB=1` | skips the console rebuild in `lab-restart` |
| `LAB_BENCH_STRICT=1` | makes a standalone benchmark enforce its performance budgets |
| `LAB_PERF_STRICT=1` | does the same for the local performance suite |

## Build and run

```sh
make deps
cp config.example.toml config.toml
openssl rand -base64 32          # paste the result into encryption_key
openssl genpkey -algorithm ED25519 -out signing.pem
openssl pkey -in signing.pem -pubout -out signing.pub
make build
build/bin/safeagent -config config.toml serve
```

`make run` runs the command with `go run` and serves the console from `web/dist`, so it needs a prior `make build` (or `npm --prefix web run build`); `make web` only starts the Vite dev server. `make dev` runs the backend plus the Vite dev server on `:5173`; Vite proxies `/console/api` to `127.0.0.1:8080`.

The console is embedded only with the `embedded` build tag. `web/dist` is not committed; `make build` produces it and then builds with `-tags embedded`. The root `Dockerfile` performs the same two stages and ships a distroless image that runs as a non-root user.

`docker-compose.dev.yml` runs PostgreSQL and pgAdmin for local development; `docker-compose.prod.yml` bind-mounts `./postgres_data` for PostgreSQL and runs the gateway with port 8080 published on all interfaces, without pgAdmin. Both files keep the database credentials inline; change the defaults before starting either stack. [Getting started](../human/getting-started.md) covers the configuration values. Starting only `postgres` from the development file still works for the unit and integration loops below.

## Release

`make release VERSION=<version>` builds `build/release/safeagent_<version>_<os>_<arch>.tar.gz` for linux/amd64, linux/arm64, darwin/amd64, darwin/arm64 and windows/amd64, embeds the console, and includes LICENSE and NOTICE; it also writes `checksums.txt`. On every `v*` tag, the [release workflow](../../.github/workflows/release.yml) runs `make verify`, `make security` and this target, then attaches the archives to the GitHub release. The binary is static (`CGO_ENABLED=0`), so a deployment needs PostgreSQL, `config.toml` and the signing key files specified in that configuration.

## Contract

The Go transport DTOs are the source of truth. `go run ./cmd/safeagent -output web/openapi.json openapi` renders the OpenAPI document, `npm --prefix web run generate` runs Orval to produce the typed client under `web/src/api/generated`, and `go run ./cmd/docsgen` renders the reference tables under `docs/agent/reference` for events, findings and detectors, gateway routes, console errors, and the console API. The generator builds the reference from the ledger and detector registries, the threat catalogue, the gateway route table, and the console specification built from the transport DTOs, so the reference cannot drift from the code. The console never uses a hand-written API client; `make check` fails when `web/src/features`, `web/src/app`, or `web/src/components` contains a hand-written `request<` call.

`make generate` runs all three generators. `make contract` renders the OpenAPI document into `build/`, regenerates the client in the working tree, runs `go run ./cmd/docsgen -check`, and compares both against the committed copies. A mismatch means the code changed and the generated files were not regenerated; the fix is `make generate`, not editing the generated files. `make check` depends on `make contract`, so both fail when `web/openapi.json`, the generated client, or any `docs/agent/reference/*.md` file is stale.

## Tests

| Layer | Location | Scope |
| --- | --- | --- |
| unit | beside each package | hashing, lineage resolution, reducer, invariants, detectors, evidence, policy, approval transitions, codecs, streaming, routing, redaction, limits, console services, transports |
| integration | `internal/storage/repository`, `internal/pipeline` | append transaction, receipt replay, projections, checkpoint finality, payload tampering, interrupted-call recovery and reconciliation, traffic-series totals, end-to-end lineage assignment, recorded assignment evidence, the content index, and administrator annotation records |
| frontend | `web/tests` | pure helpers for calls, providers, routes, redaction, formatting, highlighting, i18n, navigation and task views, run with `node --test` |
| browser | `testenv/browser` | rendered console pages and flows with Playwright |
| acceptance | `testenv` | real clients, real upstreams, agent CLIs, faults, and benchmarks |

`make test` runs Go tests with the race detector, the frontend unit tests, and the `testenv` unit tests for protocol client parsing, agent event parsing, script rendering, call accounting, and report formulas and criteria. It needs no database or network. `make integration` requires `SAFEAGENT_TEST_DATABASE` and uses the `integration` build tag; it recreates the public schema, so never point it at data that matters. `make check` runs only static checks and does not execute tests. `make verify` runs both.

Unit tests sit beside the package that owns the behavior; run one package with `go test ./internal/pipeline`. Integration tests use the build tag and a real database. Console behavior that must render belongs in the Playwright suite, and end-to-end gateway behavior belongs in the acceptance lab; do not duplicate those layers in unit tests. Cross-package fixtures live in `internal/testkit` and may be imported only from `_test.go` files, which the architecture test enforces.

`make integration` does not provision anything. The database named by `SAFEAGENT_TEST_DATABASE` must be disposable and the role must be able to drop and create the public schema; the tests recreate it on every run. A local starting point:

```sh
docker compose -f docker-compose.dev.yml up -d postgres
docker compose -f docker-compose.dev.yml exec postgres createdb -U safeagent safeagent_integration
SAFEAGENT_TEST_DATABASE='postgres://safeagent:change-me@127.0.0.1:5432/safeagent_integration?sslmode=disable' make integration
```

`make lab-integration` starts the lab database, creates `safeagent_integration`, and runs the same tests.

## Continuous integration

The [CI workflow](../../.github/workflows/ci.yml) runs `make verify` and `make security` on every push and pull request, and a second job starts PostgreSQL 17 and runs the integration tests with the `integration` build tag against a disposable database. The [release workflow](../../.github/workflows/release.yml) runs `make verify`, `make security` and the release build for a `v*` tag. Run the same gates locally before pushing: `make check` (which includes `make contract`), `make test`, `make integration` against a disposable PostgreSQL 17 database, and `make security`. The Playwright console suite and the rest of the acceptance lab are not part of those gates because they need provider credentials and real spend, so run `make lab-acceptance` locally instead.

## Package rules

| Rule | Reason |
| --- | --- |
| transport → pipeline and service → storage is the dependency direction | a transport never imports the repository, and the pipeline never imports a transport |
| domain libraries do not import service, repository, transport, or `llm` | `classify`, `lineage`, `ledger`, `state`, `authority`, `ifc`, `capability`, `threat`, `policy`, `decision`, `evidence`, `observation`, `redact`, and the `llm/*` packages stay reusable and testable |
| `internal/llm/model` depends only on the standard library | the canonical wire model is the shared vocabulary, not a consumer of platform code |
| `internal/storage/projection` is pure | the PostgreSQL store and the in-memory test store apply the same projection rules |
| the console does not name the wire model | `internal/observation/adapter` is the only bridge between console observations and the wire model |
| `internal/testkit` is test-only | the fixtures must not enter the server binary |
| the threat engine has no storage dependency | invariants run online, offline, and in tests with the same inputs |
| signing is a shared platform utility | `authority`, `capability` and `evidence` verify the one Ed25519 identity; a second implementation would fork the trust root |

[internal/app/architecture_test.go](../../internal/app/architecture_test.go) parses imports and `go list -deps` output to enforce these rules.

## Common changes

| Change | Files to touch | Verification |
| --- | --- | --- |
| new event kind | `internal/ledger` kind, payload and registry; `internal/state` or `internal/authority` reducer; `internal/storage/projection`; `internal/storage/repository/task_authority.go` when it is authority; `internal/threat/invariants.go` when it can violate an invariant; `internal/storage/repository/append.go`; console DTO; [event reference](reference/events.md) is regenerated | unit tests for reduce/hash; a lab scenario when it crosses the gateway |
| new capability | `internal/capability` name and sensitivity; sink mapping in `internal/pipeline/policy.go`; token constraint projection in `internal/storage/repository/task_authority.go`; reducer check in `internal/authority` | capability and authority tests; a lab action that spends the token |
| new detector | implement and register in `internal/threat`; add finding codes, origins, axes and catalogue entries; add the detector id to the phase lists in `internal/pipeline/policy.go` if it should run online | detector tests, engine tests, policy test endpoint, lab threat suite |
| new policy phase | CEL surface and compilation in `internal/policy`; gate wiring and detector list in `internal/pipeline/policy.go`; console editor; policy test endpoint; [security](security.md) phase table | contract tests for limits and compilation; lab policy suite |
| new console endpoint | typed declaration in `internal/transport/console`; service method; console page, router entry, and query; `make generate` | `make contract`; console typecheck; Playwright page check |
| schema change | `internal/storage/repository/schema.sql`; entity rows; repository queries; storage section of [architecture](architecture.md) | recreate every database: `FRESH=1 make lab-setup`, `make integration`; schema documentation test |
| new provider | endpoint declaration in `internal/llm/provider/builtin`; possibly discovery and auxiliary specs | provider registry tests, lab control-plane and protocol suites |
| new protocol | codec plus capability descriptors in `internal/llm/codec`; transport route; client-facing capability tests | codec format and fuzz tests, protocol matrix |

The four policy phases map to the three gates and their detector sets in `internal/pipeline/policy.go`. A protocol change must keep policy, redaction, and audit reading the canonical model rather than branching by vendor. Any change that adds a documented behavior should update the matching agent page in the same commit.

## Acceptance lab

The lab in `testenv/` is a disposable environment for checks a unit test cannot make: the four wire protocols through real clients, the four agent CLIs, the console in a headless browser, injected provider failures, and a performance comparison against direct provider calls. PostgreSQL, the agent CLIs, and the browser run in Docker; the gateway runs on the host so a change can be rebuilt without an image. A run needs at least one real provider and spends real tokens.

The [lab manual](../../testenv/README.md) covers the topology and lifecycle, the environment contract, what setup provisions, the suite list, the evidence layout, the acceptance criteria, the extension points, and troubleshooting. `testenv/acceptance.json` is the machine-readable policy for required suites and thresholds, and `testenv/scripts/acceptance.sh` fixes the order and the runner behavior. A change that adds or alters a lab check updates the manual and the suite registration in the same commit.

`make lab-acceptance` runs `make verify` first, then every suite, then the aggregate report; it keeps the lab on failure and tears it down on success unless `KEEP_LAB=1`. The secrets under `testenv/.env` and `testenv/runtime` are lab-only and never belong in a deployment.

The cross-session path has three test layers. Header-free pipeline tests exercise long transcripts, intervening traffic, conflicting histories and matched versus unrelated arguments. The PostgreSQL integration tests exercise result ownership, lookup time and key boundaries, closed tasks and projection replay. The live task suite requires three tasks, one continuation and one result match, with stable identities from every entry point. The report rejects incomplete or pre-trajectory evidence. Use a fresh disposable schema for this version. No migration of previous schemas is supplied.

For each CLI, `session-tools` and `long-session` read task details through the console API. Each generation needs an assignment. The run must contain a resolved parent link and a client tool result that points back to its proposal, with the same wire ID and a reciprocal result reference. The report shows unresolved assignments and unmatched proposals separately. Inspect those counts even for a passing run.

## Current status

Implemented:

- **Ledger and evidence.** The keyless hash-linked event log and its projections; the task authority chain with approvals, capability grants, signed capability tokens and attenuation; Ed25519-signed checkpoints and offline evidence export and verification.
- **Request path.** Four protocol codecs with bidirectional streaming conversion; reversible redaction with per-call restoration and all built-in detectors enabled by default; ingress, action and release gates; the CEL policy and approval model with approver activation; the deterministic detectors and invariants; information-flow labels, taint and provenance in [ifc](ifc.md).
- **Supply and controls.** The provider supply graph with routing, failover, breakers and quotas.
- **Task model.** The task and agent lineage engine with a keyed content index, recorded online evidence, duplicate-attempt counts and a read-time correction overlay; redacted task and turn goals.
- **Console.** The task timeline, agent swimlanes, related tasks, input and downstream queries, and administrator-only content bodies.
- **Delivery.** The acceptance lab and a security scan that blocks a release on symbol-reachable vulnerabilities.

Remaining work:

- Approval-gated declassification of a content label. A label is never lowered today; an approval authorizes one action instead.
- A finer package split of the repository and pipeline layers.
- Policy-version approvals in a verifiable authority chain. Today they live in the control-plane tables, and the active policy is snapshotted into a bundle.
- Automatic re-resolution of stored assignments when later evidence arrives. Today the online decision is recorded, and an administrator correction or a projection rebuild changes the view.
- A per-call toggle between the restored client view and the redacted upstream view.
- A labeled lineage benchmark and confidence calibration.
- A compensation catalog and external-effect adapters.
- SIEM export.
- Partitioned event storage and a streaming projector for very long tasks.
- A versioned ground-truth benchmark for the invariants and the decision model.

Known limits: there is no database migration; rate limits, breakers, and the control-plane mutex are process-local; traffic rollups cover the main lane only; and console access is a project role (viewer, approver, administrator) plus the global administrator flag.

## Related

- [agent guide](README.md)
- [architecture](architecture.md)
- [security](security.md)
- [ifc](ifc.md)
- [capability](capability.md)
- [evidence](evidence.md)
