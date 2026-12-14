// Aggregates the acceptance suites into one machine-readable and one human-readable report.
import { execSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import process from 'node:process';
import { fileURLToPath } from 'node:url';
import { agentNames } from '../agents/catalog/index.mjs';
import {
  benchmarkGaps,
  benchmarkHeader,
  expectedRouteRuns,
  featureCapabilities,
  longSessionCoverage,
  missingAgentRoutes,
  protocolFaultRate,
  validTrajectory,
} from './formulas.mjs';

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), '..', '..');
const evidence = path.join(root, 'build', 'lab');
const results = path.join(evidence, 'results');
const criteria = JSON.parse(fs.readFileSync(path.join(root, 'testenv', 'acceptance.json'), 'utf8'));

function readJSON(file, fallback = null) {
  try {
    return JSON.parse(fs.readFileSync(file, 'utf8'));
  } catch {
    return fallback;
  }
}

function readJSONL(file) {
  if (!fs.existsSync(file)) return [];
  return fs
    .readFileSync(file, 'utf8')
    .split('\n')
    .filter((line) => line.trim() !== '')
    .map((line) => {
      try {
        return JSON.parse(line);
      } catch {
        return null;
      }
    })
    .filter(Boolean);
}

function git() {
  try {
    const commit = execSync('git rev-parse --short HEAD', { cwd: root, encoding: 'utf8' }).trim();
    const dirty = execSync('git status --porcelain', { cwd: root, encoding: 'utf8' }).trim() !== '';
    return { commit, dirty };
  } catch {
    return { commit: '', dirty: false };
  }
}

const matrix = readJSON(path.join(evidence, 'matrix.json'));
const auxiliary = readJSON(path.join(evidence, 'auxiliary.json'));
const task = readJSON(path.join(evidence, 'task.json'));
const agents = readJSON(path.join(evidence, 'agents.json'));
const performanceReport = readJSON(path.join(evidence, 'performance.json'));
const benchmark = readJSON(path.join(evidence, 'benchmark.json'));
const browser = readJSON(path.join(evidence, 'browser.json'));
const audit = readJSON(path.join(evidence, 'audit.json'));

// Each suite that publishes an aggregate JSON is listed here. A missing or unparsable aggregate is
// a failed criterion instead of a silently skipped check.
const aggregateFiles = {
  protocol: 'matrix.json',
  auxiliary: 'auxiliary.json',
  task: 'task.json',
  agents: 'agents.json',
  browser: 'browser.json',
  performance: 'performance.json',
  benchmark: 'benchmark.json',
  audit: 'audit.json',
};
const aggregates = {
  protocol: matrix,
  auxiliary,
  task,
  agents,
  browser,
  performance: performanceReport,
  benchmark,
  audit,
};
// verify and integration report only through their runner exit status; every other suite must leave
// at least one check record or an aggregate.
const statusOnlySuites = new Set(['verify', 'integration']);

const suiteEntries = new Map();
for (const entry of readJSONL(path.join(results, 'suites.jsonl'))) {
  suiteEntries.set(entry.suite, entry);
}

const checkFiles = fs.existsSync(results)
  ? fs
      .readdirSync(results)
      .filter((file) => file.endsWith('.jsonl') && file !== 'suites.jsonl')
      .sort()
  : [];
const checks = [];
for (const file of checkFiles) {
  const suite = file.replace(/\.jsonl$/, '');
  for (const entry of readJSONL(path.join(results, file))) {
    checks.push({ ...entry, suite });
  }
}

function suiteStatus(name) {
  return suites.find((suite) => suite.name === name)?.status ?? 'missing';
}

function suiteChecks(name) {
  return checks.filter((check) => check.suite === name);
}

const missingAggregates = [];
const suites = [];
for (const name of Object.keys(criteria.suites)) {
  const entry = suiteEntries.get(name) ?? {};
  const own = suiteChecks(name);
  const aggregateFile = aggregateFiles[name];
  const aggregate = aggregateFile ? aggregates[name] : undefined;
  if (aggregateFile && !aggregate) missingAggregates.push(aggregateFile);
  const passed = own.filter((check) => check.status === 'passed').length;
  const failed = own.filter((check) => check.status === 'failed').length;
  const skipped = own.filter((check) => check.status === 'skipped').length;
  let status = entry.status ?? '';
  let reason = '';
  if (!status) {
    if (failed > 0 || (aggregate?.failed ?? 0) > 0) {
      status = 'failed';
      reason = 'reported failures';
    } else if (own.length > 0 || aggregate) {
      status = 'passed';
    } else {
      status = 'missing';
    }
  }
  if (status === 'passed') {
    if (aggregateFile && !aggregate) {
      status = 'failed';
      reason = `missing ${aggregateFile}`;
    } else if (!aggregateFile && !statusOnlySuites.has(name) && own.length === 0) {
      status = 'failed';
      reason = 'no check records';
    }
  }
  suites.push({
    name,
    requirement: criteria.suites[name],
    status,
    reason,
    duration_ms: entry.duration_ms ?? 0,
    passed,
    failed,
    skipped,
    records: own.length,
  });
}

const failures = [
  ...checks
    .filter((check) => check.status === 'failed')
    .map((check) => `${check.suite}: ${check.name}${check.detail ? `: ${check.detail}` : ''}`),
  ...(matrix?.failures ?? []).map((entry) => `protocol: ${entry.label}: ${entry.detail}`),
  ...(auxiliary?.failures ?? []).map((entry) => `auxiliary: ${entry}`),
  ...(task?.failures ?? []).map((entry) => `task: ${entry}`),
  ...(agents?.failures ?? []).map((entry) => `agents: ${entry}`),
  ...(browser?.failures ?? []).map((entry) => `browser: ${entry}`),
  ...(performanceReport?.failures ?? []).map((entry) => `performance: ${entry}`),
  ...(benchmark?.failures ?? []).map((entry) => `benchmark: ${entry}`),
  ...(audit?.failures ?? []).map((entry) => `audit: ${entry}`),
];
for (const suite of suites) {
  if (suite.status === 'failed' && suite.failed === 0 && suite.reason) {
    failures.push(`${suite.name}: ${suite.reason}`);
  }
}

const requiredSuites = Object.entries(criteria.suites)
  .filter(([, requirement]) => requirement === 'required')
  .map(([name]) => name);
const missingSuites = requiredSuites.filter((name) => suiteStatus(name) !== 'passed');
const failedSuites = suites.filter((suite) => suite.status === 'failed').map((suite) => suite.name);

const checkVolumeFailures = Object.entries(criteria.minChecks ?? {})
  .filter(([name, minimum]) => {
    const suite = suites.find((entry) => entry.name === name);
    return suite && suite.records < minimum;
  })
  .map(
    ([name, minimum]) =>
      `${name} (${suites.find((entry) => entry.name === name)?.records ?? 0}/${minimum})`,
  );
const evidenceCriteria = [
  {
    name: 'cross-session trajectory',
    passed: validTrajectory(task),
    detail:
      'Three tasks must retain the same continuation and result match after rebuild and correction.',
  },
  {
    name: 'aggregate evidence',
    passed: missingAggregates.length === 0,
    detail:
      missingAggregates.length === 0
        ? 'every aggregate is present and parsable'
        : `missing or unparsable: ${[...new Set(missingAggregates)].join(', ')}`,
  },
  {
    name: 'suite check volume',
    passed: checkVolumeFailures.length === 0,
    detail:
      checkVolumeFailures.length === 0
        ? 'every shell suite recorded its minimum number of checks'
        : `too few checks: ${checkVolumeFailures.join(', ')}`,
  },
  {
    name: 'suite evidence',
    passed: suites
      .filter((suite) => criteria.suites[suite.name] === 'required')
      .every(
        (suite) =>
          statusOnlySuites.has(suite.name) || suite.records > 0 || aggregateFiles[suite.name],
      ),
    detail:
      suites
        .filter(
          (suite) =>
            criteria.suites[suite.name] === 'required' &&
            !statusOnlySuites.has(suite.name) &&
            suite.records === 0 &&
            !aggregateFiles[suite.name],
        )
        .map((suite) => suite.name)
        .join(', ') || 'every required suite left evidence',
  },
];

