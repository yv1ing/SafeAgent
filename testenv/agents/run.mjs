// Drives the four agent CLIs through the live gateway. It checks the route matrix, then exercises
// every built-in tool that has a headless surface and reports per-tool latency, token usage, audit
// coverage and the exact tool names observed in the CLI event stream.
import { spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import process from 'node:process';
import { fileURLToPath } from 'node:url';
import { agents, deepPrompt, excludedTools, routePrompt, toolCases } from './cases.mjs';
import { failedTools, parseAgent, toolSucceeded } from './parse.mjs';

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), '..', '..');
const lab = path.join(root, 'testenv');
const runtime = path.join(lab, 'runtime');
const evidence = path.join(root, 'build', 'lab');
const composeFile = path.join(lab, 'docker-compose.yml');
const base = (process.env.SAFEAGENT_BASE_URL ?? 'http://127.0.0.1:8080').replace(/\/+$/, '');
const project = process.env.SAFEAGENT_PROJECT;
const adminPassword = process.env.SAFEAGENT_ADMIN_PASSWORD;
const formats = (process.env.SAFEAGENT_AVAILABLE_FORMATS ?? '').split(/\s+/).filter(Boolean);
const uid = Number(process.env.SAFEAGENT_LAB_UID ?? 1000);
const gid = Number(process.env.SAFEAGENT_LAB_GID ?? 1000);
const timeout = Number(process.env.SAFEAGENT_AGENT_TIMEOUT_MS ?? 300_000);
const startedAt = Date.now();
if (!project || !adminPassword) {
  console.error('SAFEAGENT_PROJECT and SAFEAGENT_ADMIN_PASSWORD are required');
  process.exit(2);
}

const route = (format) => process.env[`SAFEAGENT_${format.toUpperCase()}_ROUTE`];
const fallbackRoute = () => route('chat') ?? (formats.length > 0 ? route(formats[0]) : undefined);
const keyOf = (agent) => process.env[agents[agent].keyEnv] ?? '';
const keyIDOf = (agent) => process.env[agents[agent].keyIDEnv] ?? '';

let cookie = '';
async function login() {
  const response = await fetch(`${base}/console/api/session`, {
    method: 'POST',
    headers: { 'content-type': 'application/json', 'X-SafeAgent-Request': '1', Origin: base },
    body: JSON.stringify({ username: 'admin', password: adminPassword }),
  });
  if (!response.ok) throw new Error(`console login failed: HTTP ${response.status}`);
  cookie = (response.headers.get('set-cookie') ?? '').split(';')[0];
}

async function consoleGet(pathname) {
  const response = await fetch(`${base}/console/api${pathname}`, {
    headers: {
      cookie,
      'content-type': 'application/json',
      'X-SafeAgent-Request': '1',
      Origin: base,
    },
  });
  if (!response.ok) throw new Error(`console GET ${pathname} -> HTTP ${response.status}`);
  return response.json();
}

async function resolveKeyIDs() {
  const keys = await consoleGet(`/projects/${project}/keys`);
  return keys;
}

const keyLabels = { claude: 'claude-code', codex: 'codex', gemini: 'gemini', pi: 'pi' };

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function chownTree(target) {
  if (process.getuid?.() !== 0) return;
  const stat = fs.lstatSync(target);
  fs.lchownSync(target, uid, gid);
  if (!stat.isDirectory()) return;
  for (const entry of fs.readdirSync(target)) chownTree(path.join(target, entry));
}

function prepare(agent, relative, files = {}, binary = {}) {
  const directory = path.join(runtime, 'workspace', agent, relative);
  fs.rmSync(directory, { recursive: true, force: true });
  fs.mkdirSync(directory, { recursive: true });
  for (const [name, content] of Object.entries(files)) {
    fs.writeFileSync(path.join(directory, name), content);
  }
  for (const [name, content] of Object.entries(binary)) {
    fs.writeFileSync(path.join(directory, name), Buffer.from(content, 'base64'));
  }
  chownTree(path.join(runtime, 'workspace', agent));
  return { directory, container: `/workspace/${relative}` };
}

let containerSequence = 0;

