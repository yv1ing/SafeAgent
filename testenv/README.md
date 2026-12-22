# Acceptance lab

The `testenv/` lab exercises four model protocols, four agent CLIs, the console in a browser and simulated provider failures. Benchmarks compare direct provider calls with calls through the gateway. PostgreSQL, the CLIs and the browser run in Docker. The gateway runs on the host.

A lab run needs at least one real provider and spends real tokens. The lab manual lives here; the [engineering guide](../docs/agent/engineering.md) covers where the lab sits in the change workflow and which changes need which suite.

## Topology

```text
host
├── gateway          build/bin/safeagent -config testenv/runtime/config.toml serve
│                      :8080   API and embedded console
├── Docker
│   ├── database     postgres:17-alpine, 127.0.0.1:55432 -> 5432, volume pgdata
│   ├── agents       claude, codex, agy, pi (profile agents)
│   └── browser      Playwright (profile browser)
└── fault upstreams  127.0.0.1:18080 (faults), :18081 (approval), :18082 (observability),
                       :18083 (redaction), :18084 (decision), :18085 (performance)
```

- The agent and browser containers join the `lab` network and reach the gateway through `host.docker.internal`, mapped with `extra_hosts: host.docker.internal:host-gateway`.
- The database publishes only to loopback and keeps its data in the `pgdata` volume, so `make lab-down` without `PURGE` also discards database state.
- The fault upstreams are small Go programs built by the suites; they listen on loopback and never leave the host. The same binary also serves provider-shaped success endpoints, which is what makes the deterministic performance suite and offline lab smoke runs possible.
- There is no migration path. A schema fingerprint mismatch refuses startup, so a schema change requires a fresh database.

| Port  | Owner                                                |
| ----- | ---------------------------------------------------- |
| 8080  | gateway API and console                              |
| 55432 | PostgreSQL, published on 127.0.0.1                   |
| 18080 | fault upstream, started by `make lab-faults`         |
| 18081 | fault upstream, started by `make lab-approval`       |
| 18082 | fault upstream, started by `make lab-observability`  |
| 18083 | fault upstream, started by `make lab-redaction`      |
| 18084 | fault upstream, started by `make lab-decision`       |
| 18085 | fault upstream, started by `make lab-performance`    |
| 19090 | expvar metrics listener, enabled by `make lab-setup` |

## Prerequisites

- Linux or WSL2. The scripts use GNU `seq`, `date +%3N`, `setsid`, and Linux `/proc`. Restart and teardown check each recorded PID against the executable and, for the gateway, the lab configuration path. They leave unrelated listeners alone.
- Docker Engine with Compose supporting `up --wait`, usable by the current user.
- Go and Node.js with npm, both at the versions the repository pins; the lab builds the gateway, the Go utilities and the console.
- `jq`, `curl`, `openssl`, `make` and `git`. `jq` parses every API response, `openssl` mints the encryption key and the default administrator password, and `git` stamps the report with the commit.
- One or more provider formats: an upstream base URL, an API key and an upstream model name. The benchmark and a full acceptance run additionally need the complete direct URL of each configured format.
- Network access on the first run, to build the agent and browser images and to fetch the pinned static tools used by `make verify`.
- Roughly 4 GB of free disk for images and the database volume.

## Quick start

```sh
cp testenv/env.example testenv/.env
$EDITOR testenv/.env

make lab-setup        # database, gateway, project, channels, routes and keys
make lab-protocol     # the client-by-channel matrix
make lab-acceptance   # every suite, the report, then teardown on success
```

At least one provider format must be configured; `make lab-setup` exits when no `SAFEAGENT_UPSTREAM_<FORMAT>_URL` is present, and also when a `_URL` is set without its key and model. A format with no URL is skipped everywhere else, so protocol and benchmark coverage shrink to the formats that exist. `FRESH=1 make lab-setup` recreates the database and is mandatory after a schema change.

`make lab-acceptance` builds the gateway and console even when reusing a running lab. It stops on failure before the benchmark. If the benchmark fails, the task audit still runs against the same database. Any failure keeps the lab for inspection and produces a non-zero exit status. On success it runs `make lab-down` unless `KEEP_LAB=1`.

## Environment contract

### Provider formats

A format is enabled when its `_URL`, `_KEY` and `_MODEL` are present. A format with no `_URL` is skipped. Setting a `_URL` without both a key and a model is a partial configuration, not a skip: `make lab-setup` exits 1 and names the format, because running against half a format would spend tokens on an upstream the suite cannot reach correctly. The URL is the provider base URL without the endpoint path: setup records it as the channel base URL and the seeded provider supplies the path the catalog adds. Shared `SAFEAGENT_UPSTREAM_KEY`, `SAFEAGENT_UPSTREAM_MODEL` and `SAFEAGENT_UPSTREAM_PROVIDER` act as fallbacks for a format-specific value that is absent.

| Format | Channel format | Default provider | Client surface |
| --- | --- | --- | --- |
| chat | `openai_chat` | openai | `/v1/chat/completions` |
| responses | `openai_responses` | openai | `/v1/responses` |
| messages | `anthropic_messages` | anthropic | `/v1/messages` |
| gemini | `google_gemini` | google | `/v1beta/models/{model}:generateContent` and `:streamGenerateContent` |

Setup validates that the named provider is seeded and exposes the channel format; it reuses the seeded provider rows instead of rewriting them, so a provider with a fixed endpoint keeps it.

### `testenv/.env`

Copy `testenv/env.example` and fill in at least one format. Every variable is read by the lab scripts only.

| Variable | Effect |
| --- | --- |
| `SAFEAGENT_UPSTREAM_<FORMAT>_URL` | provider base URL; enables the format |
| `SAFEAGENT_UPSTREAM_<FORMAT>_KEY` | agent key sent upstream; falls back to `SAFEAGENT_UPSTREAM_KEY` |
| `SAFEAGENT_UPSTREAM_<FORMAT>_MODEL` | upstream model name used for the model row; falls back to the shared model |
| `SAFEAGENT_UPSTREAM_<FORMAT>_PROVIDER` | seeded provider id; defaults to the table above |
| `SAFEAGENT_UPSTREAM_<FORMAT>_HEADERS_JSON` | static headers stored on the channel, for example `{"api-key":"..."}` |
| `SAFEAGENT_UPSTREAM_<FORMAT>_ENDPOINT` | complete direct URL used as the benchmark baseline; required for benchmark and acceptance |
| `SAFEAGENT_UPSTREAM_<FORMAT>_DEFAULT_MAX_OUTPUT_TOKENS` | channel output limit; `0` leaves it unset |
| `SAFEAGENT_UPSTREAM_<FORMAT>_NO_THINKING` | `1` disables reasoning in the benchmark; set `0` when the provider rejects that field |
| `SAFEAGENT_ADMIN_PASSWORD` | console password; when empty setup generates one and writes it to the runtime files |
| `SAFEAGENT_BASE_URL` | origin the scripts and clients call; defaults to `http://127.0.0.1:8080` |
| `SAFEAGENT_LAB_UID` / `SAFEAGENT_LAB_GID` | owner of the agent workspace; defaults to the invoking user, root becomes `1000` |
| `SAFEAGENT_AGENT_TIMEOUT_MS` | per agent case timeout; defaults to five minutes |
| `SAFEAGENT_AGENT_FILTER` | comma-separated agent names to run instead of all four, for triage |
| `SAFEAGENT_AGENT_FORMAT_FILTER` | comma-separated route formats to run instead of every configured route, for triage |
| `SAFEAGENT_AGENT_CASE_FILTER` | substring of a built-in tool name; only matching tool cases run |
| `SAFEAGENT_AGENT_SCENARIO_FILTER` | substring of a deep-interaction scenario name; only matching scenarios run |
| `SAFEAGENT_PROTOCOL_CASE_FILTER` | substring of a protocol case kind; only matching matrix cases run while triaging |
| `SAFEAGENT_PROTOCOL_CONCURRENCY` | protocol cases run in parallel; defaults to 4 |
| `AGENT_NPM_REGISTRY` | npm registry for the agent image build when the default is unreachable |
| `SAFEAGENT_ADMIN_NEW_PASSWORD` | new password used by the browser suite when a forced change is pending |
| `SAFEAGENT_SCREENSHOTS` | screenshot directory inside the browser container |
| `SAFEAGENT_SHOWCASE_PAGES` | comma-separated console page names captured by `make lab-showcase`; empty uses the README selection |