const agentSummary = agents?.summary ?? {};
const routeRunsTotal = (agents?.route_runs ?? []).length;
const expectedRoutes = expectedRouteRuns(agentNames.length, (matrix?.routes ?? []).length);
const missingRoutes = missingAgentRoutes(agents, matrix?.routes ?? []);
const longSessions = Object.values(agents?.long_sessions ?? {}).filter(Boolean);
const compactionCoverage = longSessionCoverage(agents);
const featureViolations = [];
for (const [agent, matrix] of Object.entries(agents?.feature_matrix ?? {})) {
  for (const [capability, declared] of Object.entries(
    agents?.capabilities?.[agent]?.capabilities ?? {},
  )) {
    if (declared.status === 'required' && matrix[capability]?.status !== 'passed') {
      featureViolations.push(`${agent}/${capability}: ${matrix[capability]?.status ?? 'missing'}`);
    }
  }
}
const longFailures = [];
for (const agent of agentNames) {
  const run = agents?.long_sessions?.[agent];
  if (!run || run.status !== 'passed') {
    longFailures.push(`${agent} long session: ${run?.status ?? 'missing'}`);
    continue;
  }
  if ((run.turns ?? 0) < (criteria.agents.minLongSessionTurns ?? 16)) {
    longFailures.push(`${agent} ran ${run.turns ?? 0} turns`);
  }
  if (
    !(
      run.generations >= run.turns &&
      run.assigned === run.generations &&
      run.linked > 0 &&
      run.matched > 0 &&
      run.matched <= run.proposals
    )
  ) {
    longFailures.push(`${agent} has incomplete call or tool evidence`);
  }
  if ((run.peak_input_tokens ?? 0) < (criteria.agents.minLongSessionPeakInputTokens ?? 0)) {
    longFailures.push(`${agent} peaked at ${run.peak_input_tokens ?? 0} input tokens`);
  }
  if (
    (run.cumulative_input_tokens ?? 0) < (criteria.agents.minLongSessionCumulativeInputTokens ?? 0)
  ) {
    longFailures.push(`${agent} accumulated ${run.cumulative_input_tokens ?? 0} input tokens`);
  }
}
const agentRunsTotal =
  (agents?.route_runs ?? []).length +
  (agents?.tool_runs ?? []).length +
  (agents?.scenario_runs ?? []).length;
const agentFlakeRatio = agentRunsTotal > 0 ? (agentSummary.flaky ?? 0) / agentRunsTotal : 1;
const agentCriteria = [
  {
    name: 'agent route evidence',
    passed: (matrix?.routes?.length ?? 0) > 0 && missingRoutes.length === 0,
    detail: missingRoutes.length
      ? `unverified: ${missingRoutes.join(', ')}`
      : `Verified ${agentNames.length} clients across ${matrix?.routes?.length ?? 0} routes`,
  },
  {
    name: 'agent route matrix',
    passed:
      !criteria.agents.requireConfiguredRoutes ||
      (Object.keys(agents?.agents ?? {}).length === agentNames.length &&
        expectedRoutes > 0 &&
        (agentSummary.route_failed ?? 0) === 0 &&
        (agentSummary.route_required_skipped ?? 0) === 0 &&
        routeRunsTotal === expectedRoutes &&
        agentSummary.route_passed === expectedRoutes),
    detail: `${agentSummary.route_passed ?? 0} passed, ${agentSummary.route_failed ?? 0} failed, ${
      agentSummary.route_required_skipped ?? 0
    } required skipped, ${routeRunsTotal} runs (formula ${
      criteria.agents.routeRunFormula ?? 'agents*(formats+2)'
    } = ${expectedRoutes})`,
  },
  {
    name: 'agent required tools and scenarios',
    passed:
      !criteria.agents.requireRequiredTools ||
      ((agentSummary.required_check_failed ?? 0) === 0 &&
        (agentSummary.required_check_skipped ?? 0) === 0 &&
        (agentSummary.required_check_passed ?? 0) >= (criteria.agents.minRequiredChecks ?? 1)),
    detail: `${agentSummary.required_check_passed ?? 0} passed, ${
      agentSummary.required_check_failed ?? 0
    } failed, ${agentSummary.required_check_skipped ?? 0} skipped (minimum ${
      criteria.agents.minRequiredChecks ?? 1
    })`,
  },
  {
    name: 'agent deep interaction scenarios',
    passed:
      !criteria.agents.requireScenarios ||
      ((agentSummary.required_scenario_failed ?? 0) === 0 &&
        (agentSummary.required_scenario_skipped ?? 0) === 0 &&
        (agentSummary.scenario_passed ?? 0) >= (criteria.agents.minScenarioRuns ?? 1)),
    detail: `${agentSummary.scenario_passed ?? 0} passed, ${
      agentSummary.required_scenario_failed ?? 0
    } required failed, ${agentSummary.required_scenario_skipped ?? 0} required skipped (minimum ${
      criteria.agents.minScenarioRuns ?? 1
    })`,
  },
  {
    name: 'agent optional tools',
    passed: (agentSummary.optional_tool_skipped ?? 0) <= criteria.agents.maxOptionalSkips,
    detail: `${agentSummary.optional_tool_skipped ?? 0} skipped (limit ${
      criteria.agents.maxOptionalSkips
    })`,
  },
  {
    name: 'agent long sessions',
    passed: longSessions.length > 0 && longFailures.length === 0,
    detail:
      longFailures.length === 0
        ? `${longSessions.length} sessions reached ${criteria.agents.minLongSessionTurns} turns and ${
            criteria.agents.minLongSessionPeakInputTokens
          } peak / ${criteria.agents.minLongSessionCumulativeInputTokens} cumulative input tokens`
        : longFailures.join('; '),
  },
  {
    name: 'agent compaction coverage',
    passed:
      compactionCoverage.total > 0 &&
      compactionCoverage.ratio >= (criteria.agents.minCompactionCoverage ?? 0.75),
    detail: `${compactionCoverage.observed}/${compactionCoverage.total} long sessions compacted (minimum ${(
      (criteria.agents.minCompactionCoverage ?? 0.75) * 100
    ).toFixed(0)}%)`,
  },
  {
    name: 'agent feature matrix',
    passed: !criteria.agents.requireFeatureMatrix || featureViolations.length === 0,
    detail:
      featureViolations.length === 0
        ? 'every required capability passed, optional capabilities skipped with a reason'
        : featureViolations.join(', '),
  },
  {
    name: 'agent skip reasons',
    passed: [
      ...(agents?.route_runs ?? []),
      ...(agents?.tool_runs ?? []),
      ...(agents?.scenario_runs ?? []),
    ]
      .filter((run) => run.status === 'skipped')
      .every((run) => (run.detail ?? '').trim() !== ''),
    detail: `${
      [
        ...(agents?.route_runs ?? []),
        ...(agents?.tool_runs ?? []),
        ...(agents?.scenario_runs ?? []),
      ].filter((run) => run.status === 'skipped' && (run.detail ?? '').trim() === '').length
    } skips have no reason`,
  },
  {
    name: 'agent flake rate',
    passed: agentFlakeRatio <= (criteria.agents.maxFlakeRatio ?? 0.05),
    detail: `${(agentFlakeRatio * 100).toFixed(1)}% of ${agentRunsTotal} runs needed a retry (limit ${(
      (criteria.agents.maxFlakeRatio ?? 0.05) * 100
    ).toFixed(1)}%)`,
  },
];

const protocolTotal = matrix ? (matrix.results?.length ?? 0) : 0;
const protocolSkipRatio = matrix && protocolTotal > 0 ? (matrix.skipped ?? 0) / protocolTotal : 1;
const protocolCriteria = [
  {
    name: 'protocol required cases',
    passed: (matrix?.required_skipped ?? 0) <= criteria.protocol.maxRequiredSkips,
    detail: `${matrix?.required_skipped ?? 0} skipped (limit ${criteria.protocol.maxRequiredSkips})`,
  },
  {
    name: 'protocol failures',
    passed: matrix !== null && (matrix?.failed ?? 0) === 0,
    detail: matrix === null ? 'missing aggregate' : `${matrix.failed ?? 0} failed`,
  },
  {
    name: 'protocol case count',
    passed: protocolTotal >= criteria.protocol.minCases,
    detail: `${protocolTotal} cases (minimum ${criteria.protocol.minCases})`,
  },
  {
    name: 'protocol skip ratio',
    passed: matrix !== null && protocolSkipRatio <= criteria.protocol.maxOptionalSkipRatio,
    detail: `${(protocolSkipRatio * 100).toFixed(1)}% skipped (limit ${(
      criteria.protocol.maxOptionalSkipRatio * 100
    ).toFixed(1)}%)`,
  },
  {
    name: 'protocol family coverage',
    passed:
      matrix !== null &&
      (criteria.protocol.families ?? []).every(
        (family) => (matrix?.by_family?.[family]?.passed ?? 0) > 0,
      ),
    detail: (criteria.protocol.families ?? [])
      .map((family) => `${family} ${matrix?.by_family?.[family]?.passed ?? 0}`)
      .join(', '),
  },
  {
    name: 'protocol cases per route',
    passed:
      matrix !== null &&
      (matrix.routes?.length ?? 0) > 0 &&
      matrix.routes.every(
        (route) =>
          (matrix.by_route?.[route]?.total ?? 0) >= (criteria.protocol.minCasesPerRoute ?? 1),
      ),
    detail:
      (matrix?.routes ?? [])
        .map((route) => `${route} ${matrix.by_route?.[route]?.total ?? 0}`)
        .join(', ') || 'missing routes',
  },
  {
    name: 'protocol flake rate',
    passed: matrix !== null && protocolFaultRate(matrix) <= (criteria.protocol.maxFlakeRatio ?? 1),
    detail: `${(protocolFaultRate(matrix) * 100).toFixed(1)}% of measured cases needed a retry (limit ${(
      (criteria.protocol.maxFlakeRatio ?? 1) * 100
    ).toFixed(1)}%)`,
  },
];

