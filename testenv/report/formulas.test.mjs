import assert from 'node:assert/strict';
import test from 'node:test';
import {
  agentScenarioNames,
  benchmarkGaps,
  benchmarkHeader,
  expectedRouteRuns,
  featureCapabilities,
  longSessionCoverage,
  missingAgentRoutes,
  protocolFaultRate,
  validTrajectory,
} from './formulas.mjs';

test('a partial, stale or merged trajectory cannot pass acceptance', () => {
  const link = { source_task_id: 'a', source_id: 'src', target_id: 'dst', event_id: 'e' };
  const trace = {
    bidirectional: true,
    unchanged: true,
    stable: true,
    truncated: false,
    items: [
      { ...link, task_id: 'b', relation: 'continuation', origin: 'exact' },
      {
        ...link,
        task_id: 'c',
        relation: 'prior_result_match',
        source_event_id: 'r',
        event_id: 'p',
        lifecycle: 'executed',
      },
    ],
  };
  const task = {
    task_id: 'a',
    calls: 6,
    failed: 0,
    evidence: { valid: true, tampered_rejected: true },
    trajectory: trace,
  };
  assert.equal(validTrajectory(task), true);
  assert.equal(validTrajectory({}), false);
  assert.equal(validTrajectory({ ...task, calls: 3 }), false);
  assert.equal(validTrajectory({ ...task, failed: 1 }), false);
  for (const change of [
    { truncated: true },
    { unchanged: false },
    { stable: false },
    { bidirectional: false },
    { items: [] },
    { items: [trace.items[0], { ...trace.items[1], task_id: 'b' }] },
    { items: [trace.items[0], { ...trace.items[1], source_event_id: '' }] },
  ]) {
    assert.equal(validTrajectory({ ...task, trajectory: { ...trace, ...change } }), false);
  }
});

test('route runs follow agents*(formats+2)', () => {
  assert.equal(expectedRouteRuns(4, 1), 12);
  assert.equal(expectedRouteRuns(4, 3), 20);
  assert.equal(expectedRouteRuns(4, 4), 24);
});

test('each CLI must have a successful generation on the requested channel', () => {
  const channel = { id: 'c', model: 'model', route: 'route' };
  const agents = {
    channels: { chat: channel },
    route_runs: [
      ['claude', 'anthropic_messages'],
      ['codex', 'openai_responses'],
      ['agy', 'google_gemini'],
      ['pi', 'openai_chat'],
    ].map(([agent, client_format]) => ({
      agent,
      status: 'passed',
      format: 'chat',
      model: channel.route,
      audit: {
        completed_routes: [
          {
            id: agent,
            client_format,
            public_model: channel.route,
            channel_id: channel.id,
            upstream_model: channel.model,
          },
        ],
      },
    })),
  };
  assert.deepEqual(missingAgentRoutes(agents, ['chat']), []);
  const original = agents.route_runs.pop();
  assert.deepEqual(missingAgentRoutes(agents, ['chat']), ['pi->chat']);
  for (const mismatch of [
    { channel_id: 'other' },
    { upstream_model: 'other' },
    { client_format: 'google_gemini' },
    { public_model: 'other' },
    { id: '' },
  ]) {
    const call = { ...original.audit.completed_routes[0], ...mismatch };
    const altered = { ...original, audit: { completed_routes: [call] } };
    assert.deepEqual(
      missingAgentRoutes({ ...agents, route_runs: [...agents.route_runs, altered] }, ['chat']),
      ['pi->chat'],
    );
  }
  agents.route_runs.push(original, original);
  assert.deepEqual(missingAgentRoutes(agents, ['chat']), ['pi->chat']);
});

test('the benchmark header derives every number from the evidence', () => {
  assert.equal(
    benchmarkHeader({
      requests: 300,
      concurrency: 8,
      warmup: 2,
      cross_requests: 60,
      fallbacks: 1,
    }),
    '300 requests per native scenario at concurrency 8, 2 warm-ups, 60 cross-format requests per cell, 1 fallback run',
  );
});

test('scenario and capability names are the union of the evidence', () => {
  const agents = {
    scenario_runs: [
      { scenario: 'long-session' },
      { scenario: 'session-resume' },
      { scenario: 'long-session' },
    ],
    feature_matrix: { claude: { mcp: {}, fork: {} }, pi: { skills: {} } },
  };
  assert.deepEqual(agentScenarioNames(agents), ['long-session', 'session-resume']);
  assert.deepEqual(featureCapabilities(agents), ['fork', 'mcp', 'skills']);
});

test('long-session coverage counts observed compaction only', () => {
  const agents = {
    long_sessions: {
      claude: { compaction: { observed: true } },
      codex: { compaction: { observed: true } },
      gemini: { compaction: { observed: false } },
      pi: { compaction: { observed: true } },
    },
  };
  assert.deepEqual(longSessionCoverage(agents), { total: 4, observed: 3, ratio: 0.75 });
});

test('a partial or duplicated benchmark cannot cover a configured client and route', () => {
  const matrix = { routes: ['chat'], clients: ['gemini'] };
  const limit = { minNativeScenariosPerFormat: 1, minRequests: 300, minCrossRequests: 60 };
  const native = { format: 'chat', label: 'text-json', requests: 300 };
  const json = {
    client: 'gemini',
    format: 'chat',
    stream: false,
    requests: 60,
    succeeded: 60,
    failed: 0,
    empty_text: 0,
  };
  const stream = { ...json, stream: true };
  const gaps = (scenarios, cross) => benchmarkGaps({ scenarios, cross }, matrix, limit);
  assert.deepEqual(gaps([native], [json, stream]), []);
  for (const runs of [[], [native, native], [{ ...native, requests: 1 }]]) {
    assert.deepEqual(gaps(runs, [json, stream]), ['chat native workloads']);
  }
  for (const rows of [
    [],
    [stream, stream],
    [{ ...stream, requests: 59, succeeded: 59 }],
    [{ ...stream, succeeded: 59, failed: 1 }],
    [{ ...stream, empty_text: 1 }],
  ]) {
    assert.deepEqual(gaps([native], [json, ...rows]), ['gemini->chat stream']);
  }
});

test('protocol flake rate counts retried measured cases', () => {
  assert.equal(
    protocolFaultRate({
      results: [
        { state: 'passed', attempts: 1 },
        { state: 'passed', attempts: 2 },
        { state: 'skipped', attempts: 1 },
        { state: 'failed', attempts: 1 },
      ],
    }),
    1 / 3,
  );
});
