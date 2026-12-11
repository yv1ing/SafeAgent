import assert from 'node:assert/strict';
import test from 'node:test';
import { renderScript } from './command.mjs';

function render(turns) {
  return renderScript({
    agent: 'agy',
    scenario: { turns },
    model: 'lab-gemini',
    key: 'lab-key',
    sessionId: 'generated-session',
    container: '/workspace/scenario',
  });
}

test('Agy creates the first turn conversation and resumes it afterwards', () => {
  const script = render(['first', 'second']);
  const lines = script.split('\n');
  const first = lines.find((line) => line.includes('turn-01.jsonl'));
  const second = lines.find((line) => line.includes('turn-02.jsonl'));
  assert.ok(!first.includes('--conversation'));
  assert.ok(script.includes('AGY_CONVERSATION=$(jq -r'));
  assert.ok(second.includes('--conversation "$AGY_CONVERSATION"'));
  assert.ok(!script.includes('generated-session'));
});

test('Agy single-turn scenarios start no conversation', () => {
  const script = render(['only']);
  assert.ok(!script.includes('--conversation'));
  assert.ok(!script.includes('AGY_CONVERSATION'));
});