function benchmarkScenarios() {
  return benchmark?.scenarios ?? [];
}

function benchmarkScenarioName(scenario) {
  return scenario.format ? `${scenario.format} ${scenario.label}` : scenario.label;
}

function benchmarkChecks() {
  const rows = [];
  const limit = criteria.benchmark;
  for (const scenario of benchmarkScenarios()) {
    const gateway = scenario.gateway ?? {};
    const baseline = scenario.baseline ?? {};
    const audit = scenario.audit ?? {};
    const errorRate = gateway.error_rate ?? 1;
    const p95 = gateway.latency?.p95_ms ?? 0;
    const baselineP95 = baseline.latency?.p95_ms ?? 0;
    const allowedP95 = baselineP95 * limit.maxP95OverheadRatio + limit.maxP95OverheadMS;
    const p99 = gateway.latency?.p99_ms ?? 0;
    const baselineP99 = baseline.latency?.p99_ms ?? 0;
    const allowedP99 = baselineP99 * limit.maxP99OverheadRatio + limit.maxP99OverheadMS;
    const ttft = gateway.first_token?.p95_ms ?? 0;
    const baselineTTFT = baseline.first_token?.p95_ms ?? 0;
    const throughput = gateway.throughput_rps ?? 0;
    const baselineThroughput = baseline.throughput_rps ?? 0;
    const baselineErrorRate = baseline.error_rate ?? 1;
    rows.push({
      name: `${benchmarkScenarioName(scenario)} errors`,
      passed:
        errorRate <= limit.maxErrorRate &&
        baselineErrorRate <= limit.maxErrorRate &&
        (gateway.failed ?? 0) === 0,
      detail: `gateway failures ${gateway.failed ?? 0} (required 0), gateway ${(errorRate * 100).toFixed(2)}%, direct ${(
        baselineErrorRate * 100
      ).toFixed(2)}% (limit ${(limit.maxErrorRate * 100).toFixed(2)}%)`,
    });
    rows.push({
      name: `${benchmarkScenarioName(scenario)} p95`,
      passed: p95 <= allowedP95,
      detail: `${p95.toFixed(1)} ms (limit ${allowedP95.toFixed(1)} ms)`,
    });
    rows.push({
      name: `${benchmarkScenarioName(scenario)} p99`,
      passed: p99 <= allowedP99,
      detail: `${p99.toFixed(1)} ms (limit ${allowedP99.toFixed(1)} ms)`,
    });
    rows.push({
      name: `${benchmarkScenarioName(scenario)} first token`,
      passed: baselineTTFT <= 0 || ttft <= baselineTTFT + limit.maxFirstTokenOverheadMS,
      detail: `${ttft.toFixed(1)} ms (direct ${baselineTTFT.toFixed(1)} ms + ${
        limit.maxFirstTokenOverheadMS
      } ms)`,
    });
    rows.push({
      name: `${benchmarkScenarioName(scenario)} throughput`,
      passed:
        baselineThroughput <= 0 || throughput >= baselineThroughput * limit.minThroughputRatio,
      detail: `${throughput.toFixed(2)} req/s (minimum ${(
        baselineThroughput * limit.minThroughputRatio
      ).toFixed(2)})`,
    });
    rows.push({
      name: `${benchmarkScenarioName(scenario)} audit coverage`,
      passed:
        (audit.coverage ?? 0) >= limit.minAuditCoverage &&
        (audit.calls ?? 0) === (audit.expected ?? -1) &&
        (audit.completed ?? 0) === (audit.expected ?? -2) &&
        (audit.usage ?? 0) === (audit.expected ?? -3),
      detail: `${audit.calls ?? 0}/${audit.expected ?? 0} calls, ${
        audit.completed ?? 0
      } completed, ${audit.usage ?? 0} with usage`,
    });
    const tokenDelta = Math.abs(
      (gateway.usage?.completion_tokens ?? 0) - (baseline.usage?.completion_tokens ?? 0),
    );
    const tokenBase = baseline.usage?.completion_tokens ?? 0;
    rows.push({
      name: `${benchmarkScenarioName(scenario)} token comparability`,
      passed: tokenBase === 0 || tokenDelta <= Math.max(5, tokenBase * limit.maxTokenDeltaRatio),
      detail: `${gateway.usage?.completion_tokens ?? 0} vs ${tokenBase} tokens`,
    });
    rows.push({
      name: `${benchmarkScenarioName(scenario)} paired samples`,
      passed:
        scenario.paired != null &&
        (scenario.paired.blocks ?? 0) >= 2 &&
        scenario.requests >= limit.minRequests,
      detail: scenario.paired
        ? `${scenario.paired.blocks} interleaved blocks of ${scenario.paired.block}, ${
            scenario.requests
          } requests`
        : 'not interleaved',
    });
    const driftAbsolute = Math.abs(
      (scenario.paired?.peer_second_half_p95_ms ?? 0) -
        (scenario.paired?.peer_first_half_p95_ms ?? 0),
    );
    rows.push({
      name: `${benchmarkScenarioName(scenario)} baseline drift`,
      passed:
        (scenario.paired?.drift_ratio ?? 1) <= limit.maxBaselineDriftRatio ||
        driftAbsolute <= (limit.driftFloorMS ?? 10),
      detail: `${((scenario.paired?.drift_ratio ?? 1) * 100).toFixed(0)}% absolute ${driftAbsolute.toFixed(
        1,
      )} ms (limit ${(limit.maxBaselineDriftRatio * 100).toFixed(0)}%)`,
    });
  }
  const retried = benchmark?.flakes;
  const cells = benchmarkScenarios().length + (benchmark?.cross ?? []).length;
  rows.push({
    name: 'benchmark flake rate',
    passed: Number.isInteger(retried) && cells > 0 && retried / cells <= limit.maxFlakeRatio,
    detail: `${retried ?? 0} retries across ${cells} native scenarios and cross-format cells (limit ${(
      limit.maxFlakeRatio * 100
    ).toFixed(0)}%)`,
  });
  return rows;
}

