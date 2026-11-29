// Normalises the JSONL event streams of the four agent CLIs into one result shape:
// final text, tool executions, usage and cost. The parsers are tolerant of extra fields so a CLI
// upgrade does not silently turn an observed tool call into a missing one.
function records(raw) {
  const entries = [];
  for (const line of raw.split('\n')) {
    const trimmed = line.trim();
    if (!trimmed.startsWith('{')) continue;
    try {
      entries.push(JSON.parse(trimmed));
    } catch {
      // A CLI may interleave warnings with JSON; only valid JSON lines are events.
    }
  }
  return entries;
}

function textOf(value) {
  if (typeof value === 'string') return value;
  if (Array.isArray(value)) {
    return value
      .map((item) => {
        if (typeof item === 'string') return item;
        if (item?.type === 'text') return item.text ?? '';
        if (item?.text) return item.text;
        return '';
      })
      .join('');
  }
  return '';
}

function valueOf(value) {
  if (value == null) return '';
  if (typeof value === 'string') return value;
  try {
    return JSON.stringify(value);
  } catch {
    return String(value);
  }
}

function usageOf(raw) {
  if (!raw || typeof raw !== 'object') return null;
  const input = raw.input_tokens ?? raw.prompt_tokens ?? raw.promptTokenCount ?? raw.input;
  const output =
    raw.output_tokens ?? raw.completion_tokens ?? raw.candidatesTokenCount ?? raw.output;
  const total = raw.total_tokens ?? raw.totalTokens;
  if (input == null && output == null && total == null) return null;
  return {
    input_tokens: Number(input ?? 0),
    output_tokens: Number(output ?? 0),
    total_tokens: Number(total ?? Number(input ?? 0) + Number(output ?? 0)),
    cache_read_tokens: Number(raw.cache_read_input_tokens ?? raw.cached_input_tokens ?? 0),
    cache_write_tokens: Number(raw.cache_creation_input_tokens ?? 0),
    reasoning_tokens: Number(raw.reasoning_output_tokens ?? 0),
  };
}

function result(agent) {
  return {
    agent,
    text: '',
    tools: [],
    usage: null,
    cost_usd: null,
    turns: 0,
    duration_ms: 0,
    error: '',
    models: [],
  };
}

function addTool(value, tool) {
  const id = tool.id ?? `${tool.name}-${value.tools.length}`;
  const existing = value.tools.find((entry) => entry.id === id);
  if (existing) {
    existing.name = tool.name ?? existing.name;
    existing.ok = tool.ok ?? existing.ok;
    existing.output = tool.output ?? existing.output;
    existing.input = tool.input ?? existing.input;
    return existing;
  }
  const entry = {
    id,
    name: tool.name ?? '',
    ok: tool.ok ?? null,
    input: tool.input,
    output: tool.output,
  };
  value.tools.push(entry);
  return entry;
}

function finishTool(value, id, ok, output) {
  const tool = value.tools.find((entry) => entry.id === id) ?? addTool(value, { id });
  tool.ok = ok;
  tool.output = output;
}

export function parseClaude(raw) {
  const value = result('claude');
  const pending = new Map();
  let assistantText = '';
  let resultText = '';
  for (const event of records(raw)) {
    if (event.type === 'system' && event.subtype === 'init') {
      value.models = [event.model].filter(Boolean);
      continue;
    }
    if (event.type === 'assistant') {
      for (const block of event.message?.content ?? []) {
        if (block.type === 'text') assistantText += block.text ?? '';
        if (block.type === 'tool_use') {
          pending.set(block.id, block.name);
          addTool(value, { id: block.id, name: block.name, input: block.input });
        }
      }
      continue;
    }
    if (event.type === 'user') {
      const blocks = Array.isArray(event.message?.content) ? event.message.content : [];
      for (const block of blocks) {
        if (block.type !== 'tool_result') continue;
        const name = pending.get(block.tool_use_id);
        finishTool(
          value,
          block.tool_use_id,
          !block.is_error,
          textOf(block.content) || valueOf(block.content),
        );
        if (name) pending.delete(block.tool_use_id);
      }
      continue;
    }
    if (event.type === 'result') {
      resultText = typeof event.result === 'string' ? event.result : '';
      value.usage = usageOf(event.usage);
      value.cost_usd = event.total_cost_usd ?? null;
      value.turns = event.num_turns ?? 0;
      value.duration_ms = event.duration_ms ?? 0;
      if (event.is_error) value.error = event.subtype ?? 'agent_error';
      if (event.modelUsage && typeof event.modelUsage === 'object') {
        value.models = Object.keys(event.modelUsage);
      }
    }
  }
  value.text = (resultText || assistantText).trim();
  if (!value.usage) {
    for (const event of records(raw)) {
      if (event.type === 'assistant' && event.message?.usage) {
        value.usage = usageOf(event.message.usage);
      }
    }
  }
  return value;
}

