// Declarative checks for a scenario. The executor supplies parsed turns, the host workspace, the
// gateway aggregate and the per-turn input series; verify turns them into problems plus the metrics
// the report needs.
import { clean, readText } from './exec.mjs';
import { failedTools, toolSucceeded } from '../parser/index.mjs';

function readJSONFile(directory, name) {
  const value = readText(directory, name);
  if (value == null) return null;
  try {
    return JSON.parse(value);
  } catch {
    return null;
  }
}

function stripFence(value) {
  const text = clean(value);
  const fenced = text.match(/```(?:json)?\s*([\s\S]*?)```/i);
  return fenced ? fenced[1].trim() : text;
}

function structuredValue(agent, parsed, directory) {
  if ((agent === 'claude' || agent === 'agy') && parsed.structured != null)
    return parsed.structured;
  if (agent === 'codex') return readJSONFile(directory, 'structured.json');
  try {
    return JSON.parse(stripFence(parsed.text));
  } catch {
    return null;
  }
}

function markerExpression(marker) {
  return new RegExp(`\\b${marker}\\b`);
}

function markerCount(text, marker) {
  return (text.match(new RegExp(`\\b${marker}\\b`, 'g')) ?? []).length;
}

function markerOrder(text, markers) {
  let cursor = 0;
  for (const marker of markers) {
    const match = markerExpression(marker).exec(text.slice(cursor));
    if (!match) return false;
    cursor += match.index + match[0].length;
  }
  return true;
}

function fileProblems(directory, checks) {
  const problems = [];
  for (const check of checks) {
    const content = readText(directory, check.name);
    if (content === null) {
      problems.push(`artifact ${check.name} is missing`);
      continue;
    }
    if (check.equals != null && clean(content) !== clean(check.equals)) {
      problems.push(`artifact ${check.name} is ${JSON.stringify(clean(content).slice(0, 120))}`);
    }
    if (check.contains && !content.includes(check.contains)) {
      problems.push(`artifact ${check.name} lacks ${JSON.stringify(check.contains)}`);
    }
    if (check.markers) {
      for (const marker of check.markers) {
        const count = markerCount(content, marker);
        if (count !== 1) problems.push(`artifact ${check.name} has ${count} copies of ${marker}`);
      }
      if (!markerOrder(content, check.markers)) {
        problems.push(`artifact ${check.name} lists the markers out of order`);
      }
    }
  }
  return problems;
}

