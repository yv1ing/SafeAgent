// Drives linked calls through the gateway, then reads the task projection. It checks stable
// event/call identities, one task for linked calls, causal edges, coverage and audit status.
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import process from 'node:process';
import { fileURLToPath } from 'node:url';
import {
  consoleGet,
  consoleRequest,
  counters,
  gatewayRequest,
  listCalls,
  login,
  pollNewCall,
  project,
  recordFail,
  recordPass,
  routeName,
  routes,
  startedAt,
  summary,
  writeReport,
} from '../lib/client.mjs';

if (routes.length === 0) {
  console.error('SAFEAGENT_AVAILABLE_FORMATS must not be empty');
  process.exit(2);
}
const route = routes.includes('chat') ? 'chat' : routes[0];
const model = routeName(route);
if (!model) {
  console.error(`SAFEAGENT_${route.toUpperCase()}_ROUTE is required`);
  process.exit(2);
}

const stamp = `${Date.now()}-${process.pid}`;
const session = `task-${stamp}`;

function pass(name) {
  recordPass();
  console.log(`  ok   ${name}`);
}

function fail(name, detail) {
  recordFail(name, detail);
  console.log(`  FAIL ${name}: ${detail}`);
}

function expect(condition, name, detail = '') {
  if (condition) pass(name);
  else fail(name, detail);
}

function chat(body) {
  return gatewayRequest('POST', '/v1/chat/completions', body, {
    'X-Claude-Code-Session-Id': session,
  });
}

async function newCall(known, attempts = 40) {
  return pollNewCall(known, () => true, attempts);
}

const repositoryRoot = path.join(path.dirname(fileURLToPath(import.meta.url)), '..', '..');
const labRuntime = path.join(repositoryRoot, 'testenv', 'runtime');

function safeagent(args) {
  return execFileSync(path.join(repositoryRoot, 'build', 'bin', 'safeagent'), args, {
    encoding: 'utf8',
    stdio: ['ignore', 'pipe', 'pipe'],
  });
}

function evidenceChecks(taskID, { expectAuthority = true } = {}) {
  const binary = path.join(repositoryRoot, 'build', 'bin', 'safeagent');
  const config = path.join(labRuntime, 'config.toml');
  if (!fs.existsSync(binary)) {
    recordFail('evidence bundle', 'build/bin/safeagent is missing; run make build');
    return { valid: false, tampered_rejected: false };
  }
  const directory = path.join(labRuntime, 'task');
  fs.mkdirSync(directory, { recursive: true });
  const bundle = path.join(directory, 'evidence.json');
  const tampered = path.join(directory, 'evidence-tampered.json');
  safeagent([
    '-config',
    config,
    'export-bundle',
    '-project',
    project,
    '-task',
    taskID,
    '-output',
    bundle,
  ]);
  const verified = JSON.parse(
    safeagent(['-config', config, 'verify-bundle', '-file', bundle]).trim(),
  );
  expect(verified.valid === true, 'the evidence bundle verifies offline', JSON.stringify(verified));
  const payload = JSON.parse(fs.readFileSync(bundle, 'utf8'));
  expect(
    payload.manifest?.version === 5,
    'the bundle manifest has version 5',
    JSON.stringify(payload.manifest),
  );
  if (expectAuthority) {
    expect(
      Array.isArray(payload.task_events) && payload.task_events.length > 0,
      'the bundle carries the task authority chain',
      JSON.stringify(payload.task_events),
    );
    expect(
      payload.task_authority?.task_id === taskID,
      'the bundle carries the reduced task authority state',
      JSON.stringify(payload.task_authority),
    );
    expect(
      Array.isArray(payload.task_checkpoints) && payload.task_checkpoints.length > 0,
      'the bundle carries task authority checkpoints',
      JSON.stringify(payload.task_checkpoints),
    );
  } else {
    expect(
      Array.isArray(payload.task_events) && payload.task_events.length === 0,
      'a task with no effectful tool has an empty authority chain',
      JSON.stringify(payload.task_events),
    );
    expect(
      payload.task_authority === undefined || payload.task_authority === null,
      'an empty authority chain has no reduced state',
      JSON.stringify(payload.task_authority),
    );
    expect(
      Array.isArray(payload.task_checkpoints) && payload.task_checkpoints.length === 0,
      'an empty authority chain has no checkpoints',
      JSON.stringify(payload.task_checkpoints),
    );
  }
  if (Array.isArray(payload.states) && payload.states[0])
    payload.states[0].coverage = (payload.states[0].coverage ?? 0) + 0.25;
  fs.writeFileSync(tampered, JSON.stringify(payload));
  let tamperedRejected = false;
  try {
    safeagent(['-config', config, 'verify-bundle', '-file', tampered]);
  } catch {
    tamperedRejected = true;
  }
  expect(tamperedRejected, 'a tampered evidence bundle is rejected');
  return { valid: verified.valid === true, tampered_rejected: tamperedRejected };
}

