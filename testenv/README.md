# Acceptance lab

`testenv/` is a disposable acceptance lab for the behavior a unit test cannot prove: the four wire protocols through real clients, the four agent CLIs, the console in a real browser, injected provider failures, and a performance comparison against direct provider calls. It is not a product deployment. PostgreSQL, the agent CLIs and the browser run in Docker; the gateway runs on the host so a rebuild does not need an image build.

A lab run needs at least one real provider and spends real tokens. The lab manual lives here; the [engineering guide](../docs/agent/engineering.md) covers where the lab sits in the change workflow and which changes need which suite.

## Topology

```text
host
├── gateway          build/bin/safeagent -config testenv/runtime/config.toml serve
│                      :8080   API and embedded console
├── Docker
│   ├── database     postgres:17-alpine, 127.0.0.1:55432 -> 5432, volume pgdata
│   ├── agents       claude, codex, gemini, pi (profile agents)
│   └── browser      Playwright (profile browser)
└── fault upstream   127.0.0.1:18080 (faults), 127.0.0.1:18081 (approval)
```

- The gateway is a host process because `make lab-restart` rebuilds it from the working tree; containers only provide services that are slow or unsafe to run locally.
- The agent and browser containers join the `lab` network and reach the gateway through `host.docker.internal`, mapped with `extra_hosts: host.docker.internal:host-gateway`.
- The database publishes only to loopback and keeps its data in the `pgdata` volume, so `make lab-down` without `PURGE` also discards database state.
- The fault upstreams are small Go programs built by the suites; they listen on loopback and never leave the host.
- There is no migration path. A schema fingerprint mismatch refuses startup, so a schema change requires a fresh database.

| Port  | Owner                                          |
| ----- | ---------------------------------------------- |
| 8080  | gateway API and console                        |
| 55432 | PostgreSQL, published on 127.0.0.1             |
| 18080 | fault upstream, started by `make lab-faults`   |
| 18081 | fault upstream, started by `make lab-approval` |

## Prerequisites

- Linux or WSL2. The scripts use GNU `seq`, `date +%3N`, `setsid`, `pgrep` and optionally `fuser`; they are not portable to a plain macOS host.
- Docker Engine with the Compose v2 plugin (`docker compose`), usable by the current user.
- Go and Node.js with npm, both at the versions the repository pins; the lab builds the gateway, the Go utilities and the console.
- `jq`, `curl`, `openssl`, `make` and `git`. `jq` parses every API response, `openssl` mints the instance key and the default administrator password, and `git` stamps the report with the commit.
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

`make lab-acceptance` stops at the first failing suite, keeps the lab for inspection and exits non-zero. On success it runs `make lab-down` unless `KEEP_LAB=1`.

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
| `AGENT_NPM_REGISTRY` | npm registry for the agent image build when the default is unreachable |
| `SAFEAGENT_ADMIN_NEW_PASSWORD` | new password used by the browser suite when a forced change is pending |
| `SAFEAGENT_SCREENSHOTS` | screenshot directory inside the browser container |

The protocol matrix exposes four optional case toggles, all defaulting to `1`; setting one to `0` removes that optional case: `SAFEAGENT_TEST_REASONING`, `SAFEAGENT_TEST_MEDIA`, `SAFEAGENT_TEST_STRUCTURED`, `SAFEAGENT_TEST_SERVER_TOOLS`.

The benchmark workload is tuned with `LOAD_REQUESTS` (50), `LOAD_CONCURRENCY` (2), `LOAD_WARMUP` (1), `LOAD_MAX_TOKENS` (256) and `LOAD_CROSS_REQUESTS` (10). `LAB_BENCH_STRICT` is set to `1` by the acceptance runner; a standalone `make lab-benchmark` only reports the performance numbers.

### Generated runtime environment

`testenv/.env` is sourced first and `testenv/runtime/env` second, so the generated values win. The file is secret-bearing and gitignored.