The protocol matrix exposes four optional case toggles, all defaulting to `1`; setting one to `0` removes that optional case: `SAFEAGENT_TEST_REASONING`, `SAFEAGENT_TEST_MEDIA`, `SAFEAGENT_TEST_STRUCTURED`, `SAFEAGENT_TEST_SERVER_TOOLS`.

The benchmark workload is tuned with `LOAD_REQUESTS` (300), `LOAD_CONCURRENCY` (8), `LOAD_WARMUP` (2), `LOAD_MAX_TOKENS` (512), `LOAD_PAIR_BLOCK` (8), `LOAD_CROSS_REQUESTS` (60) and `LOAD_FALLBACK_CONCURRENCY` (4); unset variables take these defaults from `testenv/acceptance.json`. `LAB_BENCH_STRICT` is set to `1` by the acceptance runner; a standalone `make lab-benchmark` only reports the performance numbers.

The local performance suite is tuned with `PERF_REQUESTS` (80), `PERF_PAIR_BLOCK` (4) and `PERF_MAX_TOKENS` (16); `LAB_PERF_STRICT=1` makes a standalone run enforce its p95, p99, first-token and resource budgets.

The agent lab probes the CLI capabilities before a run. `make lab-preflight` writes `build/lab/capabilities.json`; a required flag that disappeared fails before any provider spend. `make lab-fixtures` starts the zero-dependency MCP server and validates every skill, command, hook, image and long-session fixture without a gateway.

### Generated runtime environment

`testenv/.env` is sourced first and `testenv/runtime/env` second, so the generated values win. The file is secret-bearing and gitignored.

| Variable | Meaning |
| --- | --- |
| `SAFEAGENT_PROJECT` | id of the `Protocol Lab` project |
| `SAFEAGENT_AVAILABLE_FORMATS` | space-separated formats that were configured |
| `SAFEAGENT_<FORMAT>_ROUTE` | route name, `lab-<format>` |
| `SAFEAGENT_<FORMAT>_ALIAS` | route alias, `lab-<format>-primary` |
| `SAFEAGENT_CLAUDE_KEY` and peers | agent keys for claude, codex, agy, pi and the matrix client |
| `SAFEAGENT_CLAUDE_KEY_ID` and peers | key ids used to filter calls in the console |
| `SAFEAGENT_METRICS_URL` | expvar metrics listener origin, `http://127.0.0.1:19090` |
| `SAFEAGENT_ADMIN_PASSWORD` | console password |
| `SAFEAGENT_LAB_UID` / `_GID` | workspace owner |

The shell library also exports `SAFEAGENT_LAB_FORMATS` from its `LAB_FORMATS` array. The Node protocol clients read that variable, so the shell and JavaScript suites share one format list instead of maintaining separate constants.

`testenv/runtime/state.json` holds the same data with full channel, route and key values; it is the easiest file to inspect when a suite needs a raw id.

## Setup and provisioned state

`make lab-setup` runs `testenv/scripts/setup.sh`:

1. Reads `testenv/.env`, validates every configured format and resolves the provider for each one. Setup exits when no format has a complete URL, key and model.
2. Creates `testenv/runtime`, the four agent workspaces with a placeholder `hello.txt` containing `bluebird`, and the Pi model catalog.
3. On `FRESH=1`, stops the lab containers and removes the database volume.
4. Waits for PostgreSQL to accept TCP connections. The temporary Unix socket used during initialization is insufficient. A database that already has an administrator is refused unless it was just recreated.
5. Resolves the encryption key: a non-empty database whose key file is gone is refused, otherwise a 32-byte key is generated. It also generates the Ed25519 signing pair when absent.
6. Writes `testenv/runtime/config.toml`, builds the console and the embedded gateway binary, starts the gateway, reads the printed `Initial administrator` line from the fresh log and rotates that password to `SAFEAGENT_ADMIN_PASSWORD` or a generated one.
7. Creates the `Protocol Lab` project with a 30 day retention and no rate, concurrency or token limits.
8. Creates one channel, one channel key, one generation model and one route per format. The route is `lab-<format>` with alias `lab-<format>-primary` and a single target; formats that share a provider share the model row. The chat route becomes the project default, or the first configured format when chat is absent.
9. Creates the agent keys `claude-code`, `codex`, `agy`, `pi` and `matrix`, all with role `agent`, trust level 1 and no limits.
10. Writes `testenv/runtime/env` and `state.json`, chowns the workspace when running as root, and prints a summary with truncated secrets.

Setup is deliberately not idempotent: rerunning it against a provisioned database fails, which keeps a stale lab from silently mixing old keys and routes. Use `FRESH=1` to start over or keep `testenv/runtime` to reuse the existing one.

| Runtime file                  | Content                                                        |
| ----------------------------- | -------------------------------------------------------------- |
| `encryption.key`              | 32-byte encryption key; never leaves the host                  |
| `signing.pem` / `signing.pub` | Ed25519 signing pair; the private key is owner-only            |
| `config.toml`                 | lab gateway configuration                                      |
| `env` / `state.json`          | project, routes, keys and the administrator password           |
| `gateway.log` / `gateway.pid` | gateway output and process id                                  |
| `pi-models.json`              | Pi model catalog mounted into the Pi container                 |
| `workspace/<agent>`           | per-CLI working directory and tool artifacts                   |
| `screenshots/`                | browser screenshots and `report.json`                          |
| per-suite directories         | cookies, fault server logs, bodies, benchmark runs, audit data |

## Commands

