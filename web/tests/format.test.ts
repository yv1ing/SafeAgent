import assert from 'node:assert/strict';
import test from 'node:test';
import {
  formatBucket,
  formatCost,
  formatDate,
  formatDuration,
  formatLimit,
  formatPercent,
  formatTokens,
  priceFromMicros,
  priceToMicros,
  severityTone,
  shortId,
  stateTone,
} from '../src/lib/format.ts';

test('tokens are compacted', () => {
  assert.equal(formatTokens(999), '999');
  assert.equal(formatTokens(1500), '1.5k');
  assert.equal(formatTokens(2_500_000), '2.5M');
});

test('token units escalate when rounding reaches the next unit', () => {
  assert.equal(formatTokens(999_949), '999.9k');
  assert.equal(formatTokens(999_999), '1.0M');
  assert.equal(formatTokens(1_000_000), '1.0M');
});

test('dates include the year outside the current year', () => {
  const currentYear = new Date().getFullYear();
  const current = formatDate(new Date(currentYear, 5, 15, 12, 0, 0).toISOString(), 'en-US');
  assert.match(current, /Jun 15/);
  assert.doesNotMatch(current, new RegExp(String(currentYear)));
  const earlier = formatDate(new Date(currentYear - 1, 0, 2, 3, 4, 5).toISOString(), 'en-US');
  assert.match(earlier, /Jan 2/);
  assert.match(earlier, new RegExp(String(currentYear - 1)));
  assert.equal(formatDate(undefined, 'en-US'), '—');
  assert.equal(formatDate('not a date', 'en-US'), 'not a date');
});

test('buckets render one consistent layout per granularity', () => {
  const hour = new Date(2026, 0, 2, 13, 30, 0);
  assert.equal(formatBucket(hour.toISOString(), 'en-US', '1h'), '01:30 PM');
  assert.equal(formatBucket(hour.toISOString(), 'en-US', '15m'), '01:30 PM');
  const midnight = new Date(2026, 0, 2, 0, 0, 0);
  assert.equal(formatBucket(midnight.toISOString(), 'en-US', '6h'), 'Jan 2, 12:00 AM');
  assert.equal(formatBucket(midnight.toISOString(), 'en-US', '1d'), 'Jan 2');
});

test('costs use the recorded currency', () => {
  assert.equal(formatCost(15_000), '$0.0150');
  assert.equal(formatCost(15_000, ''), '$0.0150');
  assert.equal(formatCost(15_000, 'CNY'), '¥0.0150');
  assert.equal(formatCost(15_000, 'GBP'), '£0.0150');
  assert.equal(formatCost(15_000, 'CHF'), '0.0150 CHF');
  assert.equal(formatCost(null), '—');
});

test('prices convert between currency units and micros', () => {
  assert.equal(priceToMicros(3), 3_000_000);
  assert.equal(priceToMicros(0.015), 15_000);
  assert.equal(priceToMicros(Number.NaN), 0);
  assert.equal(priceFromMicros(15_000_000), 15);
  assert.equal(priceFromMicros(undefined), 0);
});

test('limits treat zero as unlimited', () => {
  assert.equal(formatLimit(0, 'Unlimited'), 'Unlimited');
  assert.equal(formatLimit(undefined, 'Unlimited'), 'Unlimited');
  assert.equal(formatLimit(1200, 'Unlimited'), '1,200');
});

test('durations switch to seconds', () => {
  assert.equal(formatDuration(420), '420 ms');
  assert.equal(formatDuration(2500), '2.5 s');
  assert.equal(formatDuration(0), '—');
});

test('percentages guard against an empty whole', () => {
  assert.equal(formatPercent(1, 4), '25.0%');
  assert.equal(formatPercent(1, 0), '—');
});

test('long identifiers are shortened', () => {
  assert.equal(shortId('abc'), 'abc');
  assert.equal(shortId('0123456789abcdef'), '0123456789ab…');
});

test('states and severities map to badge tones', () => {
  assert.equal(stateTone('completed'), 'success');
  assert.equal(stateTone('running'), 'info');
  assert.equal(stateTone('failed'), 'danger');
  assert.equal(stateTone('cancelled'), 'danger');
  assert.equal(stateTone(undefined), 'neutral');
  assert.equal(severityTone('high'), 'danger');
  assert.equal(severityTone(''), 'neutral');
});
