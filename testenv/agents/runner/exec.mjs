// Host-side plumbing shared by every scenario: workspace preparation, one container run, console
// snapshots and the call aggregate used by the audit assertions.
import { spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import process from 'node:process';
import { fileURLToPath } from 'node:url';

export const root = path.join(path.dirname(fileURLToPath(import.meta.url)), '..', '..', '..');
export const lab = path.join(root, 'testenv');
export const runtime = path.join(lab, 'runtime');
export const evidence = path.join(root, 'build', 'lab');
export const composeFile = path.join(lab, 'docker-compose.yml');
export const base = (process.env.SAFEAGENT_BASE_URL ?? 'http://127.0.0.1:8080').replace(/\/+$/, '');
export const project = process.env.SAFEAGENT_PROJECT;
const adminPassword = process.env.SAFEAGENT_ADMIN_PASSWORD;
export const formats = (process.env.SAFEAGENT_AVAILABLE_FORMATS ?? '').split(/\s+/).filter(Boolean);
const uid = Number(process.env.SAFEAGENT_LAB_UID ?? 1000);
const gid = Number(process.env.SAFEAGENT_LAB_GID ?? 1000);
export const timeout = Number(process.env.SAFEAGENT_AGENT_TIMEOUT_MS ?? 300_000);

export function route(format) {
  return process.env[`SAFEAGENT_${format.toUpperCase()}_ROUTE`];
}

export function aliasOf(format) {
  return process.env[`SAFEAGENT_${format.toUpperCase()}_ALIAS`];
}

export function fallbackRoute() {
  return route('chat') ?? (formats.length > 0 ? route(formats[0]) : undefined);
}

export function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

export function chownTree(target) {
  if (process.getuid?.() !== 0) return;
  const stat = fs.lstatSync(target);
  fs.lchownSync(target, uid, gid);
  if (!stat.isDirectory()) return;
  for (const entry of fs.readdirSync(target)) chownTree(path.join(target, entry));
}

export function prepare(agent, relative, files = {}) {
  const directory = path.join(runtime, 'workspace', agent, relative);
  fs.rmSync(directory, { recursive: true, force: true });
  fs.mkdirSync(directory, { recursive: true });
  for (const [name, content] of Object.entries(files)) {
    const target = path.join(directory, name);
    fs.mkdirSync(path.dirname(target), { recursive: true });
    if (name.endsWith('.png')) fs.writeFileSync(target, Buffer.from(content, 'base64'));
    else fs.writeFileSync(target, content);
  }
  chownTree(path.join(runtime, 'workspace', agent));
  return { directory, container: `/workspace/${relative}` };
}

let containerSequence = 0;

export function runCompose(args, env, logPath, timeoutMs = timeout) {
  return new Promise((resolve) => {
    const started = Date.now();
    const name = `safeagent-agent-${process.pid}-${containerSequence++}`;
    const child = spawn(
      'docker',
      ['compose', '-f', composeFile, 'run', '--rm', '-T', '--name', name, ...args],
      { env: { ...process.env, ...env }, stdio: ['ignore', 'pipe', 'pipe'] },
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

export function readText(directory, name) {
  try {
    return fs.readFileSync(path.join(directory, name), 'utf8');
  } catch {
    return null;
  }
}

export function clean(value) {
  return String(value ?? '').trim();
}

export function readNumber(directory, name) {
  const value = clean(readText(directory, name));
  return value === '' ? null : Number(value);
}

let cookie = '';

export async function login() {
  const response = await fetch(`${base}/console/api/session`, {
    method: 'POST',
    headers: {
      'content-type': 'application/json',
      'X-SafeAgent-Request': '1',
      Origin: base,
    },
    body: JSON.stringify({ username: 'admin', password: adminPassword }),
  });
  if (!response.ok) throw new Error(`console login failed: HTTP ${response.status}`);
  cookie = (response.headers.get('set-cookie') ?? '').split(';')[0];
}

export async function consoleGet(pathname) {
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

export async function resolveKeyIDs(labels) {
  const keys = await consoleGet(`/projects/${project}/keys`);
  const ids = {};
  for (const [agent, label] of Object.entries(labels)) {
    ids[agent] = keys.find((entry) => entry.label === label)?.id ?? '';
  }
  return ids;
}

export async function snapshot(keyID) {
  const page = await consoleGet(`/projects/${project}/calls?agent_key_id=${keyID}&limit=100`);
  return new Set((page.items ?? []).map((call) => call.id));
}

export async function newCalls(keyID, before, get = consoleGet) {
  const calls = [];
  let path = `/projects/${project}/calls?agent_key_id=${keyID}&limit=100`;
  for (let page = 0; page < 100 && path; page += 1) {
    const response = await get(path);
    let reachedSnapshot = false;
    for (const call of response.items ?? []) {
      if (before.has(call.id)) {
        reachedSnapshot = true;
        break;
      }
      calls.push(call);
    }
    if (reachedSnapshot) return calls;
    if (!response.next) return calls;
    if (response.next.before == null || response.next.before_id == null) {
      throw new Error('call pagination returned an incomplete cursor');
    }
    const query = new URLSearchParams({
      agent_key_id: keyID,
      limit: '100',
      before: response.next.before,
      before_id: response.next.before_id,
    });
    path = `/projects/${project}/calls?${query.toString()}`;
  }
  throw new Error('call pagination did not reach the snapshot within 100 pages');
}

export async function callsSince(keyID, before) {
  let calls = [];
  for (let attempt = 0; attempt < 20; attempt++) {
    calls = await newCalls(keyID, before);
    if (calls.length > 0 && calls.every((call) => call.state !== 'running')) break;
    await sleep(250);
  }
  return calls.sort((left, right) =>
    String(left.created_at).localeCompare(String(right.created_at)),
  );
}

function percentile(values, fraction) {
  if (values.length === 0) return 0;
  const sorted = [...values].sort((left, right) => left - right);
  return sorted[Math.min(sorted.length - 1, Math.ceil(sorted.length * fraction) - 1)];
}

export async function sessionEvidence(calls, get = consoleGet) {
  const generations = calls.filter((call) => call.operation === 'generation');
  const ids = new Set(generations.map((call) => call.id));
  const tasks = new Set(generations.map((call) => call.task_id).filter(Boolean));
  const assigned = new Set();
  const proposals = new Map();
  const matched = new Set();
  let linked = 0;
  let unresolved = 0;
  for (const task of tasks) {
    const detail = await get(`/projects/${project}/tasks/${task}`);
    for (const assignment of detail.assignments) {
      if (!ids.has(assignment.call_id)) continue;
      assigned.add(assignment.call_id);
      if (assignment.unresolved) unresolved++;
      else if (ids.has(assignment.parent_call_id)) linked++;
    }
    for (const tool of detail.tool_calls) {
      if (tool.execution === 'client' && ids.has(tool.model_call_id)) proposals.set(tool.id, tool);
    }
    for (const result of detail.tool_results) {
      const tool = proposals.get(result.matched_tool_call_id);
      if (
        ids.has(result.model_call_id) &&
        result.status === 'matched' &&
        tool?.result_id === result.id &&
        tool?.tool_call_id === result.tool_call_id
      ) {
        matched.add(tool.id);
      }
    }
  }
  return {
    generations: ids.size,
    tasks: tasks.size,
    assigned: assigned.size,
    linked,
    unresolved,
    proposals: proposals.size,
    matched: matched.size,
  };
}

export function summarizeCalls(calls) {
  const unique = (values) => [...new Set(values.filter(Boolean))];
  const generations = calls.filter((call) => call.operation === 'generation');
  const durations = calls.map((call) => call.duration_ms).sort((left, right) => left - right);
  const firstTokens = calls
    .map((call) => call.first_token_ms)
    .filter((value) => value > 0)
    .sort((left, right) => left - right);
  return {
    calls: calls.length,
    call_ids: calls.map((call) => call.id),
    generation: generations.length,
    completed: calls.filter((call) => call.state === 'completed').length,
    failed: calls.filter((call) => call.state === 'failed').length,
    blocked: calls.filter((call) => call.outcome === 'blocked' || call.outcome === 'rejected')
      .length,
    input_tokens: calls.reduce((sum, call) => sum + (call.input_tokens ?? 0), 0),
    output_tokens: calls.reduce((sum, call) => sum + (call.output_tokens ?? 0), 0),
    cache_read_tokens: calls.reduce((sum, call) => sum + (call.cache_read_tokens ?? 0), 0),
    cache_write_tokens: calls.reduce((sum, call) => sum + (call.cache_write_tokens ?? 0), 0),
    redaction_values: calls.reduce((sum, call) => sum + (call.redaction_values ?? 0), 0),
    reasoning_tokens: calls.reduce((sum, call) => sum + (call.reasoning_tokens ?? 0), 0),
    findings: calls.reduce((sum, call) => sum + (call.finding_count ?? 0), 0),
    streams: generations.filter((call) => call.stream).length,
    usage_known: generations.filter((call) => call.usage_known).length,
    max_attempts: Math.max(0, ...calls.map((call) => call.attempts ?? 0)),
    formats: unique(calls.map((call) => call.client_format)),
    operations: unique(calls.map((call) => call.operation)),
    lanes: unique(calls.map((call) => call.lane)),
    purposes: unique(calls.map((call) => call.purpose)),
    models: unique(calls.map((call) => call.public_model)),
    upstream_models: unique(calls.map((call) => call.upstream_model)),
    completed_routes: generations
      .filter((call) => call.state === 'completed' && call.outcome === 'ok' && call.usage_known)
      .map(({ id, client_format, public_model, channel_id, upstream_model }) => ({
        id,
        client_format,
        public_model,
        channel_id,
        upstream_model,
      })),
    resolutions: unique(calls.map((call) => call.resolution)),
    sessions: unique(calls.map((call) => call.client_session_id)).length,
    losses: calls.flatMap((call) => call.losses ?? []),
    duration_p50_ms: percentile(durations, 0.5),
    duration_p95_ms: percentile(durations, 0.95),
    first_token_p95_ms: percentile(firstTokens, 0.95),
  };
}

export function auditProblems(audit, expected = {}) {
  const problems = [];
  if (audit.calls === 0) problems.push('the gateway recorded no call');
  if (audit.failed > 0) problems.push(`${audit.failed} gateway calls failed`);
  if (audit.blocked > 0) problems.push(`${audit.blocked} gateway calls were blocked`);
  if (audit.generation > 0 && audit.usage_known < audit.generation) {
    problems.push(`${audit.generation - audit.usage_known} generation calls have no usage`);
  }
  if (audit.max_attempts > 1) {
    problems.push(`the gateway retried the upstream ${audit.max_attempts} times`);
  }
  if (expected.format && !audit.formats.includes(expected.format)) {
    problems.push(
      `gateway did not see the ${expected.format} client format (saw ${
        audit.formats.join(', ') || 'none'
      })`,
    );
  }
  if (expected.model && !audit.models.includes(expected.model)) {
    problems.push(
      `gateway did not resolve model ${expected.model} (saw ${audit.models.join(', ') || 'none'})`,
    );
  }
  return problems;
}

export async function versionMap() {
  const log = path.join(runtime, 'logs', 'agent-versions.txt');
  const run = await runCompose(['--entrypoint', 'sh', 'claude', '-c', 'agent-versions'], {}, log);
  const versions = {};
  const packages = {};
  for (const line of run.stdout.split('\n')) {
    const value = line.trim();
    if (!value) continue;
    const packageMatch = value.match(/(@?[\w./-]+)@(\d+\.\d+\.\d+(?:[-+][\w.]+)?)/);
    if (packageMatch) packages[packageMatch[1]] = packageMatch[2];
    const version = value.match(/\d+\.\d+\.\d+(?:[-+][\w.]+)?/)?.[0] ?? '';
    if (/^claude\s/i.test(value)) versions.claude = version;
    else if (/^codex\s/i.test(value)) versions.codex = version;
    else if (/^agy\s/i.test(value)) versions.agy = version;
    else if (/^pi\s/i.test(value)) versions.pi = version;
  }
  return { versions, packages };
}