| Variable | Meaning |
| --- | --- |
| `SAFEAGENT_PROJECT` | id of the `Protocol Lab` project |
| `SAFEAGENT_AVAILABLE_FORMATS` | space-separated formats that were configured |
| `SAFEAGENT_<FORMAT>_ROUTE` | route name, `lab-<format>` |
| `SAFEAGENT_<FORMAT>_ALIAS` | route alias, `lab-<format>-v1` |
| `SAFEAGENT_CLAUDE_KEY` and peers | agent keys for claude, codex, gemini, pi and the matrix client |
| `SAFEAGENT_CLAUDE_KEY_ID` and peers | key ids used to filter calls in the console |
| `SAFEAGENT_ADMIN_PASSWORD` | console password |
| `SAFEAGENT_LAB_UID` / `_GID` | workspace owner |

The shell library also exports `SAFEAGENT_LAB_FORMATS` from its `LAB_FORMATS` array. The Node protocol clients read that variable, so the shell and JavaScript suites share one format list instead of maintaining separate constants.

`testenv/runtime/state.json` holds the same data with full channel, route and key values; it is the easiest file to inspect when a suite needs a raw id.

## Setup and provisioned state

`make lab-setup` runs `testenv/scripts/setup.sh`:

1. Reads `testenv/.env`, validates every configured format and resolves the provider for each one. Setup exits when no format has a complete URL, key and model.
2. Creates `testenv/runtime`, the four agent workspaces with a placeholder `hello.txt` containing `bluebird`, and the Pi model catalog.
3. On `FRESH=1`, stops the lab containers and removes the database volume.
4. Starts the database container and waits for `pg_isready`. A database that already has an administrator is refused unless it was just recreated.
5. Resolves the instance key: a non-empty database whose key file is gone is refused, otherwise a 32-byte key is generated.
6. Writes `testenv/runtime/config.toml`, builds the console and the embedded gateway binary, starts the gateway, reads the printed `Initial administrator` line from the fresh log and rotates that password to `SAFEAGENT_ADMIN_PASSWORD` or a generated one.
7. Creates the `Protocol Lab` project with a 30 day retention and no rate, concurrency or token limits.
8. Creates one channel, one channel key, one generation model and one route per format. The route is `lab-<format>` with alias `lab-<format>-v1` and a single target; formats that share a provider share the model row. The chat route becomes the project default, or the first configured format when chat is absent.
9. Creates the agent keys `claude-code`, `codex`, `gemini`, `pi` and `matrix`, all with role `agent`, trust level 1 and no limits.
10. Writes `testenv/runtime/env` and `state.json`, chowns the workspace when running as root, and prints a summary with truncated secrets.

Setup is deliberately not idempotent: rerunning it against a provisioned database fails, which keeps a stale lab from silently mixing old keys and routes. Use `FRESH=1` to start over or keep `testenv/runtime` to reuse the existing one.

| Runtime file                  | Content                                                        |
| ----------------------------- | -------------------------------------------------------------- |
| `instance.key`                | instance key; never leaves the host                            |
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
| `make lab-setup` | build and start the lab, provision the project; `FRESH=1` recreates the database and containers |
| `make lab-restart` | rebuild the console and the embedded binary, restart the gateway; `SKIP_WEB=1` reuses the current console build |
| `make verify` | formatting, staticcheck, vet, contract freshness, Go race tests, console tests and agent parser tests; needs no lab |
| `make lab-acceptance` | set up if needed, run `make verify` and every suite in order, write the report, keep the lab on failure, tear down on success |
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
| `testenv/lib/protocol.sh` | gateway request builders, response extraction and call/trajectory polling |
| `testenv/lib/client.mjs` | Node client, SSE parsers, console requests and check counters |
| `testenv/scripts` | setup, restart, suite dispatch, agent runner, acceptance, audit, integration, teardown |
| `testenv/suites` | shell acceptance suites |
| `testenv/protocol` | Node protocol suites: matrix, auxiliary and trajectory |
| `testenv/agents` | agent CLI image, configs, cases, event parsers and the runner |
| `testenv/browser` | Playwright console suite and its image |
| `testenv/load` | load generator and the direct-versus-gateway comparison |
| `testenv/faults` | deterministic fault upstream used by the faults and approval suites |
| `testenv/report` | aggregate report generator |

## Suites

Each target runs independently against an existing lab unless noted. The acceptance runner fixes the order because several suites depend on state left by earlier ones.

