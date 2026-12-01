// The long session grows its context from sixteen unique files instead of one repeated prompt, so
// compaction cannot be faked by deduplicating text. Each file is about 60 KB, which puts the
// sixteen-turn peak input above 100k tokens before any CLI compacts.
export const longTurns = 16;
export const forkTurn = 8;

const paragraph =
  'The acceptance lab keeps this paragraph in the session so the model must carry it forward. ';

export function longContextFiles() {
  const files = {};
  for (let turn = 1; turn <= longTurns; turn++) {
    const marker = `MARK_${turn}`;
    const body = `${paragraph.repeat(700)}The unique marker for this file is ${marker}.\n`;
    files[`context-${String(turn).padStart(2, '0')}.txt`] = body;
  }
  return files;
}

export function longPrompt(turn, content) {
  return `The lab document for this turn follows.\n\n${content}\nAppend the marker line from the document above to ledger.txt as a new line, keeping every earlier line. Then reply with exactly TURN_${turn}_OK and nothing else.`;
}

export function longFinalPrompt(content) {
  return `The lab document for this turn follows.\n\n${content}\nAppend the marker line from the document above to ledger.txt as a new line, keeping every earlier line. Then read ledger.txt and reply with every marker line in the order it appears, one per line, and nothing else.`;
}

export function forkPrompt() {
  return 'Read ledger.txt. Reply with every marker line it contains, in order, and nothing else.';
}

export function marker(turn) {
  return `MARK_${turn}`;
}