function runCompose(args, env, logPath, timeoutMs = timeout) {
  return new Promise((resolve) => {
    const started = Date.now();
    const name = `safeagent-agent-${process.pid}-${containerSequence++}`;
    const child = spawn(
      'docker',
      ['compose', '-f', composeFile, 'run', '--rm', '-T', '--name', name, ...args],
      {
        env: { ...process.env, ...env },
        stdio: ['ignore', 'pipe', 'pipe'],
      },
    );
    let stdout = '';
    let stderr = '';
    let timedOut = false;
    let forceTimer;
    const timer = setTimeout(() => {
      timedOut = true;
      child.kill('SIGTERM');
      forceTimer = setTimeout(() => child.kill('SIGKILL'), 5000);
    }, timeoutMs);
    child.stdout.on('data', (chunk) => {
      stdout += chunk;
    });
    child.stderr.on('data', (chunk) => {
      stderr += chunk;
    });
    child.on('error', (error) => {
      stderr += `${error.message}\n`;
    });
    child.on('close', (code) => {
      clearTimeout(timer);
      clearTimeout(forceTimer);
      if (timedOut) spawnSync('docker', ['rm', '-f', name], { stdio: 'ignore' });
      fs.mkdirSync(path.dirname(logPath), { recursive: true });
      fs.writeFileSync(logPath, stdout);
      const errorPath = logPath.endsWith('.jsonl')
        ? `${logPath.slice(0, -'.jsonl'.length)}.err`
        : `${logPath}.err`;
      fs.writeFileSync(errorPath, stderr);
      resolve({
        code: timedOut ? 124 : (code ?? 1),
        stdout,
        stderr,
        timedOut,
        duration_ms: Date.now() - started,
        timeout_ms: timeoutMs,
      });
    });
  });
}

function commandFor(agent, prompt, model, key, container) {
  switch (agent) {
    case 'claude':
      return [
        '-w',
        container,
        'claude',
        '--output-format',
        'stream-json',
        '--verbose',
        '--model',
        model,
        '--max-turns',
        '12',
        '-p',
        prompt,
      ];
    case 'codex':
      return [
        'codex',
        'exec',
        '--json',
        '--skip-git-repo-check',
        '--ephemeral',
        '-C',
        container,
        '-m',
        model,
        prompt,
      ];
    case 'gemini':
      return [
        '-w',
        container,
        'gemini',
        '-p',
        prompt,
        '-m',
        model,
        '--approval-mode=yolo',
        '--output-format',
        'stream-json',
      ];
    case 'pi':
      return [
        '-w',
        container,
        'pi',
        '--mode',
        'json',
        '--provider',
        'safeagent',
        '--model',
        model,
        '--api-key',
        key,
        '--no-session',
        prompt,
      ];
    default:
      throw new Error(`unknown agent ${agent}`);
  }
}

function toolCommand(agent, testCase, prompt, model, key, container) {
  const command = commandFor(agent, prompt, model, key, container);
  if (agent === 'claude') {
    command.splice(command.length - 2, 0, '--allowedTools', ...testCase.allowedTools);
  }
  if (agent === 'pi') {
    command.splice(command.length - 1, 0, '--tools', testCase.tools.join(','));
  }
  return command;
}

function readText(directory, name) {
  try {
    return fs.readFileSync(path.join(directory, name), 'utf8');
  } catch {
    return null;
  }
}

function clean(value) {
  return String(value ?? '').trim();
}

async function snapshot(agent, keyID) {
  const page = await consoleGet(`/projects/${project}/calls?agent_key_id=${keyID}&limit=100`);
  return new Set((page.items ?? []).map((call) => call.id));
}

function summarizeCalls(calls) {
  if (calls.length === 0) {
    return { calls: 0, completed: 0, failed: 0, blocked: 0, input_tokens: 0, output_tokens: 0 };
  }
  const durations = calls.map((call) => call.duration_ms).sort((left, right) => left - right);
  const firstTokens = calls
    .map((call) => call.first_token_ms)
    .filter((value) => value > 0)
    .sort((left, right) => left - right);
  const percentile = (values, fraction) => {
    if (values.length === 0) return 0;
    return values[Math.min(values.length - 1, Math.ceil(values.length * fraction) - 1)];
  };
  return {
    calls: calls.length,
    completed: calls.filter((call) => call.state === 'completed').length,
    failed: calls.filter((call) => call.state === 'failed').length,
    blocked: calls.filter((call) => call.outcome === 'blocked' || call.outcome === 'rejected')
      .length,
    input_tokens: calls.reduce((sum, call) => sum + (call.input_tokens ?? 0), 0),
    output_tokens: calls.reduce((sum, call) => sum + (call.output_tokens ?? 0), 0),
    redaction_values: calls.reduce((sum, call) => sum + (call.redaction_values ?? 0), 0),
    findings: calls.reduce((sum, call) => sum + (call.finding_count ?? 0), 0),
    duration_p50_ms: percentile(durations, 0.5),
    duration_p95_ms: percentile(durations, 0.95),
    first_token_p95_ms: percentile(firstTokens, 0.95),
  };
}

