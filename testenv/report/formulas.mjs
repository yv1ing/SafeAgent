import { agentNames, clientFormatOf } from '../agents/catalog/index.mjs';

export function missingAgentRoutes(agents, routes) {
  const missing = [];
  for (const agent of agentNames) {
    for (const format of routes) {
      const channel = agents?.channels?.[format];
      const runs = (agents?.route_runs ?? []).filter(
        (run) => run.agent === agent && run.format === format && !run.alias && !run.deep,
      );
      const run = runs[0];
      if (
        !channel?.id ||
        !channel.model ||
        !channel.route ||
        runs.length !== 1 ||
        run.status !== 'passed' ||
        run.model !== channel.route ||
        !run.audit?.completed_routes?.some(
          (call) =>
            call.id &&
            call.client_format === clientFormatOf(agent) &&
            call.public_model === channel.route &&
            call.channel_id === channel.id &&
            call.upstream_model === channel.model,
        )
      )
        missing.push(`${agent}->${format}`);
    }
  }
  return missing;
}

export function validTrajectory(task) {
  const trace = task?.trajectory;
  if (
    !task?.task_id ||
    task.calls !== 6 ||
    task.failed !== 0 ||
    task.evidence?.valid !== true ||
    task.evidence?.tampered_rejected !== true ||
    trace?.truncated !== false ||
    trace.bidirectional !== true ||
    trace.stable !== true ||
    trace.unchanged !== true ||
    !Array.isArray(trace.items) ||
    trace.items.length !== 2
  )
    return false;
  const ids = new Set([task.task_id]);
  for (const link of trace.items) {
    if (
      link?.source_task_id !== task.task_id ||
      !link.task_id ||
      !link.event_id ||
      !link.source_id ||
      !link.target_id
    )
      return false;
    ids.add(link.task_id);
  }
  return (
    ids.size === 3 &&
    trace.items[0].event_id !== trace.items[1].event_id &&
    trace.items.some((link) => link.relation === 'continuation' && link.origin === 'exact') &&
    trace.items.some(
      (link) =>
        link.relation === 'prior_result_match' &&
        link.source_event_id &&
        link.lifecycle === 'executed',
    )
  );
}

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

export function benchmarkGaps(benchmark, matrix, limit) {
  const routes = matrix?.routes ?? [];
  const clients = matrix?.clients ?? [];
  if (!routes.length || !clients.length) return ['missing protocol matrix'];
  const gaps = [];
  for (const route of routes) {
    const native = (benchmark?.scenarios ?? []).filter((row) => row.format === route);
    const labels = new Set(native.map((row) => row.label));
    if (
      labels.size !== native.length ||
      labels.size < limit.minNativeScenariosPerFormat ||
      native.some((row) => !row.label || !(row.requests >= limit.minRequests))
    ) {
      gaps.push(`${route} native workloads`);
    }
    for (const client of clients) {
      for (const stream of [false, true]) {
        const cells = (benchmark?.cross ?? []).filter(
          (row) => row.client === client && row.format === route && row.stream === stream,
        );
        const cell = cells[0];
        if (
          cells.length !== 1 ||
          !(cell.requests >= limit.minCrossRequests) ||
          cell.succeeded !== cell.requests ||
          cell.failed !== 0 ||
          cell.empty_text !== 0
        ) {
          gaps.push(`${client}->${route} ${stream ? 'stream' : 'json'}`);
        }
      }
    }
  }
  return gaps;
}

export function protocolFaultRate(matrix) {
  const measured = (matrix?.results ?? []).filter((entry) => entry.state !== 'skipped');
  if (measured.length === 0) return 1;
  const retried = measured.filter((entry) => (entry.attempts ?? 0) > 1).length;
  return retried / measured.length;
}