| Command | Effect |
| --- | --- |
| `make lab-setup` | build and start the lab, provision the project and the metrics listener; `FRESH=1` recreates the database and containers |
| `make lab-restart` | rebuild the console and the embedded binary, restart the gateway; `SKIP_WEB=1` reuses the current console build |
| `make verify` | formatting, staticcheck, vet, contract freshness, Go race tests, console tests, protocol parser, agent runner and report tests; needs no lab |
| `make lab-observability` | metrics counters, request ids, security headers, the anonymous OpenAPI document and API 404 handling |
| `make lab-redaction` | default and custom detectors, blocking, alerting, immutable positions, restore and the redaction index |
| `make lab-decision` | decision-model veto, authorization, unavailability, timeout, budget exhaustion and disabled configuration |
| `make lab-performance` | deterministic local overhead, concurrency scaling, feature cost and gateway resource metrics |
| `make lab-acceptance` | set up if needed, run `make verify` and every suite in order, write the report, keep the lab on failure, tear down on success |
| `make lab-preflight` | refresh the image from the pinned Dockerfile using the build cache and probe every required headless capability |
| `make lab-fixtures` | validate the MCP server, skills, commands, hooks, image and long-session fixtures offline |
| `make lab-showcase` | capture the console example screenshots through the browser service |
| `make lab-report` | re-aggregate the artifacts already in `build/lab` without running anything |
| `make lab-down` | stop the gateway and fault servers, remove containers, database volume and `testenv/runtime`; `PURGE=1` also removes images |

`make lab-restart` requires a provisioned `testenv/runtime/config.toml` and is the normal inner loop while changing the gateway or console.

Lifecycle flags are passed in the environment: `FRESH=1` recreates the lab database, `PURGE=1` removes the local lab images on teardown, `KEEP_LAB=1` leaves a passing acceptance lab running, and `SKIP_WEB=1` skips the console rebuild in `lab-restart`. `SAFEAGENT_LAB_CONFIG` points `lab-restart` at another configuration file, which is how the agent suite installs its auto-approve copy.

## Layout

| Path | Content |
| --- | --- |
| `testenv/acceptance.json` | required suites and the thresholds the aggregate report enforces |
| `testenv/env.example` | the environment contract with comments |
| `testenv/docker-compose.yml` | database, agent and browser services, plus the `lab` network and `pgdata` volume |
| `testenv/lib/lab.sh` | paths, `.env` loading, compose wrapper, gateway and port lifecycle helpers |
| `testenv/lib/console.sh` | console API client, check counters, cleanup hooks and the shell result records |
| `testenv/lib/protocol.sh` | gateway request builders, response extraction and call/task polling |
| `testenv/lib/client.mjs` | Node client, SSE parsers, console requests and check counters |
| `testenv/scripts` | setup, restart, suite dispatch, agent runner, acceptance, audit, integration, teardown |
| `testenv/suites` | shell acceptance suites |
| `testenv/protocol` | Node protocol suites: matrix, auxiliary and task |
| `testenv/agents` | agent CLI image, configs, capability catalog, fixtures, runner and event parsers |
| `testenv/browser` | Playwright console suite, the README page capture and its image |
| `testenv/load` | load generator and the direct-versus-gateway comparison |
| `testenv/faults` | deterministic upstream used by the faults, approval, observability, redaction, decision and performance suites |
| `testenv/report` | aggregate report generator and the shared formula helpers |

## Suites

Each target runs independently against an existing lab unless noted. The acceptance runner fixes the order because several suites depend on state left by earlier ones.

| Target | Driver | Requires | Evidence |
| --- | --- | --- | --- |
| `make verify` | `Makefile` | no lab | exit status |
| `make lab-protocol` | `testenv/protocol/matrix.mjs` | a configured route and a real upstream | `build/lab/matrix.json` |
| `make lab-auxiliary` | `testenv/protocol/auxiliary.mjs` | a configured route and a console session | `build/lab/auxiliary.json` |
| `make lab-task` | `testenv/protocol/task.mjs` | a chat route, a real upstream and `build/bin/safeagent` | `build/lab/task.json` |
| `make lab-agents` | `testenv/agents/runner/index.mjs` | agent image, routes and the agent CLI containers | `build/lab/agents.json` |
| `make lab-control-plane` | `testenv/suites/control.sh` | gateway and console; restarts the gateway | result records under `build/lab/results` |
| `make lab-observability` | `testenv/suites/observability.sh` | the metrics listener, a gateway call and a console session | result records |
| `make lab-redaction` | `testenv/suites/redaction.sh` | a project and the fault upstream on port 18083 | result records |
| `make lab-decision` | `testenv/suites/decision.sh` | a project and the fault upstream on port 18084 | result records |
| `make lab-policy` | `testenv/suites/policy.sh` | routes and a console session | result records |
| `make lab-approval` | `testenv/suites/approval.sh` | Go toolchain and port 18081; creates its own project | result records |
| `make lab-threat` | `testenv/suites/threat.sh` | routes and an empty active policy | result records |
| `make lab-security` | `testenv/suites/security.sh` | routes for a probe call and an administrator | result records |
| `make lab-faults` | `testenv/suites/faults.sh` | Go toolchain and port 18080; creates its own projects | result records |
| `make lab-browser` | `testenv/browser/console.mjs` | an embedded console build; traffic is optional | `build/lab/browser.json` |
| `make lab-performance` | `testenv/suites/performance.sh` | the fault upstream on port 18085; no provider | `build/lab/performance.json` and `.md` |
| `make lab-benchmark` | `testenv/suites/benchmark.sh` | a direct endpoint per format and a real upstream | `build/lab/benchmark.json` and `.md` |
| `make lab-audit` | `testenv/scripts/audit.sh` | stored tasks and the lab configuration | `build/lab/audit.json` |
| `make lab-integration` | `testenv/scripts/integration.sh` | the database container | Go test output |

Suites that only assert a gate decision (`policy`, `redaction`, `threat` and `security`) retry a request up to three times when the gateway reports a transport-level upstream failure (`upstream_unreachable`, `upstream_stream_failed` or `upstream_response_failed`) and print each retry. Such a failure happens before the upstream model runs, so the retry cannot duplicate a decision, and a persistent failure still reaches the suite as a failure. Stateful approval and decision flows are not retried at the request level.

### verify

`make verify` is `check` plus `test`: gofmt, staticcheck, `go vet`, console type checking and formatting, contract freshness, Go race tests, frontend unit tests, and lab unit tests for protocol client parsing, agent event parsing, script rendering, call accounting, and report formulas and criteria. The acceptance runner runs it first so a formatting or contract regression fails before any provider spend.

### integration

Creates `safeagent_integration` in the lab database, then runs `go test -tags integration -count=1 ./internal/storage/repository/` and `go test -tags integration -count=1 ./internal/pipeline/` against it. The integration tests own that database; the lab `safeagent` database is untouched.

### control plane

Creates its own project and provider graph. The checks cover the connect wizard (provider, channel and catalog models in one call, readable back through each endpoint), route aliases on create and rename, channel impact, acknowledged soft delete and restore of channels and models, acknowledged deletion of custom providers, target degradation, configuration health warnings for disabled channels and models, a gateway restart on a degraded graph with a warning in the log, warning cleanup after repair, and the reset of a built-in provider. It restarts the gateway, so it must not overlap another suite.

