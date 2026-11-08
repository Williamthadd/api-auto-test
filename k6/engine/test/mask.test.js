import assert from 'node:assert/strict';
import test from 'node:test';
import { createMasker, MASK } from '../mask.js';

const b64 = (s) => Buffer.from(s).toString('base64');

test('masks a registered value in plain, URL-encoded and base64 form', () => {
  const m = createMasker(b64);
  m.add('tok en/1+2');
  const text = `plain tok en/1+2 enc ${encodeURIComponent('tok en/1+2')} b64 ${b64('tok en/1+2')}`;
  assert.equal(m.mask(text), `plain ${MASK} enc ${MASK} b64 ${MASK}`);
});

test('masks every occurrence and leaves other text alone', () => {
  const m = createMasker(b64);
  m.add('secret-abc');
  assert.equal(m.mask('a secret-abc b secret-abc c'), `a ${MASK} b ${MASK} c`);
  assert.equal(m.mask('nothing here'), 'nothing here');
});

test('masks the longer of two overlapping secrets whole', () => {
  const m = createMasker(b64);
  m.add('abcd');
  m.add('abcdefgh');
  assert.equal(m.mask('x abcdefgh y'), `x ${MASK} y`);
});

test('ignores empty, short and non-string values', () => {
  const m = createMasker(b64);
  for (const v of ['', 'ab', undefined, null, 42]) m.add(v);
  assert.equal(m.size(), 0);
  assert.equal(m.mask('ab ab'), 'ab ab');
});

test('maskDeep walks objects and arrays', () => {
  const m = createMasker(b64);
  m.add('s3cr3t-value');
  const out = m.maskDeep({
    headers: { Authorization: ['Bearer s3cr3t-value'] },
    body: '{"access_token":"s3cr3t-value"}',
    n: 5,
    ok: true,
    nothing: null,
  });
  assert.deepEqual(out, {
    headers: { Authorization: [`Bearer ${MASK}`] },
    body: `{"access_token":"${MASK}"}`,
    n: 5,
    ok: true,
    nothing: null,
  });
});

test('works without a base64 function', () => {
  const m = createMasker();
  m.add('plain-secret');
  assert.equal(m.mask('x plain-secret'), `x ${MASK}`);
});

import { scrubBody, scrubSetCookie } from '../mask.js';

test('scrubBody masks token-like JSON fields at any depth and keeps the rest', () => {
  const out = JSON.parse(
    scrubBody(
      JSON.stringify({
        access_token: 'a1',
        refresh_token: 'r1',
        token_type: 'Bearer',
        expires_in: 3600,
        user: { name: 'ann', sessionId: 's1', profile: { api_key: 'k1', city: 'x' } },
        list: [{ client_secret: 'c1', id: 7 }],
        empty: { token: '' },
        nothing: { password: null },
      }),
    ),
  );
  assert.deepEqual(out, {
    access_token: '***',
    refresh_token: '***',
    token_type: 'Bearer',
    expires_in: 3600,
    user: { name: 'ann', sessionId: '***', profile: { api_key: '***', city: 'x' } },
    list: [{ client_secret: '***', id: 7 }],
    empty: { token: '' },
    nothing: { password: null },
  });
});

test('scrubBody leaves non-JSON and empty bodies alone', () => {
  assert.equal(scrubBody('plain text'), 'plain text');
  assert.equal(scrubBody(''), '');
  assert.equal(scrubBody(undefined), undefined);
});

test('scrubSetCookie masks the value and keeps attributes', () => {
  assert.equal(scrubSetCookie('session=sess_abc123; Path=/; HttpOnly'), 'session=***; Path=/; HttpOnly');
  assert.equal(scrubSetCookie('a=b'), 'a=***');
  assert.equal(scrubSetCookie(undefined), undefined);
});
