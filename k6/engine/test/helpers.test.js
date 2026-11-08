import assert from 'node:assert/strict';
import { createHash, createHmac } from 'node:crypto';
import test from 'node:test';
import { createHelpers } from '../helpers.js';

function make(overrides = {}) {
  const slept = [];
  const h = createHelpers({
    b64encode: (s) => Buffer.from(s, 'utf8').toString('base64'),
    b64decode: (s) => Buffer.from(s, 'base64').toString('utf8'),
    sha256Hex: (s) => createHash('sha256').update(s).digest('hex'),
    hmacSha256Hex: (k, s) => createHmac('sha256', k).update(s).digest('hex'),
    sleep: (n) => slept.push(n),
    now: () => Date.UTC(2026, 10, 8, 1, 2, 3, 456),
    ...overrides,
  });
  return { h, slept };
}

test('uuid is a v4 uuid and unique', () => {
  const { h } = make();
  const a = h.uuid();
  assert.match(a, /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
  assert.notEqual(a, h.uuid());
});

test('randomInt is inclusive and validates its arguments', () => {
  const { h } = make();
  const seen = new Set();
  for (let i = 0; i < 400; i++) seen.add(h.randomInt(1, 3));
  assert.deepEqual([...seen].sort(), [1, 2, 3]);
  assert.equal(h.randomInt(5, 5), 5);
  assert.throws(() => h.randomInt(3, 1), /randomInt/);
  assert.throws(() => h.randomInt(1.5, 3), /randomInt/);
});

test('randomString honours length and charset', () => {
  const { h } = make();
  assert.equal(h.randomString(0), '');
  assert.match(h.randomString(40), /^[A-Za-z0-9]{40}$/);
  assert.match(h.randomString(30, 'ab'), /^[ab]{30}$/);
  assert.throws(() => h.randomString(-1), /randomString/);
  assert.throws(() => h.randomString(5, ''), /charset/);
  assert.throws(() => h.randomString(10_001), /randomString/);
});

test('randomItem picks from the array and rejects empty input', () => {
  const { h } = make();
  const items = ['a', 'b', 'c'];
  for (let i = 0; i < 50; i++) assert.ok(items.includes(h.randomItem(items)));
  assert.throws(() => h.randomItem([]), /non-empty array/);
  assert.throws(() => h.randomItem('abc'), /non-empty array/);
});

test('randomEmail uses the reserved example.com domain', () => {
  const { h } = make();
  assert.match(h.randomEmail(), /^user_[a-z0-9]{12}@example\.com$/);
});

test('now and isoNow follow the injected clock', () => {
  const { h } = make();
  assert.equal(h.now(), Date.UTC(2026, 10, 8, 1, 2, 3, 456));
  assert.equal(h.isoNow(), '2026-11-08T01:02:03.456Z');
});

test('sleep forwards seconds and validates them', () => {
  const { h, slept } = make();
  h.sleep(0.25);
  h.sleep(0);
  assert.deepEqual(slept, [0.25, 0]);
  for (const bad of [-1, '1', NaN, 3601, undefined]) assert.throws(() => h.sleep(bad), /sleep\(seconds\)/);
});

test('base64 round trips unicode', () => {
  const { h } = make();
  assert.equal(h.base64Encode('hello wörld ✓'), Buffer.from('hello wörld ✓').toString('base64'));
  assert.equal(h.base64Decode(h.base64Encode('hello wörld ✓')), 'hello wörld ✓');
  assert.throws(() => h.base64Encode(5), /needs a string/);
});

test('sha256Hex and hmacSha256Hex match known vectors', () => {
  const { h } = make();
  assert.equal(h.sha256Hex('abc'), 'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad');
  // RFC 4231 test case 2
  assert.equal(
    h.hmacSha256Hex('Jefe', 'what do ya want for nothing?'),
    '5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843',
  );
  assert.throws(() => h.hmacSha256Hex('k'), /needs a string/);
});

test('the helper object is frozen', () => {
  const { h } = make();
  assert.throws(() => {
    h.uuid = () => 'x';
  }, TypeError);
});
