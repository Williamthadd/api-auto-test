import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createResolver } from '../vars.js';

const fixedNow = () => new Date('2026-11-07T10:00:00.123Z');

function resolver(overrides = {}) {
  return createResolver({
    vars: { hookVar: 'from-hook', shadow: 'hook' },
    data: { email: 'a@example.test', shadow: 'data', n: 7 },
    env: { baseUrl: 'http://x', shadow: 'env', envOnly: 'e' },
    secret: (k) => ({ token: 's3cret', shadow: 'secret' })[k],
    auth: (k) => ({ password: 'pw' })[k],
    vu: 3,
    iteration: 4,
    sequence: 42,
    now: fixedNow,
    ...overrides,
  });
}

test('lookup order: hook vars → dataset → env → secrets', () => {
  const r = resolver();
  assert.equal(r.resolve('{{shadow}}'), 'hook');
  assert.equal(createResolver({ data: { shadow: 'data' }, env: { shadow: 'env' } }).resolve('{{shadow}}'), 'data');
  assert.equal(createResolver({ env: { shadow: 'env' }, secret: () => 'secret' }).resolve('{{shadow}}'), 'env');
  assert.equal(r.resolve('{{token}}'), 's3cret');
  assert.equal(r.resolve('{{ envOnly }}/{{hookVar}}'), 'e/from-hook');
});

test('dataset and auth namespaces', () => {
  const r = resolver();
  assert.equal(r.resolve('{{$data.email}}'), 'a@example.test');
  assert.equal(r.resolve('{{$data.n}}'), '7');
  assert.equal(r.resolve('{{$auth.password}}'), 'pw');
  assert.equal(r.resolve('{{$data.missing}}'), '{{$data.missing}}');
});

test('built-in dynamic variables', () => {
  const r = resolver();
  assert.match(r.resolve('{{$uuid}}'), /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
  assert.notEqual(r.resolve('{{$uuid}}'), r.resolve('{{$uuid}}'));
  assert.equal(r.resolve('{{$timestamp}}'), '1794045600');
  assert.equal(r.resolve('{{$timestampMs}}'), '1794045600123');
  assert.equal(r.resolve('{{$isoTimestamp}}'), '2026-11-07T10:00:00.123Z');
  assert.equal(r.resolve('{{$vu}}-{{$iteration}}-{{$sequence}}'), '3-4-42');
  assert.match(r.resolve('{{$randomEmail}}'), /^user_[a-z0-9]{12}@example\.com$/);
  for (let i = 0; i < 200; i++) {
    const n = Number(r.resolve('{{$randomInt(5, 7)}}'));
    assert.ok(n >= 5 && n <= 7 && Number.isInteger(n), `randomInt out of range: ${n}`);
  }
  assert.equal(r.resolve('{{$randomInt(-2,-2)}}'), '-2');
  assert.match(r.resolve('{{$randomString(16)}}'), /^[A-Za-z0-9]{16}$/);
  assert.equal(r.resolve('{{$randomString(0)}}'), '');
  assert.ok(['a', 'b', 'c d'].includes(r.resolve('{{$randomItem(a, b ,c d)}}')));
});

test('invalid or unknown expressions stay visible and are reported', () => {
  const r = resolver();
  const inputs = [
    '{{nope}}',
    '{{$randomInt(5)}}',
    '{{$randomInt(9,1)}}',
    '{{$randomInt(a,b)}}',
    '{{$randomString(-1)}}',
    '{{$randomString(100001)}}',
    '{{$randomItem()}}',
    '{{$uuid(1)}}',
    '{{$bogus}}',
  ];
  for (const s of inputs) assert.equal(r.resolve(s), s, s);
  assert.deepEqual(r.unresolved().sort(), inputs.map((s) => s.slice(2, -2)).sort());
});

test('non-strings and plain text are returned unchanged', () => {
  const r = resolver();
  assert.equal(r.resolve(undefined), undefined);
  assert.equal(r.resolve(5), 5);
  assert.equal(r.resolve('no templates { here }'), 'no templates { here }');
  assert.equal(r.resolve('{"a": "{{baseUrl}}"}'), '{"a": "http://x"}');
});