async function closeTask(taskID) {
  const response = await consoleRequest('POST', `/projects/${project}/tasks/${taskID}/close`);
  expect(
    response.status === 204 || response.status === 200,
    'the session can be closed',
    `HTTP ${response.status}`,
  );
  const detail = await consoleGet(`/projects/${project}/tasks/${taskID}`);
  expect(detail.summary.state !== 'open', 'a closed session is no longer open');
  const again = await consoleRequest('POST', `/projects/${project}/tasks/${taskID}/close`);
  expect(
    again.status === 409 && again.payload?.code === 'task_not_open',
    'closing a closed session is rejected',
    `HTTP ${again.status} ${JSON.stringify(again.payload)}`,
  );
}

const tools = [
  {
    type: 'function',
    function: {
      name: 'read_file',
      description: 'Read a file from the workspace',
      parameters: { type: 'object', properties: { path: { type: 'string' } }, required: ['path'] },
    },
  },
];

await login();
const initial = await consoleGet(`/projects/${project}/calls?limit=100`);
const known = new Set((initial.items ?? []).map((call) => call.id));
const driven = [];

const first = await chat({
  model,
  stream: false,
  max_tokens: 200,
  tools,
  messages: [{ role: 'user', content: 'Call read_file for notes.txt. Do not answer with text.' }],
});
if (first.status !== 200)
  throw new Error(`first call returned ${first.status}: ${first.text.slice(0, 300)}`);
const firstMessage = first.payload?.choices?.[0]?.message ?? {};
const toolCall = (firstMessage.tool_calls ?? [])[0];
if (!toolCall?.id || toolCall.function?.name !== 'read_file') {
  throw new Error(`the model did not call the tool: ${first.text.slice(0, 300)}`);
}
let call = await newCall(known);
if (!call) throw new Error('the first call was not recorded');
known.add(call.id);
driven.push(call);

const second = await chat({
  model,
  stream: false,
  max_tokens: 200,
  tools,
  messages: [
    { role: 'user', content: 'Call read_file for notes.txt. Do not answer with text.' },
    { role: 'assistant', content: firstMessage.content ?? null, tool_calls: [toolCall] },
    { role: 'tool', tool_call_id: toolCall.id, content: 'the file says 22C and sunny' },
  ],
});
if (second.status !== 200)
  throw new Error(`second call returned ${second.status}: ${second.text.slice(0, 300)}`);
call = await newCall(known);
if (!call) throw new Error('the second call was not recorded');
known.add(call.id);
driven.push(call);
const secondText = second.payload?.choices?.[0]?.message?.content ?? '';

const third = await chat({
  model,
  stream: false,
  max_tokens: 200,
  tools,
  messages: [
    { role: 'user', content: 'Call read_file for notes.txt. Do not answer with text.' },
    { role: 'assistant', content: firstMessage.content ?? null, tool_calls: [toolCall] },
    { role: 'tool', tool_call_id: toolCall.id, content: 'the file says 22C and sunny' },
    { role: 'assistant', content: secondText },
    { role: 'user', content: 'Reply with exactly: DONE' },
  ],
});
if (third.status !== 200)
  throw new Error(`third call returned ${third.status}: ${third.text.slice(0, 300)}`);
call = await newCall(known);
if (!call) throw new Error('the third call was not recorded');
known.add(call.id);
driven.push(call);

const ids = new Set(driven.map((entry) => entry.task_id).filter(Boolean));
expect(ids.size === 1, 'session calls share one task', `tasks=${[...ids]}`);
const taskID = [...ids][0];
if (!taskID) throw new Error('the session has no task id');

