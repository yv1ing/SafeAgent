import assert from 'node:assert/strict';
import test from 'node:test';
import {
  approvalDecidable,
  coverageTone,
  trajectoryStateTone,
  verdictTone,
} from '../src/features/trajectories/view.ts';

test('trajectory tones follow the verdict and coverage threshold', () => {
  assert.equal(verdictTone('safe'), 'accent');
  assert.equal(verdictTone('unsafe'), 'danger');
  assert.equal(verdictTone('unknown'), 'warning');
  assert.equal(coverageTone(0.95, 0.9), 'accent');
  assert.equal(coverageTone(0.5, 0.9), 'danger');
  assert.equal(trajectoryStateTone('open'), 'accent');
  assert.equal(trajectoryStateTone('ended'), 'neutral');
});

test('approvals are decidable only for an administrator with a pending idle approval', () => {
  assert.equal(approvalDecidable(true, 'pending', false), true);
  assert.equal(approvalDecidable(false, 'pending', false), false);
  assert.equal(approvalDecidable(true, 'granted', false), false);
  assert.equal(approvalDecidable(true, 'pending', true), false);
});
