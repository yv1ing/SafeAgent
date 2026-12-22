import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { renderScript, supportsFork } from './command.mjs';
import { auditProblems, newCalls, sessionEvidence, summarizeCalls } from './exec.mjs';
import { turnMetrics } from './execute.mjs';

function render(turns) {
  return renderScript({
    agent: 'agy',
    scenario: { turns },
    model: 'lab-gemini',
    key: 'lab-key',
    sessionId: 'generated-session',
    container: '/workspace/scenario',
  });
}

test('Agy creates the first turn conversation and resumes it afterwards', () => {
  const script = render(['first', 'second']);
  const lines = script.split('\n');
  const first = lines.find((line) => line.includes('turn-01.jsonl'));
  const second = lines.find((line) => line.includes('turn-02.jsonl'));
  assert.ok(!first.includes('--conversation'));
  assert.ok(script.includes('AGY_CONVERSATION=$(jq -r'));
  assert.ok(second.includes('--conversation "$AGY_CONVERSATION"'));
  assert.ok(!script.includes('generated-session'));
});

test('Agy single-turn scenarios start no conversation', () => {
  const script = render(['only']);
  assert.ok(!script.includes('--conversation'));
  assert.ok(!script.includes('AGY_CONVERSATION'));
});

test('a failed CLI turn survives a later successful turn', (t) => {
  const cwd = fs.mkdtempSync(path.join(os.tmpdir(), 'safeagent-turn-'));
  t.after(() => fs.rmSync(cwd, { recursive: true, force: true }));
  fs.writeFileSync(path.join(cwd, 'run.sh'), render(['first', 'second']));
  fs.writeFileSync(
    path.join(cwd, 'agy'),
    '#!/bin/sh\nif [ -e turn-01.status ]; then exit 0; fi\nexit 7\n',
    { mode: 0o700 },
  );
  for (const turn of ['01', '02']) fs.writeFileSync(path.join(cwd, `prompt-${turn}.txt`), 'test');
  const run = spawnSync('sh', ['run.sh'], { cwd, env: { PATH: cwd + ':' + process.env.PATH } });
  assert.equal(run.status, 7);
  assert.equal(fs.readFileSync(path.join(cwd, 'turn-02.status'), 'utf8').trim(), '0');
});

test('long-session input includes cached tokens once and counts links within the run', async (t) => {
  const cwd = fs.mkdtempSync(path.join(os.tmpdir(), 'safeagent-metrics-'));
  t.after(() => fs.rmSync(cwd, { recursive: true, force: true }));
  fs.writeFileSync(path.join(cwd, 'turn-01.start'), '1000');
  fs.writeFileSync(path.join(cwd, 'turn-01.end'), '2000');
  const generation = {
    operation: 'generation',
    created_at: new Date(1500).toISOString(),
    client_format: 'anthropic_messages',
    input_tokens: 80000,
    cache_read_tokens: 60000,
    task_id: 'one',
  };
  const calls = [
    { ...generation, id: 'a', parent_call_id: 'outside' },
    { ...generation, id: 'b', parent_call_id: 'a', input_tokens: 90000 },
    { ...generation, id: 'c', operation: 'count_tokens', task_id: 'two', input_tokens: 120000 },
  ];
  const metrics = turnMetrics(calls, cwd, 1);
  assert.equal(metrics.peak, 90000);
  assert.equal(metrics.cumulative, 170000);
  const proposal = {
    id: 'p',
    model_call_id: 'a',
    execution: 'client',
    tool_call_id: 'same',
    result_id: 'r',
  };
  const result = {
    id: 'r',
    model_call_id: 'b',
    status: 'matched',
    matched_tool_call_id: 'p',
    tool_call_id: 'same',
  };
  const audit = await sessionEvidence(calls, async () => ({
    assignments: [
      { call_id: 'a', parent_call_id: 'outside' },
      { call_id: 'b', parent_call_id: 'a' },
      { call_id: 'outside', parent_call_id: 'a' },
    ],
    tool_calls: [proposal, { ...proposal, id: 'other', result_id: 'old' }],
    tool_results: [
      result,
      { ...result, id: 'old', model_call_id: 'outside', matched_tool_call_id: 'other' },
      { ...result, id: 'repeat', matched_tool_call_id: 'other', status: 'unmatched' },
    ],
  }));
  assert.deepEqual(audit, {
    generations: 2,
    tasks: 1,
    assigned: 2,
    linked: 1,
    unresolved: 0,
    proposals: 2,
    matched: 1,
  });
  for (const mismatch of [
    { id: 'another-result' },
    { matched_tool_call_id: 'another-proposal' },
    { tool_call_id: 'another-wire-id' },
    { status: 'duplicate' },
  ]) {
    const incomplete = await sessionEvidence(calls, async () => ({
      assignments: [{ call_id: 'b', parent_call_id: 'a', unresolved: true }],
      tool_calls: [proposal],
      tool_results: [{ ...result, ...mismatch }],
    }));
    assert.equal(incomplete.matched, 0);
    assert.equal(incomplete.linked, 0);
    assert.equal(incomplete.unresolved, 1);
    assert.equal(incomplete.assigned, 1);
  }
});

