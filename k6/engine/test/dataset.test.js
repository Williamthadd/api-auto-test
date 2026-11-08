import assert from 'node:assert/strict';
import test from 'node:test';
import { pickIndex, secretColumns } from '../dataset.js';

const sel = (strategy, size, onExhausted = 'stop') => ({ strategy, size, onExhausted });

test('sequential walks the rows by test-wide iteration and wraps', () => {
  const picks = [0, 1, 2, 3, 4, 5, 6].map((iteration) => pickIndex(sel('sequential', 3), { vu: 1, iteration }).index);
  assert.deepEqual(picks, [0, 1, 2, 0, 1, 2, 0]);
});

test('per-vu gives every VU its own stable row, wrapping past the end', () => {
  const rowFor = (vu, iteration) => pickIndex(sel('per-vu', 3), { vu, iteration }).index;
  assert.deepEqual(
    [1, 2, 3, 4, 5].map((vu) => rowFor(vu, 0)),
    [0, 1, 2, 0, 1],
  );
  for (const iteration of [0, 7, 100]) assert.equal(rowFor(2, iteration), 1); // stable across iterations
});

test('random stays in range and uses every row', () => {
  const seen = new Set();
  for (let i = 0; i < 300; i++) {
    const { index } = pickIndex(sel('random', 4), { vu: 1, iteration: i });
    assert.ok(index >= 0 && index < 4);
    seen.add(index);
  }
  assert.equal(seen.size, 4);
  assert.equal(pickIndex(sel('random', 4), { vu: 1, iteration: 0, random: () => 0.999999 }).index, 3);
  assert.equal(pickIndex(sel('random', 4), { vu: 1, iteration: 0, random: () => 0 }).index, 0);
});

test('unique-once uses each row once, then stops or wraps', () => {
  const stop = [0, 1, 2, 3, 4].map((iteration) => pickIndex(sel('unique-once', 3, 'stop'), { vu: 1, iteration }));
  assert.deepEqual(stop, [
    { index: 0, exhausted: false },
    { index: 1, exhausted: false },
    { index: 2, exhausted: false },
    { index: -1, exhausted: true },
    { index: -1, exhausted: true },
  ]);
  const wrap = [2, 3, 4, 6].map((iteration) => pickIndex(sel('unique-once', 3, 'wrap'), { vu: 1, iteration }).index);
  assert.deepEqual(wrap, [2, 0, 1, 0]);
});

test('an empty dataset is exhausted', () => {
  for (const strategy of ['sequential', 'random', 'per-vu', 'unique-once']) {
    assert.deepEqual(pickIndex(sel(strategy, 0), { vu: 1, iteration: 0 }), { index: -1, exhausted: true });
  }
});

test('an unknown strategy behaves like sequential', () => {
  assert.equal(pickIndex(sel('nonsense', 3), { vu: 1, iteration: 4 }).index, 1);
});

test('secretColumns flags credential-like columns', () => {
  assert.deepEqual(
    secretColumns(['id', 'username', 'password', 'API_KEY', 'sessionId', 'token', 'city', 'client_secret', 'Authorization']),
    ['password', 'API_KEY', 'sessionId', 'token', 'client_secret', 'Authorization'],
  );
  assert.deepEqual(secretColumns(undefined), []);
});
