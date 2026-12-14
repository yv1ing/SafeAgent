// Zero-dependency validation of every fixture the agent suite relies on. It runs without a gateway
// or credentials, so a broken MCP server or scenario descriptor fails before the lab spends tokens.
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import process from 'node:process';
import { agentCatalog, agentNames } from '../catalog/index.mjs';
import { longContextFiles, longTurns, marker } from '../catalog/long.mjs';
import { scenariosFor } from '../catalog/scenarios.mjs';
import { agySettings } from '../runner/settings.mjs';
import { fixtureFiles } from './index.mjs';

const problems = [];
const check = (condition, message) => {
  if (!condition) problems.push(message);
};

function validateMCP() {
  const files = fixtureFiles('claude', ['mcp'], '/workspace/selfcheck');
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'safeagent-mcp-'));
  const server = path.join(directory, 'lab-server.mjs');
  fs.writeFileSync(server, files['mcp/lab-server.mjs']);
  const child = spawn(process.execPath, [server], { stdio: ['pipe', 'pipe', 'inherit'] });
  let stdout = '';
  child.stdout.on('data', (chunk) => {
    stdout += chunk;
  });
  const requests = [
    { jsonrpc: '2.0', id: 1, method: 'initialize', params: {} },
    { jsonrpc: '2.0', id: 2, method: 'tools/list' },
    {
      jsonrpc: '2.0',
      id: 3,
      method: 'tools/call',
      params: { name: 'echo', arguments: { text: 'X' } },
    },
  ];
  return new Promise((resolve) => {
    const cleanup = () => {
      clearTimeout(timer);
      fs.rmSync(directory, { recursive: true, force: true });
    };
    const timer = setTimeout(() => {
      child.kill('SIGKILL');
      problems.push('the MCP server did not answer within five seconds');
      cleanup();
      resolve();
    }, 5000);
    child.on('exit', () => {
      const entries = stdout
        .split('\n')
        .filter(Boolean)
        .map((line) => JSON.parse(line));
      const initialize = entries.find((entry) => entry.id === 1);
      const list = entries.find((entry) => entry.id === 2);
      const call = entries.find((entry) => entry.id === 3);
      check(initialize?.result?.serverInfo?.name === 'lab', 'MCP initialize did not answer');
      check(
        list?.result?.tools?.some((tool) => tool.name === 'echo'),
        'MCP tools/list lacks the echo tool',
      );
      check(
        call?.result?.content?.[0]?.text === 'MCP_ECHO:X',
        'MCP tools/call did not echo the text',
      );
      cleanup();
      resolve();
    });
    for (const request of requests) child.stdin.write(`${JSON.stringify(request)}\n`);
    child.stdin.end();
  });
}

function validateLongSession() {
  const files = longContextFiles();
  check(
    Object.keys(files).length === longTurns,
    `long fixtures contain ${Object.keys(files).length} files`,
  );
  for (let turn = 1; turn <= longTurns; turn++) {
    const name = `context-${String(turn).padStart(2, '0')}.txt`;
    const content = files[name] ?? '';
    check(content.length >= 30_000, `${name} is only ${content.length} bytes`);
    const other = turn === 1 ? 2 : 1;
    check(
      new RegExp(`\\b${marker(turn)}\\b`).test(content) &&
        !new RegExp(`\\b${marker(other)}\\b`).test(content),
      `${name} does not carry exactly its own marker`,
    );
  }
  const markers = new Set(Object.values(files).flatMap((content) => content.match(/MARK_\d+/g)));
  check(markers.size === longTurns, `long fixtures repeat or miss a marker (${markers.size})`);
}

function validateScenarioDescriptors() {
  for (const agent of agentNames) {
    const scenarios = scenariosFor(agent);
    const names = scenarios.map((scenario) => scenario.name);
    check(new Set(names).size === names.length, `${agent} repeats a scenario name`);
    for (const scenario of scenarios) {
      check(scenario.turns?.length > 0, `${agent}/${scenario.name} has no turn`);
      check(
        scenario.turns.every((turn) => typeof turn === 'string' && turn.length > 0),
        `${agent}/${scenario.name} has an empty prompt`,
      );
      if (scenario.capability) {
        check(
          agentCatalog[agent].capabilities[scenario.capability] != null,
          `${agent}/${scenario.name} names an undeclared capability`,
        );
      }
    }
    const long = scenarios.find((scenario) => scenario.name === 'long-session');
    check(long?.turns.length === longTurns, `${agent} long session is not ${longTurns} turns`);
    check(long?.verify?.peakInputTokens >= 100_000, `${agent} long session has no peak target`);
  }
}

function validateFiles() {
  const claude = fixtureFiles('claude', ['skill', 'command', 'hook'], '/workspace/selfcheck');
  check(
    claude['.claude/skills/lab-marker/SKILL.md']?.includes('name: lab-marker'),
    'the Claude skill lacks frontmatter',
  );
  check(
    claude['.claude/commands/lab-command.md']?.includes('COMMAND_OK'),
    'the Claude command lacks its marker',
  );
  check(
    JSON.parse(claude['.claude/settings.json']).hooks.PreToolUse.length > 0,
    'the Claude hook settings are empty',
  );
  const agy = fixtureFiles('agy', ['skill', 'mcp', 'subagent'], '/workspace/selfcheck');
  check(
    agy['.agents/skills/lab-marker/SKILL.md']?.includes('name: lab-marker'),
    'the Agy skill lacks frontmatter',
  );
  check(
    JSON.parse(agy['.agents/mcp_config.json']).mcpServers?.lab != null,
    'the Agy MCP config lacks the lab server',
  );
  check(
    agy['.agents/agents/labdelegate/agent.md']?.includes('name: labdelegate'),
    'the Agy subagent lacks frontmatter',
  );
  check(
    JSON.parse(agySettings('probe-model')).customModelsConfig?.customModels?.safeagent
      ?.modelName === 'gemini-api://probe-model',
    'the agy settings do not select the requested route',
  );
  const pi = fixtureFiles('pi', ['mcp', 'skill'], '/workspace/selfcheck');
  check(pi['skill/SKILL.md']?.includes('SKILL_OK'), 'the Pi skill is empty');
  check(
    JSON.parse(pi['.pi/mcp.json']).mcpServers?.lab != null,
    'the Pi MCP config lacks the lab server',
  );
  check(
    JSON.parse(pi['.pi/settings.json']).compaction?.reserveTokens > 0,
    'the Pi settings lack compaction',
  );
  const image = fixtureFiles('claude', ['image'], '/workspace/selfcheck')['color.png'];
  check(
    Buffer.from(image, 'base64')
      .subarray(0, 8)
      .equals(Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a])),
    'the image fixture is not a PNG',
  );
}

validateLongSession();
validateScenarioDescriptors();
validateFiles();
await validateMCP();

if (problems.length > 0) {
  for (const problem of problems) console.error(`FAIL ${problem}`);
  process.exit(1);
}
console.log(`fixtures: ${agentNames.length} CLIs, ${longTurns} long turns, MCP server answered`);