test('each agent script renders its resume, fork and option flags', () => {
  const base = {
    scenario: {
      turns: ['one', 'two'],
      forkAt: 2,
      forkPrompt: 'fork',
      options: {
        tools: ['Read'],
        reasoning: 'claude',
        hook: true,
        compaction: 'claude',
        structured: true,
        schema: { type: 'object' },
        mcp: 'claude',
      },
    },
    model: 'lab-model',
    key: 'lab-key',
    sessionId: 'session-1',
    container: '/workspace/case',
  };
  const claude = renderScript({ ...base, agent: 'claude' });
  assert.ok(claude.includes("--session-id 'session-1'"));
  assert.ok(claude.includes("--resume 'session-1'"));
  assert.ok(claude.includes('--fork-session'));
  assert.ok(claude.includes('--include-hook-events'));
  assert.ok(claude.includes('--dangerously-skip-permissions') === false);
  const codex = renderScript({
    ...base,
    agent: 'codex',
    scenario: {
      turns: ['one', 'two'],
      forkAt: 2,
      forkPrompt: 'fork',
      options: { mcp: 'codex', image: 'codex', structured: true },
    },
  });
  assert.ok(codex.includes('codex exec resume'));
  assert.ok(codex.includes('codex exec fork'));
  assert.ok(codex.includes('--image=color.png'));
  assert.ok(codex.includes('/workspace/case/mcp/lab-server.mjs'));
  const pi = renderScript({
    ...base,
    agent: 'pi',
    scenario: {
      turns: ['one', 'two'],
      forkAt: 2,
      forkPrompt: 'fork',
      options: { approval: true, tools: ['Read'] },
    },
  });
  assert.ok(pi.includes('--session session.jsonl'));
  assert.ok(pi.includes('--fork session.jsonl'));
  assert.ok(pi.includes("--tools 'read'"));
  assert.equal(supportsFork('claude'), true);
  assert.equal(supportsFork('codex'), true);
  assert.equal(supportsFork('pi'), true);
  assert.equal(supportsFork('agy'), false);
});

test('call pagination follows cursors and stops at the snapshot', async () => {
  const requests = [];
  const pages = [
    {
      items: [{ id: 'c3' }, { id: 'c2' }],
      next: { before: 't2', before_id: 'c2' },
    },
    { items: [{ id: 'c1' }, { id: 'old' }] },
  ];
  const calls = await newCalls('key_1', new Set(['old']), async (path) => {
    requests.push(path);
    return pages.shift();
  });
  assert.deepEqual(
    calls.map((call) => call.id),
    ['c3', 'c2', 'c1'],
  );
  assert.equal(requests.length, 2);
  assert.ok(requests[1].includes('before_id=c2'));

  await assert.rejects(
    () =>
      newCalls('key_1', new Set(), async () => ({
        items: [],
        next: { before: 't1', before_id: '' },
      })),
    /100 pages/,
  );
  await assert.rejects(
    () => newCalls('key_1', new Set(), async () => ({ items: [], next: { before: 't1' } })),
    /incomplete cursor/,
  );
});

test('call summaries and audit problems surface failures', () => {
  const calls = [
    {
      id: 'a',
      operation: 'generation',
      state: 'completed',
      outcome: 'ok',
      usage_known: true,
      stream: true,
      client_format: 'openai_chat',
      model: 'gpt',
      duration_ms: 10,
      input_tokens: 5,
      output_tokens: 2,
      attempts: 1,
    },
    {
      id: 'b',
      operation: 'generation',
      state: 'failed',
      outcome: 'upstream_error',
      usage_known: false,
      client_format: 'openai_chat',
      model: 'other',
      duration_ms: 20,
      attempts: 2,
    },
  ];
  const summary = summarizeCalls(calls);
  assert.equal(summary.calls, 2);
  assert.equal(summary.completed, 1);
  assert.equal(summary.failed, 1);
  assert.equal(summary.max_attempts, 2);
  assert.equal(summary.input_tokens, 5);
  assert.equal(summary.duration_p50_ms, 10);
  const problems = auditProblems(summary, { format: 'openai_responses', model: 'gpt' });
  assert.ok(problems.some((problem) => problem.includes('failed')));
  assert.ok(problems.some((problem) => problem.includes('retried')));
  assert.ok(problems.some((problem) => problem.includes('openai_responses')));
});
