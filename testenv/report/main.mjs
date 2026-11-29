// Aggregates the acceptance suites into one machine-readable and one human-readable report.
import { execSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import process from 'node:process';

const root = path.join(path.dirname(new URL(import.meta.url).pathname), '..', '..');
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
const trajectory = readJSON(path.join(evidence, 'trajectory.json'));
const agents = readJSON(path.join(evidence, 'agents.json'));
const benchmark = readJSON(path.join(evidence, 'benchmark.json'));
const browser = readJSON(path.join(evidence, 'browser.json'));
const audit = readJSON(path.join(evidence, 'audit.json'));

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

const suiteNames = Object.keys(criteria.suites);
const suites = [];
for (const name of suiteNames) {
  const entry = suiteEntries.get(name) ?? {};
  const own = checks.filter((check) => check.suite === name);
  const report = {
    protocol: matrix,
    auxiliary,
    trajectory,
    agents,
    benchmark,
    browser,
    audit,
  }[name];
  const passed = own.filter((check) => check.status === 'passed').length;
  const failed = own.filter((check) => check.status === 'failed').length;
  const skipped = own.filter((check) => check.status === 'skipped').length;
  let status = entry.status ?? '';
  if (!status) {
    if (failed > 0 || (report?.failed ?? 0) > 0 || (report?.failures?.length ?? 0) > 0) {
      status = 'failed';
    } else if (own.length > 0 || report) {
      status = 'passed';
    } else {
      status = 'missing';
    }
  }
  suites.push({
    name,
    requirement: criteria.suites[name],
    status,
    duration_ms: entry.duration_ms ?? report?.duration_ms ?? 0,
    passed: passed || report?.passed || 0,
    failed: failed || report?.failed || report?.failures?.length || 0,
    skipped: skipped || report?.skipped || 0,
    detail: entry.detail ?? '',
  });
}

function suiteStatus(name) {
  return suites.find((suite) => suite.name === name)?.status ?? 'missing';
}

const failures = [
  ...checks
    .filter((check) => check.status === 'failed')
    .map((check) => `${check.suite}: ${check.name}${check.detail ? `: ${check.detail}` : ''}`),
  ...(matrix?.failures ?? []).map((entry) => `protocol: ${entry.label}: ${entry.detail}`),
  ...(auxiliary?.failures ?? []).map((entry) => `auxiliary: ${entry}`),
  ...(trajectory?.failures ?? []).map((entry) => `trajectory: ${entry}`),
  ...(browser?.failures ?? []).map((entry) => `browser: ${entry}`),
  ...(audit?.failures ?? []).map((entry) => `audit: ${entry}`),
];
for (const suite of suites) {
  if (suite.status === 'failed' && suite.failed === 0 && suite.detail) {
    failures.push(`${suite.name}: ${suite.detail}`);
  }
}

const requiredSuites = Object.entries(criteria.suites)
  .filter(([, requirement]) => requirement === 'required')
  .map(([name]) => name);
const missingSuites = requiredSuites.filter((name) => suiteStatus(name) !== 'passed');
const failedSuites = suites.filter((suite) => suite.status === 'failed').map((suite) => suite.name);

const agentSummary = agents?.summary ?? {};
const agentCriteria = [
  {
    name: 'agent route matrix',
    passed:
      !criteria.agents.requireConfiguredRoutes ||
      ((agentSummary.route_failed ?? 0) === 0 &&
        (agentSummary.route_required_skipped ?? 0) === 0 &&
        (agentSummary.route_passed ?? 0) > 0),
    detail: `${agentSummary.route_passed ?? 0} passed, ${agentSummary.route_failed ?? 0} failed, ${
      agentSummary.route_required_skipped ?? 0
    } required skipped`,
  },
  {
    name: 'agent required tools',
    passed:
      !criteria.agents.requireRequiredTools ||
      ((agentSummary.required_tool_failed ?? 0) === 0 &&
        (agentSummary.required_tool_skipped ?? 0) === 0),
    detail: `${agentSummary.required_tool_passed ?? 0} passed, ${
      agentSummary.required_tool_failed ?? 0
    } failed, ${agentSummary.required_tool_skipped ?? 0} skipped`,
  },
  {
    name: 'agent optional tools',
    passed: (agentSummary.optional_tool_skipped ?? 0) <= criteria.agents.maxOptionalSkips,
    detail: `${agentSummary.optional_tool_skipped ?? 0} skipped (limit ${
      criteria.agents.maxOptionalSkips
    })`,
  },
];

const protocolCriteria = [
  {
    name: 'protocol required cases',
    passed: (matrix?.required_skipped ?? 0) <= criteria.protocol.maxRequiredSkips,
    detail: `${matrix?.required_skipped ?? 0} skipped (limit ${criteria.protocol.maxRequiredSkips})`,
  },
  {
    name: 'protocol failures',
    passed: (matrix?.failed ?? 0) === 0,
    detail: `${matrix?.failed ?? 0} failed`,
  },
];

function benchmarkScenarios() {
  return benchmark?.scenarios ?? [];
}

function benchmarkChecks() {
  const rows = [];
  for (const scenario of benchmarkScenarios()) {
    const limit = criteria.benchmark;
    const errorRate = scenario.gateway?.error_rate ?? 1;
    const p95 = scenario.gateway?.latency?.p95_ms ?? 0;
    const baselineP95 = scenario.baseline?.latency?.p95_ms ?? 0;
    const throughput = scenario.gateway?.throughput_rps ?? 0;
    const baselineThroughput = scenario.baseline?.throughput_rps ?? 0;
    const allowedP95 = baselineP95 * limit.maxP95OverheadRatio + limit.maxP95OverheadMS;
    rows.push({
      name: `${scenario.label} errors`,
      passed: errorRate <= limit.maxErrorRate,
      detail: `${(errorRate * 100).toFixed(2)}% (limit ${(limit.maxErrorRate * 100).toFixed(2)}%)`,
    });
    rows.push({
      name: `${scenario.label} p95`,
      passed: p95 <= allowedP95,
      detail: `${p95.toFixed(1)} ms (limit ${allowedP95.toFixed(1)} ms)`,
    });
    rows.push({
      name: `${scenario.label} throughput`,
      passed:
        baselineThroughput <= 0 || throughput >= baselineThroughput * limit.minThroughputRatio,
      detail: `${throughput.toFixed(2)} req/s (minimum ${(
        baselineThroughput * limit.minThroughputRatio
      ).toFixed(2)})`,
    });
    rows.push({
      name: `${scenario.label} audit coverage`,
      passed: (scenario.audit?.coverage ?? 0) >= limit.minAuditCoverage,
      detail: `${((scenario.audit?.coverage ?? 0) * 100).toFixed(1)}%`,
    });
    rows.push({
      name: `${scenario.label} token accounting`,
      passed:
        scenario.audit?.token_delta_ratio == null ||
        scenario.audit.token_delta_ratio <= limit.maxTokenDeltaRatio,
      detail:
        scenario.audit?.token_delta_ratio == null
          ? 'not comparable'
          : `${(scenario.audit.token_delta_ratio * 100).toFixed(2)}% delta`,
    });
  }
  return rows;
}

const benchmarkRows = benchmarkChecks();
const benchmarkCriteria = [
  {
    name: 'benchmark scenarios',
    passed: benchmarkScenarios().length > 0,
    detail: `${benchmarkScenarios().length} scenarios`,
  },
  {
    name: 'benchmark thresholds',
    passed: benchmarkRows.every((row) => row.passed),
    detail: `${benchmarkRows.filter((row) => !row.passed).length} failing checks`,
  },
];

const auditCriteria = [
  {
    name: 'trajectory audit',
    passed: (audit?.failed ?? 1) === 0 && (audit?.verified ?? 0) > 0,
    detail: `${audit?.verified ?? 0} verified, ${audit?.in_progress ?? 0} in progress, ${
      audit?.failed ?? 0
    } failed`,
  },
];

const browserCriteria = [
  {
    name: 'browser flows',
    passed: (browser?.failures?.length ?? 0) === 0,
    detail: `${browser?.failures?.length ?? 0} failures across ${browser?.pages?.length ?? 0} pages`,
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
  ...protocolCriteria,
  ...agentCriteria,
  ...benchmarkCriteria,
  ...auditCriteria,
  ...browserCriteria,
];
const accepted = allCriteria.every((criterion) => criterion.passed);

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
  host: benchmark?.host ?? {},
};

const report = {
  generated_at: new Date().toISOString(),
  accepted,
  environment,
  criteria: allCriteria,
  suites,
  failures,
  protocol: matrix
    ? {
        passed: matrix.passed,
        failed: matrix.failed,
        skipped: matrix.skipped,
        required_skipped: matrix.required_skipped,
        optional_skipped: matrix.optional_skipped,
        duration_p50_ms: matrix.duration_p50_ms,
        duration_p95_ms: matrix.duration_p95_ms,
        usage: matrix.usage,
        by_client: matrix.by_client,
        by_route: matrix.by_route,
        by_kind: matrix.by_kind,
        by_stream: matrix.by_stream,
      }
    : null,
  agents: agents ?? null,
  benchmark: benchmark
    ? {
        scenarios: benchmarkScenarios(),
        rows: benchmarkRows,
        totals: benchmark.totals ?? {},
      }
    : null,
  audit: audit ?? null,
  browser: browser
    ? {
        failures: browser.failures?.length ?? 0,
        pages: browser.pages?.length ?? 0,
        traffic: browser.traffic ?? 0,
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
  ],
  checks: benchmarkRows,
};

const markdown = [];
markdown.push('# SafeAgent acceptance report', '');
markdown.push(`- generated: ${report.generated_at}`);
markdown.push(
  `- commit: ${environment.commit.commit}${environment.commit.dirty ? ' (dirty)' : ''}`,
);
markdown.push(`- result: **${accepted ? 'ACCEPTED' : 'NOT ACCEPTED'}**`);
markdown.push(`- formats: ${environment.formats.join(', ') || 'none'}`);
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
    ['suite', 'requirement', 'status', 'passed', 'failed', 'skipped', 'duration'],
    suites.map((suite) => [
      suite.name,
      suite.requirement,
      suite.status,
      suite.passed,
      suite.failed,
      suite.skipped,
      `${(suite.duration_ms / 1000).toFixed(1)} s`,
    ]),
  ),
);
if (matrix) {
  markdown.push('', '## Protocol matrix', '');
  markdown.push(
    `${matrix.passed} passed, ${matrix.failed} failed, ${matrix.skipped} skipped; p50 ${formatMs(
      matrix.duration_p50_ms,
    )} ms, p95 ${formatMs(matrix.duration_p95_ms)} ms; tokens ${matrix.usage?.input_tokens ?? 0}/${
      matrix.usage?.output_tokens ?? 0
    }`,
  );
  markdown.push('');
  markdown.push(
    table(
      ['dimension', 'value', 'passed', 'failed', 'skipped'],
      [
        ...Object.entries(matrix.by_client ?? {}).map(([value, group]) => [
          'client',
          value,
          group.passed,
          group.failed,
          group.skipped,
        ]),
        ...Object.entries(matrix.by_route ?? {}).map(([value, group]) => [
          'route',
          value,
          group.passed,
          group.failed,
          group.skipped,
        ]),
        ...Object.entries(matrix.by_kind ?? {}).map(([value, group]) => [
          'case',
          value,
          group.passed,
          group.failed,
          group.skipped,
        ]),
      ],
    ),
  );
}
if (agents) {
  markdown.push('', '## Agent CLIs', '');
  markdown.push(`approval mode: ${agents.approval_mode ?? 'manual'}`, '');
  markdown.push(
    table(
      ['agent', 'version', 'route', 'route checks', 'required tools', 'optional tools'],
      Object.entries(agents.agents ?? {}).map(([name, value]) => [
        name,
        value.version ?? '',
        value.route ?? '',
        `${value.route_passed ?? 0}/${value.route_total ?? 0}`,
        `${value.required_tool_passed ?? 0}/${value.required_tool_total ?? 0}`,
        `${value.optional_tool_passed ?? 0}/${value.optional_tool_total ?? 0}`,
      ]),
    ),
  );
  markdown.push('');
  markdown.push(
    table(
      ['agent', 'tool', 'status', 'duration', 'tools', 'detail'],
      (agents.tool_runs ?? []).map((entry) => [
        entry.agent,
        entry.tool,
        entry.status,
        `${formatMs(entry.duration_ms)} ms`,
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
if (benchmark) {
  markdown.push('', '## Benchmark', '');
  markdown.push(
    table(
      [
        'scenario',
        'requests',
        'failed',
        'p50',
        'p95',
        'TTFT p95',
        'req/s',
        'tokens/s',
        'baseline p95',
        'overhead',
        'audit',
      ],
      benchmarkScenarios().map((scenario) => [
        scenario.label,
        scenario.requests ?? benchmark.requests,
        scenario.gateway?.failed ?? '',
        formatMs(scenario.gateway?.latency?.p50_ms),
        formatMs(scenario.gateway?.latency?.p95_ms),
        formatMs(scenario.gateway?.first_token?.p95_ms),
        (scenario.gateway?.throughput_rps ?? 0).toFixed(2),
        (scenario.gateway?.tokens_per_second ?? 0).toFixed(2),
        formatMs(scenario.baseline?.latency?.p95_ms),
        formatMs(scenario.overhead?.p95_ms),
        `${((scenario.audit?.coverage ?? 0) * 100) | 0}%`,
      ]),
    ),
  );
}
if (audit) {
  markdown.push('', '## Audit', '');
  markdown.push(
    `${audit.verified} verified, ${audit.in_progress} in progress, ${audit.failed} failed of ${
      audit.total ?? audit.verified + audit.in_progress + audit.failed
    } trajectories.`,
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