async function auditAfter(agent, keyID, before) {
  let calls = [];
  for (let attempt = 0; attempt < 20; attempt++) {
    const page = await consoleGet(`/projects/${project}/calls?agent_key_id=${keyID}&limit=100`);
    calls = (page.items ?? []).filter((call) => !before.has(call.id));
    if (calls.length > 0 && calls.every((call) => call.state !== 'running')) break;
    await sleep(250);
  }
  return summarizeCalls(calls);
}

function auditProblems(audit) {
  const problems = [];
  if (audit.calls === 0) problems.push('the gateway recorded no call');
  if (audit.failed > 0) problems.push(`${audit.failed} gateway calls failed`);
  if (audit.blocked > 0) problems.push(`${audit.blocked} gateway calls were blocked`);
  return problems;
}

function verify(testCase, parsed, directory, run) {
  const problems = [];
  if (run.timedOut) problems.push(`timed out after ${run.timeout_ms} ms`);
  if (run.code !== 0) {
    const tail = clean(run.stderr).split('\n').slice(-2).join(' ');
    problems.push(`CLI exit ${run.code}${tail ? `: ${tail}` : ''}`);
  }
  if (parsed.error) problems.push(`agent reported ${parsed.error}`);
  const expectedTools = testCase.verify.tools ?? [];
  const observed = testCase.verify.toolsAny
    ? expectedTools.some((name) => toolSucceeded(parsed, name))
    : expectedTools.every((name) => toolSucceeded(parsed, name));
  if (!observed) {
    const seen = parsed.tools.map((tool) => tool.name).join(', ') || 'none';
    problems.push(`tools ${expectedTools.join('/')} were not observed (saw ${seen})`);
  }
  const failed = failedTools(parsed);
  if (failed.length > 0) problems.push(`tools failed: ${failed.join(', ')}`);
  if (testCase.verify.text && !parsed.text.includes(testCase.verify.text)) {
    problems.push(
      `final text lacks ${JSON.stringify(testCase.verify.text)}: ${JSON.stringify(parsed.text.slice(0, 160))}`,
    );
  }
  const file = testCase.verify.file;
  if (file) {
    const content = readText(directory, file.name);
    if (content === null) problems.push(`artifact ${file.name} is missing`);
    else if (file.equals != null && clean(content) !== file.equals) {
      problems.push(`artifact ${file.name} is ${JSON.stringify(clean(content))}`);
    } else if (file.contains && !content.includes(file.contains)) {
      problems.push(`artifact ${file.name} lacks ${JSON.stringify(file.contains)}`);
    }
  }
  return problems;
}

async function versionMap() {
  const log = path.join(runtime, 'logs', 'agent-versions.txt');
  const run = await runCompose(['--entrypoint', 'sh', 'claude', '-c', 'agent-versions'], {}, log);
  const versions = {};
  for (const line of run.stdout.split('\n')) {
    const value = line.trim();
    if (!value) continue;
    const version = value.match(/\d+\.\d+\.\d+(?:[-+][\w.]+)?/)?.[0] ?? value;
    if (/claude/i.test(value)) versions.claude = version;
    else if (/codex/i.test(value)) versions.codex = version;
    else if (/gemini/i.test(value)) versions.gemini = version;
    else if (/^pi\b|\bpi\s/i.test(value)) versions.pi = version;
    const piPackage = value.match(/pi-coding-agent@(\d+\.\d+\.\d+(?:[-+][\w.]+)?)/);
    if (piPackage) versions.pi = piPackage[1];
  }
  return versions;
}

