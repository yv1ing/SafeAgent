// Replay a transcript across sessions, then repeat one result value without any history.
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
const reference = `artifact_${stamp}.txt`;
const prompt = `Call read_file once with path "notes_${stamp}.txt". After the tool result, answer DONE.`;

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

function chat(body, sessionID = session) {
  return gatewayRequest('POST', '/v1/chat/completions', body, {
    'X-Claude-Code-Session-Id': sessionID,
  });
}

async function newCall(known, sessionID = session) {
  const call = await pollNewCall(
    known,
    (item) => item.client_session_id === sessionID && item.state !== 'running',
    40,
  );
  if (call) {
    if (!call.task_id || call.outcome !== 'ok' || call.state !== 'completed')
      throw new Error(`incomplete call ${call.id}`);
    known.add(call.id);
  }
  return call;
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
  const directory = path.join(labRuntime, 'task', taskID);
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
  messages: [{ role: 'user', content: prompt }],
});
if (first.status !== 200)
  throw new Error(`first call returned ${first.status}: ${first.text.slice(0, 300)}`);
const firstMessage = first.payload?.choices?.[0]?.message ?? {};
const toolCall = (firstMessage.tool_calls ?? [])[0];
if (
  firstMessage.tool_calls?.length !== 1 ||
  !toolCall?.id ||
  toolCall.function?.name !== 'read_file'
) {
  throw new Error(`the model did not call the tool: ${first.text.slice(0, 300)}`);
}
let call = await newCall(known);
if (!call) throw new Error('the first call was not recorded');
driven.push(call);

const messages = [
  { role: 'user', content: prompt },
  { role: 'assistant', content: firstMessage.content ?? null, tool_calls: [toolCall] },
  { role: 'tool', tool_call_id: toolCall.id, content: JSON.stringify({ reference }) },
];
const second = await chat({ model, stream: false, max_tokens: 200, messages });
if (second.status !== 200)
  throw new Error(`second call returned ${second.status}: ${second.text.slice(0, 300)}`);
call = await newCall(known);
if (!call) throw new Error('the second call was not recorded');
driven.push(call);
const secondText = second.payload?.choices?.[0]?.message?.content ?? '';

if (!secondText) throw new Error('missing assistant reply after tool result');
messages.push(
  { role: 'assistant', content: secondText },
  { role: 'user', content: 'Reply with exactly: DONE' },
);
const resumed = session + '-resumed';
const third = await chat({ model, stream: false, max_tokens: 200, messages }, resumed);
if (third.status !== 200)
  throw new Error(`third call returned ${third.status}: ${third.text.slice(0, 300)}`);