function performanceChecks() {
  const rows = [];
  const limit = criteria.performance;
  const scenarios = performanceReport?.scenarios ?? [];
  for (const scenario of scenarios) {
    const gateway = scenario.gateway ?? {};
    const audit = scenario.audit ?? {};
    const idle = scenario.workload === 'idle';
    rows.push({
      name: `${scenario.label} audit coverage`,
      passed: idle
        ? (audit.calls ?? 0) === (audit.expected ?? -1) && (audit.failed ?? 0) >= 1
        : (audit.calls ?? 0) === (audit.expected ?? -1) &&
          (audit.completed ?? 0) === (audit.expected ?? -2) &&
          (audit.usage ?? 0) === (audit.expected ?? -3),
      detail: idle
        ? `${audit.calls ?? 0}/${audit.expected ?? 0} calls, ${audit.failed ?? 0} failed by the idle deadline`
        : `${audit.calls ?? 0}/${audit.expected ?? 0} calls, ${audit.completed ?? 0} completed, ${audit.usage ?? 0} with usage`,
    });
    rows.push({
      name: `${scenario.label} errors`,
      passed: (gateway.failed ?? 1) === 0,
      detail: `${gateway.failed ?? 0} failed`,
    });
    if (scenario.direct) {
      const large = scenario.label === 'chat-large' || scenario.label === 'tool-large';
      const p95Limit = large
        ? (limit.maxLargeP95OverheadMS ?? limit.maxP95OverheadMS)
        : limit.maxP95OverheadMS;
      const p99Limit = large
        ? (limit.maxLargeP99OverheadMS ?? limit.maxP99OverheadMS)
        : limit.maxP99OverheadMS;
      const ttftLimit = large
        ? (limit.maxLargeFirstTokenOverheadMS ?? limit.maxFirstTokenOverheadMS)
        : limit.maxFirstTokenOverheadMS;
      const comparison = new Map(
        (Array.isArray(scenario.comparison) ? scenario.comparison : []).map((row) => [
          row.name,
          row,
        ]),
      );
      const p95 = comparison.get('p95 latency');
      rows.push({
        name: `${scenario.label} p95 overhead`,
        passed: p95 ? p95.passed : (scenario.overhead?.p95_ms ?? Infinity) <= p95Limit,
        detail: p95
          ? p95.detail
          : `${(scenario.overhead?.p95_ms ?? 0).toFixed(1)} ms (limit ${p95Limit} ms)`,
      });
      const p99 = comparison.get('p99 latency');
      rows.push({
        name: `${scenario.label} p99 overhead`,
        passed: p99 ? p99.passed : (scenario.overhead?.p99_ms ?? Infinity) <= p99Limit,
        detail: p99
          ? p99.detail
          : `${(scenario.overhead?.p99_ms ?? 0).toFixed(1)} ms (limit ${p99Limit} ms)`,
      });
      rows.push({
        name: `${scenario.label} throughput`,
        passed: (scenario.gateway?.throughput_rps ?? 0) >= limit.minGatewayRPS,
        detail: `${(scenario.gateway?.throughput_rps ?? 0).toFixed(1)} req/s (minimum ${
          limit.minGatewayRPS
        }), ${((scenario.overhead?.throughput_ratio ?? 0) * 100).toFixed(0)}% of direct`,
      });
      const firstToken = comparison.get('first token');
      rows.push({
        name: `${scenario.label} first token`,
        passed: firstToken
          ? firstToken.passed
          : (scenario.gateway?.first_token_p95_ms ?? 0) <=
            (scenario.direct?.first_token_p95_ms ?? 0) + ttftLimit,
        detail: firstToken
          ? firstToken.detail
          : `${(scenario.gateway?.first_token_p95_ms ?? 0).toFixed(1)} ms (direct ${(
              scenario.direct?.first_token_p95_ms ?? 0
            ).toFixed(1)} ms + ${ttftLimit} ms)`,
      });
      rows.push({
        name: `${scenario.label} paired samples`,
        passed: scenario.paired != null && (scenario.paired.blocks ?? 0) >= 2,
        detail: scenario.paired ? `${scenario.paired.blocks} blocks` : 'not interleaved',
      });
    }
  }
  const byLabel = new Map(scenarios.map((scenario) => [scenario.label, scenario]));
  const plain = byLabel.get('plain');
  for (const name of ['redaction', 'policy']) {
    const variant = byLabel.get(name);
    if (!plain || !variant) {
      rows.push({
        name: `${name} overhead`,
        passed: false,
        detail: 'the feature run is missing',
      });
      continue;
    }
    const delta = (variant.gateway?.latency?.p95_ms ?? 0) - (plain.gateway?.latency?.p95_ms ?? 0);
    rows.push({
      name: `${name} overhead`,
      passed: delta <= limit.maxFeatureOverheadMS,
      detail: `${delta.toFixed(1)} ms over the plain run (limit ${limit.maxFeatureOverheadMS} ms)`,
    });
  }
  const growth = performanceReport?.resources?.memory_growth_mb ?? Infinity;
  rows.push({
    name: 'gateway memory growth',
    passed: growth <= limit.maxMemoryGrowthMB,
    detail: `${growth.toFixed(1)} MB (limit ${limit.maxMemoryGrowthMB} MB)`,
  });
  const goroutineGrowth =
    (performanceReport?.resources?.final_goroutines ?? 0) -
    (performanceReport?.resources?.initial_goroutines ?? 0);
  rows.push({
    name: 'gateway goroutine growth',
    passed: goroutineGrowth <= limit.maxGoroutineGrowth,
    detail: `${goroutineGrowth} goroutines (limit ${limit.maxGoroutineGrowth})`,
  });
  const single = byLabel.get('chat-json');
  const eight = byLabel.get('chat-json-c8');
  const scaling =
    single && eight && (single.gateway?.throughput_rps ?? 0) > 0
      ? (eight.gateway?.throughput_rps ?? 0) / single.gateway.throughput_rps
      : 0;
  rows.push({
    name: 'concurrency scaling',
    passed: scaling >= limit.minScalingRatio,
    detail: `${scaling.toFixed(2)}x from concurrency 1 to 8 (minimum ${limit.minScalingRatio}x)`,
  });
  return rows;
}

const benchmarkRows = benchmarkChecks();
const performanceRows = performanceChecks();
const coverageGaps = benchmarkGaps(benchmark, matrix, criteria.benchmark);
const benchmark429 =
  (benchmark?.scenarios ?? []).reduce(
    (sum, scenario) => sum + (scenario.gateway?.error_counts?.http_429 ?? 0),
    0,
  ) /
  Math.max(
    1,
    (benchmark?.scenarios ?? []).reduce((sum, scenario) => sum + (scenario.requests ?? 0), 0),
  );
const benchmarkInputTokens = (benchmark?.scenarios ?? []).reduce(
  (sum, scenario) => sum + (scenario.gateway?.usage?.prompt_tokens ?? 0),
  0,
);
const benchmarkOutputTokens = (benchmark?.scenarios ?? []).reduce(
  (sum, scenario) => sum + (scenario.gateway?.usage?.completion_tokens ?? 0),
  0,
);
const fallbackScenarios = (benchmark?.scenarios ?? []).filter(
  (scenario) => scenario.fallback_reason,
);
const fallbackProblems = fallbackScenarios.filter(
  (scenario) =>
    scenario.effective_concurrency !== (criteria.benchmark.fallbackConcurrency ?? 4) ||
    !scenario.fallback_reason,
);
const benchmarkCriteria = [
  {
    name: 'benchmark scenarios',
    passed: benchmarkScenarios().length > 0,
    detail: `${benchmarkScenarios().length} scenarios`,
  },
  {
    name: 'benchmark workload coverage',
    passed: coverageGaps.length === 0,
    detail: coverageGaps.length
      ? `missing or invalid samples: ${coverageGaps.join(', ')}`
      : `${benchmarkScenarios().length} native scenarios and ${benchmark.cross.length} client cells`,
  },
  {
    name: 'benchmark request profile',
    passed:
      (benchmark?.requests ?? 0) >= (criteria.benchmark.minRequests ?? 0) &&
      (benchmark?.concurrency ?? 0) >= 1 &&
      (benchmark?.cross_requests ?? 0) >= criteria.benchmark.minCrossRequests,
    detail: `${benchmark?.requests ?? 0} requests at concurrency ${
      benchmark?.concurrency ?? 0
    }, ${benchmark?.cross_requests ?? 0} requests per client cell`,
  },
  {
    name: 'benchmark 429 rate',
    passed: benchmark429 <= (criteria.benchmark.max429Rate ?? 0.01),
    detail: `${(benchmark429 * 100).toFixed(2)}% (limit ${(
      (criteria.benchmark.max429Rate ?? 0.01) * 100
    ).toFixed(2)}%)`,
  },
  {
    name: 'benchmark fallback accounting',
    passed: fallbackProblems.length === 0,
    detail:
      fallbackProblems.length === 0
        ? `${fallbackScenarios.length} runs fell back and recorded their reason`
        : fallbackProblems.map((scenario) => scenario.label).join(', '),
  },
  {
    name: 'benchmark token budget',
    passed:
      benchmarkInputTokens <= (criteria.benchmark.maxBenchmarkInputTokens ?? Infinity) &&
      benchmarkOutputTokens <= (criteria.benchmark.maxBenchmarkOutputTokens ?? Infinity),
    detail: `${benchmarkInputTokens} input / ${benchmarkOutputTokens} output tokens (budget ${
      criteria.benchmark.maxBenchmarkInputTokens ?? '-'
    } / ${criteria.benchmark.maxBenchmarkOutputTokens ?? '-'})`,
  },
  {
    name: 'benchmark thresholds',
    passed: benchmarkRows.length > 0 && benchmarkRows.every((row) => row.passed),
    detail: `${benchmarkRows.filter((row) => !row.passed).length} failing checks`,
  },
];
const performanceCriteria = [
  {
    name: 'performance scenarios',
    passed: (performanceReport?.scenarios?.length ?? 0) >= (criteria.performance.minScenarios ?? 1),
    detail: `${performanceReport?.scenarios?.length ?? 0} scenarios (minimum ${
      criteria.performance.minScenarios ?? 1
    })`,
  },
  {
    name: 'performance thresholds',
    passed: performanceRows.length > 0 && performanceRows.every((row) => row.passed),
    detail: `${performanceRows.filter((row) => !row.passed).length} failing checks`,
  },
];