### observability

Enables and checks the process signals an operator uses to separate a healthy gateway from a silently failing one. The suite reads the expvar listener, asserts every published process counter and gauge exists, and proves the deltas for one successful failover call (one call, two upstream attempts), one policy-blocked call (one blocked terminal call, one gate decision) and no audit failure. It then checks that the metrics listener is not reachable through the API origin, that in-flight returns to zero, that the goroutine gauge is populated, that gateway responses carry a request id and the framing and content-type protections, that console API responses are not cached and set a referrer policy, that the OpenAPI document is readable without a session and not cached, that an unknown console API path returns a JSON 404, and that `/health` reports ok.

### protocol matrix

Runs every case against every configured route, from every client protocol, in streaming and non-streaming mode. Each case retries a small bounded number of times because a model can occasionally refuse a prompt; a pass after a retry is annotated.

| Case | Proves | Skips |
| --- | --- | --- |
| text, system, long | short text, system instructions and a long prompt survive unchanged |  |
| history, unicode | a multi-turn assistant history and non-ASCII text survive conversion |  |
| alias | a route alias resolves to the same target | Gemini, and any format without an alias |
| tool, tool_choice, parallel | the basic call needs a wire ID, name and arguments. Additional cases check forced tool choice and two parallel calls |  |
| continuation | tool history and reasoning blocks survive |  |
| redaction | an email is restored to the client and the call records a redaction hit |  |
| unknown model | an unknown model is rejected with 404 `model_not_found` or "not configured" | Gemini |
| reject | multi-choice is rejected with 422 `unsupported_multi_choice`, background Responses with 422 `background_not_supported` | a same-wire-format streaming request may pass through; the Messages case |
| usage accounting | input and output tokens are reported on JSON and stream responses |  |
| cache marker and cache usage | a Messages cache marker survives the same protocol and is recorded as a field loss across protocols; a repeated prefix reports cache-read tokens | a provider that does not report cache usage |
| reasoning replay and signature loss | a thinking block with a tool call and result is replayed; a signature the gateway did not issue is recorded as `signature_unverified`, stripped, and the tool loop still reaches the right answer |  |
| long history and long tool history | twelve turns plus a 24 KB first message, and three 30 KB tool results, still reach the right answer |  |
| stream boundary, stop and max tokens | exactly one terminal event, one copy of the text, usage before termination, and `max_tokens`/stop mapped to the client finish reason | Responses has no stop-sequence field; a channel that drops the field is an optional skip |
| image input and image in a tool result | a user image reaches the model; an image inside a tool result is refused with 422 `conversion_failed` before the upstream call | image input depends on the provider; Gemini cannot carry media in a function response |
| reasoning, media, structured, server tool | optional capabilities survive conversion | any provider that lacks the capability |

Each result records its protocol family (`caching`, `reasoning`, `long`, `stream`, or the core category), retries and response loss headers. The suite ends with a classification check: a main call must be `main`/`generation`/`chat` with outcome `ok`, and a call declared with `X-Openai-Subagent: 1` must be a `side`/`subagent` call in the same session and task. The report groups results by client, route, kind and stream, and records p50/p95 latency, token usage, retries, failures and skips.

### auxiliary

Covers the endpoints an agent uses beside generation. Model listing for the OpenAI, Anthropic and Gemini shapes and a single Gemini model; token counting for Messages, Responses and Gemini; the Responses lifecycle (create, retrieve, input items, continue, delete, gone, reuse); the Responses WebSocket when the Node runtime has a global `WebSocket`; expected refusals (unknown response 404, embedding request against a generation model 422); and embeddings passthrough when a channel declares an embedding model. The standard lab has generation models only, so the embedding passthrough is skipped.

It then checks the console accounting: auxiliary calls are hidden from the default list and selectable by lane, carry the derived operation, purpose and outcome, are completed rather than failed when refused, own a standalone task, are hidden from the default task list until `kind=auxiliary` is requested, and are excluded from project stats and monitor denominators. A temporary auxiliary-only project must show empty main-lane denominators while the auxiliary call stays visible through the explicit filter.

### agent CLIs

The four CLIs run concurrently in isolated workspaces, each with a separate agent key. Each CLI tests the configured routes sequentially, then uses its native route or the first available route for tool and session scenarios. The scenarios cover 16-turn sessions, MCP over stdio, project skills, commands, hooks, structured output, images, parallel reads, reasoning continuity, error recovery, session resumption and delegation, subject to the capabilities listed below.

The runner builds the agent image if necessary and restarts the gateway with a temporary configuration that enables `lab_auto_approve_tools`. It restores the normal configuration when the suite ends. Approval enforcement is evaluated separately by the approval suite.

The catalog in `testenv/agents/catalog` declares each CLI's format, key, required tools and capability matrix. `testenv/agents/runner` renders one shell script per scenario, executes every turn in one container so the CLI session store survives, maps gateway calls back to turns with wall-clock markers, and verifies the declared artifacts. `testenv/agents/parser` normalizes the four event streams, including MCP tool names, parallel batches, session ids, hook events and compaction. A capability the official headless surface does not expose is unavailable; an optional capability that cannot complete is skipped with a reason.

| CLI | Native format | Required built-in tools | Deep capabilities |
| --- | --- | --- | --- |
| Claude Code | Messages | Read, Write, Edit, Bash, Glob, Grep, NotebookEdit, TaskCreate, multi-read, large-tool-result, tool-error-recovery | MCP, skill, command, hook, structured output, image, parallel tools, subagent, compaction, fork, reasoning |
| Codex | Responses | shell_command, apply_patch, multi-read, large-tool-result, tool-error-recovery | MCP configuration only (server tools are not exposed in this exec build), structured output, image, parallel tools, compaction, fork, reasoning |
| agy | Gemini | read_file, write_file, edit_file, run_command, multi-read, large-tool-result, tool-error-recovery | MCP, skill, structured output, parallel tools, subagent, reasoning; image, hook, search_web and compaction optional |
| Pi | Chat Completions | read, write, edit, bash, grep, find, ls, multi-read, large-tool-result, tool-error-recovery | MCP, skill, structured output, image, parallel tools, compaction, fork, reasoning |

Each client–route pair requires a successful generation with recorded usage. The report verifies the client protocol, requested route, channel ID and upstream model against the same call. Alias and multi-step scenarios are reported separately. Duplicate runs of one pair cannot satisfy the requirement for another.

The long-session scenario supplies 16 documents of approximately 60 KB each, with a distinct marker in every document. The CLI appends the markers to a file and returns all 16 in order in its final response. Where supported, a fork after the eighth turn must reproduce the first eight markers. A nonzero CLI exit fails the scenario. Both peak and cumulative input must reach 100,000 tokens per client. Gateway input totals already include cache reads and writes. The benchmark adds separate cache counters only when parsing raw Messages responses.

For `session-tools` and `long-session`, the runner checks the task records associated with each generation. Every generation requires an assignment. Each run must contain at least one resolved predecessor and one matched client tool result. A match requires reciprocal references, identical protocol call identifiers, a result status of `matched` and both calls within the run. Each proposal contributes at most one match, including results that report a tool error. Confirmation of external effects requires independent evidence.