| Target | Driver | Requires | Evidence |
| --- | --- | --- | --- |
| `make lab-protocol` | `testenv/protocol/matrix.mjs` | a configured route and a real upstream | `build/lab/matrix.json` |
| `make lab-auxiliary` | `testenv/protocol/auxiliary.mjs` | a configured route and a console session | `build/lab/auxiliary.json` |
| `make lab-trajectory` | `testenv/protocol/trajectory.mjs` | a chat route, a real upstream and `build/bin/safeagent` | `build/lab/trajectory.json` |
| `make lab-agents` | `testenv/agents/run.mjs` | agent image, routes and the agent CLI containers | `build/lab/agents.json` |
| `make lab-control-plane` | `testenv/suites/control.sh` | gateway and console; restarts the gateway | result records under `build/lab/results` |
| `make lab-policy` | `testenv/suites/policy.sh` | routes and a console session | result records |
| `make lab-approval` | `testenv/suites/approval.sh` | Go toolchain and port 18081; creates its own project | result records |
| `make lab-threat` | `testenv/suites/threat.sh` | routes and an empty active policy | result records |
| `make lab-security` | `testenv/suites/security.sh` | routes for a probe call and an administrator | result records |
| `make lab-faults` | `testenv/suites/faults.sh` | Go toolchain and port 18080; creates its own projects | result records |
| `make lab-browser` | `testenv/browser/console.mjs` | an embedded console build; traffic is optional | `build/lab/browser.json` |
| `make lab-benchmark` | `testenv/suites/benchmark.sh` | a direct endpoint per format and a real upstream | `build/lab/benchmark.json` and `.md` |
| `make lab-audit` | `testenv/scripts/audit.sh` | stored trajectories and the lab instance key | `build/lab/audit.json` |
| `make lab-integration` | `testenv/scripts/integration.sh` | the database container | Go test output |

### verify

`make verify` is `check` plus `test`: gofmt, staticcheck, `go vet`, console type checking and formatting, contract freshness, Go race tests, console unit tests and the agent parser tests. The acceptance runner runs it first so a formatting or contract regression fails before any provider spend.

### integration

Creates `safeagent_integration` in the lab database, then runs `go test -tags integration -count=1 ./internal/storage/repository/` against it. The repository tests own that database; the lab `safeagent` database is untouched.

### control plane

Creates its own project and provider graph. The checks cover the connect wizard (provider, channel and catalog models in one call, readable back through each endpoint), route aliases on create and rename, channel impact, soft delete and restore of channels and models with acknowledgement, target degradation, configuration health warnings for disabled channels and models, a gateway restart on a degraded graph with a warning in the log, warning cleanup after repair, custom provider deletion and the reset of a built-in provider. It restarts the gateway, so it must not overlap another suite.

### protocol matrix

Runs every case against every configured route, from every client protocol, in streaming and non-streaming mode. Each case retries a small bounded number of times because a model can occasionally refuse a prompt; a pass after a retry is annotated.

| Case | Proves | Skips |
| --- | --- | --- |
| text, system, long | short text, system instructions and a long prompt survive unchanged |  |
| alias | a route alias resolves to the same target | Gemini, and any format without an alias |
| tool, parallel | one or two tool calls survive with their arguments |  |
| continuation | tool history and reasoning blocks survive |  |
| redaction | an email is restored to the client and the call records a redaction hit |  |
| unknown model | an unknown model is rejected with 404 `model_not_found` or "not configured" | Gemini |
| reject | multi-choice is rejected with 422 `unsupported_multi_choice`, background Responses with 422 `background_not_supported` | a same-wire-format streaming request may pass through; the Messages case |
| reasoning, media, structured, server tool | optional capabilities survive conversion | any provider that lacks the capability |

The suite ends with a classification check: a main call must be `main`/`generation`/`chat` with outcome `ok`, and a call declared with `X-Openai-Subagent: 1` must be a `side`/`subagent` call in the same session and trajectory. The report groups results by client, route, kind and stream, and records p50/p95 latency, token usage, retries, failures and skips.

### auxiliary

Covers the endpoints an agent uses beside generation. Model listing for the OpenAI, Anthropic and Gemini shapes and a single Gemini model; token counting for Messages, Responses and Gemini; the Responses lifecycle (create, retrieve, input items, continue, delete, gone, reuse); the Responses WebSocket when the Node runtime has a global `WebSocket`; expected refusals (unknown response 404, embedding request against a generation model 422); and embeddings passthrough when a channel declares an embedding model. The standard lab has generation models only, so the embedding passthrough is skipped.

