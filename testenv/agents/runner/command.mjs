// Renders one POSIX shell script that runs every turn of a scenario in one container, so sessions
// survive across turns. Each turn writes its event stream, stderr, status and wall-clock markers;
// the markers map gateway calls back to the turn that caused them.
const PI_NAMES = {
  Read: 'read',
  Write: 'write',
  Edit: 'edit',
  Bash: 'bash',
  Glob: 'find',
  Grep: 'grep',
};

function shellQuote(value) {
  return `'${String(value ?? '').replace(/'/g, `'\\''`)}'`;
}

function selectedTools(options) {
  return options.tools ?? [];
}

function claudeCommand(options, model, session, prompt, image, container) {
  const args = [
    'claude',
    '--output-format',
    'stream-json',
    '--verbose',
    '--model',
    shellQuote(model),
    '--max-turns',
    String(options.maxTurns ?? 12),
  ];
  const tools = selectedTools(options);
  if (tools.length > 0) args.push('--allowedTools', shellQuote(tools.join(',')));
  if (options.permission === 'bypass') args.push('--dangerously-skip-permissions');
  if (options.mcp === 'claude') args.push('--mcp-config', 'mcp.json', '--strict-mcp-config');
  if (options.agentsJson) args.push('--agents', shellQuote(options.agentsJson));
  if (options.hook || options.compaction === 'claude') {
    args.push('--settings', '.claude/settings.json', '--include-hook-events');
  }
  if (options.compaction === 'claude') args.push('--autocompact', '180000');
  if (options.reasoning === 'claude') args.push('--effort', 'high');
  if (options.structured) args.push('--json-schema', shellQuote(JSON.stringify(options.schema)));
  if (session.mode === 'new') args.push('--session-id', shellQuote(session.id));
  if (session.mode === 'resume' || session.mode === 'fork') {
    args.push('--resume', shellQuote(session.id));
  }
  if (session.mode === 'fork') args.push('--fork-session');
  if (image) args.push('--input-format', 'stream-json', '-p', '<', 'input.jsonl');
  else args.push('-p', `"$(cat ${prompt})"`);
  return args.join(' ');
}

function codexCommand(options, model, session, prompt, container) {
  const resumed = session.mode === 'resume' || session.mode === 'fork';
  const args = ['codex', 'exec'];
  if (resumed) args.push(session.mode === 'fork' ? 'fork' : 'resume');
  args.push('--json', '--skip-git-repo-check', '-m', shellQuote(model));
  if (options.reasoning === 'codex') args.push('-c', shellQuote('model_reasoning_effort="high"'));
  if (options.compaction === 'codex') {
    args.push('-c', shellQuote('model_context_window=131072'));
    args.push('-c', shellQuote('model_auto_compact_token_limit=105000'));
  }
  if (options.mcp === 'codex') {
    args.push('-c', shellQuote('mcp_servers.lab.command="node"'));
    args.push('-c', shellQuote(`mcp_servers.lab.args=["${container}/mcp/lab-server.mjs"]`));
  }
  if (options.image === 'codex') args.push('--image=color.png');
  if (options.structured) args.push('--output-schema', 'schema.json', '-o', 'structured.json');
  if (resumed) args.push('"$THREAD"');
  args.push(`"$(cat ${prompt})"`);
  return args.join(' ');
}

function agyCommand(options, agent, model, session, prompt, image, container) {
  const text = image ? `"@color.png $(cat ${prompt})"` : `"$(cat ${prompt})"`;
  const args = [
    'agy',
    '--settings',
    `${container}/.agy/settings.json`,
    '--model',
    'safeagent',
    '--output-format',
    'stream-json',
    '--print-timeout',
    '0s',
    '--dangerously-skip-permissions',
  ];
  if (options.structured) args.push('--json-schema', `${container}/schema.json`);
  if (options.reasoning === agent) args.push('--effort', 'high');
  if (session.mode === 'resume') args.push('--conversation', '"$AGY_CONVERSATION"');
  args.push('-p', text);
  return args.join(' ');
}

function piCommand(options, model, key, session, prompt, image, container) {
  const args = [
    'pi',
    '--mode',
    'json',
    '--provider',
    'safeagent',
    '--model',
    shellQuote(model),
    '--api-key',
    shellQuote(key),
  ];
  const tools = selectedTools(options);
  if (tools.length > 0) {
    args.push('--tools', shellQuote(tools.map((name) => PI_NAMES[name] ?? name).join(',')));
  }
  if (options.approval || options.mcp === 'pi' || options.skill || options.compaction === 'pi') {
    args.push('--approve');
  }
  if (options.reasoning === 'pi') args.push('--thinking', 'high');
  if (options.thinking) args.push('--thinking', options.thinking);
  if (options.skill) args.push('--skill', shellQuote(`${container}/${options.skill}`));
  if (session.mode === 'new' || session.mode === 'resume') {
    args.push('--session', 'session.jsonl');
  }
  if (session.mode === 'fork') args.push('--fork', 'session.jsonl');
  if (image) args.push('@color.png');
  args.push(`"$(cat ${prompt})"`);
  return args.join(' ');
}

function commandFor(agent, options, model, key, session, prompt, image, container) {
  if (agent === 'claude') return claudeCommand(options, model, session, prompt, image, container);
  if (agent === 'codex') return codexCommand(options, model, session, prompt, container);
  if (agent === 'agy') return agyCommand(options, agent, model, session, prompt, image, container);
  return piCommand(options, model, key, session, prompt, image, container);
}

function runBlock(prefix, command) {
  return [
    `date +%s%3N > ${prefix}.start`,
    `${command} > ${prefix}.jsonl 2> ${prefix}.err`,
    'code=$?',
    `echo "$code" > ${prefix}.status`,
    'if [ "$code" != 0 ]; then status=$code; fi',
    `date +%s%3N > ${prefix}.end`,
  ];
}

export function turnPrefix(turn) {
  return `turn-${String(turn).padStart(2, '0')}`;
}

export function renderScript({ agent, scenario, model, key, sessionId, container }) {
  const options = scenario.options ?? {};
  const image = Boolean(options.image);
  const turns = scenario.turns ?? [];
  const lines = ['#!/bin/sh', 'cd "$(dirname "$0")"', 'set +e', 'status=0'];
  let session = { mode: turns.length > 1 ? 'new' : 'none', id: sessionId };
  for (let index = 0; index < turns.length; index++) {
    const turn = index + 1;
    const prompt = `prompt-${String(turn).padStart(2, '0')}.txt`;
    const prefix = turnPrefix(turn);
    const command = commandFor(
      agent,
      options,
      model,
      key,
      session,
      prompt,
      image && turn === 1,
      container,
    );
    lines.push(...runBlock(prefix, command));
    if (agent === 'codex' && session.mode === 'new') {
      lines.push(
        `THREAD=$(jq -r 'select(.type=="thread.started") | .thread_id' ${prefix}.jsonl 2>/dev/null | head -1)`,
      );
    }
    if (agent === 'agy' && session.mode === 'new') {
      lines.push(
        `AGY_CONVERSATION=$(jq -r 'select(.event=="init") | .conversation_id' ${prefix}.jsonl 2>/dev/null | head -1)`,
      );
    }
    if (session.mode === 'new') session = { mode: 'resume', id: sessionId };
    if (supportsFork(agent) && scenario.forkAt && turn === scenario.forkAt && scenario.forkPrompt) {
      const forkSession = { mode: 'fork', id: sessionId };
      const forkCommand = commandFor(
        agent,
        options,
        model,
        key,
        forkSession,
        'fork.txt',
        false,
        container,
      );
      lines.push(...runBlock('fork', forkCommand));
    }
  }
  lines.push('exit "$status"');
  return `${lines.join('\n')}\n`;
}

export function supportsFork(agent) {
  return agent === 'claude' || agent === 'codex' || agent === 'pi';
}
