SHELL := /bin/sh
.SHELLFLAGS := -eu -c
.DEFAULT_GOAL := help

export GOFLAGS ?= -buildvcs=false

CONFIG ?= config.toml
VERSION ?= dev
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_TIME ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.buildTime=$(BUILD_TIME)
GENERATED := web/src/api/generated
DOCS_EN := README.md testenv/README.md $(shell find docs -name '*.md' ! -name '*_zh.md' ! -path '*/reference/*' | sort)
DOCS_ZH := README_zh.md $(shell find docs -name '*_zh.md' | sort)
LAB_JS := $(sort $(wildcard testenv/protocol/*.mjs testenv/lib/*.mjs testenv/agents/*.mjs testenv/agents/*/*.mjs testenv/report/*.mjs testenv/browser/*.mjs))
CONFIG_YAML := docker-compose.dev.yml docker-compose.prod.yml testenv/docker-compose.yml $(sort $(wildcard .github/workflows/*.yml))

.PHONY: help deps generate format check contract staticcheck test integration verify build release run web dev security clean \
	lab-setup lab-restart lab-agents lab-protocol lab-auxiliary lab-task lab-control-plane lab-observability \
	lab-policy lab-redaction lab-approval lab-decision lab-threat lab-security lab-faults lab-browser lab-performance \
	lab-integration lab-benchmark lab-audit lab-report lab-acceptance lab-down lab-preflight lab-fixtures lab-showcase

help:
	@printf '%s\n' \
		'Usage: make <target> [CONFIG=config.toml]' \
		'  deps         Install locked Go and frontend dependencies' \
		'  generate     Regenerate the OpenAPI contract, the frontend client and the reference tables' \
		'  format       Format Go, frontend and documentation sources' \
		'  check        Check formatting, staticcheck, vet, types, and that the contract and reference tables are up to date' \
		'  contract     Verify the committed OpenAPI document, generated client and reference tables match the code' \
		'  staticcheck  Run staticcheck' \
		'  test         Run Go race tests, frontend unit tests, agent parser tests and report formula tests' \
		'  integration  Run repository and pipeline tests against SAFEAGENT_TEST_DATABASE' \
		'  lab-setup    Build and start the acceptance lab: make lab-setup [FRESH=1]' \
		'  lab-preflight Probe the agent image and record the CLI capability matrix' \
		'  lab-fixtures Validate the MCP server, skills, commands, hooks and long-session fixtures' \
		'  lab-showcase Capture the console example screenshots' \
		'  lab-restart  Rebuild the console and binary, then restart the lab gateway' \
		'  lab-control-plane Check connect, soft delete/restore, impact, aliases and degraded configuration health' \
		'  lab-observability Check the metrics listener, request ids, security headers and JSON 404 handling' \
		'  lab-agents   Run the four CLIs through routes, MCP, skills, long sessions and deep interactions' \
		'  lab-protocol Run the live client-by-channel protocol matrix' \
		'  lab-auxiliary Run model, counting, Responses lifecycle and WebSocket checks' \
		'  lab-task Drive a tool loop and check task identity, edges, coverage and chain' \
		'  lab-policy   Check request, tool-call and tool-result enforcement across client protocols' \
		'  lab-redaction Check default and custom detector rules, blocking, alerting and restore behavior' \
		'  lab-approval Check approval request, grant, single-use consumption and deny flows' \
		'  lab-decision Check decision-model veto, authorization, unavailability, budget and timeout paths' \
		'  lab-threat Check detector findings, coverage, redaction index and task chain status' \
		'  lab-security Check authentication, quotas, isolation, console permissions and stream review settings' \
		'  lab-faults   Check failover, truncation, tool holds, stream review, audit projection, auxiliary mapping and limits' \
		'  lab-browser  Run the Playwright console acceptance suite' \
		'  lab-performance Run the deterministic local overhead, concurrency and feature-cost suites' \
		'  lab-integration Run repository and pipeline integration tests on the lab database' \
		'  lab-audit    Verify every stored task chain on the lab database' \
		'  lab-benchmark Run the protocol benchmark and audit-coverage metrics' \
		'  lab-report   Aggregate the lab reports into build/lab/report.{json,md}' \
		'  lab-acceptance Run every lab suite in order, then clean up on success' \
		'  lab-down     Stop the lab and remove its containers, volume and runtime files' \
		'  verify       Run check and test' \
		'  build        Build build/bin/safeagent with the console embedded' \
		'  release      Build static release archives for Linux, macOS and Windows' \
		'  run          Run the backend with CONFIG; serves the console from web/dist' \
		'  web          Run the console dev server on :5173, proxying the API to :8080' \
		'  dev          Run the backend and the console dev server together' \
		'  security     Write dependency inventories, SBOMs and vulnerability reports to build/security' \
		'  clean        Remove build output'

deps:
	go mod download
	npm --prefix web ci --ignore-scripts

generate:
	go run ./cmd/safeagent -output web/openapi.json openapi
	npm --prefix web run generate
	go run ./cmd/docsgen

format:
	gofmt -w cmd internal testenv web/*.go
	npm --prefix web run format
	npx --prefix web prettier --write --single-quote --trailing-comma all --print-width 100 $(LAB_JS)
	npx --prefix web prettier --write $(CONFIG_YAML)
	npx --prefix web prettier --write --prose-wrap never --print-width 100 $(DOCS_EN)
	npx --prefix web prettier --write --prose-wrap preserve --print-width 100 $(DOCS_ZH)

check: contract staticcheck
	@unformatted=$$(gofmt -l cmd internal testenv web/*.go); \
		if [ -n "$$unformatted" ]; then printf '%s\n' "$$unformatted"; exit 1; fi
	go vet ./...
	npm --prefix web run typecheck
	@if grep -RIn "request<" web/src/features web/src/app web/src/components >/dev/null 2>&1; then \
		echo 'hand-written API request under web/src: use the generated client'; exit 1; fi
	npm --prefix web run format:check
	npx --prefix web prettier --check --single-quote --trailing-comma all --print-width 100 $(LAB_JS)
	npx --prefix web prettier --check $(CONFIG_YAML)
	npx --prefix web prettier --check --prose-wrap never --print-width 100 $(DOCS_EN)
	npx --prefix web prettier --check --prose-wrap preserve --print-width 100 $(DOCS_ZH)

staticcheck:
	go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...

# Fails when the committed OpenAPI document, generated client or generated reference tables differ from what the code produces.
contract:
	@mkdir -p build
	@go run ./cmd/docsgen -check
	@trap 'rm -rf build/generated build/openapi.json' EXIT; \
	go run ./cmd/safeagent -output build/openapi.json openapi; \
	cmp -s build/openapi.json web/openapi.json || { echo 'web/openapi.json is stale: run make generate'; exit 1; }; \
	rm -rf build/generated && cp -r $(GENERATED) build/generated; \
	npm --prefix web run generate; \
	diff -r -q build/generated $(GENERATED) || { echo 'generated client is stale: run make generate'; exit 1; }

test:
	go test -race ./...
	npm --prefix web run test
	node --test testenv/agents/parser/parse.test.mjs testenv/agents/runner/command.test.mjs testenv/report/formulas.test.mjs

integration:
	@test -n "$$SAFEAGENT_TEST_DATABASE" || { echo 'SAFEAGENT_TEST_DATABASE is not set; use make lab-integration for a disposable database'; exit 1; }
	go test -tags integration -count=1 ./internal/storage/repository/
	go test -tags integration -count=1 ./internal/pipeline/

lab-setup:
	testenv/scripts/setup.sh

lab-restart:
	testenv/scripts/restart-gateway.sh

lab-agents:
	testenv/scripts/run-agents.sh

lab-preflight:
	node testenv/agents/preflight.mjs

lab-fixtures:
	node testenv/agents/fixtures/selfcheck.mjs

lab-protocol:
	testenv/scripts/run-suite.sh protocol

lab-auxiliary:
	testenv/scripts/run-suite.sh auxiliary

lab-task:
	testenv/scripts/run-suite.sh task

lab-control-plane:
	testenv/suites/control.sh

lab-observability:
	testenv/suites/observability.sh

lab-policy:
	testenv/suites/policy.sh

lab-redaction:
	testenv/suites/redaction.sh

lab-approval:
	testenv/suites/approval.sh

lab-decision:
	testenv/suites/decision.sh

lab-threat:
	testenv/suites/threat.sh

lab-security:
	testenv/suites/security.sh

lab-faults:
	testenv/suites/faults.sh

lab-browser:
	testenv/scripts/run-suite.sh browser

lab-showcase:
	node testenv/browser/showcase.mjs

lab-performance:
	testenv/suites/performance.sh

lab-integration:
	testenv/scripts/integration.sh

lab-audit:
	testenv/scripts/audit.sh

lab-benchmark:
	testenv/suites/benchmark.sh

lab-report:
	node testenv/report/main.mjs

lab-acceptance:
	testenv/scripts/acceptance.sh

lab-down:
	testenv/scripts/teardown.sh

verify: check test

build:
	npm --prefix web run build
	CGO_ENABLED=0 go build -trimpath -tags embedded -ldflags "$(LDFLAGS)" -o build/bin/safeagent ./cmd/safeagent

RELEASE_TARGETS ?= linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64

release: security
	npm --prefix web run build
	@rm -rf build/release && mkdir -p build/release
	@for target in $(RELEASE_TARGETS); do \
		os=$${target%/*}; arch=$${target#*/}; \
		name="safeagent_$(VERSION)_$${os}_$${arch}"; \
		binary=safeagent; \
		if [ "$$os" = "windows" ]; then binary=safeagent.exe; fi; \
		mkdir -p "build/release/$$name"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -tags embedded -ldflags "-s -w $(LDFLAGS)" -o "build/release/$$name/$$binary" ./cmd/safeagent; \
		cp LICENSE NOTICE "build/release/$$name/"; \
		tar -C build/release -czf "build/release/$$name.tar.gz" "$$name"; \
		rm -rf "build/release/$$name"; \
	done
	@cd build/release && if command -v sha256sum >/dev/null 2>&1; then sha256sum *.tar.gz > checksums.txt; else shasum -a 256 *.tar.gz > checksums.txt; fi

run:
	go run ./cmd/safeagent -config "$(CONFIG)" serve

web:
	npm --prefix web run dev

dev:
	@backend=; frontend=; \
	cleanup() { \
		if [ -n "$$backend" ]; then kill "$$backend" 2>/dev/null || true; fi; \
		if [ -n "$$frontend" ]; then kill "$$frontend" 2>/dev/null || true; fi; \
	}; \
	trap cleanup INT TERM EXIT; \
	go run ./cmd/safeagent -config "$(CONFIG)" serve & backend=$$!; \
	npm --prefix web run dev & frontend=$$!; \
	wait

security:
	@mkdir -p build/security
	@status=0; \
	go list -m -json all > build/security/go-dependencies.json || status=1; \
	go mod verify || status=1; \
	go run github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod@v1.9.0 mod -json -output build/security/backend.cdx.json || status=1; \
	npm --prefix web sbom --sbom-format cyclonedx --package-lock-only > build/security/frontend.cdx.json || status=1; \
	npm --prefix web audit --omit=dev --json > build/security/npm-audit.json || status=1; \
	go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 -json ./... > build/security/go-vulnerabilities.json || status=1; \
	go run ./cmd/securitycheck build/security/go-vulnerabilities.json || status=1; \
	exit $$status

clean:
	rm -rf build web/dist