It then checks the console accounting: auxiliary calls are hidden from the default list and selectable by lane, carry the derived operation, purpose and outcome, are completed rather than failed when refused, own a standalone trajectory without a session, and are excluded from project stats and monitor denominators. A temporary auxiliary-only project must show empty main-lane denominators while the auxiliary call stays visible through the explicit filter.

### agent CLIs

Runs Claude Code, Codex, Gemini CLI and Pi through every configured route, then once on the CLI's native wire format with a deep prompt that must come back exactly. The runner builds the agent image when missing, installs a copy of the lab configuration with `lab_auto_approve_tools = true`, restarts the gateway with it, and restores the normal configuration afterwards. Approval behavior is exercised by the approval suite, not here.

Each case parses the CLI event stream with `testenv/agents/parse.mjs`, checks the expected tool execution, the final text and the artifact file, then reads the calls for that agent key and fails when a call failed, was blocked, or none was recorded.

| CLI | Native format | Required tools | Optional tools |
| --- | --- | --- | --- |
| Claude | Messages | Read, Write, Edit, Bash, Glob, Grep, NotebookEdit, TaskCreate | WebFetch, WebSearch |
| Codex | Responses | shell_command, apply_patch | update_plan, view_image, web_search |
| Gemini | Gemini | read_file, write_file, replace, glob, search_file_content, run_shell_command, list_directory | read_many_files, write_todos, web_fetch, google_web_search |
| Pi | Chat Completions | read, write, edit, bash, grep, find, ls | none |

Optional cases are best effort: a case that cannot complete is reported as a skip with its reason, including an unsupported, unavailable, forbidden or network-blocked capability, a timeout, or a failed run. A required case fails the suite when it fails. Interactive tools such as question prompts, plan mode, nested agents, skills and MCP resources are excluded with a reason in `testenv/agents/cases.mjs`. The default time limit is five minutes per case.

### policy

Saves request, tool-result and tool-call rules against the lab project and checks them across the four client protocols and every route: a request-phase rule returns 403 with `request_blocked` on the OpenAI surfaces and the rule reason on the Anthropic and Gemini surfaces; a tool-result rule returns 403 with `tool_result_blocked`; a tool-call rule blocks the invocation before its arguments are released and reports `tool_call_blocked`. The suite rolls the policy back and asserts the empty baseline, because the threat suite refuses to run against a non-empty policy. Response-phase blocking is covered by the stream review project in the faults suite.

### approval

Builds the fault upstream on port 18081 and its own project. A plain turn opens a trajectory; a following side-effecting call whose client history contains an untrusted tool result is held for approval. The suite checks the pending approval, grants it through the console, and verifies that the same invocation is released, that the trajectory records approval consumption and authorization, and that replaying the approval fails. It then repeats the flow with a denial and verifies the invocation stays blocked and the denial is recorded.

### threat

Refuses to run while the active policy is non-empty. For every client and route it sends a prompt with an injection instruction, an email address and an exfiltration link, then asserts the call is a completed main call with `prompt_injection` and `exfiltration_link` findings, a redaction hit, a trajectory with `trajectory.start` and `action.executed` events, coverage at or above its threshold and an integrity status of `verified` or `in_progress`. It also checks that a main call and a declared subagent call share a session and trajectory, that their lanes and purposes differ, and that the trajectory redaction index reports one distinct value id for each of the two addresses it sends.

### security

Authentication and authorization across the gateway and the console: an invalid key is rejected for each client; a key cannot use another project's route; a low rate limit returns 429 on the second request; a daily token quota is enforced before the upstream; a non-member cannot read project calls and a member can, but cannot list channels or users, create channels, change stream review settings or read the global operation log; raw segment content is administrator-only and reading it writes a `readTrajectorySegment` operation log entry; console mutations without the request marker or from a foreign origin are rejected; a disabled key is rejected; a session header over 128 characters returns 400 `invalid_session`; a body over the request cap returns 413. The isolation and quota projects are deleted and the temporary user is disabled and removed from the project afterwards.

### faults

