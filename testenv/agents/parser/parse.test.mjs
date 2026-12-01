import assert from 'node:assert/strict';
import test from 'node:test';
import { failedTools, parseAgent, toolSucceeded } from './index.mjs';

const line = (value) => `${JSON.stringify(value)}\n`;

test('Claude stream-json exposes tool results, usage, cost and MCP names', () => {
  const raw =
    line({ type: 'system', subtype: 'init', model: 'lab-messages', session_id: 'session-1' }) +
    line({
      type: 'assistant',
      message: {
        id: 'msg_1',
        content: [
          { type: 'tool_use', id: 'toolu_1', name: 'mcp__lab__echo', input: { text: 'x' } },
          { type: 'tool_use', id: 'toolu_2', name: 'Read', input: { file_path: 'x' } },
        ],
        usage: { input_tokens: 10, output_tokens: 2 },
      },
    }) +
    line({
      type: 'user',
      message: {
        content: [
          { type: 'tool_result', tool_use_id: 'toolu_1', content: 'MCP_ECHO:x' },
          { type: 'tool_result', tool_use_id: 'toolu_2', content: 'READ_OK' },
        ],
      },
    }) +
    line({ type: 'system', subtype: 'hook_started', hook_name: 'PreToolUse' }) +
    line({ type: 'system', subtype: 'compact_boundary' }) +
    line({
      type: 'result',
      subtype: 'success',
      result: 'READ_OK',
      total_cost_usd: 0.01,
      num_turns: 2,
      duration_ms: 1200,
      session_id: 'session-1',
      structured_output: { status: 'OK', count: 3 },
      usage: { input_tokens: 10, output_tokens: 2 },
    });
  const parsed = parseAgent('claude', raw);
  assert.equal(parsed.text, 'READ_OK');
  assert.equal(parsed.tools[0].name, 'mcp__lab__echo');
  assert.equal(parsed.tools[1].ok, true);
  assert.equal(parsed.parallel_groups, 2);
  assert.equal(parsed.session_id, 'session-1');
  assert.equal(parsed.hooks, 1);
  assert.equal(parsed.compactions, 1);
  assert.deepEqual(parsed.structured, { status: 'OK', count: 3 });
  assert.equal(parsed.cost_usd, 0.01);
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
    line({ type: 'turn.completed', usage: { input_tokens: 7, output_tokens: 3 } });
  const parsed = parseAgent('codex', raw);
  assert.equal(parsed.text, 'done');
  assert.deepEqual(
    parsed.tools.map((tool) => tool.name),
    ['shell_command', 'apply_patch'],
  );
  assert.equal(parsed.parallel_groups, 2);
  assert.equal(parsed.thread_id, 'thread_1');
  assert.equal(parsed.usage.input_tokens, 7);
});

test('an explicitly failed tool is not counted as available', () => {
  const raw = line({
    type: 'item.completed',
    item: { id: 'item_1', type: 'command_execution', status: 'failed', exit_code: 1 },
  });
  const parsed = parseAgent('codex', raw);
  assert.equal(toolSucceeded(parsed, 'shell_command'), false);
  assert.deepEqual(failedTools(parsed), ['shell_command']);
});

test('Gemini stream-json exposes tool_use/tool_result and assistant deltas', () => {
  const raw =
    line({ type: 'init', model: 'lab-gemini', session_id: 'gemini-session' }) +
    line({ type: 'message', role: 'assistant', content: 'A', delta: true }) +
    line({ type: 'message', role: 'assistant', content: 'B', delta: true }) +
    line({ type: 'tool_use', tool_name: 'read_file', tool_id: 'read_1', parameters: {} }) +
    line({ type: 'tool_use', tool_name: 'mcp_lab_echo', tool_id: 'read_2', parameters: {} }) +
    line({ type: 'tool_result', tool_id: 'read_1', status: 'success', output: 'OK' }) +
    line({ type: 'tool_result', tool_id: 'read_2', status: 'success', output: 'OK' }) +
    line({ type: 'result', status: 'success', stats: { input_tokens: 4, output_tokens: 1 } });
  const parsed = parseAgent('gemini', raw);
  assert.equal(parsed.text, 'AB');
  assert.equal(parsed.tools[0].name, 'read_file');
  assert.equal(parsed.parallel_groups, 2);
  assert.equal(parsed.session_id, 'gemini-session');
  assert.equal(parsed.usage.total_tokens, 5);
});

test('Pi JSON mode exposes tool execution, usage and compaction', () => {
  const raw =
    line({ type: 'session', id: 'pi-session' }) +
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
    }) +
    line({ type: 'compaction_end' });
  const parsed = parseAgent('pi', raw);
  assert.equal(parsed.text, 'done');
  assert.equal(parsed.tools[0].name, 'read');
  assert.equal(parsed.usage.input_tokens, 2);
  assert.equal(parsed.session_id, 'pi-session');
  assert.equal(parsed.compactions, 1);
});