The long-session table reports task counts, resolved predecessor links, unresolved assignments and matched results relative to client tool proposals. Branching, context compaction and ambiguous history can each produce additional tasks. The task suite independently checks known predecessors, tool results and task boundaries. Evidence of compaction includes CLI events, hook artifacts and an indirect indicator based on an input decrease of more than 10% following a turn with more than 20,000 input tokens. Compaction is optional for agy and required for the other three CLIs.

The `multi-read` case requires access to multiple files, `large-tool-result` reads a 26 KB file and `tool-error-recovery` requires recovery from a failed initial read. The MCP scenario checks the `MCP_ECHO:` prefix in both the generated file and the tool event stream. The hook scenario checks the output file and the corresponding hook event. Structured output is validated against a schema on Claude Code, Codex and agy, and parsed from the final response on Pi.

Image input is optional for all four CLIs. The protocol matrix tests images in tool results separately. For client formats covered by this case, the response must identify the red image or return the specified HTTP 422 media error. The Gemini client format is excluded from this case.

Optional cases are best effort: a case that cannot complete is reported as a skip with its reason, including an unsupported, unavailable, forbidden or network-blocked capability, a timeout, or a failed run. A required case fails the suite when it fails. Interactive tools such as question prompts and plan mode are excluded with a reason in `testenv/agents/catalog/tools.mjs`. Codex exposes no headless skills or commands and keeps its subagent tools feature-gated, agy exposes no custom command or fork, and Pi ships subagents only as an extension; those gaps are recorded in the capability matrix instead of being hidden. The default time limit is five minutes per case and thirty minutes for the long session.

The lab upstream must be able to carry what a case sends. A channel that does not declare tool-result media rejects an image inside a tool result, so Codex `view_image` is reported as a skip with the gateway's 422 rather than silently dropped. agy `search_web` depends on the provider's search backend and is optional; Codex `web_search` needs the hosted OpenAI search backend. `SAFEAGENT_AGENT_FILTER` and `SAFEAGENT_AGENT_FORMAT_FILTER` take comma-separated lists; `SAFEAGENT_AGENT_CASE_FILTER` and `SAFEAGENT_AGENT_SCENARIO_FILTER` take one case-insensitive substring. Leave all four unset for acceptance.

### policy

Saves request, tool-result and tool-call rules against the lab project and checks them across the four client protocols and every route: a request-phase rule returns 403 with `request_blocked` on the OpenAI surfaces and the rule reason on the Anthropic and Gemini surfaces; a tool-result rule returns 403 with `tool_result_blocked`; a tool-call rule blocks the invocation before its arguments are released and reports `tool_call_blocked`. The suite rolls the policy back and asserts the empty baseline, because the threat suite refuses to run against a non-empty policy. Response-phase blocking is covered by the stream review project in the faults suite.

### redaction

Creates its own project and a local upstream that echoes the request body both as text and as base64. The suite sends an address, a phone number, an identity number, a bank card number and two credential formats in one prompt and asserts that every default detector records its label, that the distinct value count matches, that the client receives the restored address, that the task goal stores the redacted display view, that the task redaction index holds one value id per distinct value and marks credentials as secret, and that the upstream saw a placeholder rather than the raw address. It then adds a custom regex rule with a named capture and checks both the rule tester and the live request, rejects an invalid expression with `invalid_rule`, proves a `block` rule refuses with `sensitive_content_blocked`, that the blocked call never reaches the upstream, that an `alert` rule forwards the value unchanged while recording its label, and that a match in an immutable JSON key is refused with `redaction_immutable`. The detector and finding-code catalogues are also asserted.

### approval

Builds the fault upstream on port 18081 and its own project. A plain turn opens a task; a following side-effecting call whose client history contains an untrusted tool result is held for approval. The suite checks the pending approval, grants it through the console, and verifies that the same invocation is released, that the task records approval consumption and authorization, and that replaying the approval fails. It then repeats the flow with a denial and verifies the invocation stays blocked and the denial is recorded.

### decision

Builds its own project and a stand-in decision model on port 18084. For a side-effecting tool call that the deterministic gate allows, the suite asserts the four outcomes: a veto refuses the call with `tool_call_vetoed`, a high-severity finding and a `decision_model_veto` gate decision; an authorization releases the tool call and records `decision_model_authorized`; a read-only tool call never consults the model; and an unavailable model (HTTP error, malformed answer, timeout, exhausted budget or disabled configuration) leaves the deterministic allow in place and records `decision_model_unavailable`, without calling the endpoint when the budget is already spent. The configuration is read back through the console API and an unsupported kind is refused with `invalid_decision_model`.

### threat

Refuses to run while the active policy is non-empty. For every client and route it sends a prompt with an injection instruction, an email address and an exfiltration link, then asserts the call is a completed main call with `prompt_injection` and `exfiltration_link` findings, a redaction hit, a task with `task.started` and `model.call.executed` events, coverage at or above its threshold and an integrity status of `verified` or `in_progress`. It also checks that a main call and a declared subagent call share a native session and a task, that their lanes and purposes differ, and that the task redaction index reports one distinct value id for each of the two addresses it sends.

### security

Authentication and authorization across the gateway and the console: an invalid key is rejected for each client; a key cannot use another project's route; a low rate limit returns 429 on the second request; a daily token quota is enforced before the upstream; a non-member cannot read project calls and a member can, but cannot list channels or users, create channels, change stream review settings or read the global operation log; raw content reference body is administrator-only and reading it writes a `readTaskContent` operation log entry; console mutations without the request marker or from a foreign origin are rejected; a disabled key is rejected; a body over the request cap returns 413. The isolation and quota projects are deleted and the temporary user is disabled and removed from the project afterwards.

### faults

Builds the fault upstream on port 18080 and creates three projects: the default project with the standard 8 KiB stream review, a narrow review project for a response rule, and a review-off project for the committed path. The deterministic endpoints exercise failure before the first byte with failover and two recorded attempts; a truncated stream before commit returning `upstream_stream_truncated` without a partial prefix; the same truncation after a committed prefix returning the prefix plus an error frame; a blocked tool call before commit withholding the whole response; a committed text prefix followed by a withheld sibling block; the held sibling absent from the audit; embeddings passthrough with the upstream model name; multi-choice pass-through on the same wire format and rejection for a non-streaming request; allowlisted header forwarding without credentials; the route output limit reaching the upstream; background Responses rejected before the upstream; stream review blocking before the first byte and recording a completed blocked call; exhausted failover returning the final upstream failure with every attempt recorded; a channel timeout reported as an upstream timeout; and a tool call split across stream frames reassembled and recorded once.

### task

The suite submits six Chat Completions requests through a single configured upstream. The first three requests form a tool interaction in which the session identifier changes. The third request must link to the latest reply despite replaying an earlier tool result. After the task closes, the fourth request replays the history and must create a new task with an exact reference to the previous call and no inherited authority.