const auditCriteria = [
  {
    name: 'task audit',
    passed: (audit?.failed ?? 1) === 0 && (audit?.verified ?? 0) > 0,
    detail: `${audit?.verified ?? 0} verified, ${audit?.in_progress ?? 0} in progress, ${
      audit?.failed ?? 0
    } failed`,
  },
];

const browserCriteria = [
  {
    name: 'browser flows',
    passed: (browser?.failures?.length ?? 0) === 0 && (browser?.pages?.length ?? 0) > 0,
    detail: `${browser?.failures?.length ?? 0} failures across ${browser?.pages?.length ?? 0} pages`,
  },
  {
    name: 'browser traffic',
    passed: (browser?.traffic ?? 0) > 0,
    detail: `${browser?.traffic ?? 0} calls available for the traffic checks`,
  },
];

const allCriteria = [
  {
    name: 'required suites',
    passed: missingSuites.length === 0,
    detail:
      missingSuites.length === 0
        ? 'all reached'
        : `missing or not passed: ${missingSuites.join(', ')}`,
  },
  {
    name: 'suite failures',
    passed: failedSuites.length === 0,
    detail: failedSuites.length === 0 ? 'none' : failedSuites.join(', '),
  },
  ...evidenceCriteria,
  ...protocolCriteria,
  ...agentCriteria,
  ...benchmarkCriteria,
  ...performanceCriteria,
  ...auditCriteria,
  ...browserCriteria,
];
const accepted = allCriteria.every((criterion) => criterion.passed);
for (const row of [...benchmarkRows, ...performanceRows]) {
  if (!row.passed) failures.push(`${row.name}: ${row.detail}`);
}

function percentile(values, fraction) {
  if (values.length === 0) return 0;
  const sorted = [...values].sort((left, right) => left - right);
  const index = Math.min(sorted.length - 1, Math.max(0, Math.ceil(sorted.length * fraction) - 1));
  return sorted[index];
}

function callTokens(value) {
  const usage = value?.usage ?? value ?? {};
  return {
    input: usage.input_tokens ?? usage.prompt_tokens ?? usage.promptTokenCount ?? 0,
    output: usage.output_tokens ?? usage.completion_tokens ?? usage.candidatesTokenCount ?? 0,
  };
}

const protocolResults = matrix?.results ?? [];
function protocolStats(entries) {
  const measured = entries.filter((entry) => entry.state !== 'skipped');
  const durations = measured.map((entry) => entry.duration_ms);
  const tokens = entries.reduce(
    (sum, entry) => {
      const value = callTokens(entry);
      return { input: sum.input + value.input, output: sum.output + value.output };
    },
    { input: 0, output: 0 },
  );
  return {
    total: entries.length,
    passed: entries.filter((entry) => entry.state === 'passed').length,
    failed: entries.filter((entry) => entry.state === 'failed').length,
    skipped: entries.filter((entry) => entry.state === 'skipped').length,
    p50_ms: percentile(durations, 0.5),
    p95_ms: percentile(durations, 0.95),
    retried: measured.filter((entry) => entry.attempts > 1).length,
    input_tokens: tokens.input,
    output_tokens: tokens.output,
  };
}
function protocolCell(client, route, stream) {
  return protocolStats(
    protocolResults.filter(
      (entry) => entry.client === client && entry.route === route && entry.stream === stream,
    ),
  );
}
function protocolCaseCell(kind, client) {
  return protocolStats(
    protocolResults.filter((entry) => entry.kind === kind && entry.client === client),
  );
}

const protocolAttempts = {};
for (const entry of protocolResults.filter((item) => item.state !== 'skipped')) {
  const bucket = entry.attempts >= 4 ? '4+' : String(entry.attempts);
  protocolAttempts[bucket] = (protocolAttempts[bucket] ?? 0) + 1;
}

const agentRuns = [
  ...(agents?.route_runs ?? []),
  ...(agents?.tool_runs ?? []),
  ...(agents?.scenario_runs ?? []),
];
const agentTotals = {};
for (const [name, value] of Object.entries(agents?.agents ?? {})) {
  const runs = agentRuns.filter((entry) => entry.agent === name);
  const tokens = runs.reduce(
    (sum, entry) => {
      const audit = callTokens(entry.audit);
      return { input: sum.input + audit.input, output: sum.output + audit.output };
    },
    { input: 0, output: 0 },
  );
  agentTotals[name] = {
    calls: runs.reduce((sum, entry) => sum + (entry.audit?.calls ?? 0), 0),
    input: tokens.input,
    output: tokens.output,
    reasoning: runs.reduce((sum, entry) => sum + (entry.audit?.reasoning_tokens ?? 0), 0),
    runs: runs.length,
  };
}

const benchmarkNativeCalls = benchmarkScenarios().reduce(
  (sum, scenario) => sum + (scenario.requests ?? 0) + (scenario.warmup ?? 0),
  0,
);
const benchmarkCrossCalls = benchmark?.totals?.cross_calls
  ? benchmark.totals.cross_calls
  : (benchmark?.cross ?? []).reduce(
      (sum, entry) => sum + (entry.requests ?? 0) + (entry.warmup ?? 0),
      0,
    );
const benchmarkGatewayCalls =
  benchmark?.totals?.gateway_calls ?? benchmarkNativeCalls + benchmarkCrossCalls;
const benchmarkDirectCalls = benchmark?.totals?.direct_calls ?? benchmarkNativeCalls;
const performanceGatewayCalls = (performanceReport?.scenarios ?? []).reduce(
  (sum, scenario) => sum + (scenario.requests ?? 0),
  0,
);

const totals = {
  suites: suites.length,
  suite_records: suites.reduce((sum, suite) => sum + suite.records, 0),
  protocol_cases: protocolTotal,
  protocol_measured: protocolResults.filter((entry) => entry.state !== 'skipped').length,
  agent_runs: agentRuns.length,
  agent_calls: Object.values(agentTotals).reduce((sum, value) => sum + value.calls, 0),
  benchmark_gateway_calls: benchmarkGatewayCalls,
  benchmark_native_calls: benchmarkNativeCalls,
  benchmark_direct_calls: benchmarkDirectCalls,
  benchmark_cross_calls: benchmarkCrossCalls,
  benchmark_cross_requests: benchmark?.cross_requests ?? 0,
  benchmark_fallbacks: benchmark?.fallbacks ?? 0,
  performance_gateway_calls: performanceGatewayCalls,
  auxiliary_calls: (auxiliary?.auxiliary_calls ?? 0) + (auxiliary?.main_calls ?? 0),
  task_calls: task?.calls ?? 0,
  tasks: audit?.total ?? audit?.verified ?? 0,
  browser_pages: browser?.pages?.length ?? 0,
  wall_clock_ms: suites.reduce((sum, suite) => sum + suite.duration_ms, 0),
  protocol_input_tokens: matrix?.usage?.input_tokens ?? 0,
  protocol_output_tokens: matrix?.usage?.output_tokens ?? 0,
  agent_input_tokens: Object.values(agentTotals).reduce((sum, value) => sum + value.input, 0),
  agent_output_tokens: Object.values(agentTotals).reduce((sum, value) => sum + value.output, 0),
  agent_reasoning_tokens: Object.values(agentTotals).reduce(
    (sum, value) => sum + value.reasoning,
    0,
  ),
  audit_verified: audit?.verified ?? 0,
  audit_in_progress: audit?.in_progress ?? 0,
  audit_failed: audit?.failed ?? 0,
};

function escape(value) {
  return String(value ?? '').replace(/\|/g, '\\|');
}

function table(headers, rows) {
  if (rows.length === 0) return '_none_';
  return [
    `| ${headers.map(escape).join(' | ')} |`,
    `| ${headers.map(() => '---').join(' | ')} |`,
    ...rows.map((row) => `| ${row.map(escape).join(' | ')} |`),
  ].join('\n');
}

