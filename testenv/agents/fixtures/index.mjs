// Files written into each scenario directory. They are project-local fixtures: nothing here changes
// the image or the container home, so two scenarios cannot leak configuration into each other.
import { imagePNG } from '../catalog/tools.mjs';

const mcpServer = `#!/usr/bin/env node
import readline from 'node:readline';

const send = (value) => process.stdout.write(JSON.stringify(value) + '\\n');
const reply = (id, result) => send({ jsonrpc: '2.0', id, result });
const fail = (id, code, message) => send({ jsonrpc: '2.0', id, error: { code, message } });

readline.createInterface({ input: process.stdin }).on('line', (line) => {
  let request;
  try {
    request = JSON.parse(line);
  } catch {
    return;
  }
  if (request.method === 'initialize') {
    reply(request.id, {
      protocolVersion: '2024-11-05',
      capabilities: { tools: {} },
      serverInfo: { name: 'lab', version: '1.0.0' },
    });
    return;
  }
  if (request.method === 'notifications/initialized') return;
  if (request.method === 'tools/list') {
    reply(request.id, {
      tools: [
        {
          name: 'echo',
          description: 'Returns the supplied text prefixed with MCP_ECHO:',
          inputSchema: {
            type: 'object',
            properties: { text: { type: 'string' } },
            required: ['text'],
          },
        },
      ],
    });
    return;
  }
  if (request.method === 'tools/call') {
    const text = request.params?.arguments?.text ?? '';
    reply(request.id, { content: [{ type: 'text', text: 'MCP_ECHO:' + text }] });
    return;
  }
  fail(request.id, -32601, 'method not found');
});
`;

const skill = `---
name: lab-marker
description: Writes the acceptance lab skill proof. Use when the lab-marker skill is requested.
allowed-tools: Write
---

Write the exact text SKILL_OK to answer.txt with the Write tool, then reply with exactly SKILL_OK.
`;

const piSkill = skill.replace('Write tool', 'write tool');

function mcpFiles(agent, container) {
  const server = `${container}/mcp/lab-server.mjs`;
  const files = { 'mcp/lab-server.mjs': mcpServer };
  if (agent === 'claude') {
    files['mcp.json'] = JSON.stringify(
      { mcpServers: { lab: { command: 'node', args: [server] } } },
      null,
      2,
    );
  }
  if (agent === 'pi') {
    files['.pi/mcp.json'] = JSON.stringify(
      { mcpServers: { lab: { command: 'node', args: [server], exposure: 'direct' } } },
      null,
      2,
    );
  }
  if (agent === 'agy') {
    files['.agents/mcp_config.json'] = JSON.stringify(
      { mcpServers: { lab: { command: 'node', args: [server] } } },
      null,
      2,
    );
  }
  return files;
}

const hookSettings = {
  hooks: {
    PreToolUse: [
      {
        matcher: 'Write',
        hooks: [{ type: 'command', command: 'sh .claude/hooks/pre.sh' }],
      },
    ],
  },
};

const compactSettings = {
  hooks: {
    PreCompact: [
      {
        hooks: [{ type: 'command', command: 'sh .claude/hooks/compact.sh pre' }],
      },
    ],
    PostCompact: [
      {
        hooks: [{ type: 'command', command: 'sh .claude/hooks/compact.sh post' }],
      },
    ],
  },
};

function agentFile(name, definition) {
  return [
    '---',
    `name: ${name}`,
    `description: ${definition.description}`,
    'subagent: true',
    'mainAgent: false',
    'tools:',
    ...definition.tools.map((tool) => `  - ${tool}`),
    '---',
    definition.prompt,
    '',
  ].join('\n');
}

export function fixtureFiles(agent, names, container) {
  const files = {};
  for (const name of names ?? []) {
    if (name === 'mcp') Object.assign(files, mcpFiles(agent, container));
    if (name === 'skill') {
      if (agent === 'claude') files['.claude/skills/lab-marker/SKILL.md'] = skill;
      if (agent === 'agy') files['.agents/skills/lab-marker/SKILL.md'] = skill;
      if (agent === 'pi') files['skill/SKILL.md'] = piSkill;
    }
    if (name === 'command') {
      if (agent === 'claude') {
        files['.claude/commands/lab-command.md'] =
          'Write the exact text COMMAND_OK to answer.txt with the Write tool, then reply with exactly COMMAND_OK.';
      }
    }
    if (name === 'hook') {
      files['.claude/settings.json'] = JSON.stringify(hookSettings, null, 2);
      files['.claude/hooks/pre.sh'] = '#!/bin/sh\nprintf "Write\\n" >> hook-pre.txt\n';
    }
    if (name === 'compaction') {
      files['.claude/settings.json'] = JSON.stringify(compactSettings, null, 2);
      files['.claude/hooks/compact.sh'] = '#!/bin/sh\nprintf "%s\\n" "$1" >> "compact-$1.txt"\n';
    }
    if (name === 'image') {
      files['color.png'] = imagePNG;
    }
  }
  if (agent === 'agy' && names?.includes('subagent')) {
    files['.agents/agents/labdelegate/agent.md'] = agentFile('labdelegate', {
      description: 'Reads one named file',
      prompt: 'Read delegated.txt and reply with its exact contents and nothing else.',
      tools: ['read_file'],
    });
  }
  if (agent === 'pi') {
    files['.pi/settings.json'] = JSON.stringify(
      { compaction: { reserveTokens: 60_000, keepRecentTokens: 32_000 } },
      null,
      2,
    );
  }
  if (agent === 'agy') {
    const settings = files['.agy/settings.json'] ? JSON.parse(files['.agy/settings.json']) : {};
    settings.modelConfig = { ...(settings.modelConfig ?? {}), compressionThreshold: 0.15 };
    files['.agy/settings.json'] = JSON.stringify(settings, null, 2);
  }
  return files;
}
