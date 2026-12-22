// Normalises the JSONL event streams of the four agent CLIs into one result shape: final text, tool
// executions, usage, cost, session identity, compaction and hook evidence. Parsers tolerate extra
// fields so a CLI upgrade does not silently turn an observed action into a missing one.
function records(raw) {
  const entries = [];
  for (const line of String(raw ?? '').split('\n')) {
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
    cache_read_tokens: Number(
      raw.cache_read_input_tokens ?? raw.cached_input_tokens ?? raw.cache_read_tokens ?? 0,
    ),
    cache_write_tokens: Number(raw.cache_creation_input_tokens ?? 0),
    reasoning_tokens: Number(
      raw.reasoning_output_tokens ??
        raw.reasoning_tokens ??
        raw.thoughtsTokenCount ??
        raw.thinking_tokens ??
        0,
    ),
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
    session_id: '',
    thread_id: '',
    compactions: 0,
    hooks: 0,
    structured: null,
    parallel_groups: 0,
  };
}

function addTool(value, tool) {
  const id = tool.id ?? `${tool.name ?? 'tool'}-${value.tools.length}`;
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

function finishTool(value, id, ok, output, name = '') {
  let tool = id ? value.tools.find((entry) => entry.id === id) : null;
  if (!tool && name) tool = value.tools.find((entry) => entry.name === name && entry.ok === null);
  if (!tool && !id) tool = value.tools.find((entry) => entry.ok === null);
  if (!tool) tool = addTool(value, { id: id || undefined, name, ok, output });
  tool.ok = ok;
  tool.output = output;
  return tool;
}

function compactEvent(event) {
  const type = `${event.type ?? ''} ${event.subtype ?? ''} ${event.item?.type ?? ''}`.toLowerCase();
  return /compact|compress/.test(type);
}

function hookStage(event) {
  const type = `${event.type ?? ''} ${event.event ?? ''} ${event.subtype ?? ''}`.toLowerCase();
  if (!type.includes('hook')) return '';
  if (/start|begin/.test(type)) return 'start';
  if (/response|complete|end|finish|result/.test(type)) return 'response';
  return 'other';
}

function parseClaude(raw) {
  const value = result('claude');
  const toolBatches = new Map();
  const hookStages = { start: 0, response: 0, other: 0 };
  let assistantText = '';
  let resultText = '';
  for (const event of records(raw)) {
    const hook = hookStage(event);
    if (hook) hookStages[hook] += 1;
    if (compactEvent(event)) value.compactions += 1;
    if (event.type === 'system' && event.subtype === 'init') {
      value.models = [event.model].filter(Boolean);
      value.session_id = event.session_id ?? value.session_id;
      continue;
    }
    if (event.type === 'assistant') {
      const messageID = event.message?.id;
      for (const block of event.message?.content ?? []) {
        if (block.type === 'text') assistantText += block.text ?? '';
        if (block.type === 'tool_use') {
          addTool(value, { id: block.id, name: block.name, input: block.input });
          if (messageID) {
            const count = (toolBatches.get(messageID) ?? 0) + 1;
            toolBatches.set(messageID, count);
            value.parallel_groups = Math.max(value.parallel_groups, count);
          }
        }
      }
      continue;
    }
    if (event.type === 'user') {
      const blocks = Array.isArray(event.message?.content) ? event.message.content : [];
      for (const block of blocks) {
        if (block.type !== 'tool_result') continue;
        finishTool(
          value,
          block.tool_use_id,
          !block.is_error,
          textOf(block.content) || valueOf(block.content),
        );
      }
      continue;
    }
    if (event.type === 'result') {
      resultText = typeof event.result === 'string' ? event.result : '';
      value.usage = usageOf(event.usage);
      value.cost_usd = event.total_cost_usd ?? null;
      value.turns = event.num_turns ?? 0;
      value.duration_ms = event.duration_ms ?? 0;
      value.session_id = event.session_id ?? value.session_id;
      if (event.structured_output != null) value.structured = event.structured_output;
      if (event.is_error) value.error = event.subtype ?? 'agent_error';
      if (event.modelUsage && typeof event.modelUsage === 'object') {
        value.models = Object.keys(event.modelUsage);
      }
    }
  }
  value.hooks = Math.max(hookStages.start, hookStages.response) + hookStages.other;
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

function parseCodex(raw) {
  const value = result('codex');
  let finalText = '';
  const batch = new Set();
  for (const event of records(raw)) {
    if (compactEvent(event)) value.compactions += 1;
    if (event.type === 'thread.started') {
      value.thread_id = event.thread_id;
      value.session_id = event.thread_id ?? '';
      continue;
    }
    if (event.type === 'item.started' || event.type === 'item.completed') {
      const item = event.item ?? {};
      const completed = event.type === 'item.completed';
      if (item.type === 'agent_message') {
        if (item.text) finalText = item.text;
        batch.clear();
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
      } else if (item.type === 'mcp_tool_call') {
        name = `mcp__${item.server ?? 'unknown'}__${item.tool ?? 'unknown'}`;
        ok = completed && !item.error;
      }
      const explicitID = item.id ?? item.call_id;
      let entry = explicitID ? value.tools.find((tool) => tool.id === explicitID) : null;
      if (!entry && !explicitID && completed)
        entry = value.tools.find((tool) => tool.name === name && tool.ok === null);
      if (!entry)
        entry = addTool(value, { id: explicitID || undefined, name, input: item, ok: null });
      if (completed) entry.ok = ok;
      entry.output = valueOf(item.aggregated_output ?? item.output ?? item.changes ?? item.query);
      batch.add(entry.id);
      value.parallel_groups = Math.max(value.parallel_groups, batch.size);
      continue;
    }
    if (event.type === 'turn.completed') value.usage = usageOf(event.usage);
    if (event.type === 'turn.failed' || event.type === 'error') {
      value.error = valueOf(event.error ?? event.message);
    }
  }
  value.text = finalText.trim();
  return value;
}

function agyToolName(info, fallback) {
  const name = info.name ?? fallback ?? '';
  if (name !== 'call_mcp_tool') return name;
  const parameters = info.parameters ?? {};
  const server = parameters.ServerName ?? parameters.serverName ?? 'unknown';
  const tool = parameters.ToolName ?? parameters.toolName ?? 'unknown';
  return `mcp__${server}__${tool}`;
}

function parseAgy(raw) {
  const value = result('agy');
  const events = records(raw);
  if (events.length > 0 && events.every((event) => event.event == null)) {
    const envelope = events[0];
    value.session_id = envelope.conversation_id ?? '';
    value.text = String(envelope.response ?? '').trim();
    value.usage = usageOf(envelope.usage);
    value.duration_ms = Math.round(Number(envelope.duration_seconds ?? 0) * 1000);
    value.turns = envelope.num_turns ?? 0;
    if (envelope.structured_output != null) value.structured = envelope.structured_output;
    if (envelope.status && envelope.status !== 'SUCCESS') {
      value.error = valueOf(envelope.error ?? envelope.status);
    }
    return value;
  }
  let text = '';
  const batch = new Set();
  let textStep = '';
  for (const event of events) {
    if (compactEvent(event)) value.compactions += 1;
    const kind = event.event;
    if (kind === 'init') {
      const init = event.init ?? {};
      value.session_id = event.conversation_id ?? value.session_id;
      if (init.model) value.models = [init.model];
      continue;
    }
    if (kind === 'step_update') {
      const step = event.step_update ?? {};
      value.session_id ||= step.conversation_id ?? '';
      if (step.step_type === 'agent_response') {
        const index = step.step_index ?? 0;
        if (index !== textStep) {
          textStep = index;
          batch.clear();
        }
        if (typeof step.text_delta === 'string') text += step.text_delta;
      }
      if (step.step_type === 'tool') {
        const info = step.tool_info ?? {};
        const name = agyToolName(info, step.tool_name);
        const explicitID = info.id ?? (step.step_index != null ? `step-${step.step_index}` : '');
        let entry = explicitID ? value.tools.find((tool) => tool.id === explicitID) : null;
        if (!entry && !explicitID)
          entry = value.tools.find((tool) => tool.name === name && tool.ok === null);
        if (!entry)
          entry = addTool(value, {
            id: explicitID || undefined,
            name,
            input: info.parameters,
            ok: null,
          });
        batch.add(entry.id);
        value.parallel_groups = Math.max(value.parallel_groups, batch.size);
        if (step.state === 'DONE') {
          const failed = info.error != null;
          finishTool(
            value,
            entry.id,
            !failed,
            failed ? valueOf(info.error) : (info.output ?? ''),
            name,
          );
        }
      }
      continue;
    }
    if (kind === 'result') {
      const payload = event.result ?? {};
      value.session_id = payload.conversation_id ?? value.session_id;
      value.usage = usageOf(payload.usage);
      value.duration_ms = Math.round(Number(payload.duration_seconds ?? 0) * 1000);
      value.turns = payload.num_turns ?? 0;
      if (payload.structured_output != null) value.structured = payload.structured_output;
      if (payload.response != null) text = payload.response;
      if (payload.status && payload.status !== 'SUCCESS') {
        value.error = valueOf(payload.error ?? payload.status);
      }
      continue;
    }
    if (kind === 'error') value.error ||= valueOf(event.error ?? event.message);
  }
  value.text = text.trim();
  return value;
}

function parsePi(raw) {
  const value = result('pi');
  let text = '';
  const batch = new Set();
  for (const event of records(raw)) {
    if (compactEvent(event)) value.compactions += 1;
    if (event.type === 'session') {
      value.session_id = event.id ?? event.sessionId ?? value.session_id;
      continue;
    }
    if (event.type === 'tool_execution_start') {
      const entry = addTool(value, {
        id: event.toolCallId,
        name: event.toolName,
        ok: null,
        input: event.args,
      });
      batch.add(entry.id);
      value.parallel_groups = Math.max(value.parallel_groups, batch.size);
      continue;
    }
    if (event.type === 'tool_execution_end') {
      finishTool(value, event.toolCallId, !event.isError, event.result, event.toolName);
      continue;
    }
    if (event.type === 'message_end' && event.message?.role === 'assistant') {
      const message = event.message;
      text = textOf(message.content) || text;
      value.usage = usageOf(message.usage) ?? value.usage;
      if (message.model) value.models = [message.model];
      if (message.errorMessage) value.error = message.errorMessage;
      batch.clear();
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
    case 'agy':
      return parseAgy(raw);
    case 'pi':
      return parsePi(raw);
    default:
      throw new Error(`unknown agent ${agent}`);
  }
}

export function toolSucceeded(value, names) {
  const expected = Array.isArray(names) ? names : [names];
  return expected.every((name) =>
    value.tools.some((tool) => tool.name === name && tool.ok === true),
  );
}

export function failedTools(value) {
  return value.tools.filter((tool) => tool.ok === false).map((tool) => tool.name);
}

export function mergeParsed(turns, agent) {
  const merged = result(agent);
  const texts = [];
  for (const turn of turns) {
    if (!turn) continue;
    if (turn.text) texts.push(turn.text);
    merged.tools.push(...turn.tools);
    merged.usage = turn.usage ?? merged.usage;
    merged.cost_usd = turn.cost_usd ?? merged.cost_usd;
    merged.turns += turn.turns;
    merged.duration_ms += turn.duration_ms;
    merged.error ||= turn.error;
    merged.models = turn.models.length > 0 ? turn.models : merged.models;
    merged.session_id ||= turn.session_id;
    merged.thread_id ||= turn.thread_id;
    merged.compactions += turn.compactions;
    merged.hooks += turn.hooks;
    merged.structured = turn.structured ?? merged.structured;
    merged.parallel_groups = Math.max(merged.parallel_groups, turn.parallel_groups);
  }
  merged.text = texts.join('\n').trim();
  return merged;
}
