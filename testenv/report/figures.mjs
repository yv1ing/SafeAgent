// Renders the small set of report figures from the last acceptance evidence. The figures are
// documentation assets, not test evidence: the numbers come from build/lab/*.json and this script
// only turns the same records into a matrix and a benchmark chart.
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), '..', '..');
const evidence = path.join(root, 'build', 'lab');
const out = path.join(root, 'docs', 'human', 'assets');

function read(file, fallback = null) {
  try {
    return JSON.parse(fs.readFileSync(path.join(evidence, file), 'utf8'));
  } catch {
    return fallback;
  }
}

function esc(value) {
  return String(value).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
}

function svg(width, height, body) {
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="${height}" viewBox="0 0 ${width} ${height}" font-family="ui-sans-serif, -apple-system, Segoe UI, Helvetica, Arial, sans-serif">
<rect width="${width}" height="${height}" fill="#ffffff"/>
${body}
</svg>
`;
}

function label(x, y, value, { size = 12, weight = 400, fill = '#24292f', anchor = 'start' } = {}) {
  return `<text x="${x}" y="${y}" font-size="${size}" font-weight="${weight}" fill="${fill}" text-anchor="${anchor}">${esc(value)}</text>`;
}

function heat(value, low, high) {
  if (!Number.isFinite(value) || value <= 0) return '#f6f8fa';
  const ratio = Math.max(0, Math.min(1, (value - low) / (high - low)));
  const hue = 140 - ratio * 140;
  return `hsl(${hue.toFixed(0)} 65% 82%)`;
}

function percentile(values, fraction) {
  if (values.length === 0) return 0;
  const sorted = [...values].sort((left, right) => left - right);
  return sorted[Math.min(sorted.length - 1, Math.ceil(sorted.length * fraction) - 1)];
}

const clientLabels = {
  chat: 'OpenAI Chat',
  responses: 'OpenAI Responses',
  messages: 'Anthropic Messages',
  gemini: 'Google Gemini',
};

function protocolFigure(matrix) {
  if (!matrix) return;
  const clients = matrix.clients ?? [];
  const routes = matrix.routes ?? [];
  const routeNames = matrix.route_names ?? {};
  const results = matrix.results ?? [];
  const cells = [];
  for (const client of clients) {
    for (const route of routes) {
      for (const stream of [false, true]) {
        const entries = results.filter(
          (entry) => entry.client === client && entry.route === route && entry.stream === stream,
        );
        cells.push({
          client,
          route,
          stream,
          passed: entries.filter((entry) => entry.state === 'passed').length,
          total: entries.length,
          p95: percentile(
            entries.filter((entry) => entry.state !== 'skipped').map((entry) => entry.duration_ms),
            0.95,
          ),
        });
      }
    }
  }
  const p95s = cells.map((cell) => cell.p95).filter((value) => value > 0);
  const low = Math.min(...p95s);
  const high = Math.max(...p95s);
  const cellWidth = 138;
  const cellHeight = 62;
  const left = 170;
  const top = 96;
  const panels = 2;
  const width = left + panels * routes.length * cellWidth + 40;
  const headerHeight = 34;
  const height = top + clients.length * (cellHeight + headerHeight) + 44;
  const body = [];
  body.push(
    label(24, 34, 'Protocol matrix: cases passed and p95 latency', { size: 20, weight: 600 }),
  );
  body.push(
    label(
      24,
      58,
      `${matrix.passed} passed, ${matrix.failed} failed, ${matrix.skipped} skipped; colour is gateway p95`,
      { size: 12, fill: '#57606a' },
    ),
  );
  let x = left;
  for (const stream of [false, true]) {
    const panelWidth = routes.length * cellWidth;
    body.push(
      `<rect x="${x}" y="${top - 28}" width="${panelWidth}" height="24" rx="4" fill="#f6f8fa"/>`,
    );
    body.push(
      label(x + panelWidth / 2, top - 11, stream ? 'streaming' : 'non-streaming', {
        size: 12,
        weight: 600,
        anchor: 'middle',
        fill: '#57606a',
      }),
    );
    routes.forEach((route, index) => {
      body.push(
        label(x + index * cellWidth + cellWidth / 2, top + 6, routeNames[route] ?? route, {
          size: 11,
          weight: 600,
          anchor: 'middle',
          fill: '#57606a',
        }),
      );
    });
    x += panelWidth + 18;
  }
  clients.forEach((client, row) => {
    const y = top + headerHeight + row * cellHeight;
    body.push(label(24, y + 30, clientLabels[client] ?? client, { size: 12, weight: 600 }));
    body.push(
      label(24, y + 46, `${matrix.by_client?.[client]?.passed ?? 0} cases`, {
        size: 11,
        fill: '#57606a',
      }),
    );
    let cursor = left;
    for (const stream of [false, true]) {
      routes.forEach((route) => {
        const cell = cells.find(
          (entry) => entry.client === client && entry.route === route && entry.stream === stream,
        );
        if (!cell) return;
        body.push(
          `<rect x="${cursor + 3}" y="${y + 8}" width="${cellWidth - 6}" height="${cellHeight - 10}" rx="5" fill="${heat(cell.p95, low, high)}" stroke="#d0d7de"/>`,
        );
        body.push(
          label(cursor + cellWidth / 2, y + 32, `${cell.passed}/${cell.total}`, {
            size: 13,
            weight: 600,
            anchor: 'middle',
          }),
        );
        body.push(
          label(cursor + cellWidth / 2, y + 50, `p95 ${(cell.p95 / 1000).toFixed(2)} s`, {
            size: 10,
            fill: '#57606a',
            anchor: 'middle',
          }),
        );
        cursor += cellWidth;
      });
      cursor += 18;
    }
  });
  fs.mkdirSync(out, { recursive: true });
  fs.writeFileSync(
    path.join(out, 'protocol-matrix.svg'),
    svg(height === 0 ? 900 : width, height, body.join('\n')),
  );
}

function benchmarkFigure(benchmark) {
  if (!benchmark) return;
  const scenarios = benchmark.scenarios ?? [];
  if (scenarios.length === 0) return;
  const width = 940;
  const rowHeight = 46;
  const top = 96;
  const left = 230;
  const chartWidth = width - left - 80;
  const height = top + scenarios.length * rowHeight + 46;
  const maxP95 = Math.max(
    ...scenarios.flatMap((scenario) => [
      scenario.baseline?.latency?.p95_ms ?? 0,
      scenario.gateway?.latency?.p95_ms ?? 0,
    ]),
  );
  const scale = (value) => Math.max(2, (value / maxP95) * chartWidth);
  const body = [];
  body.push(label(24, 34, 'Benchmark: direct versus gateway p95', { size: 20, weight: 600 }));
  body.push(
    label(
      24,
      58,
      `${benchmark.requests ?? ''} requests per native scenario, concurrency ${
        benchmark.concurrency ?? ''
      }, ${benchmark.cross?.length ?? 0} cross-format cells of 30 requests each`,
      { size: 12, fill: '#57606a' },
    ),
  );
  body.push(`<rect x="${left}" y="74" width="10" height="10" rx="2" fill="#8c959f"/>`);
  body.push(label(left + 16, 83, 'direct', { size: 11, fill: '#57606a' }));
  body.push(`<rect x="${left + 80}" y="74" width="10" height="10" rx="2" fill="#1f6feb"/>`);
  body.push(label(left + 96, 83, 'gateway', { size: 11, fill: '#57606a' }));
  scenarios.forEach((scenario, index) => {
    const y = top + index * rowHeight;
    body.push(label(24, y + 20, scenario.label, { size: 12, weight: 600 }));
    body.push(
      label(
        24,
        y + 36,
        `${scenario.requests ?? ''} req · ${(scenario.gateway?.throughput_rps ?? 0).toFixed(2)} req/s`,
        {
          size: 10,
          fill: '#57606a',
        },
      ),
    );
    const direct = scenario.baseline?.latency?.p95_ms ?? 0;
    const gateway = scenario.gateway?.latency?.p95_ms ?? 0;
    body.push(
      `<rect x="${left}" y="${y + 8}" width="${scale(direct)}" height="12" rx="3" fill="#8c959f"/>`,
    );
    body.push(
      label(left + scale(direct) + 6, y + 18, `${direct.toFixed(0)} ms`, {
        size: 10,
        fill: '#57606a',
      }),
    );
    body.push(
      `<rect x="${left}" y="${y + 24}" width="${scale(gateway)}" height="12" rx="3" fill="#1f6feb"/>`,
    );
    body.push(
      label(left + scale(gateway) + 6, y + 34, `${gateway.toFixed(0)} ms`, {
        size: 10,
        fill: '#0969da',
      }),
    );
  });
  fs.mkdirSync(out, { recursive: true });
  fs.writeFileSync(path.join(out, 'benchmark-latency.svg'), svg(width, height, body.join('\n')));
}

function agentFigure(agents) {
  if (!agents) return;
  const names = Object.keys(agents.agents ?? {});
  const scenarios = [
    'routes',
    'session-resume',
    'session-tools',
    'fix-script',
    'deep-reasoning',
    'subagent-delegation',
  ];
  const columns = scenarios.length + 1;
  const cellWidth = 116;
  const cellHeight = 54;
  const width = 190 + columns * cellWidth + 30;
  const height = 96 + names.length * cellHeight + 36;
  const body = [];
  body.push(label(24, 34, 'Agent deep-interaction matrix', { size: 20, weight: 600 }));
  body.push(
    label(24, 58, 'route checks and scenarios per CLI; tools are counted separately', {
      size: 12,
      fill: '#57606a',
    }),
  );
  body.push(label(24, 84, 'CLI', { size: 11, weight: 600, fill: '#57606a' }));
  scenarios.forEach((scenario, index) => {
    body.push(
      label(190 + index * cellWidth + cellWidth / 2, 84, scenario, {
        size: 10,
        weight: 600,
        fill: '#57606a',
        anchor: 'middle',
      }),
    );
  });
  names.forEach((name, row) => {
    const y = 96 + row * cellHeight;
    const value = agents.agents[name];
    body.push(label(24, y + 24, name, { size: 13, weight: 600 }));
    body.push(
      label(24, y + 40, `${value.version ?? ''} · ${value.required_tool_passed ?? 0} tools`, {
        size: 10,
        fill: '#57606a',
      }),
    );
    const routes = `${value.route_passed ?? 0}/${value.route_total ?? 0}`;
    body.push(
      `<rect x="193" y="${y + 6}" width="${cellWidth - 6}" height="${cellHeight - 10}" rx="5" fill="#dafbe1" stroke="#d0d7de"/>`,
    );
    body.push(
      label(190 + cellWidth / 2, y + 32, routes, { size: 12, weight: 600, anchor: 'middle' }),
    );
    scenarios.slice(1).forEach((scenario, index) => {
      const runs = (agents.scenario_runs ?? []).filter(
        (entry) => entry.agent === name && entry.scenario === scenario,
      );
      const calls = runs.reduce((sum, entry) => sum + (entry.audit?.calls ?? 0), 0);
      const cell =
        runs.length === 0
          ? 'n/a'
          : `${runs.filter((entry) => entry.status === 'passed').length}/${runs.length} · ${calls}c`;
      const fill =
        runs.length === 0
          ? '#f6f8fa'
          : cell.startsWith(`${runs.length}/${runs.length}`)
            ? '#dafbe1'
            : '#ffebe9';
      const x = 190 + (index + 1) * cellWidth;
      body.push(
        `<rect x="${x + 3}" y="${y + 6}" width="${cellWidth - 6}" height="${cellHeight - 10}" rx="5" fill="${fill}" stroke="#d0d7de"/>`,
      );
      body.push(
        label(x + cellWidth / 2, y + 32, cell, { size: 12, weight: 600, anchor: 'middle' }),
      );
    });
  });
  fs.mkdirSync(out, { recursive: true });
  fs.writeFileSync(path.join(out, 'agent-matrix.svg'), svg(width, height, body.join('\n')));
}

const matrix = read('matrix.json');
const benchmark = read('benchmark.json');
const agents = read('agents.json');
protocolFigure(matrix);
benchmarkFigure(benchmark);
agentFigure(agents);
console.log(`figures: ${out}`);