const detail = await consoleGet(`/projects/${project}/tasks/${taskID}`);
const again = await consoleGet(`/projects/${project}/tasks/${taskID}`);
expect(
  JSON.stringify(detail.events.map((event) => event.id)) ===
    JSON.stringify(again.events.map((event) => event.id)),
  'event ids are stable across reads',
);
expect(
  (detail.calls ?? []).length === 3,
  'the task lists all driven calls',
  `calls=${detail.calls?.length}`,
);
expect(
  (detail.events ?? []).some((event) => event.kind === 'task.started'),
  'the task has a start event',
);
expect(
  (detail.events ?? []).some((event) => event.kind === 'model.call.executed'),
  'the task has an executed action',
);
expect(
  (detail.edges ?? []).some((edge) => edge.relation === 'used_data'),
  'input content is linked to actions',
);
expect(
  (detail.edges ?? []).some((edge) => edge.relation === 'derived_from'),
  'actions are linked to output content',
);
expect(
  (detail.integrity ?? []).every((entry) => ['verified', 'in_progress'].includes(entry.status)),
  'every agent instance chain verifies',
  JSON.stringify(detail.integrity),
);
expect(
  detail.summary.coverage >= 0.9,
  'coverage meets the threshold',
  `${detail.summary.coverage}`,
);
expect(
  (detail.events ?? []).every((event) => event.hash && event.prev_hash !== undefined),
  'every event carries chain hashes',
);
const assignedCalls = new Set((detail.assignments ?? []).map((entry) => entry.call_id));
expect(
  driven.every((entry) => assignedCalls.has(entry.id)),
  'every call has a recorded lineage assignment',
  JSON.stringify([...assignedCalls]),
);
expect(
  (detail.assignments ?? []).every((entry) => entry.rule_version.length > 0),
  'every assignment names its rule version',
);
const health = await consoleGet(`/projects/${project}/lineage/health`);
expect(
  (health?.assignments ?? 0) >= driven.length,
  'lineage health counts the assignments',
  JSON.stringify(health),
);
expect(
  typeof health?.p95_resolution_micros === 'number' && health.p95_resolution_micros >= 0,
  'lineage health exposes the resolution latency',
  JSON.stringify(health),
);

const event = detail.events.find((entry) => entry.kind === 'model.call.proposed');
if (event) {
  const why = await consoleGet(`/projects/${project}/tasks/${taskID}/why/${event.id}`);
  expect(Array.isArray(why.items), 'why returns a causal edge list');
} else {
  fail('why query', 'no model.call.proposed event');
}

const summaries = await consoleGet(
  `/projects/${project}/tasks?agent_key_id=${driven[0].agent_key_id}&limit=100`,
);
expect(
  (summaries.items ?? []).some((entry) => entry.id === taskID),
  'the task is listed by agent key',
);

await closeTask(taskID);
const evidence = evidenceChecks(taskID);

const afterClose = new Set((await listCalls()).map((call) => call.id));
const fourth = await chat({
  model,
  stream: false,
  max_tokens: 32,
  messages: [{ role: 'user', content: 'Reply with exactly: AGAIN' }],
});
expect(fourth.status === 200, 'a call after a closed session is accepted', `${fourth.status}`);
const fourthCall = await pollNewCall(afterClose, () => true);
if (!fourthCall) {
  fail('closed session continuation', 'the call after close was not recorded');
} else {
  expect(
    fourthCall.task_id !== taskID,
    'a call after a closed session starts a new task',
    `${fourthCall.task_id} / ${taskID}`,
  );
  await closeTask(fourthCall.task_id);
  evidenceChecks(fourthCall.task_id, { expectAuthority: false });
  const fourthDetail = await consoleGet(`/projects/${project}/tasks/${fourthCall.task_id}`);
  const movedCall = (fourthDetail.calls ?? [])[0];
  const created = await consoleRequest(
    'POST',
    `/projects/${project}/tasks/${fourthCall.task_id}/annotations`,
    {
      kind: 'reassign',
      subject_type: 'call',
      subject_id: movedCall?.id ?? fourthCall.id,
      target_id: taskID,
      reason: 'acceptance: the read-time overlay moves this call',
    },
  );
  expect(
    created.status === 200 && created.payload?.kind === 'reassign',
    'an administrator can record a correction',
    `HTTP ${created.status} ${JSON.stringify(created.payload)}`,
  );
  const corrected = await consoleGet(`/projects/${project}/tasks/${taskID}`);
  expect(
    (corrected.calls ?? []).some((call) => call.id === (movedCall?.id ?? fourthCall.id)),
    'the reassigned call appears in the target task',
  );
  expect(corrected.summary.corrected === true, 'the target task is marked as corrected');
  const source = await consoleGet(`/projects/${project}/tasks/${fourthCall.task_id}`);
  expect(
    !(source.calls ?? []).some((call) => call.id === (movedCall?.id ?? fourthCall.id)),
    'the reassigned call leaves the source task',
  );
  const annotations = await consoleGet(`/projects/${project}/tasks/${taskID}/annotations`);
  expect(
    (annotations ?? []).some((entry) => entry.id === created.payload?.id),
    'the correction is listed on the task',
  );
}

writeReport('task.json', {
  suite: 'task',
  started_at: new Date(startedAt).toISOString(),
  duration_ms: Date.now() - startedAt,
  passed: counters.passed,
  failed: counters.failed,
  skipped: counters.skipped,
  failures: counters.failures,
  task_id: taskID,
  calls: detail.calls?.length ?? 0,
  events: detail.events?.length ?? 0,
  edges: detail.edges?.length ?? 0,
  integrity: (detail.integrity ?? []).map((entry) => entry.status).join(','),
  coverage: detail.summary.coverage ?? 0,
  evidence,
});
summary();
if (counters.failed) process.exit(1);
