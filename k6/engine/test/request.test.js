import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  appendQuery,
  buildCookies,
  buildHeaders,
  buildUrl,
  formUrlEncoded,
  setDefaultHeader,
  setHeader,
  stripUserInfo,
  withUserInfo,
} from '../request.js';

const id = (s) => s;
const upper = (s) => s.replace('{{v}}', 'V');

test('buildUrl appends enabled params with encoding', () => {
  const params = [
    { key: 'q', value: 'a b&c', enabled: true },
    { key: 'off', value: 'x', enabled: false },
    { key: 'v', value: '{{v}}', enabled: true },
    { key: '', value: 'ignored', enabled: true },
  ];
  assert.equal(buildUrl('http://h/p', params, upper), 'http://h/p?q=a%20b%26c&v=V');
  assert.equal(buildUrl('http://h/p?x=1#frag', params, upper), 'http://h/p?x=1&q=a%20b%26c&v=V#frag');
  assert.equal(buildUrl('http://h/p?', [{ key: 'a', value: '1', enabled: true }], id), 'http://h/p?a=1');
  assert.equal(buildUrl('http://h/p', [], id), 'http://h/p');
  assert.equal(appendQuery('http://h/?a=1', 'api_key', 'k y'), 'http://h/?a=1&api_key=k%20y');
});

test('headers: enabled only, repeated names joined, case-insensitive helpers', () => {
  const h = buildHeaders(
    [
      { key: 'Accept', value: 'a', enabled: true },
      { key: 'accept', value: 'b', enabled: true },
      { key: 'X-Off', value: 'x', enabled: false },
    ],
    id,
  );
  assert.deepEqual(h, { Accept: 'a, b' });
  setDefaultHeader(h, 'ACCEPT', 'ignored');
  assert.equal(h.Accept, 'a, b');
  setHeader(h, 'authorization', 'one');
  setHeader(h, 'Authorization', 'two');
  assert.deepEqual(h, { Accept: 'a, b', Authorization: 'two' });
});

test('cookies and form bodies', () => {
  assert.deepEqual(
    buildCookies(
      [
        { key: 's', value: '{{v}}', enabled: true },
        { key: 'o', value: 'x', enabled: false },
      ],
      upper,
    ),
    { s: 'V' },
  );
  assert.equal(
    formUrlEncoded(
      [
        { key: 'a b', value: '1&2', enabled: true, type: 'text' },
        { key: 'f', enabled: true, type: 'file', contentBase64: 'eA==' },
        { key: 'off', value: 'x', enabled: false },
        { key: 'c', value: '{{v}}', enabled: true },
      ],
      upper,
    ),
    'a%20b=1%262&c=V',
  );
});

test('withUserInfo adds encoded credentials after the scheme', () => {
  assert.equal(withUserInfo('http://h:8090/a?b=1', 'test user', 'p@ss:w/rd'), 'http://test%20user:p%40ss%3Aw%2Frd@h:8090/a?b=1');
  assert.equal(withUserInfo('https://h/', 'u', 'p'), 'https://u:p@h/');
  assert.equal(withUserInfo('not-a-url', 'u', 'p'), 'not-a-url');
});

test('stripUserInfo removes credentials and nothing else', () => {
  assert.equal(stripUserInfo('http://u:p@h:8090/a?x=a@b#f'), 'http://h:8090/a?x=a@b#f');
  assert.equal(stripUserInfo('https://token@h/'), 'https://h/');
  assert.equal(stripUserInfo('http://h/a@b'), 'http://h/a@b');
  assert.equal(stripUserInfo('http://h/?email=a@b.c'), 'http://h/?email=a@b.c');
  assert.equal(stripUserInfo(undefined), undefined);
});

test('withUserInfo and stripUserInfo are inverses for display', () => {
  const url = 'http://h:1/p?q=1';
  assert.equal(stripUserInfo(withUserInfo(url, 'a b', 'c@d')), url);
});
