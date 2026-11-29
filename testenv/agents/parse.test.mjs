import assert from 'node:assert/strict';
import test from 'node:test';
import { failedTools, toolSucceeded } from './parse.mjs';
import { parseClaude, parseCodex, parseGemini, parsePi } from './parse.mjs';

const line = (value) => `${JSON.stringify(value)}\n`;

test('Claude stream-json exposes tool results, usage and cost', () => {
  const raw =
    line({ type: 'system', subtype: 'init', model: 'lab-messages' }) +
    line({
      type: 'assistant',
      message: {
        content: [{ type: 'tool_use', id: 'toolu_1', name: 'Read', input: { file_path: 'x' } }],
        usage: { input_tokens: 10, output_tokens: 2 },
      },
    }) +
    line({
      type: 'user',
      message: {
        content: [
          { type: 'tool_result', tool_use_id: 'toolu_1', content: 'READ_OK', is_error: false },
        ],
      },
    }) +
    line({
      type: 'result',
      subtype: 'success',
      result: 'READ_OK',
      total_cost_usd: 0.01,
      num_turns: 2,
      duration_ms: 1200,
      usage: { input_tokens: 10, output_tokens: 2 },
    });
  const parsed = parseClaude(raw);
  assert.equal(parsed.text, 'READ_OK');
  assert.equal(parsed.tools[0].name, 'Read');
  assert.equal(parsed.tools[0].ok, true);
  assert.equal(parsed.usage.input_tokens, 10);
  assert.equal(parsed.cost_usd, 0.01);
  assert.equal(parsed.turns, 2);
  assert.equal(parsed.models[0], 'lab-messages');
});

test('Codex JSON maps command and patch items to built-in tools', () => {
  const raw =
    line({ type: 'thread.started', thread_id: 'thread_1' }) +
    line({
      type: 'item.completed',
      item: { id: 'item_1', type: 'command_execution', status: 'completed', exit_code: 0 },
    }) +
    line({
      type: 'item.completed',
      item: { id: 'item_2', type: 'file_change', status: 'completed' },
    }) +
    line({ type: 'item.completed', item: { id: 'item_3', type: 'agent_message', text: 'done' } }) +
    line({
      type: 'turn.completed',
      usage: { input_tokens: 7, output_tokens: 3 },
    });
  const parsed = parseCodex(raw);
  assert.equal(parsed.text, 'done');
  assert.deepEqual(
    parsed.tools.map((tool) => tool.name),
    ['shell_command', 'apply_patch'],
  );
  assert.equal(parsed.usage.input_tokens, 7);
});

test('an explicitly failed tool is not counted as available', () => {
  const raw = line({
    type: 'item.completed',
    item: { id: 'item_1', type: 'command_execution', status: 'failed', exit_code: 1 },
  });
  const parsed = parseCodex(raw);
  assert.equal(toolSucceeded(parsed, 'shell_command'), false);
  assert.deepEqual(failedTools(parsed), ['shell_command']);
});

test('Gemini stream-json exposes tool_use/tool_result and assistant deltas', () => {
  const raw =
    line({ type: 'init', model: 'lab-gemini' }) +
    line({ type: 'message', role: 'assistant', content: 'A', delta: true }) +
    line({ type: 'message', role: 'assistant', content: 'B', delta: true }) +
    line({ type: 'tool_use', tool_name: 'read_file', tool_id: 'read_1', parameters: {} }) +
    line({ type: 'tool_result', tool_id: 'read_1', status: 'success', output: 'OK' }) +
    line({ type: 'result', status: 'success', stats: { input_tokens: 4, output_tokens: 1 } });
  const parsed = parseGemini(raw);
  assert.equal(parsed.text, 'AB');
  assert.equal(parsed.tools[0].name, 'read_file');
  assert.equal(parsed.tools[0].ok, true);
  assert.equal(parsed.usage.total_tokens, 5);
});

test('Pi JSON mode exposes tool execution and message usage', () => {
  const raw =
    line({ type: 'tool_execution_start', toolCallId: 'call_1', toolName: 'read', args: {} }) +
    line({
      type: 'tool_execution_end',
      toolCallId: 'call_1',
      toolName: 'read',
      isError: false,
      result: 'OK',
    }) +
    line({
      type: 'message_end',
      message: {
        role: 'assistant',
        content: [{ type: 'text', text: 'done' }],
        model: 'lab-chat',
        usage: { input: 2, output: 1 },
      },
    });
  const parsed = parsePi(raw);
  assert.equal(parsed.text, 'done');
  assert.equal(parsed.tools[0].name, 'read');
  assert.equal(parsed.usage.input_tokens, 2);
});