export function parseCodex(raw) {
  const value = result('codex');
  const items = new Map();
  let finalText = '';
  for (const event of records(raw)) {
    if (event.type === 'thread.started') {
      value.thread = event.thread_id;
      continue;
    }
    if (event.type === 'item.started' || event.type === 'item.completed') {
      const item = event.item ?? {};
      const id = item.id ?? `${item.type}-${items.size}`;
      const completed = event.type === 'item.completed';
      if (item.type === 'agent_message') {
        if (item.text) finalText = item.text;
        continue;
      }
      if (item.type === 'reasoning') continue;
      let name = item.type;
      let ok = completed;
      if (item.type === 'command_execution') {
        name = 'shell_command';
        ok = completed && item.status === 'completed' && (item.exit_code ?? 0) === 0;
      } else if (item.type === 'file_change') {
        name = 'apply_patch';
        ok = completed && item.status === 'completed';
      } else if (item.type === 'todo_list' || /plan/i.test(item.type)) {
        name = 'update_plan';
        ok = completed;
      } else if (item.type === 'image_view' || item.type === 'view_image') {
        name = 'view_image';
        ok = completed;
      } else if (item.type === 'web_search') {
        name = 'web_search';
        ok = completed;
      }
      const entry = addTool(value, { id, name, input: item });
      entry.ok = ok;
      entry.output = valueOf(item.aggregated_output ?? item.output ?? item.changes ?? item.query);
      items.set(id, entry);
      continue;
    }
    if (event.type === 'turn.completed') {
      value.usage = usageOf(event.usage);
    }
    if (event.type === 'turn.failed' || event.type === 'error') {
      value.error = valueOf(event.error ?? event.message);
    }
  }
  value.text = finalText.trim();
  return value;
}

export function parseGemini(raw) {
  const value = result('gemini');
  const pending = new Map();
  let text = '';
  for (const event of records(raw)) {
    if (event.type === 'init') {
      value.models = [event.model].filter(Boolean);
      continue;
    }
    if (event.type === 'message' && event.role === 'assistant') {
      text += typeof event.content === 'string' ? event.content : textOf(event.content);
      continue;
    }
    if (event.type === 'tool_use') {
      const id = event.tool_id ?? event.id;
      pending.set(id, event.tool_name);
      addTool(value, { id, name: event.tool_name, input: event.parameters });
      continue;
    }
    if (event.type === 'tool_result') {
      finishTool(
        value,
        event.tool_id ?? event.id,
        event.status === 'success' || event.status === 'completed',
        event.output ?? event.result,
      );
      continue;
    }
    if (event.type === 'result') {
      value.usage = usageOf(event.stats);
      value.duration_ms = event.stats?.duration_ms ?? event.stats?.durationMs ?? 0;
      if (event.status === 'error') value.error = valueOf(event.error);
      if (event.stats?.models) value.models = Object.keys(event.stats.models);
    }
    if (event.type === 'error') value.error ||= valueOf(event.error ?? event.message);
  }
  value.text = text.trim();
  return value;
}

export function parsePi(raw) {
  const value = result('pi');
  let text = '';
  for (const event of records(raw)) {
    if (event.type === 'tool_execution_end') {
      addTool(value, {
        id: event.toolCallId,
        name: event.toolName,
        ok: !event.isError,
        output: event.result,
      });
      continue;
    }
    if (event.type === 'tool_execution_start') {
      addTool(value, {
        id: event.toolCallId,
        name: event.toolName,
        ok: null,
        input: event.args,
      });
      continue;
    }
    if (event.type === 'message_end' && event.message?.role === 'assistant') {
      const message = event.message;
      text = textOf(message.content) || text;
      value.usage = usageOf(message.usage) ?? value.usage;
      if (message.model) value.models = [message.model];
      if (message.errorMessage) value.error = message.errorMessage;
    }
    if (event.type === 'agent_end' && event.errorMessage) value.error = event.errorMessage;
  }
  value.text = text.trim();
  return value;
}

export function parseAgent(agent, raw) {
  switch (agent) {
    case 'claude':
      return parseClaude(raw);
    case 'codex':
      return parseCodex(raw);
    case 'gemini':
      return parseGemini(raw);
    case 'pi':
      return parsePi(raw);
    default:
      throw new Error(`unknown agent ${agent}`);
  }
}

export function toolSucceeded(value, names) {
  const expected = Array.isArray(names) ? names : [names];
  return expected.every((name) =>
    value.tools.some((tool) => tool.name === name && tool.ok !== false),
  );
}

export function failedTools(value) {
  return value.tools.filter((tool) => tool.ok === false).map((tool) => tool.name);
}