call = await newCall(known, resumed);
if (!call) throw new Error('the third call was not recorded');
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
  detail.integrity.length > 0 &&
    detail.integrity.every((entry) => ['verified', 'in_progress'].includes(entry.status)),
  'every agent instance chain verifies',
  JSON.stringify(detail.integrity),
);
expect(
  detail.summary.coverage_threshold > 0 &&
    detail.summary.coverage >= detail.summary.coverage_threshold,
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
  expect(
    why.items.some(
      (edge) =>
        edge.relation === 'used_data' &&
        edge.event_id === event.id &&
        edge.dst === event.action_id &&
        event.inputs.includes(edge.src),
    ),
    'why returns the proposed action and its request',
  );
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

const sourceTool = detail.tool_calls.find(
  (tool) => tool.model_call_id === driven[0].id && tool.tool_call_id === toolCall.id,
);
const result = detail.tool_results.find(
  (item) => item.matched_tool_call_id === sourceTool?.id && item.status === 'matched',
);
if (!sourceTool || !result?.result_content) throw new Error('no matched tool result');
expect(
  detail.edges.some(
    (edge) =>
      edge.relation === 'reported_result' &&
      edge.event_id === result.id &&
      edge.src === sourceTool.id &&
      edge.dst === result.result_content,
  ),
  'the tool result names the original proposal',
);
const blast = await consoleGet(
  `/projects/${project}/tasks/${taskID}/blast/${sourceTool.arguments_content}`,
);
expect(
  blast.items.some(
    (edge) => edge.relation === 'reported_result' && edge.dst === result.result_content,
  ) &&
    !blast.items.some((edge) =>
      ['tool_context', 'authorized_by', 'continuation'].includes(edge.relation),
    ),
  'blast reaches the result and stops at control relationships',
);
expect(
  driven[2].parent_call_id === driven[1].id &&
    driven[2].client_session_id !== driven[1].client_session_id,
  'the latest assistant reply continues the same task across sessions',
);

await closeTask(taskID);
const evidence = evidenceChecks(taskID);

const reply = third.payload?.choices?.[0]?.message?.content;
if (!reply) throw new Error('cannot verify a continuation without an assistant reply');
const closedSession = session + '-closed';
const fourth = await chat(
  {
    model,
    stream: false,
    max_tokens: 100,
    messages: [
      ...messages,
      { role: 'assistant', content: reply },
      { role: 'user', content: 'Reply with exactly: AGAIN' },
    ],
  },
  closedSession,
);
if (fourth.status !== 200) throw new Error(`continuation failed: HTTP ${fourth.status}`);
const fourthCall = await newCall(known, closedSession);
if (!fourthCall) throw new Error('the continuation was not recorded');
expect(
  fourthCall.task_id !== taskID,
  'a call after a closed session starts a new task',
  `${fourthCall.task_id} / ${taskID}`,
);
await closeTask(fourthCall.task_id);
evidenceChecks(fourthCall.task_id, { expectAuthority: false });
const fourthDetail = await consoleGet(`/projects/${project}/tasks/${fourthCall.task_id}`);
const probeSession = session + '-independent';
const request = {
  role: 'user',
  content: `Use read_file once with path "${reference}". After the tool result, answer DONE.`,
};
const probe = await chat(
  { model, stream: false, max_tokens: 200, tools, messages: [request] },
  probeSession,
);
const proposal = probe.payload?.choices?.[0]?.message;
const proposed = proposal?.tool_calls?.[0];
if (
  probe.status !== 200 ||
  proposal?.tool_calls?.length !== 1 ||
  !proposed?.id ||
  proposed.function?.name !== 'read_file' ||
  JSON.parse(proposed.function.arguments).path !== reference
) {
  throw new Error(
    'the upstream did not produce the requested reference, so reuse cannot be evaluated',
  );
}
const probeCall = await newCall(known, probeSession);
if (!probeCall || !probeCall.task_id || [taskID, fourthCall.task_id].includes(probeCall.task_id))
  throw new Error('a value match must keep the new task separate');
const final = await chat(
  {
    model,
    stream: false,
    max_tokens: 100,
    messages: [
      request,
      { role: 'assistant', content: proposal.content ?? null, tool_calls: [proposed] },
      { role: 'tool', tool_call_id: proposed.id, content: 'DONE' },
    ],
  },
  probeSession,
);
const finalCall = await newCall(known, probeSession);
if (final.status !== 200 || finalCall?.task_id !== probeCall.task_id)
  throw new Error('could not settle the second tool loop');
await closeTask(probeCall.task_id);
evidenceChecks(probeCall.task_id);
const readTrajectory = (id) => consoleGet(`/projects/${project}/tasks/${id}/trajectory`);
const targetDetail = await consoleGet(`/projects/${project}/tasks/${probeCall.task_id}`);
const targetTool = targetDetail.tool_calls.find(
  (tool) => tool.model_call_id === probeCall.id && tool.tool_call_id === proposed.id,
);
const eventID = targetDetail.events.find(
  (event) => event.kind === 'tool.call.proposed' && event.action_id === targetTool?.id,
)?.id;
if (!eventID || !targetTool || targetTool.lifecycle !== 'executed')
  throw new Error('the destination action has no completed tool loop');
const trajectory = await readTrajectory(taskID);
const continuation = trajectory.items.find(
  (link) =>
    link.relation === 'continuation' &&
    link.source_task_id === taskID &&
    link.task_id === fourthCall.task_id,
);
const match = trajectory.items.find(
  (link) =>
    link.relation === 'prior_result_match' &&
    link.source_task_id === taskID &&
    link.task_id === probeCall.task_id,
);
expect(
  continuation?.source_id === 'act_model_' + driven[2].id &&
    continuation?.target_id === 'act_model_' + fourthCall.id &&
    continuation.origin === 'exact',
  'closed history retains a predecessor across task boundaries',
);
expect(
  match?.source_event_id === result.id &&
    match.source_id === sourceTool.id &&
    match.event_id === eventID &&
    match.target_id === targetTool.id,
  'the earlier result and the new proposal have a directed link',
);
const sameTrajectory = async (id) =>
  JSON.stringify(await readTrajectory(id)) === JSON.stringify(trajectory);
const bidirectional =
  (await sameTrajectory(fourthCall.task_id)) && (await sameTrajectory(probeCall.task_id));
expect(
  bidirectional && !trajectory.truncated && trajectory.items.length === 2,
  'all three tasks show the same two links',
);
for (const id of [taskID, fourthCall.task_id, probeCall.task_id]) {
  const rebuilt = await consoleRequest('POST', `/projects/${project}/tasks/${id}/rebuild`);
  if (![200, 204].includes(rebuilt.status))
    throw new Error(`projection rebuild failed: HTTP ${rebuilt.status}`);
}
const stable = await sameTrajectory(probeCall.task_id);
expect(stable, 'the links and action states survive a projection rebuild');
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
const unchanged = await sameTrajectory(fourthCall.task_id);
expect(unchanged, 'a display correction preserves recorded ownership');
writeReport('task.json', {
  suite: 'task',
  started_at: new Date(startedAt).toISOString(),
  duration_ms: Date.now() - startedAt,
  passed: counters.passed,
  failed: counters.failed,
  skipped: counters.skipped,
  failures: counters.failures,
  task_id: taskID,
  calls: new Set([...driven, fourthCall, probeCall, finalCall].map((item) => item.id)).size,
  events: detail.events.length + fourthDetail.events.length + targetDetail.events.length,
  edges: detail.edges.length + fourthDetail.edges.length + targetDetail.edges.length,
  integrity: (detail.integrity ?? []).map((entry) => entry.status).join(','),
  coverage: detail.summary.coverage ?? 0,
  evidence,
  trajectory: { ...trajectory, bidirectional, stable, unchanged },
});
summary();
if (counters.failed) process.exit(1);
