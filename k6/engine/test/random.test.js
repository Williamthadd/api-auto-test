import assert from 'node:assert/strict';
import { test } from 'node:test';
import { randomEmail, randomInt, randomItem, randomString, uuid } from '../random.js';

test('uuid', () => {
  const seen = new Set();
  for (let i = 0; i < 500; i++) seen.add(uuid());
  assert.equal(seen.size, 500);
});

test('randomInt bounds and validation', () => {
  const values = new Set();
  for (let i = 0; i < 1000; i++) values.add(randomInt(1, 3));
  assert.deepEqual([...values].sort(), [1, 2, 3]);
  assert.throws(() => randomInt(3, 1));
  assert.throws(() => randomInt(1.5, 2));
});

test('randomString charset and length', () => {
  assert.match(randomString(50, 'xy'), /^[xy]{50}$/);
  assert.throws(() => randomString(5, ''));
  assert.throws(() => randomString(-1));
});

test('randomItem and randomEmail', () => {
  assert.equal(randomItem(['only']), 'only');
  assert.throws(() => randomItem([]));
  assert.match(randomEmail(), /@example\.com$/);
});
