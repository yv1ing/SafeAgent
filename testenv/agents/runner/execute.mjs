// Executes one descriptor in one container and returns a report row. Every turn runs inside the same
// container so the CLI session store survives; markers written before and after each turn map
// gateway calls back to the turn that produced them.
import { randomUUID } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import process from 'node:process';
import { agentCatalog, clientFormatOf } from '../catalog/index.mjs';
import { imagePNG } from '../catalog/tools.mjs';
import { fixtureFiles } from '../fixtures/index.mjs';
import { mergeParsed, parseAgent } from '../parser/index.mjs';
import { renderScript, turnPrefix } from './command.mjs';
import { agySettings, gatewayOrigin } from './settings.mjs';
import {
  auditProblems,
  callsSince,
  chownTree,
  clean,
  prepare,
  readNumber,
  readText,
  runCompose,
  runtime,
  sessionEvidence,
  sleep,
  snapshot,
  summarizeCalls,
  timeout as defaultTimeout,
} from './exec.mjs';
import { verifyScenario } from './verify.mjs';

export function turnMetrics(calls, directory, turnCount) {
  const generations = calls.filter((call) => call.operation === 'generation');
  const peaks = [];
  for (let turn = 1; turn <= turnCount; turn++) {
    const prefix = turnPrefix(turn);
    const start = readNumber(directory, `${prefix}.start`);
    const end = readNumber(directory, `${prefix}.end`);
    let selected = [];
    if (start != null && end != null) {
      selected = generations.filter((call) => {
        const created = Date.parse(call.created_at);
        return created >= start && created <= end;
      });
    }
    peaks.push(Math.max(0, ...selected.map((call) => call.input_tokens ?? 0)));
  }
  const drops = [];
  for (let index = 1; index < peaks.length; index++) {
    const previous = peaks[index - 1];
    const current = peaks[index];
    if (previous > 20_000 && current > 0 && current < previous * 0.9) {
      drops.push({ turn: index + 1, from: previous, to: current });
    }
  }
  const compactFiles = fs
    .readdirSync(directory)
    .filter((name) => /^compact-/.test(name))
    .sort();
  return {
    peaks,
    peak: peaks.length === 0 ? 0 : Math.max(...peaks),
    final: peaks.length === 0 ? 0 : peaks[peaks.length - 1],
    cumulative: generations.reduce((sum, call) => sum + (call.input_tokens ?? 0), 0),
    drops,
    compact_files: compactFiles,
  };
}

function parseTurns(agent, directory, turnCount) {
  const turns = [];
  for (let turn = 1; turn <= turnCount; turn++) {
    const prefix = turnPrefix(turn);
    turns.push(parseAgent(agent, readText(directory, `${prefix}.jsonl`) ?? ''));
  }
  return turns;
}

function parseFork(agent, directory) {
  const status = readNumber(directory, 'fork.status');
  if (status == null) return null;
  return {
    status,
    parsed: parseAgent(agent, readText(directory, 'fork.jsonl') ?? ''),
  };
}

function promptFiles(agent, scenario, model) {
  const files = {};
  for (const [index, prompt] of (scenario.turns ?? []).entries()) {
    files[`prompt-${String(index + 1).padStart(2, '0')}.txt`] = prompt;
  }
  if (scenario.forkPrompt) files['fork.txt'] = scenario.forkPrompt;
  if (scenario.schema) {
    files['schema.json'] = JSON.stringify(scenario.schema, null, 2);
    scenario.options = { ...scenario.options, schema: scenario.schema };
  }
  if (scenario.agents) {
    scenario.options = { ...scenario.options, agentsJson: JSON.stringify(scenario.agents) };
  }
  if (agent === 'agy') {
    files['.agy/settings.json'] = agySettings(model);
  }
  if (scenario.options?.image === true && scenario.turns?.length === 1) {
    files['input.jsonl'] = `${JSON.stringify({
      type: 'user',
      message: {
        role: 'user',
        content: [
          { type: 'text', text: scenario.turns[0] },
          {
            type: 'image',
            source: { type: 'base64', media_type: 'image/png', data: imagePNG },
          },
        ],
      },
    })}\n`;
  }
  return files;
}

