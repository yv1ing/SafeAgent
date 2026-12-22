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

test('SSE parsing accepts CRLF and multi-line data fields', () => {
  const raw =
    'data: {"choices":[{"delta":\r\ndata: {"content":"hi"}}]}\r\n\r\n' + 'data: [DONE]\r\n\r\n';
  const parsed = parseResponse('chat', raw, true);
  assert.equal(parsed.text, 'hi');
  assert.equal(parsed.done, true);
  assert.equal(parsed.error, '');
});

test('a Gemini stream is not done until a terminal finish reason arrives', () => {
  const partial = `data: ${JSON.stringify({ candidates: [{ content: { parts: [{ text: 'hel' }] } }] })}\n\n`;
  const parsed = parseResponse('gemini', partial, true);
  assert.equal(parsed.text, 'hel');
  assert.equal(parsed.done, false);
  assert.equal(parsed.finish, '');
  const complete =
    partial + `data: ${JSON.stringify({ candidates: [{ finishReason: 'STOP' }] })}\n\n`;
  assert.equal(parseResponse('gemini', complete, true).done, true);
  assert.equal(parseResponse('gemini', complete, true).finish, 'STOP');
});

test('Responses custom tool calls keep their name and identity in both modes', () => {
  const item = {
    id: 'ctc_1',
    type: 'custom_tool_call',
    call_id: 'call_1',
    name: 'apply_patch',
    input: 'patch',
  };
  const stream = `data: ${JSON.stringify({ type: 'response.output_item.done', item })}\n\ndata: ${JSON.stringify({ type: 'response.completed', response: { status: 'completed' } })}\n\n`;
  const streamed = parseResponse('responses', stream, true);
  assert.deepEqual(streamed.toolCalls, [{ id: 'call_1', name: 'apply_patch', arguments: 'patch' }]);
  const json = parseResponse(
    'responses',
    JSON.stringify({ status: 'completed', output: [item] }),
    false,
  );
  assert.deepEqual(json.toolCalls, [{ id: 'call_1', name: 'apply_patch', arguments: 'patch' }]);
  const withoutCall = parseResponse(
    'responses',
    JSON.stringify({ status: 'completed', output: [{ ...item, call_id: undefined }] }),
    false,
  );
  assert.equal(withoutCall.toolCalls[0].id, 'ctc_1');
  assert.equal(withoutCall.toolCalls[0].name, 'apply_patch');
});

test('a streamed Responses function call still requires call_id', () => {
  const frame = (item) =>
    `data: ${JSON.stringify({ type: 'response.output_item.done', item })}\n\n` +
    `data: ${JSON.stringify({ type: 'response.completed', response: { status: 'completed' } })}\n\n`;
  const call = { type: 'function_call', id: 'fc_1', name: 'read', arguments: '{}' };
  assert.equal(parseResponse('responses', frame(call), true).toolCalls[0].id, undefined);
  assert.equal(
    parseResponse('responses', frame({ ...call, call_id: 'call_1' }), true).toolCalls[0].id,
    'call_1',
  );
});