Builds the fault upstream on port 18080 and creates its own project plus a review project. The deterministic endpoints exercise failure before the first byte with failover and two recorded attempts, a truncated stream reported to the client and recorded as failed after one attempt, a tool call blocked before its arguments are released, a held sibling withheld from the client and absent from the audit, embeddings passthrough with the upstream model name, multi-choice pass-through on the same wire format and rejection for a non-streaming request, allowlisted header forwarding without credentials, the route output limit reaching the upstream, background Responses rejected before the upstream, stream review blocking before the first byte and recording a completed call with a blocked outcome, exhausted failover returning the final upstream failure with every attempt recorded, a channel timeout reported as an upstream timeout, and a tool call split across stream frames reassembled and recorded once.

### trajectory

Drives a chat session through the gateway and reads the projection back. Checks that the three driven calls share one trajectory, that event ids are stable across reads, that start and executed events exist, that `used_data` and `derived_from` edges link segments to actions, that every event carries chain hashes, that coverage meets its threshold, that the chain verifies, that the trajectory is listed by agent key and that the `why` query returns a causal edge list. The evidence bundle is exported, verified offline and re-verified after tampering, and the session is closed through the console. A call after the close is accepted and starts a new trajectory. Evidence files are written under `testenv/runtime/trajectory`.

### browser

One Playwright session drives the console at desktop and at 390 px mobile width. Every page must render an `h1` without a client error, a console error or a failed API call, and screenshots are written for each page and flow. Desktop flows cover sign-in, project create, switch and settings, the provider connect wizard, route aliases, agent keys, channel, model and route soft delete and restore, policy save and rollback, redaction rule creation, tester, edit and delete, user create, disable and enable, forced password change, member add and remove, the default route, language and theme switching, and traffic checks when the lab project already has calls. Traffic-dependent assertions are skipped with a log line when no calls exist, so the suite also runs without upstream credentials.

### benchmark

Builds the load generator from `testenv/load`. For every configured format and both streaming modes it measures a direct provider baseline and the same workload through the gateway, waits for the audit projection, and records latency, first-token latency, throughput, tokens, error counts and audit coverage. Cross-format samples then send every client protocol to every channel format. The acceptance runner sets `LAB_BENCH_STRICT=1`, which turns the p95, throughput and error budgets into failures; a standalone run reports them informationally but still fails on audit coverage or cross-format errors. Each run writes `testenv/runtime/benchmark/<stamp>` and republishes `build/lab/benchmark.json` and `benchmark.md`.

### audit

Runs `verify-trajectory -json` over every stored trajectory with the lab configuration and summarizes the result into `build/lab/audit.json`. A trajectory that is still `in_progress` is allowed; any other status fails the suite. The raw per-trajectory report stays in `testenv/runtime/audit`.

## Evidence and reports

`build/lab` survives `make lab-down`; `testenv/runtime` does not.

| Path | Content |
| --- | --- |
| `build/lab/acceptance.log` | the ordered transcript of an acceptance run |
| `build/lab/report.md` | the human-readable aggregate report |
| `build/lab/report.json` | the same verdict and data as JSON |
| `build/lab/results/suites.jsonl` | one record per acceptance suite with status and duration |
| `build/lab/results/<suite>.jsonl` | one record per shell suite check |
| `build/lab/matrix.json` | protocol matrix cases, groups, timings, usage, failures and skips |
| `build/lab/auxiliary.json` | auxiliary suite results |
| `build/lab/trajectory.json` | trajectory suite results and the evidence-bundle verdict |
| `build/lab/agents.json` | agent versions, route runs, tool runs, summary and exclusions |
| `build/lab/browser.json` | browser pages, steps and failures, copied from the container report |
| `build/lab/benchmark.json` | benchmark scenarios, cross-format samples and host information |
| `build/lab/benchmark.md` | benchmark tables |
| `build/lab/audit.json` | verified, in-progress and failed trajectory counts with failures |

The report generator derives each suite status from the acceptance record, then the suite's own aggregate JSON, then its result records; a suite that has none of these is `missing`. It then evaluates the criteria in `testenv/acceptance.json` and writes its verdict. Running `make lab-report` after a partial run therefore shows the missing suites and is not accepted. Suite result records are keyed by `LAB_SUITE`, which the acceptance runner sets to the name in `testenv/acceptance.json`; a shell suite run directly records under its script name instead, so use `make lab-acceptance` for a verdict.

