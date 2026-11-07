import assert from 'node:assert/strict';
import { test } from 'node:test';
import { checkName, evaluateChecks } from '../checks.js';
import { deepEqual, parsePath, query } from '../jsonpath.js';

test('jsonpath subset', () => {
  const doc = { data: { items: [{ id: 1, 'weird key': true }] }, 'a-b': null };
  assert.deepEqual(query(doc, '$.data.items[0].id'), { found: true, value: 1 });
  assert.deepEqual(query(doc, "$.data.items[0]['weird key']"), { found: true, value: true });
  assert.deepEqual(query(doc, '$.a-b'), { found: true, value: null });
  assert.equal(query(doc, '$.data.items[5]').found, false);
  assert.equal(query(doc, '$.data.items.id').found, false);
  assert.equal(query(doc, '$.missing.deeper').found, false);
  assert.deepEqual(query(doc, '$'), { found: true, value: doc });
  for (const bad of ['data.id', '$..id', '$.items[*]', '$[-1]', '$.']) assert.throws(() => parsePath(bad), bad);
  assert.ok(deepEqual({ a: [1, { b: 'x' }] }, { a: [1, { b: 'x' }] }));
  assert.ok(!deepEqual({ a: 1 }, { a: 1, b: 2 }));
  assert.ok(!deepEqual([1], { 0: 1 }));
});

test('default check is 2xx', () => {
  assert.deepEqual(evaluateChecks([], { status: 204 }), [{ name: 'status is 2xx', passed: true }]);
  assert.deepEqual(evaluateChecks(undefined, { status: 500 }), [{ name: 'status is 2xx', passed: false }]);
});

test('configured checks', () => {
  const res = { status: 201, body: '{"id": 7, "tags": ["a"], "errors": []}', durationMs: 120 };
  const checks = [
    { type: 'status_in', statuses: [200, 201] },
    { type: 'status_range', min: 300, max: 399 },
    { type: 'response_time_lt', maxMs: 100 },
    { type: 'body_contains', contains: '"id": 7' },
    { type: 'jsonpath_equals', path: '$.tags', equals: ['a'] },
    { type: 'jsonpath_equals', path: '$.id', equals: 8, name: 'custom name' },
    { type: 'graphql_no_errors' },
    { type: 'status_in', statuses: [201] }, // duplicate name → suffixed
    { type: 'status_in', statuses: [201] },
  ];
  assert.deepEqual(evaluateChecks(checks, res), [
    { name: 'status in [200, 201]', passed: true },
    { name: 'status 300-399', passed: false },
    { name: 'response time < 100ms', passed: false },
    { name: 'body contains "\\"id\\": 7"', passed: true },
    { name: '$.tags == ["a"]', passed: true },
    { name: 'custom name', passed: false },
    { name: 'no GraphQL errors', passed: true },
    { name: 'status in [201]', passed: true },
    { name: 'status in [201] #2', passed: true },
  ]);
});

test('body checks fail safely without a body', () => {
  const r = evaluateChecks(
    [
      { type: 'jsonpath_equals', path: '$.a', equals: 1 },
      { type: 'body_contains', contains: 'x' },
      { type: 'graphql_no_errors' },
    ],
    { status: 200, body: null },
  );
  assert.ok(r.every((c) => !c.passed));
  assert.equal(
    evaluateChecks([{ type: 'graphql_no_errors' }], { status: 200, body: '{"errors":[{"message":"x"}]}' })[0].passed,
    false,
  );
  assert.equal(checkName({ type: 'mystery' }), 'mystery');
});
