const finite = (value) => typeof value === 'number' && Number.isFinite(value);

function benchmarkScenarioName(scenario) {
  return scenario.format ? `${scenario.format} ${scenario.label}` : scenario.label;
}

export function benchmarkChecks(benchmark, limit) {
  const rows = [];
  for (const scenario of benchmark?.scenarios ?? []) {
    const gateway = scenario.gateway ?? {};
    const baseline = scenario.baseline ?? {};
    const audit = scenario.audit ?? {};
    const errorRate = finite(gateway.error_rate) ? gateway.error_rate : null;
    const baselineErrorRate = finite(baseline.error_rate) ? baseline.error_rate : null;
    rows.push({
      name: `${benchmarkScenarioName(scenario)} errors`,
      passed:
        errorRate !== null &&
        baselineErrorRate !== null &&
        errorRate <= limit.maxErrorRate &&
        baselineErrorRate <= limit.maxErrorRate &&
        gateway.failed === 0,
      detail: `gateway failures ${gateway.failed ?? 'missing'} (required 0), gateway ${
        errorRate === null ? 'missing' : `${(errorRate * 100).toFixed(2)}%`
      }, direct ${
        baselineErrorRate === null ? 'missing' : `${(baselineErrorRate * 100).toFixed(2)}%`
      } (limit ${(limit.maxErrorRate * 100).toFixed(2)}%)`,
    });
    const p95 = gateway.latency?.p95_ms;
    const baselineP95 = baseline.latency?.p95_ms;
    const measuredP95 = finite(p95) && finite(baselineP95) && baselineP95 > 0;
    const allowedP95 = measuredP95
      ? baselineP95 * limit.maxP95OverheadRatio + limit.maxP95OverheadMS
      : 0;
    rows.push({
      name: `${benchmarkScenarioName(scenario)} p95`,
      passed: measuredP95 && p95 <= allowedP95,
      detail: measuredP95
        ? `${p95.toFixed(1)} ms (limit ${allowedP95.toFixed(1)} ms)`
        : 'gateway or baseline p95 latency is missing',
    });
    const p99 = gateway.latency?.p99_ms;
    const baselineP99 = baseline.latency?.p99_ms;
    const measuredP99 = finite(p99) && finite(baselineP99) && baselineP99 > 0;
    const allowedP99 = measuredP99
      ? baselineP99 * limit.maxP99OverheadRatio + limit.maxP99OverheadMS
      : 0;
    rows.push({
      name: `${benchmarkScenarioName(scenario)} p99`,
      passed: measuredP99 && p99 <= allowedP99,
      detail: measuredP99
        ? `${p99.toFixed(1)} ms (limit ${allowedP99.toFixed(1)} ms)`
        : 'gateway or baseline p99 latency is missing',
    });
    const ttft = gateway.first_token?.p95_ms;
    const baselineTTFT = baseline.first_token?.p95_ms;
    const measuredTTFT = finite(ttft) && finite(baselineTTFT) && baselineTTFT > 0 && ttft > 0;
    rows.push({
      name: `${benchmarkScenarioName(scenario)} first token`,
      passed: measuredTTFT && ttft <= baselineTTFT + limit.maxFirstTokenOverheadMS,
      detail: measuredTTFT
        ? `${ttft.toFixed(1)} ms (direct ${baselineTTFT.toFixed(1)} ms + ${
            limit.maxFirstTokenOverheadMS
          } ms)`
        : 'gateway or baseline first-token latency is missing',
    });
    const throughput = gateway.throughput_rps;
    const baselineThroughput = baseline.throughput_rps;
    const measuredThroughput =
      finite(throughput) && finite(baselineThroughput) && baselineThroughput > 0;
    rows.push({
      name: `${benchmarkScenarioName(scenario)} throughput`,
      passed: measuredThroughput && throughput >= baselineThroughput * limit.minThroughputRatio,
      detail: measuredThroughput
        ? `${throughput.toFixed(2)} req/s (minimum ${(
            baselineThroughput * limit.minThroughputRatio
          ).toFixed(2)})`
        : 'gateway or baseline throughput is missing',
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
    const gatewayTokens = gateway.usage?.completion_tokens;
    const baselineTokens = baseline.usage?.completion_tokens;
    const measuredTokens = finite(gatewayTokens) && finite(baselineTokens) && baselineTokens > 0;
    const tokenDelta = measuredTokens ? Math.abs(gatewayTokens - baselineTokens) : Infinity;
    rows.push({
      name: `${benchmarkScenarioName(scenario)} token comparability`,
      passed:
        measuredTokens && tokenDelta <= Math.max(5, baselineTokens * limit.maxTokenDeltaRatio),
      detail: measuredTokens
        ? `${gatewayTokens} vs ${baselineTokens} tokens`
        : 'gateway or baseline completion tokens are missing',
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
    const driftRatio = scenario.paired?.drift_ratio;
    const firstHalf = scenario.paired?.peer_first_half_p95_ms;
    const secondHalf = scenario.paired?.peer_second_half_p95_ms;
    const measuredDrift = finite(driftRatio) && finite(firstHalf) && finite(secondHalf);
    const driftAbsolute = measuredDrift ? Math.abs(secondHalf - firstHalf) : Infinity;
    rows.push({
      name: `${benchmarkScenarioName(scenario)} baseline drift`,
      passed:
        measuredDrift &&
        (driftRatio <= limit.maxBaselineDriftRatio || driftAbsolute <= (limit.driftFloorMS ?? 10)),
      detail: measuredDrift
        ? `${(driftRatio * 100).toFixed(0)}% absolute ${driftAbsolute.toFixed(
            1,
          )} ms (limit ${(limit.maxBaselineDriftRatio * 100).toFixed(0)}%)`
        : 'baseline drift samples are missing',
    });
  }
  const retried = benchmark?.flakes;
  const cells = (benchmark?.scenarios?.length ?? 0) + (benchmark?.cross?.length ?? 0);
  rows.push({
    name: 'benchmark flake rate',
    passed: Number.isInteger(retried) && cells > 0 && retried / cells <= limit.maxFlakeRatio,
    detail: `${retried ?? 0} retries across ${cells} native scenarios and cross-format cells (limit ${(
      limit.maxFlakeRatio * 100
    ).toFixed(0)}%)`,
  });
  return rows;
}

export function performanceChecks(report, limit) {
  const rows = [];
  const scenarios = report?.scenarios ?? [];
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
      passed: gateway.failed === 0,
      detail: `${gateway.failed ?? 'missing'} failed`,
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
      const p95Value = scenario.overhead?.p95_ms;
      rows.push({
        name: `${scenario.label} p95 overhead`,
        passed: p95 ? p95.passed === true : finite(p95Value) && p95Value <= p95Limit,
        detail: p95
          ? p95.detail
          : finite(p95Value)
            ? `${p95Value.toFixed(1)} ms (limit ${p95Limit} ms)`
            : 'p95 overhead is missing',
      });
      const p99 = comparison.get('p99 latency');
      const p99Value = scenario.overhead?.p99_ms;
      rows.push({
        name: `${scenario.label} p99 overhead`,
        passed: p99 ? p99.passed === true : finite(p99Value) && p99Value <= p99Limit,
        detail: p99
          ? p99.detail
          : finite(p99Value)
            ? `${p99Value.toFixed(1)} ms (limit ${p99Limit} ms)`
            : 'p99 overhead is missing',
      });
      const throughput = scenario.gateway?.throughput_rps;
      rows.push({
        name: `${scenario.label} throughput`,
        passed: finite(throughput) && throughput >= limit.minGatewayRPS,
        detail: `${finite(throughput) ? throughput.toFixed(1) : 'missing'} req/s (minimum ${
          limit.minGatewayRPS
        }), ${((scenario.overhead?.throughput_ratio ?? 0) * 100).toFixed(0)}% of direct`,
      });
      const firstToken = comparison.get('first token');
      const gatewayTTFT = scenario.gateway?.first_token_p95_ms;
      const directTTFT = scenario.direct?.first_token_p95_ms;
      const measuredTTFT = finite(gatewayTTFT) && finite(directTTFT);
      rows.push({
        name: `${scenario.label} first token`,
        passed: firstToken
          ? firstToken.passed === true
          : measuredTTFT && gatewayTTFT <= directTTFT + ttftLimit,
        detail: firstToken
          ? firstToken.detail
          : measuredTTFT
            ? `${gatewayTTFT.toFixed(1)} ms (direct ${directTTFT.toFixed(1)} ms + ${ttftLimit} ms)`
            : 'first-token latency is missing',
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
    const plainLatency = plain.gateway?.latency?.p95_ms;
    const variantLatency = variant.gateway?.latency?.p95_ms;
    const measured = finite(plainLatency) && finite(variantLatency);
    const delta = measured ? variantLatency - plainLatency : Infinity;
    rows.push({
      name: `${name} overhead`,
      passed: measured && delta <= limit.maxFeatureOverheadMS,
      detail: measured
        ? `${delta.toFixed(1)} ms over the plain run (limit ${limit.maxFeatureOverheadMS} ms)`
        : 'the feature latency is missing',
    });
  }
  const growth = report?.resources?.memory_growth_mb;
  rows.push({
    name: 'gateway memory growth',
    passed: finite(growth) && growth <= limit.maxMemoryGrowthMB,
    detail: finite(growth)
      ? `${growth.toFixed(1)} MB (limit ${limit.maxMemoryGrowthMB} MB)`
      : 'memory growth is missing',
  });
  const initialGoroutines = report?.resources?.initial_goroutines;
  const finalGoroutines = report?.resources?.final_goroutines;
  const measuredGoroutines = finite(initialGoroutines) && finite(finalGoroutines);
  const goroutineGrowth = measuredGoroutines ? finalGoroutines - initialGoroutines : Infinity;
  rows.push({
    name: 'gateway goroutine growth',
    passed: measuredGoroutines && goroutineGrowth <= limit.maxGoroutineGrowth,
    detail: measuredGoroutines
      ? `${goroutineGrowth} goroutines (limit ${limit.maxGoroutineGrowth})`
      : 'goroutine counts are missing',
  });
  const single = byLabel.get('chat-json');
  const eight = byLabel.get('chat-json-c8');
  const singleRate = single?.gateway?.throughput_rps;
  const eightRate = eight?.gateway?.throughput_rps;
  const scaling =
    finite(singleRate) && finite(eightRate) && singleRate > 0 ? eightRate / singleRate : 0;
  rows.push({
    name: 'concurrency scaling',
    passed: scaling >= limit.minScalingRatio,
    detail: `${scaling.toFixed(2)}x from concurrency 1 to 8 (minimum ${limit.minScalingRatio}x)`,
  });
  return rows;
}
