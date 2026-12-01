import assert from 'node:assert/strict';
import test from 'node:test';
import {
  agentScenarioNames,
  benchmarkHeader,
  benchmarkScenarioCounts,
  expectedRouteRuns,
  featureCapabilities,
  longSessionCoverage,
  protocolFaultRate,
} from './formulas.mjs';

test('route runs follow agents*(formats+2)', () => {
  assert.equal(expectedRouteRuns(4, 1), 12);
  assert.equal(expectedRouteRuns(4, 3), 20);
  assert.equal(expectedRouteRuns(4, 4), 24);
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

test('benchmark scenario counts group by format', () => {
  assert.deepEqual(
    benchmarkScenarioCounts({
      scenarios: [{ format: 'chat' }, { format: 'chat' }, { format: 'messages' }],
    }),
    { chat: 2, messages: 1 },
  );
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