function formatMs(value) {
  if (value == null) return '';
  return Number(value).toFixed(1);
}

const environment = {
  commit: git(),
  formats: matrix?.routes ?? [],
  base: matrix?.base ?? '',
  project: matrix?.project ?? '',
  gateway: browser?.base ?? '',
  agent_versions: agents?.versions ?? {},
  agent_packages: agents?.packages ?? {},
  host: benchmark?.host ?? {},
  benchmark_profile: benchmarkHeader(benchmark),
  routes: agents?.routes ?? {},
  long_sessions: agents?.long_sessions ?? {},
};

const protocolMatrix = {};
for (const client of matrix?.clients ?? []) {
  protocolMatrix[client] = {};
  for (const route of matrix?.routes ?? []) {
    protocolMatrix[client][route] = {
      json: protocolCell(client, route, false),
      stream: protocolCell(client, route, true),
    };
  }
}
const protocolCases = {};
for (const kind of Object.keys(matrix?.by_kind ?? {})) {
  protocolCases[kind] = Object.fromEntries(
    (matrix?.clients ?? []).map((client) => [client, protocolCaseCell(kind, client)]),
  );
}

const report = {
  generated_at: new Date().toISOString(),
  accepted,
  totals,
  environment,
  criteria: allCriteria,
  suites,
  evidence: {
    aggregates: Object.fromEntries(
      Object.entries(aggregateFiles).map(([name, file]) => [
        file,
        aggregates[name] ? 'present' : 'missing',
      ]),
    ),
    missing: [...new Set(missingAggregates)],
  },
  failures,
  protocol: matrix
    ? {
        passed: matrix.passed,
        failed: matrix.failed,
        skipped: matrix.skipped,
        required_skipped: matrix.required_skipped,
        optional_skipped: matrix.optional_skipped,
        total: protocolTotal,
        skip_ratio: protocolSkipRatio,
        duration_p50_ms: matrix.duration_p50_ms,
        duration_p95_ms: matrix.duration_p95_ms,
        usage: matrix.usage,
        by_client: matrix.by_client,
        by_route: matrix.by_route,
        by_kind: matrix.by_kind,
        by_family: matrix.by_family,
        by_stream: matrix.by_stream,
        client_formats: matrix.clients ?? [],
        route_names: matrix.route_names ?? {},
        cells: protocolMatrix,
        cases: protocolCases,
        attempts: protocolAttempts,
        p50_ms: matrix.duration_p50_ms,
      }
    : null,
  agents: agents ?? null,
  agent_features: agents?.feature_matrix ?? null,
  long_sessions: agents?.long_sessions ?? null,
  performance: performanceReport
    ? {
        passed: performanceReport.passed ?? 0,
        failed: performanceReport.failed ?? 0,
        scenarios: performanceReport.scenarios ?? [],
        resources: performanceReport.resources ?? {},
        rows: performanceRows,
      }
    : null,
  benchmark: benchmark
    ? {
        scenarios: benchmarkScenarios(),
        cross: benchmark.cross ?? [],
        resources: benchmark.resources ?? {},
        rows: benchmarkRows,
        totals: benchmark.totals ?? {},
      }
    : null,
  audit: audit
    ? {
        total: audit.total ?? 0,
        verified: audit.verified ?? 0,
        in_progress: audit.in_progress ?? 0,
        failed: audit.failed ?? 0,
      }
    : null,
  browser: browser
    ? {
        failures: browser.failures?.length ?? 0,
        pages: browser.pages?.length ?? 0,
        traffic: browser.traffic ?? 0,
        skips: browser.trafficSkips ?? [],
        duration_ms: browser.duration_ms ?? 0,
      }
    : null,
  skips: [
    ...checks
      .filter((check) => check.status === 'skipped')
      .map((check) => `${check.suite}: ${check.name}${check.detail ? `: ${check.detail}` : ''}`),
    ...(matrix?.skips ?? []).map((entry) => `protocol: ${entry.label}: ${entry.detail}`),
    ...(agents?.tool_runs ?? [])
      .filter((entry) => entry.status === 'skipped')
      .map((entry) => `agents: ${entry.agent}/${entry.tool}: ${entry.detail}`),
    ...(agents?.route_runs ?? [])
      .filter((entry) => entry.status === 'skipped')
      .map((entry) => `agents: ${entry.agent}/${entry.format}: ${entry.detail}`),
    ...(browser?.trafficSkips ?? []).map((entry) => `browser: ${entry}`),
  ],
  checks: [...benchmarkRows, ...performanceRows],
};