export function verifyScenario({
  scenario,
  agent,
  turns,
  fork,
  directory,
  run,
  audit,
  turnMetrics,
}) {
  const verify = scenario.verify ?? {};
  const problems = [];
  const parsed = turns[turns.length - 1];
  if (run.timedOut) problems.push(`timed out after ${run.timeout_ms} ms`);
  if (run.code !== 0) {
    const tail = clean(run.stderr).split('\n').slice(-2).join(' ');
    problems.push(`runner exit ${run.code}${tail ? `: ${tail}` : ''}`);
  }
  for (const [index, parsedTurn] of turns.entries()) {
    if (parsedTurn?.error) problems.push(`turn ${index + 1} reported ${parsedTurn.error}`);
  }
  if (parsed?.error) problems.push(`agent reported ${parsed.error}`);

  if (verify.turnTexts) {
    for (const [index, expected] of verify.turnTexts.entries()) {
      const text = turns[index]?.text ?? '';
      if (!text.includes(expected)) {
        problems.push(`turn ${index + 1} text lacks ${JSON.stringify(expected)}`);
      }
    }
  }
  if (verify.text && !(parsed?.text ?? '').includes(verify.text)) {
    problems.push(`final text lacks ${JSON.stringify(verify.text)}`);
  }
  if (verify.textPattern && !verify.textPattern.test(parsed?.text ?? '')) {
    problems.push(`final text does not match ${verify.textPattern}`);
  }
  if (verify.finalMarkers) {
    const text = turns.map((turn) => turn?.text ?? '').join('\n');
    for (const marker of verify.finalMarkers) {
      if (!markerExpression(marker).test(text)) problems.push(`final answer lacks ${marker}`);
    }
    if (!markerOrder(text, verify.finalMarkers)) {
      problems.push('final answer lists the markers out of order');
    }
  }
  const fileChecks = [];
  if (verify.file) fileChecks.push(verify.file);
  if (verify.files) fileChecks.push(...verify.files);
  if (verify.ledgerMarkers) {
    fileChecks.push({ name: 'ledger.txt', markers: verify.ledgerMarkers });
  }
  problems.push(...fileProblems(directory, fileChecks));

  const tools = turns.flatMap((turn) => turn?.tools ?? []);
  const toolsAnyMode = verify.toolsAny === true;
  if (verify.tools && !toolsAnyMode) {
    for (const name of verify.tools) {
      if (!tools.some((tool) => tool.name === name && tool.ok !== false)) {
        problems.push(`tool ${name} was not observed`);
      }
    }
  }
  if (toolsAnyMode) {
    if (!verify.tools?.some((name) => toolSucceeded({ tools }, name))) {
      problems.push(`none of the tools ${verify.tools?.join('/')} was observed`);
    }
  } else if (Array.isArray(verify.toolsAny)) {
    if (!verify.toolsAny.some((name) => toolSucceeded({ tools }, name))) {
      problems.push(`none of the tools ${verify.toolsAny.join('/')} was observed`);
    }
  }
  if (verify.observedTools) {
    const seen = new Set(tools.map((tool) => tool.name));
    const missing = verify.observedTools.filter((name) => !seen.has(name));
    if (missing.length > 0) problems.push(`tools ${missing.join('/')} were never called`);
  }
  if (verify.toolsContain) {
    const matched = tools.some(
      (tool) => tool.name.toLowerCase().includes(verify.toolsContain) && tool.ok !== false,
    );
    if (!matched) {
      problems.push(
        `no tool name contains ${verify.toolsContain} (saw ${
          [...new Set(tools.map((tool) => tool.name))].join(', ') || 'none'
        })`,
      );
    }
  }
  if (verify.toolCount && tools.length < verify.toolCount) {
    problems.push(`only ${tools.length} tool calls were observed, expected ${verify.toolCount}`);
  }
  if (verify.allowFailedTools !== true) {
    const failed = failedTools({ tools });
    if (failed.length > 0) problems.push(`tools failed: ${failed.join(', ')}`);
  }
  if (verify.parallelGroups) {
    const groups = Math.max(0, ...turns.map((turn) => turn?.parallel_groups ?? 0));
    if (groups < verify.parallelGroups) {
      problems.push(
        `the largest tool batch held ${groups} calls, expected ${verify.parallelGroups}`,
      );
    }
  }
  if (verify.minCalls && audit.calls < verify.minCalls) {
    problems.push(`the gateway recorded ${audit.calls} calls, expected ${verify.minCalls}`);
  }
  if (verify.inputGrowth && turnMetrics.peaks.length >= 2) {
    const first = turnMetrics.peaks[0];
    const last = turnMetrics.peaks[turnMetrics.peaks.length - 1];
    if (!(last > first)) {
      problems.push(`the session did not replay history: input ${first} -> ${last} tokens`);
    }
  }
  if (verify.peakInputTokens && turnMetrics.peak < verify.peakInputTokens) {
    problems.push(
      `peak turn input was ${turnMetrics.peak} tokens, expected ${verify.peakInputTokens}`,
    );
  }
  if (verify.cumulativeInputTokens && turnMetrics.cumulative < verify.cumulativeInputTokens) {
    problems.push(
      `cumulative input was ${turnMetrics.cumulative} tokens, expected ${verify.cumulativeInputTokens}`,
    );
  }
  if (
    verify.compaction &&
    verify.compactionRequired !== false &&
    !turnMetrics.compaction.observed
  ) {
    problems.push('no compaction event or input drop was observed');
  }
  if (verify.reasoningTokens) {
    const reasoning = (audit.reasoning_tokens ?? 0) + (parsed?.usage?.reasoning_tokens ?? 0);
    if (reasoning <= 0) problems.push('neither the CLI nor the gateway reported reasoning tokens');
  }
  if (verify.hookEvents) {
    const hooks = turns.reduce((sum, turn) => sum + (turn?.hooks ?? 0), 0);
    if (hooks <= 0) problems.push('the CLI emitted no hook event');
  }
  if (verify.structured) {
    const value = structuredValue(agent, parsed, directory);
    if (!value || typeof value !== 'object') {
      problems.push('the agent did not produce a structured object');
    } else {
      for (const [key, expected] of Object.entries(verify.structured)) {
        if (value[key] !== expected) {
          problems.push(`structured field ${key} is ${JSON.stringify(value[key])}`);
        }
      }
    }
  }
  if (verify.fork) {
    if (!fork) {
      problems.push('the fork turn was not run');
    } else {
      if (fork.status !== 0) problems.push(`fork turn exit ${fork.status}`);
      if (fork.parsed.error) problems.push(`fork reported ${fork.parsed.error}`);
      for (const marker of verify.forkMarkers ?? []) {
        if (!markerExpression(marker).test(fork.parsed.text)) {
          problems.push(`fork answer lacks ${marker}`);
        }
      }
      if (!markerOrder(fork.parsed.text, verify.forkMarkers ?? [])) {
        problems.push('fork answer lists the markers out of order');
      }
      const source = turns.find((turn) => turn?.session_id)?.session_id ?? '';
      const forked = fork.parsed.session_id ?? '';
      if (source && forked && source === forked) {
        problems.push('the fork reused the source session id');
      }
    }
  }
  return { problems, tools };
}
