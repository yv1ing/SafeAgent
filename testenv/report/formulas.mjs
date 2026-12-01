// Derived quantities shared by the report and the figures. Keeping them here prevents the caption
// hard-codes that drifted away from the evidence in earlier runs.
export function expectedRouteRuns(agentCount, formatCount) {
  return agentCount * (formatCount + 2);
}

export function benchmarkHeader(benchmark) {
  if (!benchmark) return '';
  const requests = benchmark.requests ?? 0;
  const concurrency = benchmark.concurrency ?? 0;
  const cross = benchmark.cross_requests ?? 0;
  const warmup = benchmark.warmup ?? 0;
  const fallbacks = benchmark.fallbacks ?? 0;
  return `${requests} requests per native scenario at concurrency ${concurrency}, ${warmup} warm-ups, ${cross} cross-format requests per cell${
    fallbacks > 0 ? `, ${fallbacks} fallback ${fallbacks === 1 ? 'run' : 'runs'}` : ''
  }`;
}

export function agentScenarioNames(agents) {
  return [...new Set((agents?.scenario_runs ?? []).map((run) => run.scenario))].sort();
}

export function featureCapabilities(agents) {
  const names = new Set();
  for (const matrix of Object.values(agents?.feature_matrix ?? {})) {
    for (const name of Object.keys(matrix)) names.add(name);
  }
  return [...names].sort();
}

export function longSessionCoverage(agents) {
  const runs = Object.values(agents?.long_sessions ?? {}).filter(Boolean);
  if (runs.length === 0) return { total: 0, observed: 0, ratio: 0 };
  const observed = runs.filter((run) => run.compaction?.observed).length;
  return { total: runs.length, observed, ratio: observed / runs.length };
}

export function benchmarkScenarioCounts(benchmark) {
  const scenarios = benchmark?.scenarios ?? [];
  const byFormat = {};
  for (const scenario of scenarios) {
    byFormat[scenario.format] = (byFormat[scenario.format] ?? 0) + 1;
  }
  return byFormat;
}

export function protocolFaultRate(matrix) {
  const measured = (matrix?.results ?? []).filter((entry) => entry.state !== 'skipped');
  if (measured.length === 0) return 1;
  const retried = measured.filter((entry) => (entry.attempts ?? 0) > 1).length;
  return retried / measured.length;
}
