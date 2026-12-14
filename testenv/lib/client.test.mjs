import assert from 'node:assert/strict';
import test from 'node:test';

Object.assign(process.env, {
  SAFEAGENT_MATRIX_KEY: 'fixture',
  SAFEAGENT_PROJECT: 'fixture',
  SAFEAGENT_ADMIN_PASSWORD: 'fixture',
  SAFEAGENT_LAB_FORMATS: 'chat responses messages gemini',
});
const { parseResponse } = await import('./client.mjs');

test('a Chat stream index cannot substitute for a tool call ID', () => {
  const frame = (call) =>
    `data: ${JSON.stringify({ choices: [{ delta: { tool_calls: [call] } }] })}\n\n`;
  const first = frame({ index: 0, function: { name: 'read' } });
  const last = frame({ index: 0, id: 'call_1', function: { arguments: '{}' } });
  assert.equal(parseResponse('chat', first, true).toolCalls[0].id, undefined);
  assert.deepEqual(parseResponse('chat', first + last, true).toolCalls, [
    { name: 'read', id: 'call_1', arguments: '{}' },
  ]);
});

test('a Responses item ID cannot substitute for call_id in a function result', () => {
  const output = (call_id) =>
    JSON.stringify({ output: [{ type: 'function_call', id: 'fc_1', name: 'read', call_id }] });
  assert.equal(parseResponse('responses', output(), false).toolCalls[0].id, undefined);
  assert.equal(parseResponse('responses', output('call_1'), false).toolCalls[0].id, 'call_1');
});