async function routeRun(agent, format, key, keyID, deep = false, modelOverride = '') {
  const model = modelOverride || route(format);
  const relative = `routes/${format}${deep ? '-deep' : ''}`;
  const files = { 'hello.txt': 'bluebird\n' };
  if (deep) files['prefix.txt'] = 'deep-';
  const { directory, container } = prepare(agent, relative, files);
  const prompt = deep ? deepPrompt(agent, format) : routePrompt(agent, format);
  const before = await snapshot(agent, keyID);
  const log = path.join(runtime, 'logs', `${agent}-${format}${deep ? '-deep' : ''}.jsonl`);
  const command = commandFor(agent, prompt, model, key, container);
  if (agent === 'claude')
    command.splice(command.length - 2, 0, '--allowedTools', ...agents[agent].routeTools);
  if (agent === 'pi')
    command.splice(command.length - 1, 0, '--tools', agents[agent].routeTools.join(','));
  const run = await runCompose(command, { SAFEAGENT_KEY: key }, log);
  const parsed = parseAgent(agent, run.stdout);
  const audit = await auditAfter(agent, keyID, before);
  const expected = deep ? 'deep-bluebird' : `bluebird from ${agent}-${format}`;
  const answer = readText(directory, 'answer.txt');
  const problems = [];
  if (run.timedOut) problems.push('timeout');
  if (run.code !== 0) problems.push(`CLI exit ${run.code}: ${clean(run.stderr).slice(-240)}`);
  if (parsed.error) problems.push(`agent reported ${parsed.error}`);
  if (clean(answer) !== expected) {
    problems.push(`answer ${JSON.stringify(clean(answer))} != ${JSON.stringify(expected)}`);
  }
  problems.push(...auditProblems(audit));
  return {
    agent,
    format,
    deep,
    model,
    status: problems.length === 0 ? 'passed' : 'failed',
    duration_ms: run.duration_ms,
    exit_code: run.code,
    detail: problems.join('; '),
    answer: clean(answer),
    parsed: {
      text: parsed.text.slice(0, 240),
      tools: parsed.tools.map((tool) => tool.name),
      usage: parsed.usage,
      cost_usd: parsed.cost_usd,
    },
    audit,
  };
}

async function toolRun(agent, testCase, key, keyID, modelOverride = '') {
  const format = agents[agent].format;
  const model = modelOverride || route(format) || fallbackRoute();
  const slug = testCase.tool.replace(/[^a-z0-9]+/gi, '-').toLowerCase();
  const { directory, container } = prepare(
    agent,
    `tools/${slug}`,
    testCase.files ?? {},
    testCase.binary ?? {},
  );
  const before = await snapshot(agent, keyID);
  const log = path.join(runtime, 'logs', `${agent}-tool-${slug}.jsonl`);
  const command = toolCommand(agent, testCase, testCase.prompt, model, key, container);
  const run = await runCompose(command, { SAFEAGENT_KEY: key }, log, testCase.timeout_ms);
  const parsed = parseAgent(agent, run.stdout);
  const audit = await auditAfter(agent, keyID, before);
  const problems = verify(testCase, parsed, directory, run);
  problems.push(...auditProblems(audit));
  const status = problems.length === 0 ? 'passed' : testCase.optional ? 'skipped' : 'failed';
  return {
    agent,
    tool: testCase.tool,
    required: !testCase.optional,
    format,
    model,
    status,
    duration_ms: run.duration_ms,
    exit_code: run.code,
    detail: problems.join('; '),
    tools: parsed.tools.map((tool) => `${tool.name}${tool.ok === false ? ':error' : ''}`),
    usage: parsed.usage,
    cost_usd: parsed.cost_usd,
    parsed: {
      text: parsed.text.slice(0, 240),
      turns: parsed.turns,
    },
    audit,
  };
}

