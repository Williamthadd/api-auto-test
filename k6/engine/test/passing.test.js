import assert from 'node:assert/strict';
import { test } from 'node:test';
import { graphqlParts } from '../protocols/graphql.js';
import {
  leftoverTemplates,
  parseExact,
  readValue,
  setInJson,
  setPath,
  stringifyExact,
  valueText,
  variableValue,
} from '../passing.js';

const source = (over = {}) => ({
  status: 200,
  headers: { 'X-Trace': 't-1', 'Content-Type': 'application/json' },
  cookies: { sid: 'abc' },
  body: JSON.stringify({ data: [{ id: 7, name: 'Ann', none: null, blank: '', off: false, zero: 0 }] }),
  ...over,
});
const read = (from, path, s = source()) => readValue({ from, path }, s, 'Get cases');

test('values are read from the body, headers, cookies and status, with their type', () => {
  assert.equal(read('body', '$.data[0].id'), 7);
  assert.equal(read('body', '$.data[0].off'), false);
  assert.equal(read('body', '$.data[0].zero'), 0);
  assert.equal(read('body', '$.data[0]').name, 'Ann');
  assert.equal(read('header', 'x-trace'), 't-1');
  assert.equal(read('cookie', 'sid'), 'abc');
  assert.equal(read('status', ''), 200);
});

test('a value that is not there fails with what is missing and where', () => {
  assert.throws(
    () => read('body', '$.data[3].id'),
    /^Error: \$\.data\[3\]\.id is not in the response of "Get cases" \(HTTP 200\)$/,
  );
  assert.throws(() => read('body', '$.data[0].none'), /is empty in the response/);
  assert.throws(() => read('body', '$.data[0].blank'), /is empty in the response/);
  assert.throws(() => read('header', 'X-Nope'), /header X-Nope is not in the response/);
  assert.throws(() => read('cookie', 'toString'), /cookie toString is not in the response/);
  assert.throws(() => read('body', '$.id', source({ status: 502, body: '<html>' })), /\(HTTP 502\) is not JSON/);
  assert.throws(() => read('body', '$.id', null), /"Get cases" got no response to take \$\.id from/);
});

test('64-bit ids keep every digit', () => {
  const s = source({
    body: '{"id": 1234567890123456789, "text": "id 9999999999999999999", "small": 12, "n": -9223372036854775808}',
  });
  assert.equal(valueText(read('body', '$.id', s)), '1234567890123456789');
  assert.equal(variableValue(read('body', '$.id', s)), '1234567890123456789');
  assert.equal(read('body', '$.text', s), 'id 9999999999999999999');
  assert.equal(read('body', '$.small', s), 12);
  assert.equal(
    setInJson('{"ref": 9007199254740993}', [{ path: '$.caseId', value: read('body', '$.id', s) }]),
    '{"ref":9007199254740993,"caseId":1234567890123456789}',
  );
  assert.equal(valueText(read('body', '$', s)).includes('-9223372036854775808'), true);
  assert.equal(variableValue(read('body', '$', s)).includes('"id":1234567890123456789'), true);
  assert.throws(() => parseExact('{"id": 1234567890123456789'));
  assert.equal(stringifyExact(parseExact('[1e3, 0.5, 12345678901234567890]')), '[1000,0.5,12345678901234567890]');
});

test('values become text for parameters and headers', () => {
  assert.equal(valueText('a b'), 'a b');
  assert.equal(valueText(true), 'true');
  assert.equal(valueText(1.5), '1.5');
  assert.equal(valueText({ a: [1] }), '{"a":[1]}');
  assert.deepEqual(variableValue({ a: [1] }), { a: [1] });
});

test('setPath creates what is missing and refuses what does not fit', () => {
  assert.deepEqual(setPath({}, '$.user.id', 1), { user: { id: 1 } });
  assert.deepEqual(setPath({ items: null }, '$.items[0].id', 1), { items: [{ id: 1 }] });
  assert.deepEqual(setPath({ items: [{ id: 0, q: 2 }] }, '$.items[0].id', 1), { items: [{ id: 1, q: 2 }] });
  assert.deepEqual(setPath([1], '$[1]', 2), [1, 2]);
  assert.throws(() => setPath({}, '$.items[999999999]', 1), /\$\.items has only 0 items/);
  assert.throws(() => setPath({ a: 'text' }, '$.a.b', 1), /\$\.a is not an object/);
  assert.throws(() => setPath({ a: {} }, '$.a[0]', 1), /\$\.a is not a list/);
  assert.throws(() => setPath([], '$.a', 1), /\$ is not an object/);
  const o = setPath({}, '$.__proto__.polluted', 'yes');
  assert.equal({}.polluted, undefined);
  assert.equal(JSON.stringify(o), '{"__proto__":{"polluted":"yes"}}');
});

test('a JSON body can have a template where the value goes', () => {
  const set = (text) => setInJson(text, [{ path: '$.caseId', value: 7 }]);
  assert.equal(set('{"caseId": {{caseId}}, "note": "a {{x}} b"}'), '{"caseId":7,"note":"a {{x}} b"}');
  assert.equal(set('{"caseId": "{{caseId}}"}'), '{"caseId":7}');
  assert.equal(set(''), '{"caseId":7}');
  assert.throws(() => set('{oops'), /not valid JSON/);
});

test('GraphQL variables can be set', () => {
  const parts = graphqlParts({ query: 'query Q($id: ID!) { a }', variables: '{"id": {{id}}, "first": 1}' }, (s) => s, [
    { path: '$.id', value: 'c-7' },
  ]);
  assert.deepEqual(parts.variables, { id: 'c-7', first: 1 });
});

test('only templates that are still in the request count as missing', () => {
  const p = {
    displayUrl: 'http://x/a?q=%7B%7B%20inQuery%20%7D%7D',
    headers: { 'X-A': '{{inHeader}}' },
    params: { cookies: { c: '{{inCookie}}' } },
    body: '{"a":"{{inBody}}"}',
  };
  assert.deepEqual(leftoverTemplates(p, ['inQuery', 'inHeader', 'inCookie', 'inBody', 'replaced', '$randomInt(x)']), [
    'inQuery',
    'inHeader',
    'inCookie',
    'inBody',
  ]);
  assert.deepEqual(leftoverTemplates({ url: 'http://x/%', headers: {}, body: { f: '{{field}}', file: {} } }, ['field', 'x']), [
    'field',
  ]);
});
