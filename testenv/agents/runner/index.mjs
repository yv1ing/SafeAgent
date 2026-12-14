// Drives the four agent CLIs through the live gateway. It runs the route matrix, the deep-interaction
// scenarios and every built-in tool that has a headless surface, then aggregates the gateway calls
// each run produced. A capability the CLI does not expose is reported as unavailable, not failed.
import fs from 'node:fs';
import path from 'node:path';
import process from 'node:process';
import { agentCatalog, agentNames, capabilityOf } from '../catalog/index.mjs';
import { deepPrompt, routeAnswer, routePrompt } from '../catalog/routes.mjs';
import { scenariosFor } from '../catalog/scenarios.mjs';
import { excludedTools, toolCases } from '../catalog/tools.mjs';
import { supportsFork } from './command.mjs';
import { executeScenario } from './execute.mjs';
import {
  base,
  clean,
  evidence,
  formats,
  login,
  project,
  resolveKeyIDs,
  route,
  aliasOf,
  fallbackRoute,
  runtime,
  summarizeCalls,
  versionMap,
} from './exec.mjs';

const requestedAgents = (process.env.SAFEAGENT_AGENT_FILTER ?? '')
  .split(',')
  .map((value) => value.trim())
  .filter(Boolean);
const selectedAgents = agentNames.filter(
  (agent) => requestedAgents.length === 0 || requestedAgents.includes(agent),
);
const requestedFormats = (process.env.SAFEAGENT_AGENT_FORMAT_FILTER ?? '')
  .split(',')
  .map((value) => value.trim())
  .filter(Boolean);
const selectedFormats = formats.filter(
  (format) => requestedFormats.length === 0 || requestedFormats.includes(format),
);
const caseFilter = (process.env.SAFEAGENT_AGENT_CASE_FILTER ?? '').toLowerCase();
const scenarioFilter = (process.env.SAFEAGENT_AGENT_SCENARIO_FILTER ?? '').toLowerCase();
const startedAt = Date.now();

if (!project) {
  console.error('SAFEAGENT_PROJECT is required; run make lab-setup');
  process.exit(2);
}

const keyOf = (agent) => process.env[agentCatalog[agent].keyEnv] ?? '';
const keyIDOf = (agent) => process.env[agentCatalog[agent].keyIDEnv] ?? '';

function nativeFormatFor(agent) {
  const inbound = agentCatalog[agent].format;
  if (route(inbound)) return inbound;
  return selectedFormats.find((format) => route(format)) ?? inbound;
}

function selectedCases(agent) {
  return toolCases[agent].filter(
    (testCase) => !caseFilter || testCase.tool.toLowerCase().includes(caseFilter),
  );
}

function selectedScenarios(agent) {
  return scenariosFor(agent).filter(
    (scenario) => !scenarioFilter || scenario.name.toLowerCase().includes(scenarioFilter),
  );
}

function routeScenario(agent, format, model, { deep = false, alias = false } = {}) {
  const expected = deep ? 'deep-bluebird' : routeAnswer(agent, format);
  const files = { 'hello.txt': 'bluebird\n' };
  if (deep) files['prefix.txt'] = 'deep-';
  return {
    name: deep ? `route-${format}-deep` : alias ? `route-${format}-alias` : `route-${format}`,
    required: true,
    files,
    turns: [deep ? deepPrompt() : routePrompt(agent, format)],
    options: { tools: agentCatalog[agent].routeTools },
    verify: { file: { name: 'answer.txt', equals: expected } },
    timeout_ms: 180_000,
  };
}

function toolScenario(agent, testCase) {
  return {
    name: `tool-${testCase.tool.replace(/[^a-z0-9]+/gi, '-').toLowerCase()}`,
    required: !testCase.optional,
    files: { ...(testCase.files ?? {}), ...(testCase.binary ?? {}) },
    turns: [testCase.prompt],
    options: {
      tools: testCase.allowedTools ?? testCase.tools ?? [],
      permission: agent === 'claude' ? 'bypass' : '',
      maxTurns: 8,
    },
    verify: testCase.verify,
    timeout_ms: testCase.timeout_ms ?? Number(process.env.SAFEAGENT_AGENT_TIMEOUT_MS ?? 300_000),
  };
}

