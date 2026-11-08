import assert from 'node:assert/strict';
import test from 'node:test';
import { describe, locationOf } from '../errloc.js';

const stack = 'Error: boom\n\tat beforeRequest (file:///run/abc/hooks.js:12:5(7))\n\tat file:///run/abc/main.js:99:3(1)\n';

test('locationOf reads the first frame in hooks.js', () => {
  assert.deepEqual(locationOf(stack), { line: 12, column: 5 });
});

test('locationOf ignores frames outside hooks.js and non-strings', () => {
  assert.equal(locationOf('Error\n\tat file:///run/main.js:3:1'), null);
  assert.equal(locationOf(undefined), null);
  assert.equal(locationOf(42), null);
});

test('describe appends the location when there is one', () => {
  assert.equal(describe({ message: 'boom', stack }), 'boom (hooks.js:12:5)');
  assert.equal(describe({ message: 'plain', stack: 'Error: plain' }), 'plain');
  assert.equal(describe('just a string'), 'just a string');
  assert.equal(describe(new Error('real error')), 'real error');
});