export async function executeScenario({ agent, scenario, model, key, keyID, maxAttempts = 1 }) {
  const relative = `scenarios/${scenario.name}`;
  const files = promptFiles(agent, scenario, model);
  const sessionId = randomUUID();
  fs.mkdirSync(path.join(runtime, 'logs'), { recursive: true });
  const log = path.join(runtime, 'logs', `${agent}-${scenario.name}.jsonl`);
  const turnCount = scenario.turns?.length ?? 0;

  let run;
  let audit;
  let turns;
  let attempts = 0;
  let result;
  for (; attempts < maxAttempts; attempts++) {
    // A retry starts from the declared fixtures, not from the previous attempt's side effects.
    const scratch = prepare(agent, relative, {
      ...(scenario.files ?? {}),
      ...fixtureFiles(agent, scenario.fixtures, `/workspace/${relative}`),
    });
    for (const [name, content] of Object.entries(files)) {
      const target = path.join(scratch.directory, name);
      fs.mkdirSync(path.dirname(target), { recursive: true });
      fs.writeFileSync(target, content);
    }
    const script = renderScript({
      agent,
      scenario,
      model,
      key,
      sessionId,
      container: scratch.container,
    });
    fs.writeFileSync(path.join(scratch.directory, 'run.sh'), script);
    chownTree(path.join(runtime, 'workspace', agent));
    const before = await snapshot(keyID);
    run = await runCompose(
      ['-w', scratch.container, '--entrypoint', 'sh', agent, `${scratch.container}/run.sh`],
      {
        SAFEAGENT_KEY: key,
        ...(agent === 'agy' ? { GEMINI_API_KEY: key, GOOGLE_GEMINI_BASE_URL: gatewayOrigin } : {}),
        ...(scenario.options?.env ?? {}),
      },
      log,
      scenario.timeout_ms ?? defaultTimeout,
    );
    const calls = await callsSince(keyID, before);
    audit = summarizeCalls(calls);
    turns = parseTurns(agent, scratch.directory, turnCount);
    const fork = parseFork(agent, scratch.directory);
    const metrics = turnMetrics(calls, scratch.directory, turnCount);
    const compactionEvents = turns.reduce((sum, turn) => sum + (turn?.compactions ?? 0), 0);
    metrics.compaction = {
      observed:
        compactionEvents > 0 || metrics.drops.length > 0 || metrics.compact_files.length > 0,
      events: compactionEvents,
      drops: metrics.drops,
      files: metrics.compact_files,
    };
    const verified = verifyScenario({
      scenario,
      agent,
      turns,
      fork,
      directory: scratch.directory,
      run,
      audit,
      turnMetrics: metrics,
    });
    const problems = [
      ...verified.problems,
      ...auditProblems(audit, {
        format: clientFormatOf(agent),
        model,
      }),
    ];
    if (scenario.name === 'long-session' || scenario.name === 'session-tools') {
      const trail = await sessionEvidence(calls);
      audit.trail = trail;
      if (trail.assigned !== trail.generations) problems.push('missing lineage assignments');
      if (!trail.linked) problems.push('no observed predecessor in the session');
      if (!trail.matched) problems.push('no client tool result linked to its proposal');
    }
    result = {
      agent,
      scenario: scenario.name,
      capability: scenario.capability ?? '',
      required: scenario.required !== false,
      format: agentCatalog[agent].format,
      model,
      attempts: attempts + 1,
      duration_ms: run.duration_ms,
      exit_code: run.code,
      status: problems.length === 0 ? 'passed' : scenario.required === false ? 'skipped' : 'failed',
      detail: problems.join('; '),
      turn_texts: turns.map((turn) => turn.text.slice(0, 160)),
      tools: [...new Set(turns.flatMap((turn) => turn.tools.map((tool) => tool.name)))],
      usage: mergeParsed(turns, agent).usage,
      reasoning_tokens: audit.reasoning_tokens,
      peak_input_tokens: metrics.peak,
      final_input_tokens: metrics.final,
      cumulative_input_tokens: metrics.cumulative,
      turn_input_tokens: metrics.peaks,
      compaction: metrics.compaction,
      parallel_groups: Math.max(0, ...turns.map((turn) => turn.parallel_groups ?? 0)),
      hooks: turns.reduce((sum, turn) => sum + (turn.hooks ?? 0), 0),
      session_ids: [...new Set(turns.map((turn) => turn.session_id).filter(Boolean))],
      fork: fork
        ? {
            status: fork.status,
            text: (fork.parsed.text ?? '').slice(0, 240),
            session_id: fork.parsed.session_id,
          }
        : null,
      audit,
    };
    if (result.status !== 'failed') break;
    if (attempts + 1 < maxAttempts) await sleep(1000);
  }
  return result;
}
