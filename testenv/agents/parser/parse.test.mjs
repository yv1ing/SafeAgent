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
    line({ type: 'system', subtype: 'hook_response', hook_name: 'PreToolUse' }) +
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

test('Agy json mode exposes the conversation envelope, response and usage', () => {
  const raw = `${JSON.stringify({
    conversation_id: 'agy-conversation',
    status: 'SUCCESS',
    response: 'READ_OK',
    duration_seconds: 1.5,
    num_turns: 1,
    structured_output: { status: 'OK', count: 3 },
    usage: {
      input_tokens: 12,
      output_tokens: 4,
      thinking_tokens: 2,
      cache_read_tokens: 6,
      total_tokens: 16,
    },
  })}\n`;
  const parsed = parseAgent('agy', raw);
  assert.equal(parsed.text, 'READ_OK');
  assert.equal(parsed.session_id, 'agy-conversation');
  assert.equal(parsed.usage.total_tokens, 16);
  assert.equal(parsed.usage.reasoning_tokens, 2);
  assert.equal(parsed.usage.cache_read_tokens, 6);
  assert.equal(parsed.duration_ms, 1500);
  assert.deepEqual(parsed.structured, { status: 'OK', count: 3 });
});

test('Agy stream-json exposes init, text deltas, tool steps, usage and errors', () => {
  const raw =
    line({
      event: 'init',
      conversation_id: 'agy-session',
      init: { cwd: '/workspace', tools: ['read_file'], model: 'lab-gemini' },
    }) +
    line({
      event: 'step_update',
      step_update: {
        conversation_id: 'agy-session',
        step_index: 0,
        state: 'ACTIVE',
        step_type: 'agent_response',
        text_delta: 'A',
      },
    }) +
    line({
      event: 'step_update',
      step_update: {
        conversation_id: 'agy-session',
        step_index: 0,
        state: 'DONE',
        step_type: 'agent_response',
        text_delta: 'B',
      },
    }) +
    line({
      event: 'step_update',
      step_update: {
        conversation_id: 'agy-session',
        step_index: 1,
        state: 'DONE',
        step_type: 'tool',
        tool_info: { name: 'read_file', parameters: { path: 'x' }, output: 'READ_OK' },
      },
    }) +
    line({
      event: 'step_update',
      step_update: {
        conversation_id: 'agy-session',
        step_index: 2,
        state: 'DONE',
        step_type: 'tool',
        tool_info: { name: 'run_command', parameters: {}, error: { message: 'denied' } },
      },
    }) +
    line({
      event: 'result',
      result: {
        conversation_id: 'agy-session',
        status: 'ERROR',
        response: 'done',
        error: 'tool failed',
        duration_seconds: 2,
        num_turns: 1,
        usage: { input_tokens: 9, output_tokens: 3, total_tokens: 12 },
      },
    });
  const parsed = parseAgent('agy', raw);
  assert.equal(parsed.text, 'done');
  assert.equal(parsed.session_id, 'agy-session');
  assert.deepEqual(
    parsed.tools.map((tool) => tool.name),
    ['read_file', 'run_command'],
  );
  assert.equal(parsed.tools[0].ok, true);
  assert.equal(parsed.tools[1].ok, false);
  assert.equal(parsed.parallel_groups, 2);
  assert.equal(parsed.usage.input_tokens, 9);
  assert.equal(parsed.models[0], 'lab-gemini');
  assert.equal(parsed.error, 'tool failed');
  assert.equal(parsed.duration_ms, 2000);
});

test('Agy MCP calls resolve to the server tool name', () => {
  const raw =
    line({
      event: 'step_update',
      step_update: {
        conversation_id: 'agy-session',
        step_index: 1,
        state: 'DONE',
        step_type: 'tool',
        tool_info: {
          name: 'call_mcp_tool',
          parameters: { ServerName: 'lab', ToolName: 'echo', Arguments: { text: 'x' } },
          output: 'MCP_ECHO:x',
        },
      },
    }) + line({ event: 'result', result: { conversation_id: 'agy-session', status: 'SUCCESS' } });
  const parsed = parseAgent('agy', raw);
  assert.equal(parsed.tools[0].name, 'mcp__lab__echo');
  assert.equal(parsed.tools[0].ok, true);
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

test('CLI lifecycle events do not duplicate tools or hooks', () => {
  const claude = parseAgent(
    'claude',
    line({ type: 'system', subtype: 'hook_started', hook_name: 'PreToolUse' }) +
      line({ type: 'system', subtype: 'hook_response', hook_name: 'PreToolUse' }) +
      line({
        type: 'assistant',
        message: { id: 'm1', content: [{ type: 'tool_use', name: 'Read', input: {} }] },
      }) +
      line({
        type: 'user',
        message: { content: [{ type: 'tool_result', content: 'ok' }] },
      }),
  );
  assert.equal(claude.hooks, 1);
  assert.deepEqual(
    claude.tools.map((tool) => tool.ok),
    [true],
  );

  const codex = parseAgent(
    'codex',
    line({
      type: 'item.started',
      item: { id: 'i1', type: 'command_execution', status: 'in_progress' },
    }) +
      line({
        type: 'item.completed',
        item: { id: 'i1', type: 'command_execution', status: 'completed', exit_code: 0 },
      }),
  );
  assert.equal(codex.tools.length, 1);
  assert.equal(codex.tools[0].ok, true);
  assert.equal(codex.parallel_groups, 1);
  assert.equal(toolSucceeded(codex, 'shell_command'), true);

  const pendingCodex = parseAgent(
    'codex',
    line({
      type: 'item.started',
      item: { id: 'i2', type: 'command_execution', status: 'in_progress' },
    }),
  );
  assert.equal(toolSucceeded(pendingCodex, 'shell_command'), false);

  const agy = parseAgent(
    'agy',
    line({
      event: 'step_update',
      step_update: {
        conversation_id: 'a',
        step_index: 4,
        state: 'ACTIVE',
        step_type: 'tool',
        tool_info: { name: 'read_file', parameters: {} },
      },
    }) +
      line({
        event: 'step_update',
        step_update: {
          conversation_id: 'a',
          step_index: 4,
          state: 'DONE',
          step_type: 'tool',
          tool_info: { name: 'read_file', output: 'ok' },
        },
      }),
  );
  assert.equal(agy.tools.length, 1);
  assert.equal(agy.tools[0].ok, true);
  assert.equal(agy.parallel_groups, 1);

  const pi = parseAgent(
    'pi',
    line({ type: 'tool_execution_start', toolName: 'read', args: {} }) +
      line({ type: 'tool_execution_end', toolName: 'read', isError: false, result: 'ok' }),
  );
  assert.equal(pi.tools.length, 1);
  assert.equal(pi.tools[0].ok, true);
  assert.equal(toolSucceeded(pi, 'read'), true);
});