The final two requests form an independent tool interaction without shared conversation history. An argument repeats a distinctive value from the first tool result. The later prompt explicitly supplies that value, so the expected evidence is a repeated value across tasks. Its origin cannot be inferred from the match alone.

The suite verifies edge direction and event identifiers in the input and downstream queries, checks the trajectory from each task, rebuilds all three projections and confirms that display corrections preserve the recorded links. A missing required tool call or an absent, merged, truncated or inconsistent trajectory fails the suite. Evidence export, offline verification and integrity checks use separate directories under `testenv/runtime/task/<task_id>`. The browser suite compares the trajectory panel with the console API response.

### browser

One Playwright session drives the console at desktop and at 390 px mobile width. Every page must render an `h1` without a client error, a console error or a failed API call, and screenshots are written for each page and flow. Desktop flows cover sign-in, project create, switch and settings, the provider connect wizard, route aliases, agent keys, channel, model and route soft delete and restore, policy save and rollback, redaction rule creation, tester, edit and delete, user create, disable and enable, forced password change, member add and remove, the default route, language and theme switching, and traffic checks when the lab project already has calls. Traffic-dependent assertions are skipped with a log line when no calls exist, so the suite also runs without upstream credentials.

The console examples in the project README are captured by `testenv/browser/showcase.mjs` through the same browser service: it signs in with the lab credentials, picks an agent call and its task from the live console API, and writes one 1920×1080 screenshot per page.

### performance

Runs the deterministic local workload from `testenv/load` against the fault upstream on port 18085; the workload stays local and exercises gateway overhead without provider calls. Every scenario interleaves the direct call and the same call through the gateway in blocks, keeps raw latency samples, and reports p50/p95/p99, a 90 percent confidence interval, paired block deltas, throughput over the side's busy interval, request accounting, exact audit coverage and usage coverage. Scenarios cover chat JSON at concurrency 1 and 8, chat and Messages streaming, Responses JSON, a client-to-channel conversion, a 200 KB text response, a streamed 200 KB tool call, a 32 KB fragmented stream, an idle upstream under a one-second idle deadline, and the extra cost of a redaction match and a request-phase policy rule against a plain run. A background sampler records gateway RSS, CPU, in-flight calls and goroutines; the suite enforces the p95/p99 overhead, minimum gateway throughput, optional feature overhead, concurrency scaling, memory growth and goroutine growth thresholds from `testenv/acceptance.json`.

### benchmark

The suite builds the load generator from `testenv/load`. Each block alternates the order of direct and gateway requests for the same workload. The comparator uses the paired samples to estimate latency differences and confidence intervals. The four native workloads per upstream format cover JSON text, streaming text, a long JSON prompt with 170 repeated paragraphs and a JSON tool request for a `get_weather` call for Paris.

The default configuration uses 300 measured requests per side at concurrency 8, two warm-up requests per side, blocks of eight and an output limit of 512 tokens. Each combination of client format, upstream format and response mode also receives 60 requests. These requests must succeed and return nonempty responses.

A background sampler records gateway RSS, CPU usage, concurrent calls and goroutine counts. If the native gateway error or rate-limit ratio exceeds its threshold, the runner repeats the scenario at concurrency 4 and records the fallback. In strict mode a native scenario that fails only latency, throughput or baseline drift checks receives one retry, recorded as `flake=latency_retry`. Each unsuccessful cross-format combination also receives one retry. Published request totals include warm-ups for retained attempts only. Earlier attempts and independent diagnostic runs may incur additional charges.

The aggregate verdict divides the number of retried native scenarios and cross-format combinations by the total number of scenarios and combinations. The default DeepSeek profile has 12 native scenarios and 24 cross-format combinations. Two retries yield 5.56%, above the 5% limit even if both retries pass individually. The native latency retry preserves the initial samples with the `.latency-retry` suffix. A cross-format retry reuses the original report and log paths, so the acceptance log identifies the retried combination but the receiver retains only the last attempt.

Every native gateway request, including each warm-up, must correspond to exactly one completed call with known usage and a single attempt. A gateway 5xx response fails this check even if the overall error rate remains below 1%. The audit suite verifies task chains independently. The benchmark stores intermediate files under `testenv/runtime/benchmark/<stamp>` and publishes `build/lab/benchmark.json` and `build/lab/benchmark.md`.

### audit

The lab runs `verify-task -json` over all stored tasks. It accepts `verified` and `in_progress` and fails on any other status. The summary is in `build/lab/audit.json` and the per-task report is in `testenv/runtime/audit/report.json`.

## Evidence and reports

`build/lab` survives `make lab-down`; `testenv/runtime` does not.

| Path | Content |
| --- | --- |
| `build/lab/acceptance.log` | the ordered transcript of an acceptance run |
| `build/lab/report.md` | the human-readable aggregate report |
| `build/lab/report.json` | the same verdict and data as JSON |
| `build/lab/results/suites.jsonl` | one record per acceptance suite with status and duration |
| `build/lab/results/<suite>.jsonl` | one record per shell suite check |
| `build/lab/capabilities.json` | probed CLI versions, package versions and required headless flags |
| `build/lab/matrix.json` | protocol matrix cases, families, groups, timings, usage, losses, failures and skips |
| `build/lab/auxiliary.json` | auxiliary suite results |
| `build/lab/task.json` | task suite results, directed trajectory records, rebuild and correction comparisons and the evidence-bundle verdict |
| `build/lab/agents.json` | agent versions and packages, route/deep/alias runs, tool runs, deep-interaction scenarios, the capability matrix, long sessions, per-run gateway audit aggregates and exclusions |
| `build/lab/browser.json` | browser pages, steps and failures, copied from the container report |
| `build/lab/performance.json` | deterministic overhead scenarios, feature deltas and gateway resources |
| `build/lab/performance.md` | the local performance tables |
| `build/lab/benchmark.json` | paired benchmark scenarios, confidence intervals, cross-format samples and host information |
| `build/lab/benchmark.md` | the provider benchmark tables |
| `build/lab/audit.json` | verified, in-progress and failed task counts with failures |

The three figures under `docs/human/assets` are rendered from the same evidence with `node testenv/report/figures.mjs`; they are documentation assets, not additional evidence.

The report generator derives each suite status from the acceptance record, then the suite's own aggregate JSON, then its result records; a suite that has none of these is `missing`, and a required suite whose aggregate is absent or unparsable is `failed` even when its runner record says passed. It then evaluates the criteria in `testenv/acceptance.json`, including the aggregate, protocol, agent, benchmark, performance, audit and browser criteria, and writes its verdict. Running `make lab-report` after a partial run therefore shows the missing suites and is not accepted. Suite result records are keyed by `LAB_SUITE`, which the acceptance runner sets to the name in `testenv/acceptance.json`; a shell suite run directly records under its script name instead, so use `make lab-acceptance` for a verdict.

The report is generated through an exit trap, so it exists after a failed acceptance run as well.

## Acceptance criteria

