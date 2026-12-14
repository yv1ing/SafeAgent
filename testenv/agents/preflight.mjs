// Probes the built agent image for every headless capability the lab requires. It records the CLI
// help surfaces and package versions in build/lab/capabilities.json and fails before a token is
// spent when a required flag disappeared.
import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import process from 'node:process';
import { evidence, composeFile, versionMap } from './runner/exec.mjs';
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

const build = docker(['compose', '-f', composeFile, '--profile', 'agents', 'build', 'claude'], {
  timeout: 900_000,
});
if (build.status !== 0) {
  console.error(build.stderr);
  process.exit(1);
}

const help = {};
for (const [name, command] of Object.entries(helpCommands)) {
  const result = inImage(`${command} 2>&1`);
  help[name] = result.stdout;
}

const { versions, packages } = await versionMap();
const flags = {};
const failures = [];
const sources = {
  claude: ['claude'],
  codex: ['codexExec', 'codexFork'],
  agy: ['agy'],
  pi: ['pi', 'piMcp'],
};
for (const [agent, groups] of Object.entries(required)) {
  if (!versions[agent]) failures.push(`${agent} does not report a version`);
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

const agySettingsProbe = docker([
  'run',
  '--rm',
  '--network',
  'none',
  '--user',
  'node',
  '-e',
  'GEMINI_API_KEY=offline',
  '-e',
  'GOOGLE_GEMINI_BASE_URL=http://127.0.0.1',
  '--entrypoint',
  'agy',
  image,
  '--settings',
  agySettings('probe-model'),
  'models',
]);
if (agySettingsProbe.status !== 0 || !/^SafeAgent\s/m.test(agySettingsProbe.stdout))
  failures.push(`agy did not load the SafeAgent model: ${agySettingsProbe.stderr.trim()}`);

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
