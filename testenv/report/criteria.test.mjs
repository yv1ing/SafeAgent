import assert from 'node:assert/strict';
import test from 'node:test';
import { benchmarkChecks, performanceChecks } from './criteria.mjs';

const benchmarkLimit = {
  maxErrorRate: 0.01,
  maxP95OverheadRatio: 1.3,
  maxP95OverheadMS: 250,
  maxP99OverheadRatio: 1.5,
  maxP99OverheadMS: 500,
  maxFirstTokenOverheadMS: 400,
  minThroughputRatio: 0.6,
  minAuditCoverage: 1,
  maxTokenDeltaRatio: 0.25,
  minRequests: 300,
  maxBaselineDriftRatio: 2,
  driftFloorMS: 20,
  maxFlakeRatio: 0.05,
};

const performanceLimit = {
  maxP95OverheadMS: 130,
  maxP99OverheadMS: 150,
  maxFirstTokenOverheadMS: 130,
  minGatewayRPS: 8,
  maxFeatureOverheadMS: 30,
  maxMemoryGrowthMB: 128,
  maxGoroutineGrowth: 128,
  minScalingRatio: 2.5,
};

function benchmarkScenario(patch = {}) {
  const scenario = {
    format: 'openai_chat',
    label: 'text-stream',
    stream: true,
    requests: 300,
    gateway: {
      error_rate: 0,
      failed: 0,
      latency: { p95_ms: 100, p99_ms: 200 },
      first_token: { p95_ms: 50 },
      throughput_rps: 20,
      usage: { completion_tokens: 100 },
    },
    baseline: {
      error_rate: 0,
      latency: { p95_ms: 80, p99_ms: 160 },
      first_token: { p95_ms: 40 },
      throughput_rps: 22,
      usage: { completion_tokens: 100 },
    },
    audit: { coverage: 1, calls: 300, expected: 300, completed: 300, usage: 300 },
    paired: {
      blocks: 3,
      block: 8,
      drift_ratio: 1.05,
      peer_first_half_p95_ms: 80,
      peer_second_half_p95_ms: 82,
    },
    ...patch,
  };
  return {
    ...scenario,
    gateway: { ...scenario.gateway, ...(patch.gateway ?? {}) },
    baseline: { ...scenario.baseline, ...(patch.baseline ?? {}) },
  };
}

test('benchmark checks reject missing evidence instead of treating it as zero', () => {
  const complete = benchmarkChecks(
    { scenarios: [benchmarkScenario()], cross: [], flakes: 0 },
    benchmarkLimit,
  );
  assert.equal(
    complete.every((row) => row.passed),
    true,
    JSON.stringify(complete.filter((row) => !row.passed)),
  );
  const missing = benchmarkChecks(
    {
      scenarios: [
        benchmarkScenario({
          gateway: {
            latency: {},
            first_token: {},
            throughput_rps: null,
            usage: {},
            error_rate: null,
          },
          paired: { blocks: 2, block: 8 },
        }),
      ],
      cross: [],
    },
    benchmarkLimit,
  );
  for (const name of [
    'errors',
    'p95',
    'p99',
    'first token',
    'throughput',
    'token comparability',
    'baseline drift',
    'flake rate',
  ]) {
    assert.equal(missing.find((row) => row.name.includes(name))?.passed, false, name);
  }
  assert.equal(missing.find((row) => row.name.includes('flake rate')).passed, false);
});

function performanceScenario(label, patch = {}) {
  return {
    label,
    workload: 'text',
    gateway: {
      failed: 0,
      throughput_rps: 20,
      latency: { p95_ms: 10 },
      first_token_p95_ms: 5,
    },
    direct: { first_token_p95_ms: 4 },
    overhead: { p95_ms: 2, p99_ms: 3, throughput_ratio: 0.9 },
    audit: { calls: 10, expected: 10, completed: 10, usage: 10 },
    paired: { blocks: 2 },
    ...patch,
  };
}

test('performance checks require measured latency and resource values', () => {
  const report = {
    scenarios: [
      performanceScenario('chat-json', {
        gateway: { failed: 0, throughput_rps: 10, latency: { p95_ms: 10 }, first_token_p95_ms: 5 },
      }),
      performanceScenario('chat-json-c8', {
        gateway: { failed: 0, throughput_rps: 30, latency: { p95_ms: 10 }, first_token_p95_ms: 5 },
      }),
      performanceScenario('plain'),
      performanceScenario('redaction'),
      performanceScenario('policy'),
    ],
    resources: { memory_growth_mb: 1, initial_goroutines: 10, final_goroutines: 12 },
  };
  const rows = performanceChecks(report, performanceLimit);
  assert.equal(
    rows.every((row) => row.passed),
    true,
    JSON.stringify(rows.filter((row) => !row.passed)),
  );
  const missing = performanceChecks(
    {
      scenarios: [
        performanceScenario('chat-json', { direct: {}, overhead: {}, gateway: { failed: 0 } }),
        performanceScenario('plain', { gateway: { latency: {} } }),
        performanceScenario('redaction', { gateway: { latency: {} } }),
      ],
      resources: {},
    },
    performanceLimit,
  );
  for (const name of [
    'p95 overhead',
    'p99 overhead',
    'throughput',
    'first token',
    'redaction overhead',
    'memory growth',
    'goroutine growth',
  ]) {
    assert.equal(missing.find((row) => row.name.includes(name))?.passed, false, name);
  }
});