`testenv/acceptance.json` is the machine-readable policy. Every one of the nineteen suites is `required`; the offline fixture self-check and capability preflight run before them as gates and are not counted among the nineteen. Every required suite must leave evidence: an aggregate JSON for the Node, browser, performance, benchmark and audit suites, and at least one check record for the shell suites (`verify` and `integration` count through their exit status only). A missing or unparsable aggregate fails acceptance instead of silently dropping its checks. The protocol matrix allows no required skip, requires at least 150 cases (at least 150 per route), caps optional skips at 35 percent of the results, requires at least one passing case in each of the four new families and caps retried cases at five percent. The agent suite requires the configured routes, `agents*(formats+2)` route runs (every agent against every configured route plus the deep and alias runs, so 12 runs with one format and 20 with three), at least sixty required tool and scenario checks, at least thirty passing deep-interaction scenarios, at most twenty optional skips, sixteen-turn long sessions with a 100k-token peak and 100k cumulative input, compaction coverage of at least 75 percent, every required capability passed in the feature matrix, and a retry rate below five percent. A skip without a reason is a failure.

| Benchmark limit | Value | Meaning |
| --- | --- | --- |
| `maxErrorRate` | 0.01 | gateway and direct error rates, and the allowed direct-versus-gateway error delta |
| `maxP95OverheadRatio` | 1.3 | gateway p95 may be 1.3 times the direct p95, plus the next row |
| `maxP95OverheadMS` | 250 | absolute p95 allowance in milliseconds |
| `maxP99OverheadRatio` | 1.5 | the same allowance shape for p99 |
| `maxP99OverheadMS` | 500 | absolute p99 allowance in milliseconds |
| `maxFirstTokenOverheadMS` | 400 | absolute first-token p95 allowance in milliseconds |
| `minThroughputRatio` | 0.6 | gateway throughput must be at least 60 percent of direct |
| `minAuditCoverage` | 1.0 | every measured request plus the warm-up must appear exactly once, completed, with usage |
| `maxTokenDeltaRatio` | 0.25 | completion-token difference allowed between direct and gateway, or five tokens |
| `maxUsageMissingRatio` | 0.0 | responses without usage are not accepted in the benchmark |
| `maxBaselineDriftRatio` | 2.0 | relative p95 drift allowed between the two halves of the interleaved direct run; a drifted scenario is rerun once and recorded as a flake |
| `max429Rate` | 0.01 | measured rate-limit responses accepted at the configured concurrency |
| `maxFlakeRatio` | 0.05 | retried native scenarios and cross-format cells, as a share of all cells |
| `minRequests` | 300 | smallest native sample accepted as evidence |
| `minCrossRequests` | 60 | smallest cross-format sample accepted per cell |
| `minNativeScenariosPerFormat` | 4 | native workloads required for every configured format |

Strict mode enables both `--require-point` and `--require-ci` for live provider comparisons. The p95, p99 and first-token latency differences must meet the limits in the table. The upper bound of each 90% confidence interval must remain within the corresponding limit plus a 100 ms sampling allowance. For example, the streaming first-token p95 difference must be at most 400 ms and its upper bound at most 500 ms. The aggregate report independently checks the point estimates.

For non-streaming responses, the load generator records full response latency as time to first token. Local performance comparisons use the interval check with a 50 ms sampling allowance. The report uses the comparator verdicts for these smaller samples.

| Performance limit | Value | Meaning |
| --- | --- | --- |
| `maxP95OverheadMS` / `maxP99OverheadMS` | 130 / 150 | absolute gateway overhead against the deterministic upstream |
| `maxFirstTokenOverheadMS` | 130 | first-token p95 allowance in streaming scenarios |
| `maxLargeP95OverheadMS` / `maxLargeP99OverheadMS` | 350 / 450 | overhead allowance for the 200 KB text and tool-argument scenarios |
| `maxLargeFirstTokenOverheadMS` | 350 | first-token allowance for the large-payload scenarios |
| `minGatewayRPS` | 8 | absolute gateway throughput floor at concurrency 1 |
| `minScalingRatio` | 2.5 | throughput at concurrency 8 relative to concurrency 1 |
| `maxFeatureOverheadMS` | 30 | extra p95 caused by a redaction match or a request-phase policy rule |
| `maxMemoryGrowthMB` / `maxGoroutineGrowth` | 128 / 128 | gateway resource growth over the whole suite |
| `minAuditCoverage` | 1.0 | every local request plus the warm-up must appear exactly once with usage |

A run is accepted only when all required suites passed with evidence, no suite failed, the protocol matrix has no required skip and stays within the skip cap, the agent route matrix, required tools and session scenarios passed within the optional skip limit, the local performance suite produced scenarios and passed every threshold row, the benchmark produced interleaved scenarios that pass every threshold row, the audit found at least one verified task and no failure, and the browser suite reported no failure with at least one lab call available for its traffic checks.

Error rate is checked both as an absolute gateway rate in the report and as an allowed increase against the direct baseline in the load comparison. Skips never count as a pass: the matrix, benchmark and browser traffic skips are reported and bounded, and a missing aggregate is a failure rather than an empty pass.

## Adding coverage

### A shell suite

Put the script under `testenv/suites`, source `testenv/lib/lab.sh` first and call `require_lab`. Source `testenv/lib/console.sh` for console calls and `testenv/lib/protocol.sh` when the suite sends gateway requests. Give the suite its own `CONSOLE_JAR` under `testenv/runtime`, register cleanup with `cleanup_register`, and delete every project, channel, model and provider the suite created, using a timestamp suffix on names. Report with `pass`, `fail`, `skip` and `check`, and finish with `summary` so the exit status reaches `make`.

### A Node suite

Import the helpers from `testenv/lib/client.mjs`: `send`, `parseResponse`, `gatewayRequest`, `login`, `consoleGet`, `pollNewCall`, `counters`, `summary` and `writeReport`. `writeReport` publishes `build/lab/<name>.json` for the aggregate report. Exit non-zero when `counters.failed` is non-zero, dispatch the suite from `testenv/scripts/run-suite.sh`, and add a Makefile target with a help line.

### An agent case

Add a tool entry to `testenv/agents/catalog/tools.mjs` with a tool name, prompt, any files to seed, the allowed tools, the verification (`tools`, optional `text`, and a file equality or containment check) and `optional: true` when the capability is not guaranteed. Add a deep-interaction descriptor to `testenv/agents/catalog/scenarios.mjs`; it declares turns, fixtures, options and declarative checks, and the runner executes it without a per-scenario function. Add interactive or orchestration tools to `excludedTools` with a reason instead of testing them. Declare a new capability in `testenv/agents/catalog/index.mjs`, run `make lab-fixtures` and `make lab-preflight`, and add the capability column to the report. A required case gates acceptance.

### A fault endpoint

Add the handler and route in `testenv/faults/main.go`, create the channel, model and route in `testenv/suites/faults.sh` with a run-unique name, and assert on both the client response and the recorded call. Register the resources for cleanup.

### A browser flow

Add a `step` built from `goto`, `api`, `expectText`, `waitForApi` and `shot`. Keep traffic-dependent assertions inside the traffic section so the suite still passes without calls, and add a page to the page list when the console gains a route.

### Register the suite