The report is generated through an exit trap, so it exists after a failed acceptance run as well.

## Acceptance criteria

`testenv/acceptance.json` is the machine-readable policy. Every one of the fifteen suites is `required`. The protocol matrix allows no required skip. The agent suite requires the configured routes and the required tools and allows at most nine optional skips, the total number of optional tool cases defined in `testenv/agents/cases.mjs`.

| Benchmark limit | Value | Meaning |
| --- | --- | --- |
| `maxErrorRate` | 0.01 | gateway error rate, and the allowed direct-versus-gateway error delta |
| `maxP95OverheadRatio` | 1.3 | gateway p95 may be 1.3 times the direct p95, plus the next row |
| `maxP95OverheadMS` | 250 | absolute p95 allowance in milliseconds |
| `minThroughputRatio` | 0.6 | gateway throughput must be at least 60 percent of direct |
| `minAuditCoverage` | 1.0 | every measured benchmark request plus warm-up must appear in the console |

A run is accepted only when all required suites passed, no suite failed, the protocol matrix has no required skip and no failure, the agent route matrix and required tools passed within the optional skip limit, the benchmark produced scenarios and every threshold row passed, the audit found at least one verified trajectory and no failure, and the browser suite reported no failure.

Error rate is checked both as an absolute gateway rate in the report and as an allowed increase against the direct baseline in the load comparison.

A skip carries a reason and never counts as a pass. A required skip fails acceptance; an optional skip only counts against the limits above.

## Adding coverage

### A shell suite

Put the script under `testenv/suites`, source `testenv/lib/lab.sh` first and call `require_lab`. Source `testenv/lib/console.sh` for console calls and `testenv/lib/protocol.sh` when the suite sends gateway requests. Give the suite its own `CONSOLE_JAR` under `testenv/runtime`, register cleanup with `cleanup_register`, and delete every project, channel, model and provider the suite created, using a timestamp suffix on names. Report with `pass`, `fail`, `skip` and `check`, and finish with `summary` so the exit status reaches `make`.

### A Node suite

Import the helpers from `testenv/lib/client.mjs`: `send`, `parseResponse`, `gatewayRequest`, `login`, `consoleGet`, `pollNewCall`, `counters`, `summary` and `writeReport`. `writeReport` publishes `build/lab/<name>.json` for the aggregate report. Exit non-zero when `counters.failed` is non-zero, dispatch the suite from `testenv/scripts/run-suite.sh`, and add a Makefile target with a help line.

### An agent case

Add an entry to `toolCases` in `testenv/agents/cases.mjs` with a tool name, prompt, any files to seed, the allowed tools, the verification (`tools`, optional `text`, and a file equality or containment check) and `optional: true` when the capability is not guaranteed. Add interactive or orchestration tools to `excludedTools` with a reason instead of testing them. A required case gates acceptance.

### A fault endpoint

Add the handler and route in `testenv/faults/main.go`, create the channel, model and route in `testenv/suites/faults.sh` with a run-unique name, and assert on both the client response and the recorded call. Register the resources for cleanup.

### A browser flow

Add a `step` built from `goto`, `api`, `expectText`, `waitForApi` and `shot`. Keep traffic-dependent assertions inside the traffic section so the suite still passes without calls, and add a page to the page list when the console gains a route.

### Register the suite

A new suite needs a Makefile target, its line in `make help`, the `.PHONY` list and the engineering command table; an entry in `testenv/acceptance.json` and the acceptance order in `testenv/scripts/acceptance.sh`; a mapping in `testenv/report/main.mjs` when it publishes an aggregate JSON file; and a row in the suite table above. Run `make format` afterwards, since the repository formats lab JavaScript and lab markdown; then run the suite alone and finally `make lab-acceptance`.

## Failure triage

