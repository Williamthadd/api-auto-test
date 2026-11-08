import assert from 'node:assert/strict';
import test from 'node:test';
import { describeMatch, findFrom, matches } from '../wsmatch.js';

test('contains, regex and jsonpath_equals match message text', () => {
  assert.equal(matches({ type: 'contains', value: 'ok' }, 'all ok here'), true);
  assert.equal(matches({ type: 'contains', value: 'nope' }, 'all ok here'), false);
  assert.equal(matches({ type: 'regex', value: '^seq":\\d+' }, 'seq":3'), true);
  assert.equal(matches({ type: 'jsonpath_equals', path: '$.data.id', equals: 7 }, '{"data":{"id":7}}'), true);
  assert.equal(matches({ type: 'jsonpath_equals', path: '$.data.id', equals: 7 }, '{"data":{"id":8}}'), false);
});

test('an invalid regular expression or non-JSON text never matches', () => {
  assert.equal(matches({ type: 'regex', value: '([' }, 'anything'), false);
  assert.equal(matches({ type: 'jsonpath_equals', path: '$.a', equals: 1 }, 'not json'), false);
  assert.equal(matches({ type: 'unknown' }, 'x'), false);
  assert.equal(matches({ type: 'contains', value: 'x' }, undefined), false);
});

test('findFrom returns the first match at or after the cursor', () => {
  const msgs = ['a', 'b-1', 'b-2', 'c'];
  assert.equal(findFrom({ type: 'contains', value: 'b' }, msgs, 0), 1);
  assert.equal(findFrom({ type: 'contains', value: 'b' }, msgs, 2), 2);
  assert.equal(findFrom({ type: 'contains', value: 'a' }, msgs, 1), -1);
});

test('describeMatch names the match for check names', () => {
  assert.equal(describeMatch({ type: 'contains', value: 'ok' }), 'contains "ok"');
  assert.equal(describeMatch({ type: 'regex', value: 'a+' }), 'matches /a+/');
  assert.equal(describeMatch({ type: 'jsonpath_equals', path: '$.id', equals: 3 }), '$.id == 3');
});