async function main() {
  fs.mkdirSync(evidence, { recursive: true });
  fs.mkdirSync(path.join(runtime, 'logs'), { recursive: true });
  await login();
  const versions = await versionMap();
  const keyIDs = {};
  const keys = await resolveKeyIDs();
  for (const [agent, label] of Object.entries(keyLabels)) {
    keyIDs[agent] = keyIDOf(agent) || (keys.find((entry) => entry.label === label)?.id ?? '');
    if (!keyIDs[agent]) throw new Error(`no key id for ${agent}; rerun make lab-setup`);
  }

  const routeRuns = [];
  const toolRuns = [];
  for (const agent of Object.keys(agents)) {
    const key = keyOf(agent);
    const keyID = keyIDs[agent];
    if (!key) throw new Error(`${agents[agent].keyEnv} is required`);
    for (const format of formats) {
      if (!route(format)) {
        routeRuns.push({ agent, format, status: 'skipped', detail: 'no route' });
        continue;
      }
      const run = await routeRun(agent, format, key, keyID);
      routeRuns.push(run);
      console.log(
        `${run.status === 'passed' ? 'PASS' : 'FAIL'} route ${agent}->${format} ${run.duration_ms} ms ${run.detail}`,
      );
    }
    const native = agents[agent].format;
    const nativeModel = route(native) || fallbackRoute();
    if (nativeModel) {
      const run = await routeRun(agent, native, key, keyID, true, nativeModel);
      routeRuns.push(run);
      console.log(
        `${run.status === 'passed' ? 'PASS' : 'FAIL'} deep ${agent}->${native} ${run.duration_ms} ms ${run.detail}`,
      );
    } else {
      routeRuns.push({
        agent,
        format: native,
        deep: true,
        status: 'skipped',
        detail: 'no native or fallback route is available',
      });
    }

    if (!nativeModel) {
      for (const testCase of toolCases[agent]) {
        toolRuns.push({
          agent,
          tool: testCase.tool,
          required: !testCase.optional,
          status: 'skipped',
          detail: 'no native or fallback route is available',
          tools: [],
        });
      }
      continue;
    }
    for (const testCase of toolCases[agent]) {
      const run = await toolRun(agent, testCase, key, keyID, nativeModel);
      toolRuns.push(run);
      console.log(
        `${run.status === 'passed' ? 'PASS' : run.status === 'failed' ? 'FAIL' : 'SKIP'} tool ${agent}/${testCase.tool} ${run.duration_ms} ms ${run.detail}`,
      );
    }
  }

  const summary = {
    route_passed: routeRuns.filter((run) => run.status === 'passed').length,
    route_failed: routeRuns.filter((run) => run.status === 'failed').length,
    route_skipped: routeRuns.filter((run) => run.status === 'skipped').length,
    route_required_skipped: routeRuns.filter((run) => !run.deep && run.status === 'skipped').length,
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
  };
  const agentSummaries = {};
  for (const agent of Object.keys(agents)) {
    const routes = routeRuns.filter((run) => run.agent === agent);
    const tools = toolRuns.filter((run) => run.agent === agent);
    agentSummaries[agent] = {
      version: versions[agent] ?? '',
      route: route(agents[agent].format) ?? fallbackRoute() ?? '',
      route_passed: routes.filter((run) => run.status === 'passed').length,
      route_failed: routes.filter((run) => run.status === 'failed').length,
      route_total: routes.length,
      required_tool_passed: tools.filter((run) => run.required && run.status === 'passed').length,
      required_tool_failed: tools.filter((run) => run.required && run.status === 'failed').length,
      required_tool_total: tools.filter((run) => run.required).length,
      optional_tool_passed: tools.filter((run) => !run.required && run.status === 'passed').length,
      optional_tool_total: tools.filter((run) => !run.required).length,
    };
  }
  const report = {
    suite: 'agents',
    started_at: new Date(startedAt).toISOString(),
    duration_ms: Date.now() - startedAt,
    approval_mode: process.env.SAFEAGENT_AGENT_APPROVAL_MODE ?? 'manual',
    versions,
    routes: Object.fromEntries(
      Object.keys(agents).map((agent) => [agent, route(agents[agent].format) ?? '']),
    ),
    summary,
    agents: agentSummaries,
    route_runs: routeRuns,
    tool_runs: toolRuns,
    excluded: excludedTools,
    passed: summary.route_passed + summary.tool_passed,
    failed: summary.route_failed + summary.tool_failed,
    skipped: summary.route_skipped + summary.tool_skipped,
    failures: [
      ...routeRuns
        .filter((run) => run.status === 'failed')
        .map((run) => `route ${run.agent}->${run.format}: ${run.detail}`),
      ...toolRuns
        .filter((run) => run.status === 'failed')
        .map((run) => `tool ${run.agent}/${run.tool}: ${run.detail}`),
    ],
  };
  fs.writeFileSync(path.join(evidence, 'agents.json'), `${JSON.stringify(report, null, 2)}\n`);
  fs.mkdirSync(path.join(runtime, 'agents'), { recursive: true });
  fs.writeFileSync(
    path.join(runtime, 'agents', 'report.json'),
    `${JSON.stringify(report, null, 2)}\n`,
  );
  console.log(
    `\n${summary.route_passed} routes, ${summary.tool_passed} tools passed; ${summary.tool_failed} tools failed, ${summary.optional_tool_skipped} optional skipped`,
  );
  if (report.failed > 0) process.exit(1);
}

main().catch((error) => {
  console.error(error instanceof Error ? error.stack : String(error));
  process.exit(1);
});