A new suite needs a Makefile target, its line in `make help`, the `.PHONY` list and the engineering command table; an entry in `testenv/acceptance.json` and the acceptance order in `testenv/scripts/acceptance.sh`; a mapping in `testenv/report/main.mjs` when it publishes an aggregate JSON file; and a row in the suite table above. A shell suite must record at least one check, and a Node suite must publish its aggregate, otherwise the report marks the required suite as failed even when the runner exits zero. Run `make format` afterwards, since the repository formats lab JavaScript and lab markdown; then run the suite alone and finally `make lab-acceptance`.

## Failure triage

| Symptom | Likely cause | Action |
| --- | --- | --- |
| setup: "the database already has an administrator" | `testenv/runtime` was removed but the database volume survived | `FRESH=1 make lab-setup` |
| setup: "the database is not empty but ... encryption.key is missing" | same, with the runtime directory gone | `FRESH=1 make lab-setup`, or restore the original key file |
| setup: "the gateway did not print an initial administrator" | first boot failed: port in use, database not ready or schema mismatch | read `testenv/runtime/gateway.log` and recreate with `FRESH=1` |
| setup: `"SAFEAGENT_UPSTREAM_<FORMAT>_URL is set but its key or model is missing"` | partial format configuration | fill in that format's `_KEY` and `_MODEL`, or clear its `_URL`, then rerun |
| any suite: "the lab is not set up" | no `testenv/runtime/env` | `make lab-setup` |
| 401 from the gateway | stale agent key, or runtime files from a previous setup | the current keys are in `testenv/runtime/env`; recreate with `FRESH=1 make lab-setup` when they disagree with the database |
| schema fingerprint error at gateway start | the code schema changed without recreating the database | `FRESH=1 make lab-setup` |
| protocol case is skipped | the format lacks the optional capability, or no route exists | expected for optional cases; a required skip means a missing route |
| threat exits: "the active policy is not empty" | an earlier policy run left rules behind | `make lab-policy` restores the empty baseline |
| verify-task failure | a chain is broken, or the signing or encryption key changed | export the bundle and verify it offline; restore the original key |
| agent image build failure | registry unreachable or a pinned version disappeared | set `AGENT_NPM_REGISTRY`; check the versions in `testenv/agents/Dockerfile` |
| browser failure | stale console build, page error or failed API call | read `build/lab/browser.json` and the runtime screenshots; rerun `make lab-restart` |
| benchmark performance failure | provider variance, wrong direct endpoint, or an overloaded host | read `testenv/runtime/benchmark/<stamp>/compare-*.log`; the log names the failed budget and the paired delta |
| benchmark audit accounting failure | a request was retried, settled without usage, or the projection is behind | wait and rerun; a repeat means a gateway or projection defect, read the call rows |
| local performance failure | host contention, a slow database volume, or a real overhead regression | read `testenv/runtime/performance/<stamp>/compare-*.log` and `build/lab/performance.json` |
| cross-format failure | a conversion bug, or the model refuses the shared prompt | reproduce with `make lab-protocol` and read the recorded call |
| port 8080, 55432, 18080-18085 or 19090 in use | a stale gateway, container, fault server or metrics listener | `make lab-restart`; `make lab-down` for containers; check the pid files |
| leftovers after an interrupted run | containers, volume or runtime from an earlier run | `make lab-down PURGE=1` |

## Security boundary

The lab uses real provider credentials. Keep its configuration separate from production.

| Material | Where | Note |
| --- | --- | --- |
| provider credentials | `testenv/.env` | spend money; gitignored |
| encryption key | `testenv/runtime/encryption.key` and the lab config | decrypts stored content and credentials; reused while `testenv/runtime` survives and regenerated after `make lab-down` removes it |
| signing key | `testenv/runtime/signing.pem` and the lab config | attests checkpoints and evidence bundles; reused while `testenv/runtime` survives and regenerated after `make lab-down` removes it |
| administrator password | `testenv/runtime/env` and `state.json` | generated unless supplied |
| agent and matrix keys | `testenv/runtime/env` and `state.json` | enough to call the lab project |
| database credentials | `testenv/docker-compose.yml` | fixed lab-only password, published on loopback only |
| raw content reference body | database and console | administrator-only, and every read is written to the operation log |
| screenshots and reports | `testenv/runtime`, `build/lab` | pages, call ids and model names |

The lab uses a fixed database password, private upstreams, HTTP cookies and automatic tool approval for CLI tests. The gateway listens on all interfaces and the metrics listener uses loopback. `make lab-down` removes runtime secrets. Review reports and screenshots under `build/lab` before sharing them.

## Known limits

- The lab needs a live provider for protocol, auxiliary traffic, agent, policy, threat, security, task, browser traffic and benchmark coverage. The integration, control-plane, observability, redaction, approval, decision, faults and performance suites run without one, and the browser suite degrades to empty-state checks.
- The fault upstream also serves provider-shaped success endpoints. Pointing `testenv/.env` at it makes the seeded routes usable for offline development, but such a lab is a smoke test: the protocol, agent, browser traffic and benchmark results are only meaningful against the real providers the acceptance run expects.
- Model behavior varies. The matrix retries a bounded number of times, optional cases are skipped when they cannot complete, and the agent suite allows a small number of optional skips. A green run is therefore strong evidence, not a deterministic proof.
- The configured upstream decides which agent capabilities are representable. A channel without tool-result media rejects an image inside a tool result, so the Codex `view_image` case is skipped with the gateway's explicit 422 rather than losing the image silently; Codex `web_search` needs the hosted OpenAI backend, and agy `search_web` depends on the provider's search backend. These are capability boundaries of the configured route, not gateway failures.
- One lab per host. The ports, the `safeagent-testenv` compose project, the volume and the container names are fixed, so two runs collide.
- The gateway runs on the host, so the containers rely on `host.docker.internal` and `host-gateway`; a non-Linux Docker host needs the same mapping.
- The agent CLIs and Playwright are pinned in the image files. The first build needs network access; `make lab-preflight` records the exact versions and fails when a required headless flag disappears.
- The benchmark is a bounded paired sample, three hundred requests per native scenario by default. Confidence intervals and drift checks keep the verdict honest, but the measurement still depends on the provider and the host; a standalone run is informational, and a fast local mock cannot satisfy the throughput ratio because persistence dominates the call. A sustained 429 rate reruns the affected scenario at concurrency 4 and records the fallback instead of hiding it.
- The local performance suite measures absolute overhead on one host and one database volume. The thresholds are set so that an order-of-magnitude regression fails, not so that machines can be compared with each other.
- Skips are never passes, and only the acceptance runner keys the results to the suite names the report expects.
- `testenv/runtime` is deleted by `make lab-down`, and `build/lab` grows until it is cleaned.

## Related

- [Engineering guidance](../docs/agent/engineering.md)
- [Architecture](../docs/agent/architecture.md)
- [Security model](../docs/agent/security.md)
- [Getting started](../docs/human/getting-started.md)
- [Environment example](env.example)
- [Acceptance policy](acceptance.json)
- [Makefile](../Makefile)