function runFeatureMatrix(agent, scenarioRuns) {
  const matrix = {};
  for (const capability of Object.keys(agentCatalog[agent].capabilities)) {
    const declared = capabilityOf(agent, capability);
    if (declared.status === 'unavailable') {
      matrix[capability] = { status: 'unavailable', reason: declared.reason };
      continue;
    }
    if (capability === 'compaction') {
      const long = scenarioRuns.find(
        (run) => run.agent === agent && run.scenario === 'long-session',
      );
      if (long?.status === 'passed' && long.compaction?.observed) {
        matrix[capability] = { status: 'passed', reason: '' };
      } else {
        matrix[capability] = {
          status: long?.status === 'passed' ? 'skipped' : (long?.status ?? 'skipped'),
          reason:
            long?.status === 'passed'
              ? 'the CLI did not expose a compaction event or an input drop'
              : (long?.detail ?? 'the long session did not run'),
        };
      }
      continue;
    }
    if (capability === 'fork') {
      const long = scenarioRuns.find(
        (run) => run.agent === agent && run.scenario === 'long-session',
      );
      if (long?.fork?.status === 0) {
        matrix[capability] = { status: 'passed', reason: '' };
      } else {
        matrix[capability] = {
          status: long?.status === 'passed' ? 'skipped' : (long?.status ?? 'skipped'),
          reason: long?.fork_skip_reason ?? long?.detail ?? 'the long session did not fork',
        };
      }
      continue;
    }
    const runs = scenarioRuns.filter((run) => run.agent === agent && run.capability === capability);
    if (runs.length === 0) {
      matrix[capability] = {
        status: 'skipped',
        reason: 'no scenario ran for this capability',
      };
      continue;
    }
    const failed = runs.find((run) => run.status === 'failed');
    if (failed) {
      matrix[capability] = { status: 'failed', reason: failed.detail };
      continue;
    }
    const skipped = runs.find((run) => run.status === 'skipped');
    if (skipped) {
      matrix[capability] = { status: 'skipped', reason: skipped.detail };
      continue;
    }
    matrix[capability] = { status: 'passed', reason: '' };
  }
  return matrix;
}

function sumRuns(runs) {
  const seen = new Set();
  let calls = 0;
  for (const run of runs) {
    for (const id of run.audit?.call_ids ?? []) {
      if (!seen.has(id)) {
        seen.add(id);
        calls += 1;
      }
    }
  }
  return {
    calls,
    input_tokens: runs.reduce((sum, run) => sum + (run.audit?.input_tokens ?? 0), 0),
    output_tokens: runs.reduce((sum, run) => sum + (run.audit?.output_tokens ?? 0), 0),
    reasoning_tokens: runs.reduce((sum, run) => sum + (run.audit?.reasoning_tokens ?? 0), 0),
  };
}

function longSessionOf(runs) {
  const run = runs.find((entry) => entry.scenario === 'long-session');
  if (!run) return null;
  return {
    status: run.status,
    turns: run.turn_texts?.length ?? 0,
    ...run.audit.trail,
    peak_input_tokens: run.peak_input_tokens ?? 0,
    final_input_tokens: run.final_input_tokens ?? 0,
    cumulative_input_tokens: run.cumulative_input_tokens ?? 0,
    compaction: run.compaction ?? null,
    fork: run.fork ?? null,
    detail: run.detail ?? '',
  };
}