| Symptom | Likely cause | Action |
| --- | --- | --- |
| setup: "the database already has an administrator" | `testenv/runtime` was removed but the database volume survived | `FRESH=1 make lab-setup` |
| setup: "the database is not empty but ... instance.key is missing" | same, with the runtime directory gone | `FRESH=1 make lab-setup`, or restore the original key file |
| setup: "the gateway did not print an initial administrator" | first boot failed: port in use, database not ready or schema mismatch | read `testenv/runtime/gateway.log` and recreate with `FRESH=1` |
| setup: `"SAFEAGENT_UPSTREAM_<FORMAT>_URL is set but its key or model is missing"` | partial format configuration | fill in that format's `_KEY` and `_MODEL`, or clear its `_URL`, then rerun |
| any suite: "the lab is not set up" | no `testenv/runtime/env` | `make lab-setup` |
| 401 from the gateway | stale agent key, or runtime files from a previous setup | the current keys are in `testenv/runtime/env`; recreate with `FRESH=1 make lab-setup` when they disagree with the database |
| schema fingerprint error at gateway start | the code schema changed without recreating the database | `FRESH=1 make lab-setup` |
| protocol case is skipped | the format lacks the optional capability, or no route exists | expected for optional cases; a required skip means a missing route |
| threat exits: "the active policy is not empty" | an earlier policy run left rules behind | `make lab-policy` restores the empty baseline |
| verify-trajectory failure | a chain is broken, or the instance key changed | export the bundle and verify it offline; restore the original key |
| agent image build failure | registry unreachable or a pinned version disappeared | set `AGENT_NPM_REGISTRY`; check the versions in `testenv/agents/Dockerfile` |
| browser failure | stale console build, page error or failed API call | read `build/lab/browser.json` and the runtime screenshots; rerun `make lab-restart` |
| benchmark performance failure | provider variance, wrong direct endpoint, or an overloaded host | read `testenv/runtime/benchmark/<stamp>/compare-*.log` and rerun |
| cross-format failure | a conversion bug, or the model refuses the shared prompt | reproduce with `make lab-protocol` and read the recorded call |
| port 8080, 55432, 18080 or 18081 in use | a stale gateway, container or fault server | `make lab-restart`; `make lab-down` for containers; check the pid files |
| leftovers after an interrupted run | containers, volume or runtime from an earlier run | `make lab-down PURGE=1` |

## Security boundary

The lab is deliberately permissive and holds real credentials. Keep both out of a deployment.

| Material | Where | Note |
| --- | --- | --- |
| provider credentials | `testenv/.env` | spend money; gitignored |
| instance key | `testenv/runtime/instance.key` and the lab config | root of trust for every chain; recreate only via `FRESH=1` |
| administrator password | `testenv/runtime/env` and `state.json` | generated unless supplied |
| agent and matrix keys | `testenv/runtime/env` and `state.json` | enough to call the lab project |
| database credentials | `testenv/docker-compose.yml` | fixed lab-only password, published on loopback only |
| raw segment content | database and console | administrator-only, and every read is written to the operation log |
| screenshots and reports | `testenv/runtime`, `build/lab` | pages, call ids and model names |

Lab-only settings that must not become product defaults: the fixed database password, channels with `allow_private_network = true`, `secure_cookies = false`, an empty `public_origin`, a gateway listening on all interfaces, `lab_auto_approve_tools` in the agent configuration, and one process per database. Port 8080 is meant to stay on the development host. `make lab-down` removes the runtime secrets; `build/lab` survives and should be reviewed before it is shared.

## Known limits

- The lab needs a live provider for protocol, auxiliary traffic, agent, policy, threat, security, trajectory, browser traffic and benchmark coverage. The integration, control-plane, faults and approval suites can run without one, and the browser suite degrades to empty-state checks.
- Model behavior varies. The matrix retries a bounded number of times, optional cases are skipped when they cannot complete, and the agent suite allows a small number of optional skips. A green run is therefore strong evidence, not a deterministic proof.
- There is no migration path. A schema change costs the database and the stored trajectories, and setup refuses to reuse a database with an existing administrator.
- One lab per host. The ports, the `safeagent-testenv` compose project, the volume and the container names are fixed, so two runs collide.
- The gateway runs on the host, so the containers rely on `host.docker.internal` and `host-gateway`; a non-Linux Docker host needs the same mapping.
- The agent CLIs and Playwright are pinned in the image files. The first build needs network access, and the versions in the report are whatever the image contains.
- The benchmark is a bounded sample, fifty requests by default. The acceptance thresholds are strict, but the measurement is noisy and depends on the provider and the host; a standalone run is informational.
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
