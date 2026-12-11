// Probes the built agent image for every headless capability the lab requires. It records the CLI
// help surfaces and package versions in build/lab/capabilities.json and fails before a token is
// spent when a required flag disappeared.
import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import process from 'node:process';
import { evidence, composeFile } from './runner/exec.mjs';
import { agySettings } from './runner/settings.mjs';

const image = 'safeagent-testenv-agents';

const required = {
  claude: {
    help: [
      '--mcp-config',
      '--strict-mcp-config',
      '--json-schema',
      '--agents',
      '--fork-session',
      '--include-hook-events',
      '--autocompact',
      '--effort',
      '--input-format',
      '--session-id',
      '--resume',
      '--settings',
      '--dangerously-skip-permissions',
      '--output-format',
      '--verbose',
      '--allowedTools',
      '--model',
      '-p',
    ],
  },
  codex: {
    exec: [
      'resume',
      'fork',
      '--output-schema',
      '--image',
      '--json',
      '--skip-git-repo-check',
      '-m',
      '-c',
      '-o',
    ],
    fork: ['SESSION_ID', '--json'],
  },
  agy: {
    help: [
      '--settings',
      '--model',
      '--output-format',
      '--print-timeout',
      '--dangerously-skip-permissions',
      '--json-schema',
      '--effort',
      '--conversation',
      '-p',
    ],
  },
  pi: {
    help: [
      '--fork',
      '--skill',
      '--thinking',
      '--session',
      '--approve',
      '--tools',
      '--mode',
      '--no-mcp',
      '--provider',
      '--model',
      '--api-key',
    ],
    mcp: ['add'],
  },
};

const helpCommands = {
  claude: 'claude --help',
  codexExec: 'codex exec --help',
  codexFork: 'codex exec fork --help',
  agy: 'agy --help',
  agyVersion: 'agy --version',
  pi: 'pi --help',
  piMcp: 'pi mcp --help',
};

function docker(args, options = {}) {
  const result = spawnSync('docker', args, {
    encoding: 'utf8',
    timeout: options.timeout ?? 180_000,
    maxBuffer: 32 * 1024 * 1024,
  });
  return {
    status: result.status ?? 1,
    stdout: result.stdout ?? '',
    stderr: result.stderr ?? '',
  };
}

function inImage(command) {
  return docker([
    'compose',
    '-f',
    composeFile,
    'run',
    '--rm',
    '-T',
    '--entrypoint',
    'sh',
    'claude',
    '-c',
    command,
  ]);
}

if (docker(['image', 'inspect', image]).status !== 0) {
  console.log('building the agent image');
  const build = docker(['compose', '-f', composeFile, '--profile', 'agents', 'build', 'claude'], {
    timeout: 900_000,
  });
  if (build.status !== 0) {
    console.error(build.stderr);
    process.exit(1);
  }
}

const help = {};
for (const [name, command] of Object.entries(helpCommands)) {
  const result = inImage(`${command} 2>&1`);
  help[name] = result.stdout;
}

const versions = {};
const packages = {};
const versionRun = inImage('agent-versions 2>&1');
for (const line of versionRun.stdout.split('\n')) {
  const packageMatch = line.trim().match(/(@?[\w./-]+)@(\d+\.\d+\.\d+(?:[-+][\w.]+)?)/);
  if (packageMatch) packages[packageMatch[1]] = packageMatch[2];
  const match = line.trim().match(/^(claude|codex|agy|pi)\b.*?(\d+\.\d+\.\d+\S*)/i);
  if (match) versions[match[1].toLowerCase()] = match[2];
}

const flags = {};
const failures = [];
const sources = {
  claude: ['claude'],
  codex: ['codexExec', 'codexFork'],
  agy: ['agy'],
  pi: ['pi', 'piMcp'],
};
for (const [agent, groups] of Object.entries(required)) {
  flags[agent] = {};
  for (const [group, tokens] of Object.entries(groups)) {
    const source = sources[agent].find((key) => {
      if (group === 'help') return key === agent;
      return key.toLowerCase().includes(group.toLowerCase());
    });
    const text = source ? (help[source] ?? '') : '';
    for (const token of tokens) {
      const found = text.includes(token);
      flags[agent][`${group}:${token}`] = found;
      if (!found) failures.push(`${agent} ${group} is missing ${token}`);
    }
  }
}

// agy reads its model from a settings file the runner writes per run. Preflight proves the binary
// reports a version and that the exact settings the runner will write parses and names the safeagent
// model, so a broken template fails here instead of inside a scenario.
const agyVersion = inImage('agy --version 2>&1');
for (const line of agyVersion.stdout.split('\n')) {
  const match = line.trim().match(/(\d+\.\d+\.\d+\S*)/);
  if (match) versions.agy = match[1];
}
if (!versions.agy) failures.push('agy does not report a version');
const agySettingsProbe = inImage(
  `printf '%s' '${Buffer.from(agySettings('probe-model')).toString('base64')}' | base64 -d > /tmp/agy-settings.json && node -e "const s=JSON.parse(require('fs').readFileSync('/tmp/agy-settings.json'));process.exit(s.customModelsConfig?.customModels?.safeagent?0:1)" 2>&1`,
);
if (agySettingsProbe.status !== 0)
  failures.push('agy settings file does not name the safeagent model');

const report = {
  suite: 'preflight',
  generated_at: new Date().toISOString(),
  image,
  versions,
  packages,
  flags,
  failures,
};
fs.mkdirSync(evidence, { recursive: true });
fs.writeFileSync(path.join(evidence, 'capabilities.json'), `${JSON.stringify(report, null, 2)}\n`);

console.log(
  `preflight: ${Object.entries(versions)
    .map(([agent, version]) => `${agent} ${version}`)
    .join(', ')}`,
);
if (failures.length > 0) {
  for (const failure of failures) console.error(`FAIL ${failure}`);
  process.exit(1);
}
console.log(`capabilities: ${JSON.stringify(flags)}`);