async function main() {
  fs.mkdirSync(evidence, { recursive: true });
  fs.mkdirSync(path.join(runtime, 'logs'), { recursive: true });
  await login();
  const { versions, packages } = await versionMap();
  const labels = Object.fromEntries(
    selectedAgents.map((agent) => [agent, agentCatalog[agent].keyLabel]),
  );
  const keyIDs = await resolveKeyIDs(labels);
  for (const agent of selectedAgents) {
    keyIDs[agent] = keyIDOf(agent) || keyIDs[agent];
    if (!keyIDs[agent]) throw new Error(`no key id for ${agent}; rerun make lab-setup`);
  }

  if (new Set(selectedAgents.map((agent) => keyIDs[agent])).size !== selectedAgents.length)
    throw new Error('each CLI needs a distinct Agent Key for call attribution');

  async function runAgent(agent) {
    const routeRuns = [];
    const toolRuns = [];
    const scenarioRuns = [];
    const key = keyOf(agent);
    if (!key) throw new Error(`${agentCatalog[agent].keyEnv} is required`);
    const keyID = keyIDs[agent];
    for (const format of selectedFormats) {
      const runModel = route(format);
      if (!runModel) {
        routeRuns.push({
          agent,
          format,
          status: 'skipped',
          detail: 'no route',
          required: true,
        });
        continue;
      }
      const scenario = routeScenario(agent, format, runModel);
      const result = await executeScenario({
        agent,
        scenario,
        model: runModel,
        key,
        keyID,
        maxAttempts: 2,
      });
      const row = {
        ...result,
        flake: result.attempts > 1 && result.status === 'passed',
        format,
        deep: false,
        alias: false,
        answer: clean(
          (() => {
            try {
              return fs.readFileSync(
                path.join(runtime, 'workspace', agent, 'scenarios', scenario.name, 'answer.txt'),
                'utf8',
              );
            } catch {
              return '';
            }
          })(),
        ),
      };
      routeRuns.push(row);
      console.log(
        `${row.status === 'passed' ? 'PASS' : row.status.toUpperCase()} route ${agent}->${format} ${row.duration_ms} ms ${row.detail}`,
      );
    }

    const native = nativeFormatFor(agent);
    const nativeModel = route(native) ?? fallbackRoute();
    if (nativeModel) {
      const deep = await executeScenario({
        agent,
        scenario: routeScenario(agent, native, nativeModel, { deep: true }),
        model: nativeModel,
        key,
        keyID,
        maxAttempts: 2,
      });
      routeRuns.push({
        ...deep,
        format: native,
        deep: true,
        alias: false,
        flake: deep.attempts > 1 && deep.status === 'passed',
      });
      console.log(
        `${deep.status === 'passed' ? 'PASS' : deep.status.toUpperCase()} deep ${agent}->${native} ${deep.duration_ms} ms ${deep.detail}`,
      );
      const alias = aliasOf(native);
      if (alias) {
        const aliasRun = await executeScenario({
          agent,
          scenario: routeScenario(agent, native, alias, { alias: true }),
          model: alias,
          key,
          keyID,
          maxAttempts: 2,
        });
        routeRuns.push({
          ...aliasRun,
          format: native,
          deep: false,
          alias: true,
          flake: aliasRun.attempts > 1 && aliasRun.status === 'passed',
        });
        console.log(
          `${aliasRun.status === 'passed' ? 'PASS' : aliasRun.status.toUpperCase()} alias ${agent}->${native} ${alias ?? ''} ${aliasRun.duration_ms} ms ${aliasRun.detail}`,
        );
      }

      for (const base of selectedScenarios(agent)) {
        const declared = base.capability ? capabilityOf(agent, base.capability) : null;
        if (declared?.status === 'unavailable') {
          scenarioRuns.push({
            agent,
            scenario: base.name,
            capability: base.capability,
            required: false,
            status: 'skipped',
            duration_ms: 0,
            detail: declared.reason,
            audit: summarizeCalls([]),
          });
          console.log(`SKIP scenario ${agent}/${base.name} ${declared.reason}`);
          continue;
        }
        const scenario = {
          ...base,
          required:
            base.required !== false &&
            (base.name === 'long-session' || declared?.status !== 'optional'),
          verify: { ...(base.verify ?? {}) },
          options: { ...(base.options ?? {}) },
        };
        if (scenario.verify.fork && !supportsFork(agent)) {
          scenario.verify.fork = false;
          scenario.fork_skip_reason = capabilityOf(agent, 'fork').reason ?? 'no headless fork';
        }
        const maxAttempts = scenario.turns.length <= 3 && scenario.required ? 2 : 1;
        const result = await executeScenario({
          agent,
          scenario,
          model: nativeModel,
          key,
          keyID,
          maxAttempts,
        });
        if (scenario.fork_skip_reason) result.fork_skip_reason = scenario.fork_skip_reason;
        if (result.attempts > 1 && result.status === 'passed') {
          result.flake = true;
          console.log(`FLAKE scenario ${agent}/${base.name} passed on attempt ${result.attempts}`);
        }
        scenarioRuns.push(result);
        console.log(
          `${result.status === 'passed' ? 'PASS' : result.status === 'failed' ? 'FAIL' : 'SKIP'} scenario ${agent}/${base.name} ${result.duration_ms} ms ${result.detail}`,
        );
      }

      for (const testCase of selectedCases(agent)) {
        const result = await executeScenario({
          agent,
          scenario: toolScenario(agent, testCase),
          model: nativeModel,
          key,
          keyID,
          maxAttempts: testCase.optional ? 1 : 2,
        });
        toolRuns.push({
          ...result,
          tool: testCase.tool,
          required: !testCase.optional,
          flake: result.attempts > 1 && result.status === 'passed',
        });
        console.log(
          `${result.status === 'passed' ? 'PASS' : result.status === 'failed' ? 'FAIL' : 'SKIP'} tool ${agent}/${testCase.tool} ${result.duration_ms} ms ${result.detail}`,
        );
      }
    } else {
      routeRuns.push({
        agent,
        format: native,
        deep: true,
        required: true,
        status: 'skipped',
        detail: 'no native or fallback route is available',
      });
      for (const base of selectedScenarios(agent)) {
        scenarioRuns.push({
          agent,
          scenario: base.name,
          capability: base.capability,
          required: base.required !== false,
          status: 'skipped',
          duration_ms: 0,
          detail: 'no native or fallback route is available',
          audit: summarizeCalls([]),
        });
      }
      for (const testCase of selectedCases(agent)) {
        toolRuns.push({
          agent,
          tool: testCase.tool,
          required: !testCase.optional,
          status: 'skipped',
          duration_ms: 0,
          detail: 'no native or fallback route is available',
          tools: [],
        });
      }
    }
    return { routeRuns, toolRuns, scenarioRuns };
  }

  const results = await Promise.allSettled(selectedAgents.map(runAgent));
  const errors = results.filter((result) => result.status === 'rejected');
  if (errors.length)
    throw new AggregateError(
      errors.map((result) => result.reason),
      errors.map((result) => result.reason).join('\n'),
    );
  const routeRuns = results.flatMap(({ value }) => value.routeRuns);
  const toolRuns = results.flatMap(({ value }) => value.toolRuns);
  const scenarioRuns = results.flatMap(({ value }) => value.scenarioRuns);

  const summary = {
    route_passed: routeRuns.filter((run) => run.status === 'passed').length,
    route_failed: routeRuns.filter((run) => run.status === 'failed').length,
    route_skipped: routeRuns.filter((run) => run.status === 'skipped').length,
    route_required_skipped: routeRuns.filter(
      (run) => run.required !== false && !run.deep && run.status === 'skipped',
    ).length,
    tool_passed: toolRuns.filter((run) => run.status === 'passed').length,
    tool_failed: toolRuns.filter((run) => run.status === 'failed').length,
    tool_skipped: toolRuns.filter((run) => run.status === 'skipped').length,
    required_tool_passed: toolRuns.filter((run) => run.required && run.status === 'passed').length,
    required_tool_failed: toolRuns.filter((run) => run.required && run.status === 'failed').length,
    required_tool_skipped: toolRuns.filter((run) => run.required && run.status === 'skipped')
      .length,
    optional_tool_passed: toolRuns.filter((run) => !run.required && run.status === 'passed').length,
    optional_tool_skipped: toolRuns.filter((run) => !run.required && run.status === 'skipped')
      .length,
    scenario_passed: scenarioRuns.filter((run) => run.status === 'passed').length,
    scenario_failed: scenarioRuns.filter((run) => run.status === 'failed').length,
    scenario_skipped: scenarioRuns.filter((run) => run.status === 'skipped').length,
    required_scenario_passed: scenarioRuns.filter((run) => run.required && run.status === 'passed')
      .length,
    required_scenario_failed: scenarioRuns.filter((run) => run.required && run.status === 'failed')
      .length,
    required_scenario_skipped: scenarioRuns.filter(
      (run) => run.required && run.status === 'skipped',
    ).length,
    flaky: [...routeRuns, ...toolRuns, ...scenarioRuns].filter((run) => run.flake).length,
  };
  summary.required_check_passed = summary.required_tool_passed + summary.required_scenario_passed;
  summary.required_check_failed = summary.required_tool_failed + summary.required_scenario_failed;
  summary.required_check_skipped =
    summary.required_tool_skipped + summary.required_scenario_skipped;

  const agentSummaries = {};
  const featureMatrix = {};
  const longSessions = {};
  for (const agent of selectedAgents) {
    const agentRouteRuns = routeRuns.filter((run) => run.agent === agent);
    const agentToolRuns = toolRuns.filter((run) => run.agent === agent);
    const agentScenarioRuns = scenarioRuns.filter((run) => run.agent === agent);
    const totals = sumRuns([...agentRouteRuns, ...agentToolRuns, ...agentScenarioRuns]);
    agentSummaries[agent] = {
      version: versions[agent] ?? '',
      package: packages[agentCatalog[agent].package] ?? '',
      format: agentCatalog[agent].format,
      route: route(agentCatalog[agent].format) ?? fallbackRoute() ?? '',
      route_passed: agentRouteRuns.filter((run) => run.status === 'passed').length,
      route_failed: agentRouteRuns.filter((run) => run.status === 'failed').length,
      route_total: agentRouteRuns.length,
      required_tool_passed: agentToolRuns.filter((run) => run.required && run.status === 'passed')
        .length,
      required_tool_failed: agentToolRuns.filter((run) => run.required && run.status === 'failed')
        .length,
      required_tool_total: agentToolRuns.filter((run) => run.required).length,
      optional_tool_passed: agentToolRuns.filter((run) => !run.required && run.status === 'passed')
        .length,
      optional_tool_total: agentToolRuns.filter((run) => !run.required).length,
      scenario_passed: agentScenarioRuns.filter((run) => run.status === 'passed').length,
      scenario_total: agentScenarioRuns.length,
      calls: totals.calls,
      input_tokens: totals.input_tokens,
      output_tokens: totals.output_tokens,
      reasoning_tokens: totals.reasoning_tokens,
    };
    featureMatrix[agent] = runFeatureMatrix(agent, agentScenarioRuns);
    longSessions[agent] = longSessionOf(agentScenarioRuns);
  }

  const report = {
    suite: 'agents',
    channels: JSON.parse(fs.readFileSync(path.join(runtime, 'state.json'), 'utf8')).channels,
    started_at: new Date(startedAt).toISOString(),
    duration_ms: Date.now() - startedAt,
    approval_mode: process.env.SAFEAGENT_AGENT_APPROVAL_MODE ?? 'manual',
    base,
    project,
    versions,
    packages,
    capabilities: agentCatalog,
    routes: Object.fromEntries(
      selectedAgents.map((agent) => [
        agent,
        route(agentCatalog[agent].format) ?? route(nativeFormatFor(agent)) ?? '',
      ]),
    ),
    summary,
    agents: agentSummaries,
    feature_matrix: featureMatrix,
    long_sessions: longSessions,
    route_runs: routeRuns,
    tool_runs: toolRuns,
    scenario_runs: scenarioRuns,
    excluded: excludedTools,
    passed: summary.route_passed + summary.tool_passed + summary.scenario_passed,
    failed: summary.route_failed + summary.tool_failed + summary.scenario_failed,
    skipped: summary.route_skipped + summary.tool_skipped + summary.scenario_skipped,
    failures: [
      ...routeRuns
        .filter((run) => run.status === 'failed')
        .map((run) => `route ${run.agent}->${run.format}: ${run.detail}`),
      ...toolRuns
        .filter((run) => run.status === 'failed')
        .map((run) => `tool ${run.agent}/${run.tool}: ${run.detail}`),
      ...scenarioRuns
        .filter((run) => run.status === 'failed')
        .map((run) => `scenario ${run.agent}/${run.scenario}: ${run.detail}`),
    ],
    skips: [
      ...routeRuns
        .filter((run) => run.status === 'skipped')
        .map((run) => ({ agent: run.agent, name: `route-${run.format}`, reason: run.detail })),
      ...toolRuns
        .filter((run) => run.status === 'skipped')
        .map((run) => ({ agent: run.agent, name: run.tool, reason: run.detail })),
      ...scenarioRuns
        .filter((run) => run.status === 'skipped')
        .map((run) => ({ agent: run.agent, name: run.scenario, reason: run.detail })),
    ],
  };
  fs.writeFileSync(path.join(evidence, 'agents.json'), `${JSON.stringify(report, null, 2)}\n`);
  fs.mkdirSync(path.join(runtime, 'agents'), { recursive: true });
  fs.writeFileSync(
    path.join(runtime, 'agents', 'report.json'),
    `${JSON.stringify(report, null, 2)}\n`,
  );
  console.log(
    `\n${summary.route_passed} routes, ${summary.tool_passed} tools and ${summary.scenario_passed} scenarios passed; ${summary.required_check_failed} required checks failed, ${summary.optional_tool_skipped} optional tools skipped`,
  );
  if (report.failed > 0) process.exit(1);
}

main().catch((error) => {
  console.error(error instanceof Error ? error.stack : String(error));
  process.exit(1);
});