const markdown = [];
markdown.push('# SafeAgent acceptance report', '');
markdown.push(`- generated: ${report.generated_at}`);
markdown.push(
  `- commit: ${environment.commit.commit}${environment.commit.dirty ? ' (dirty)' : ''}`,
);
markdown.push(`- result: **${accepted ? 'ACCEPTED' : 'NOT ACCEPTED'}**`);
markdown.push(`- formats: ${environment.formats.join(', ') || 'none'}`);
for (const [format, channel] of Object.entries(agents?.channels ?? {})) {
  markdown.push(`- ${format} upstream: ${channel.provider_id} / ${channel.model}`);
}
markdown.push('');
const wallClock = (() => {
  const seconds = Math.round(totals.wall_clock_ms / 1000);
  return `${Math.floor(seconds / 60)}m ${String(seconds % 60).padStart(2, '0')}s`;
})();
markdown.push('## Run at a glance', '');
markdown.push(
  table(
    ['dimension', 'value'],
    [
      [
        'suites',
        `${totals.suites} required, ${suites.filter((suite) => suite.status === 'passed').length} passed`,
      ],
      ['recorded suite checks', totals.suite_records],
      ['protocol checks', `${totals.protocol_cases} (${totals.protocol_measured} evaluated)`],
      [
        'agent runs',
        `${totals.agent_runs} across ${Object.keys(agents?.agents ?? {}).length} CLIs`,
      ],
      ['gateway calls in reported CLI runs', totals.agent_calls],
      [
        'benchmark samples including warm-ups, excluding discarded attempts',
        `${totals.benchmark_direct_calls} direct, ${totals.benchmark_gateway_calls} through the gateway (${totals.benchmark_native_calls} native and ${totals.benchmark_cross_calls} in the client matrix)`,
      ],
      ['performance requests', `${totals.performance_gateway_calls} through the gateway`],
      [
        'tokens observed',
        `protocol ${totals.protocol_input_tokens}/${totals.protocol_output_tokens}, agents ${totals.agent_input_tokens}/${totals.agent_output_tokens}`,
      ],
      [
        'tasks audited',
        `${totals.audit_verified} verified, ${totals.audit_in_progress} in progress, ${totals.audit_failed} failed`,
      ],
      ['browser pages', totals.browser_pages],
      ['wall clock', wallClock],
    ],
  ),
);
markdown.push('');
markdown.push('## Acceptance criteria', '');
markdown.push(
  table(
    ['criterion', 'result', 'detail'],
    allCriteria.map((criterion) => [
      criterion.name,
      criterion.passed ? 'PASS' : 'FAIL',
      criterion.detail,
    ]),
  ),
);
markdown.push('', '## Suites', '');
markdown.push(
  table(
    ['suite', 'requirement', 'status', 'records', 'passed', 'failed', 'skipped', 'duration'],
    suites.map((suite) => [
      suite.name,
      suite.requirement,
      suite.status + (suite.reason ? ` (${suite.reason})` : ''),
      suite.records,
      suite.passed,
      suite.failed,
      suite.skipped,
      `${(suite.duration_ms / 1000).toFixed(1)} s`,
    ]),
  ),
);
if (matrix) {
  const routeLabel = (route) => matrix.route_names?.[route] ?? route;
  const cell = (stats) =>
    stats.total === 0
      ? '-'
      : `${stats.passed}/${stats.total} · p95 ${formatMs(stats.p95_ms)} ms${
          stats.skipped ? ` · ${stats.skipped} skip` : ''
        }`;
  markdown.push('', '## Protocol matrix', '');
  markdown.push(
    `${matrix.passed} passed, ${matrix.failed} failed, ${matrix.skipped} skipped of ${protocolTotal} cases (${(
      protocolSkipRatio * 100
    ).toFixed(1)}% skipped); p50 ${formatMs(matrix.duration_p50_ms)} ms, p95 ${formatMs(
      matrix.duration_p95_ms,
    )} ms; tokens ${matrix.usage?.input_tokens ?? 0}/${matrix.usage?.output_tokens ?? 0}`,
  );
  markdown.push('');
  for (const stream of [false, true]) {
    markdown.push(`### Client × upstream channel (${stream ? 'streaming' : 'non-streaming'})`, '');
    markdown.push(
      table(
        ['client format', ...matrix.routes.map(routeLabel), 'total'],
        (matrix.clients ?? []).map((client) => {
          const cells = matrix.routes.map((route) => protocolCell(client, route, stream));
          const passed = cells.reduce((sum, entry) => sum + entry.passed, 0);
          const total = cells.reduce((sum, entry) => sum + entry.total, 0);
          return [client, ...cells.map(cell), `${passed}/${total}`];
        }),
      ),
    );
    markdown.push('');
  }
  markdown.push('### Case coverage', '');
  markdown.push(
    table(
      ['case', ...(matrix.clients ?? []), 'total'],
      Object.keys(matrix.by_kind ?? {}).map((kind) => {
        const cells = (matrix.clients ?? []).map((client) => protocolCaseCell(kind, client));
        const passed = cells.reduce((sum, entry) => sum + entry.passed, 0);
        const total = cells.reduce((sum, entry) => sum + entry.total, 0);
        const skipped = cells.reduce((sum, entry) => sum + entry.skipped, 0);
        return [
          kind,
          ...cells.map((entry) =>
            entry.total === 0
              ? '-'
              : `${entry.passed}/${entry.total}${entry.skipped ? ` (${entry.skipped} skip)` : ''}`,
          ),
          `${passed}/${total}${skipped ? ` (${skipped} skip)` : ''}`,
        ];
      }),
    ),
  );
  markdown.push('');
  markdown.push('### Per-channel latency and tokens', '');
  markdown.push(
    table(
      ['channel', 'cases', 'passed', 'skipped', 'p50', 'p95', 'retried', 'tokens in/out'],
      matrix.routes.map((route) => {
        const stats = protocolStats(protocolResults.filter((entry) => entry.route === route));
        return [
          routeLabel(route),
          stats.total,
          stats.passed,
          stats.skipped,
          `${formatMs(stats.p50_ms)} ms`,
          `${formatMs(stats.p95_ms)} ms`,
          stats.retried,
          `${stats.input_tokens}/${stats.output_tokens}`,
        ];
      }),
    ),
  );
  markdown.push('');
  if (matrix.by_family) {
    markdown.push(
      `families: ${Object.entries(matrix.by_family)
        .map(([family, stats]) => `${family} ${stats.passed}/${stats.total}`)
        .join(', ')}`,
    );
    markdown.push('');
  }
  markdown.push(
    `attempts: ${Object.entries(protocolAttempts)
      .map(([attempt, count]) => `${attempt} ${count}`)
      .join(', ')}; the first attempt passed ${
      protocolResults.filter((entry) => entry.state === 'passed' && entry.attempts === 1).length
    } of ${protocolResults.filter((entry) => entry.state === 'passed').length} passed cases`,
  );
}
if (agents) {
  markdown.push('', '## Agent CLIs', '');
  markdown.push(`approval mode: ${agents.approval_mode ?? 'manual'}`, '');
  markdown.push(
    table(
      [
        'agent',
        'version',
        'route',
        'route checks',
        'required tools',
        'optional tools',
        'scenarios',
        'calls',
        'tokens in/out',
        'reasoning tokens',
      ],
      Object.entries(agents.agents ?? {}).map(([name, value]) => [
        name,
        value.version ?? '',
        value.route ?? '',
        `${value.route_passed ?? 0}/${value.route_total ?? 0}`,
        `${value.required_tool_passed ?? 0}/${value.required_tool_total ?? 0}`,
        `${value.optional_tool_passed ?? 0}/${value.optional_tool_total ?? 0}`,
        `${value.scenario_passed ?? 0}/${value.scenario_total ?? 0}`,
        agentTotals[name].calls,
        `${agentTotals[name].input}/${agentTotals[name].output}`,
        agentTotals[name].reasoning,
      ]),
    ),
  );
  const capabilities = featureCapabilities(agents);
  if (capabilities.length > 0) {
    markdown.push('', '### CLI capability matrix', '');
    markdown.push(
      table(
        ['CLI', ...capabilities],
        Object.keys(agents.agents ?? {}).map((name) => [
          name,
          ...capabilities.map((capability) => {
            const entry = agents.feature_matrix?.[name]?.[capability];
            if (!entry) return '-';
            return entry.status === 'passed'
              ? 'pass'
              : entry.status === 'unavailable'
                ? 'unavailable'
                : `${entry.status}${entry.reason ? ` (${entry.reason})` : ''}`;
          }),
        ]),
      ),
    );
  }
  if (Object.keys(agents.long_sessions ?? {}).length > 0) {
    markdown.push('', '### Long sessions', '');
    markdown.push(
      table(
        [
          'CLI',
          'status',
          'turns',
          'generations',
          'tasks',
          'linked to an earlier call in this run',
          'unresolved',
          'matched client results / proposals',
          'peak input',
          'final input',
          'cumulative input',
          'compaction',
          'fork',
        ],
        Object.entries(agents.long_sessions ?? {}).map(([name, run]) => [
          name,
          run?.status ?? 'missing',
          run?.turns ?? 0,
          run?.generations ?? 0,
          run?.tasks ?? 0,
          run?.linked ?? 0,
          run?.unresolved ?? 0,
          `${run?.matched ?? 0}/${run?.proposals ?? 0}`,
          run?.peak_input_tokens ?? 0,
          run?.final_input_tokens ?? 0,
          run?.cumulative_input_tokens ?? 0,
          run?.compaction?.observed
            ? `yes (${run.compaction.events || run.compaction.drops?.length || 0})`
            : 'no',
          run?.fork?.status === 0 ? 'pass' : (run?.fork_skip_reason ?? 'no'),
        ]),
      ),
    );
  }
  const agentFormats = [
    ...new Set(
      (agents.route_runs ?? [])
        .filter((entry) => !entry.deep && !entry.alias)
        .map((entry) => entry.format),
    ),
  ];
  markdown.push('');
  markdown.push('### Native route matrix', '');
  markdown.push(
    table(
      ['agent', ...agentFormats],
      Object.keys(agents.agents ?? {}).map((name) => [
        name,
        ...agentFormats.map((format) => {
          const entry = (agents.route_runs ?? []).find(
            (run) => run.agent === name && run.format === format && !run.deep && !run.alias,
          );
          if (!entry) return '-';
          return `${entry.status} · ${formatMs(entry.duration_ms)} ms · ${entry.audit?.calls ?? 0} calls`;
        }),
      ]),
    ),
  );
  markdown.push('');
  markdown.push(
    table(
      ['agent', 'format', 'kind', 'status', 'duration', 'calls', 'tokens in/out', 'detail'],
      (agents.route_runs ?? []).map((entry) => [
        entry.agent,
        entry.format,
        entry.alias ? 'alias' : entry.deep ? 'deep' : 'route',
        entry.status,
        `${formatMs(entry.duration_ms)} ms`,
        entry.audit?.calls ?? 0,
        `${entry.audit?.input_tokens ?? 0}/${entry.audit?.output_tokens ?? 0}`,
        entry.detail ?? '',
      ]),
    ),
  );
  markdown.push('');
  markdown.push(
    table(
      [
        'agent',
        'scenario',
        'status',
        'duration',
        'calls',
        'tokens in/out',
        'turn tokens',
        'tools',
        'detail',
      ],
      (agents.scenario_runs ?? []).map((entry) => [
        entry.agent,
        entry.scenario,
        entry.status,
        `${formatMs(entry.duration_ms)} ms`,
        entry.audit?.calls ?? 0,
        `${entry.audit?.input_tokens ?? 0}/${entry.audit?.output_tokens ?? 0}`,
        entry.first_input_tokens != null
          ? `${entry.first_input_tokens}->${entry.second_input_tokens ?? 0}`
          : '',
        (entry.tools ?? []).join(', '),
        entry.detail ?? '',
      ]),
    ),
  );
  markdown.push('');
  markdown.push(
    table(
      ['agent', 'tool', 'status', 'duration', 'calls', 'tokens in/out', 'tools', 'detail'],
      (agents.tool_runs ?? []).map((entry) => [
        entry.agent,
        entry.tool,
        entry.status,
        `${formatMs(entry.duration_ms)} ms`,
        entry.audit?.calls ?? 0,
        `${entry.audit?.input_tokens ?? 0}/${entry.audit?.output_tokens ?? 0}`,
        (entry.tools ?? []).join(', '),
        entry.detail ?? '',
      ]),
    ),
  );
  const excluded = Object.entries(agents.excluded ?? {}).flatMap(([agent, tools]) =>
    tools.map((entry) => [agent, entry.tool, entry.reason]),
  );
  if (excluded.length > 0) {
    markdown.push('', '### Not in the headless matrix', '');
    markdown.push(table(['agent', 'tool', 'reason'], excluded));
  }
}
if (performanceReport) {
  markdown.push('', '## Local performance', '');
  markdown.push(
    `Deterministic fault upstream, ${performanceReport.requests ?? 0} requests per side in interleaved blocks of ${
      performanceReport.pair_block ?? 0
    }.`,
  );
  markdown.push('');
  markdown.push(
    table(
      [
        'scenario',
        'concurrency',
        'p95',
        'p95 90% CI',
        'p99',
        'direct p95',
        'p95 overhead',
        'req/s',
        'direct req/s',
        'audit',
      ],
      (performanceReport.scenarios ?? []).map((scenario) => [
        scenario.label,
        scenario.concurrency,
        formatMs(scenario.gateway?.latency?.p95_ms),
        `${formatMs(scenario.gateway?.p95_ci?.low)}..${formatMs(scenario.gateway?.p95_ci?.high)}`,
        formatMs(scenario.gateway?.p99_ms),
        scenario.direct ? formatMs(scenario.direct?.latency?.p95_ms) : '-',
        scenario.overhead ? formatMs(scenario.overhead?.p95_ms) : '-',
        (scenario.gateway?.throughput_rps ?? 0).toFixed(2),
        scenario.direct ? (scenario.direct?.throughput_rps ?? 0).toFixed(2) : '-',
        `${((scenario.audit?.coverage ?? 0) * 100) | 0}%`,
      ]),
    ),
  );
  const resources = performanceReport.resources ?? {};
  markdown.push('');
  markdown.push(
    `resources: peak RSS ${(resources.peak_rss_mb ?? 0).toFixed(0)} MB, growth ${(
      resources.memory_growth_mb ?? 0
    ).toFixed(0)} MB, CPU ${(resources.cpu_ms ?? 0).toFixed(0)} ms (${(
      resources.cpu_ms_per_call ?? 0
    ).toFixed(2)} ms/call), peak in-flight ${resources.peak_in_flight ?? 0}, goroutines ${
      resources.initial_goroutines ?? 0
    } -> ${resources.final_goroutines ?? 0}`,
  );
}
if (benchmark) {
  markdown.push('', '## Benchmark', '');
  markdown.push(benchmarkHeader(benchmark));
  markdown.push('');
  markdown.push(
    table(
      [
        'format',
        'scenario',
        'workload',
        'concurrency',
        'requests',
        'failed',
        'p50',
        'p95',
        'p95 90% CI',
        'p99',
        'TTFT p95',
        'req/s',
        'direct p95',
        'p95 delta',
        'paired delta 90% CI',
        'audit',
      ],
      benchmarkScenarios().map((scenario) => [
        scenario.format ?? '-',
        scenario.label,
        scenario.workload ?? 'text',
        `${scenario.effective_concurrency ?? scenario.concurrency ?? benchmark.concurrency}${
          scenario.fallback_reason ? ` (${scenario.fallback_reason})` : ''
        }`,
        scenario.requests ?? benchmark.requests,
        scenario.gateway?.failed ?? '',
        formatMs(scenario.gateway?.latency?.p50_ms),
        formatMs(scenario.gateway?.latency?.p95_ms),
        `${formatMs(scenario.gateway?.latency_ci?.p95?.low)}..${formatMs(
          scenario.gateway?.latency_ci?.p95?.high,
        )}`,
        formatMs(scenario.gateway?.latency?.p99_ms),
        formatMs(scenario.gateway?.first_token?.p95_ms),
        (scenario.gateway?.throughput_rps ?? 0).toFixed(2),
        formatMs(scenario.baseline?.latency?.p95_ms),
        formatMs(scenario.overhead?.p95_ms),
        scenario.paired
          ? `${formatMs(scenario.paired.mean_delta_ms)} (${formatMs(
              scenario.paired.mean_delta_ci90?.low,
            )}..${formatMs(scenario.paired.mean_delta_ci90?.high)})`
          : '-',
        `${((scenario.audit?.coverage ?? 0) * 100) | 0}%`,
      ]),
    ),
  );
  const resources = benchmark.resources ?? {};
  const cross = benchmark.cross ?? [];
  const crossClients = [...new Set(cross.map((entry) => entry.client))];
  const crossFormats = [...new Set(cross.map((entry) => entry.format))];
  if (cross.length > 0) {
    markdown.push('', '### Cross-format requests', '');
    for (const stream of [false, true]) {
      markdown.push(`#### ${stream ? 'Streaming' : 'Non-streaming'}`, '');
      markdown.push(
        table(
          ['client format', ...crossFormats],
          crossClients.map((client) => [
            client,
            ...crossFormats.map((format) => {
              const entry = cross.find(
                (item) =>
                  item.client === client && item.format === format && item.stream === stream,
              );
              if (!entry) return '-';
              return `${entry.succeeded}/${entry.requests} · p95 ${formatMs(
                entry.latency?.p95_ms,
              )} ms`;
            }),
          ]),
        ),
      );
      markdown.push('');
    }
  }
  markdown.push('');
  markdown.push(
    `resources: peak RSS ${(resources.peak_rss_mb ?? 0).toFixed(0)} MB, growth ${(
      resources.memory_growth_mb ?? 0
    ).toFixed(0)} MB, CPU ${(resources.cpu_ms ?? 0).toFixed(0)} ms, peak in-flight ${
      resources.peak_in_flight ?? 0
    }, goroutines ${resources.initial_goroutines ?? 0} -> ${resources.final_goroutines ?? 0}`,
  );
}
if (audit) {
  markdown.push('', '## Audit', '');
  markdown.push(
    `${audit.verified} verified, ${audit.in_progress} in progress, ${audit.failed} failed of ${
      audit.total ?? audit.verified + audit.in_progress + audit.failed
    } tasks.`,
  );
}
if (browser) {
  markdown.push('', '## Browser', '');
  markdown.push(
    `${browser.pages?.length ?? 0} pages, ${browser.traffic ?? 0} calls, ${
      browser.failures?.length ?? 0
    } failures.`,
  );
}
markdown.push('', '## Provenance', '');
markdown.push(
  table(
    ['item', 'value'],
    [
      ['commit', `${environment.commit.commit}${environment.commit.dirty ? ' (dirty)' : ''}`],
      [
        'host',
        environment.host?.os
          ? `${environment.host.os}/${environment.host.arch}, ${environment.host.num_cpu} vCPU, Go ${environment.host.go_version}`
          : 'unknown',
      ],
      [
        'routes',
        Object.entries(environment.routes)
          .map(([agent, route]) => `${agent} ${route}`)
          .join(', ') || 'none',
      ],
      [
        'CLI versions',
        Object.entries(environment.agent_versions)
          .map(([agent, version]) => `${agent} ${version}`)
          .join(', ') || 'none',
      ],
      [
        'CLI packages',
        Object.entries(environment.agent_packages)
          .map(([name, version]) => `${name}@${version}`)
          .join(', ') || 'none',
      ],
      ['benchmark profile', environment.benchmark_profile || 'none'],
    ],
  ),
);
if (report.skips.length > 0) {
  markdown.push('', '## Skips', '');
  for (const skip of report.skips) markdown.push(`- ${skip}`);
}
if (failures.length > 0) {
  markdown.push('', '## Failures', '');
  for (const failure of failures) markdown.push(`- ${failure}`);
}
markdown.push('');

fs.mkdirSync(evidence, { recursive: true });
fs.writeFileSync(path.join(evidence, 'report.json'), `${JSON.stringify(report, null, 2)}\n`);
fs.writeFileSync(path.join(evidence, 'report.md'), `${markdown.join('\n')}\n`);

console.log(`report: ${path.join(evidence, 'report.md')}`);
console.log(`accepted: ${accepted ? 'yes' : 'no'}`);
for (const criterion of allCriteria.filter((entry) => !entry.passed)) {
  console.log(`FAIL ${criterion.name}: ${criterion.detail}`);
}
if (!accepted) process.exit(1);
