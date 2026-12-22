import assert from 'node:assert/strict';
import test from 'node:test';
import { en } from '../src/i18n/messages.ts';
import { zhCN } from '../src/i18n/zh-CN.ts';
import { errorMessage, findingLabel, interpolate } from '../src/i18n/text.ts';
import { ApiError } from '../src/api/client.ts';

function entries(value: object, prefix = ''): [string, unknown][] {
  return Object.entries(value).flatMap(([key, nested]) =>
    nested && typeof nested === 'object'
      ? entries(nested, `${prefix}${key}.`)
      : [[`${prefix}${key}`, nested] as [string, unknown]],
  );
}

test('translation catalogs have identical keys', () => {
  assert.deepEqual(
    entries(zhCN)
      .map(([key]) => key)
      .sort(),
    entries(en)
      .map(([key]) => key)
      .sort(),
  );
});

test('no translation is empty', () => {
  for (const [key, value] of entries(en)) {
    assert.equal(typeof value, 'string', key);
    assert.ok((value as string).trim().length > 0, key);
  }
  for (const [key, value] of entries(zhCN)) {
    assert.equal(typeof value, 'string', key);
    assert.ok((value as string).trim().length > 0, key);
  }
});

test('chinese catalog is actually translated', () => {
  const english = new Map(entries(en));
  const chinese = new Map(entries(zhCN));
  let translated = 0;
  for (const [key, value] of chinese) {
    if (value !== english.get(key)) translated += 1;
  }
  assert.ok(translated / chinese.size > 0.8, 'most keys must differ from English');
});

function placeholders(value: string): string[] {
  return [...value.matchAll(/\{(\w+)\}/g)].map((match) => match[1]).sort();
}

test('translations keep the same interpolation placeholders', () => {
  const english = new Map(entries(en));
  const chinese = new Map(entries(zhCN));
  for (const [key, value] of english) {
    assert.deepEqual(placeholders(chinese.get(key) as string), placeholders(value as string), key);
  }
});

test('translation helpers handle placeholders, API errors and unknown codes', () => {
  assert.equal(interpolate('{count} of {total}', { count: 1 }), '1 of {total}');
  assert.equal(interpolate('{count}', { count: 2 }), '2');
  assert.equal(
    errorMessage(en, new ApiError(400, 'invalid_request', 'bad')),
    en.errors.invalid_request,
  );
  assert.equal(errorMessage(en, new Error('network')), en.errors.network_error);
  assert.equal(findingLabel(en, 'unknown_code'), en.findingCodes.unknown);
});
