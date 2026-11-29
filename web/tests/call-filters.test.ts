import assert from 'node:assert/strict';
import test from 'node:test';
import {
  filtersOf,
  hasFilters,
  listParams,
  validateCallsSearch,
} from '../src/features/calls/search.ts';

test('call filters accept only known values and keep selectors', () => {
  const parsed = validateCallsSearch({
    state: 'completed',
    min_severity: 'high',
    lane: 'main',
    operation: 'generation',
    purpose: 'chat',
    outcome: 'ok',
    model: 'gpt-5',
    agent_key_id: 'key_1',
    call: 'call_1',
  });
  assert.equal(parsed.state, 'completed');
  assert.equal(parsed.min_severity, 'high');
  assert.equal(parsed.lane, 'main');
  assert.equal(parsed.operation, 'generation');
  assert.equal(parsed.purpose, 'chat');
  assert.equal(parsed.outcome, 'ok');
  assert.equal(parsed.model, 'gpt-5');
  assert.equal(parsed.agent_key_id, 'key_1');
  assert.equal(parsed.call, 'call_1');
  const invalid = validateCallsSearch({ state: 'not-a-state', purpose: 'not-a-purpose' });
  assert.equal(invalid.state, undefined);
  assert.equal(invalid.purpose, undefined);
});

test('the selected call is not part of the list filters', () => {
  assert.deepEqual(filtersOf({ state: 'failed', call: 'call_1' }), { state: 'failed' });
});

test('filters report presence and lane selection overrides auxiliary', () => {
  assert.equal(hasFilters({}), false);
  assert.equal(hasFilters({ state: 'failed' }), true);
  assert.deepEqual(listParams({ lane: 'side', include_auxiliary: true }), {
    lane: 'side',
    include_auxiliary: undefined,
  });
  assert.deepEqual(listParams({ include_auxiliary: true }), { include_auxiliary: true });
});
