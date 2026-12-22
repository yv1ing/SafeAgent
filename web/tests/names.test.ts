import assert from 'node:assert/strict';
import test from 'node:test';
import { splitNames } from '../src/lib/names.ts';
import {
  globalItemForPath,
  normalizePath,
  projectItemForPath,
  projectSectionFromPath,
  visibleItems,
  globalItems,
  projectSections,
} from '../src/app/navigation.ts';
import { ruleInput, rulePayload } from '../src/features/redaction/rule.ts';

test('splitNames trims, splits and deduplicates', () => {
  assert.deepEqual(splitNames(' a, b\n\n c ,a '), ['a', 'b', 'c']);
  assert.deepEqual(splitNames('   '), []);
});

test('navigation normalizes the console base and filters permissions', () => {
  assert.equal(normalizePath('/console'), '/');
  assert.equal(normalizePath('/console/projects/p/calls'), '/projects/p/calls');
  assert.equal(projectSectionFromPath('/console/projects/p/unknown'), 'overview');
  assert.equal(projectSectionFromPath('/projects/p/redaction'), 'redaction');
  assert.equal(projectItemForPath('/console/projects/p/routes').section, 'routes');
  assert.equal(globalItemForPath('/console/operations')?.key, 'operations');
  assert.equal(globalItemForPath('/console/projects/p')?.key, 'projects');
  assert.equal(
    visibleItems(globalItems, false, false).some((item) => item.admin),
    false,
  );
  assert.equal(
    visibleItems(projectSections, false, true).some((item) => item.approver),
    true,
  );
  assert.equal(
    visibleItems(projectSections, false, false).some((item) => item.approver),
    false,
  );
});

test('rule payloads drop fields that do not belong to the selected kind', () => {
  const builtin = ruleInput({
    id: 'r1',
    kind: 'builtin',
    detector: 'email',
    pattern: 'x',
    capture: '(.*)',
    action: 'replace',
    label: 'EMAIL',
    enabled: true,
    version: 2,
    project_id: 'p',
  } as never);
  const builtinPayload = rulePayload(builtin);
  assert.equal(builtinPayload.detector, 'email');
  assert.equal(builtinPayload.pattern, undefined);
  assert.equal(builtinPayload.capture, undefined);
  assert.equal(builtinPayload.version, 2);
  const regexPayload = rulePayload({ ...builtin, kind: 'regex', pattern: 'x+' });
  assert.equal(regexPayload.pattern, 'x+');
  assert.equal(regexPayload.detector, undefined);
});
