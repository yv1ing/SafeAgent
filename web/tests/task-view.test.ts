import assert from 'node:assert/strict';
import test from 'node:test';
import { en } from '../src/i18n/messages.ts';
import { zhCN } from '../src/i18n/zh-CN.ts';
import {
  approvalDecidable,
  coverageTone,
  integrityEventCount,
  integrityLabel,
  integrityTone,
  laneSeconds,
  matchedResults,
  spanPercent,
  taskStateTone,
  verdictTone,
} from '../src/features/tasks/view.ts';

test('task tones follow the verdict and coverage threshold', () => {
  assert.equal(verdictTone('safe'), 'accent');
  assert.equal(verdictTone('unsafe'), 'danger');
  assert.equal(verdictTone('unknown'), 'warning');
  assert.equal(coverageTone(0.95, 0.9), 'accent');
  assert.equal(coverageTone(0.5, 0.9), 'danger');
  assert.equal(taskStateTone('open'), 'accent');
  assert.equal(taskStateTone('ended'), 'neutral');
});

test('approvals are decidable only for an approver with a pending idle approval', () => {
  assert.equal(approvalDecidable(true, 'pending', false), true);
  assert.equal(approvalDecidable(false, 'pending', false), false);
  assert.equal(approvalDecidable(true, 'granted', false), false);
  assert.equal(approvalDecidable(true, 'pending', true), false);
});

test('lane positions clip to the visible window', () => {
  assert.equal(laneSeconds('not a date'), 0);
  assert.equal(laneSeconds('2026-01-01T00:00:00Z'), 1767225600000);
  assert.equal(spanPercent(0, 10, 0, 10), 100);
  assert.equal(spanPercent(20, 30, 0, 10), 0);
  assert.equal(spanPercent(5, 15, 0, 10), 50);
  assert.equal(spanPercent(0, 10, 10, 10), 0);
});

test('the timeline uses action identity even when clients recycle a tool id', () => {
  const result = {
    status: 'matched',
    tool_call_id: 'reused',
    matched_tool_call_id: 'action1',
    id: 'a',
  };
  const matches = matchedResults([
    result,
    { ...result, id: 'b', matched_tool_call_id: 'action2' },
    { ...result, id: 'c', matched_tool_call_id: '', status: 'unmatched' },
    { ...result, id: 'd', status: 'duplicate' },
  ]);
  assert.equal(matches.size, 2);
  assert.equal(matches.get('action1')?.id, 'a');
  assert.equal(matches.get('action2')?.id, 'b');
  assert.equal(matches.get('reused'), undefined);
});

test('integrity statuses localize with a safe fallback', () => {
  for (const status of ['verified', 'in_progress', 'incomplete', 'broken', 'unavailable']) {
    assert.ok(integrityLabel(en, status).length > 0);
    assert.ok(integrityLabel(zhCN, status).length > 0);
  }
  assert.equal(integrityLabel(en, 'unknown_status'), 'unknown_status');
  assert.equal(integrityTone('verified'), 'accent');
  assert.equal(integrityTone('in_progress'), 'accent');
  assert.equal(integrityTone('incomplete'), 'warning');
  assert.equal(integrityTone('broken'), 'warning');
  assert.equal(integrityTone('unavailable'), 'warning');
  assert.equal(integrityEventCount(en, 3), '3 events');
  assert.equal(integrityEventCount(zhCN, 3), '3 个事件');
});
