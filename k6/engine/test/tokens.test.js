import assert from 'node:assert/strict';
import test from 'node:test';
import {
  applyCredential,
  encodeForm,
  expiryOf,
  extractCredential,
  isFresh,
  oauthRequest,
  parseOAuthResponse,
  skewMs,
} from '../tokens.js';

test('skew is 20% of the lifetime, capped at 30 s', () => {
  assert.equal(skewMs(3000), 600);
  assert.equal(skewMs(3600_000), 30000);
  assert.equal(skewMs(0), 0);
});

test('expiryOf prefers an explicit ttl over expires_in and 0 means never', () => {
  assert.equal(expiryOf(1000, { expiresInSec: 60, ttlSeconds: 0 }), 61000);
  assert.equal(expiryOf(1000, { expiresInSec: 60, ttlSeconds: 5 }), 6000);
  assert.equal(expiryOf(1000, { expiresInSec: 0, ttlSeconds: 0 }), 0);
  assert.equal(expiryOf(1000, { expiresInSec: undefined, ttlSeconds: undefined }), 0);
});

test('isFresh refreshes before the token expires', () => {
  const tok = { value: 'x', acquiredAt: 0, expiresAt: 10_000 }; // 10 s lifetime → 2 s skew
  assert.equal(isFresh(tok, 7_999), true);
  assert.equal(isFresh(tok, 8_000), false);
  assert.equal(isFresh(tok, 12_000), false);
  assert.equal(isFresh({ value: 'x', acquiredAt: 0, expiresAt: 0 }, 9e12), true); // never expires
  assert.equal(isFresh({ value: '', acquiredAt: 0, expiresAt: 0 }, 0), false);
  assert.equal(isFresh(null, 0), false);
});

test('parseOAuthResponse accepts a token response', () => {
  const r = parseOAuthResponse(
    200,
    JSON.stringify({ access_token: 'abc', expires_in: 3600, refresh_token: 'r1', token_type: 'Bearer' }),
  );
  assert.deepEqual(r, { ok: true, accessToken: 'abc', refreshToken: 'r1', expiresInSec: 3600 });
  const noExpiry = parseOAuthResponse(200, JSON.stringify({ access_token: 'abc' }));
  assert.equal(noExpiry.expiresInSec, 0);
  assert.equal(noExpiry.refreshToken, '');
});

test('parseOAuthResponse errors never contain the response body', () => {
  const cases = [
    [401, '{"error":"invalid_client","error_description":"client_secret=hunter2"}', /HTTP 401: invalid_client/],
    [200, '{"token_type":"Bearer"}', /no access_token/],
    [200, 'not json hunter2', /non-JSON/],
    [500, '<html>hunter2</html>', /HTTP 500/],
  ];
  for (const [status, body, want] of cases) {
    const r = parseOAuthResponse(status, body);
    assert.equal(r.ok, false);
    assert.match(r.error, want);
    assert.doesNotMatch(r.error, /hunter2/);
  }
});

test('oauthRequest builds client credentials with the secret in the body', () => {
  const { fields, basic } = oauthRequest(
    { clientId: 'cid', scope: 'read', audience: 'api', clientAuth: 'body' },
    { type: 'client_credentials' },
    { clientSecret: 's3' },
  );
  assert.deepEqual(fields, [
    ['grant_type', 'client_credentials'],
    ['scope', 'read'],
    ['audience', 'api'],
    ['client_id', 'cid'],
    ['client_secret', 's3'],
  ]);
  assert.equal(basic, null);
});

test('oauthRequest with basic client auth keeps credentials out of the form', () => {
  const { fields, basic } = oauthRequest(
    { clientId: 'cid', clientAuth: 'basic' },
    { type: 'client_credentials' },
    { clientSecret: 's3' },
  );
  assert.deepEqual(fields, [['grant_type', 'client_credentials']]);
  assert.deepEqual(basic, { id: 'cid', secret: 's3' });
});

test('oauthRequest password and refresh grants', () => {
  const pw = oauthRequest(
    { clientId: 'c', clientAuth: 'body' },
    { type: 'password', username: 'u' },
    { password: 'p', clientSecret: '' },
  );
  assert.deepEqual(pw.fields, [
    ['grant_type', 'password'],
    ['username', 'u'],
    ['password', 'p'],
    ['client_id', 'c'],
  ]);
  const rf = oauthRequest(
    { clientId: 'c', clientAuth: 'body' },
    { type: 'refresh_token', refreshToken: 'rt' },
    { clientSecret: 's' },
  );
  assert.deepEqual(rf.fields.slice(0, 2), [
    ['grant_type', 'refresh_token'],
    ['refresh_token', 'rt'],
  ]);
});

test('encodeForm escapes names and values', () => {
  assert.equal(
    encodeForm([
      ['a b', 'c&d'],
      ['x', '='],
    ]),
    'a%20b=c%26d&x=%3D',
  );
});

test('extractCredential from json, header and cookie', () => {
  const res = { body: '{"data":{"token":"T1"},"n":7}', headers: { 'X-Auth-Token': 'H1' }, cookies: { session: 'C1' } };
  assert.deepEqual(extractCredential({ from: 'json', path: '$.data.token' }, res), { ok: true, value: 'T1' });
  assert.deepEqual(extractCredential({ from: 'json', path: '$.n' }, res), { ok: true, value: '7' });
  assert.deepEqual(extractCredential({ from: 'header', name: 'x-auth-token' }, res), { ok: true, value: 'H1' });
  assert.deepEqual(extractCredential({ from: 'cookie', name: 'session' }, res), { ok: true, value: 'C1' });
});

test('extractCredential failures are explicit and carry no body', () => {
  const res = { body: '{"secret":"hunter2"}', headers: {}, cookies: {} };
  for (const [extract, want] of [
    [{ from: 'json', path: '$.token' }, /no value at \$\.token/],
    [{ from: 'header', name: 'X-T' }, /no header X-T/],
    [{ from: 'cookie', name: 'sid' }, /no cookie sid/],
    [{ from: 'nope' }, /unknown extract/],
  ]) {
    const r = extractCredential(extract, res);
    assert.equal(r.ok, false);
    assert.match(r.error, want);
    assert.doesNotMatch(r.error, /hunter2/);
  }
  assert.equal(extractCredential({ from: 'json', path: '$.x' }, { body: 'oops', headers: {}, cookies: {} }).ok, false);
});

test('applyCredential as bearer, header and cookie', () => {
  assert.deepEqual(applyCredential({ as: 'bearer' }, 'T'), { header: ['Authorization', 'Bearer T'] });
  assert.deepEqual(applyCredential({ as: 'bearer', prefix: 'Token' }, 'T'), { header: ['Authorization', 'Token T'] });
  assert.deepEqual(applyCredential({ as: 'header', name: 'X-Auth-Token' }, 'T'), { header: ['X-Auth-Token', 'T'] });
  assert.deepEqual(applyCredential({ as: 'header', name: 'X-A', prefix: 'K' }, 'T'), { header: ['X-A', 'K T'] });
  assert.deepEqual(applyCredential({ as: 'cookie', name: 'sid' }, 'T'), { cookie: ['sid', 'T'] });
});

test('oauthRequest sends extra parameters with a grant, but not with a refresh', () => {
  const cfg = {
    clientId: 'c',
    clientAuth: 'body',
    extraParams: [
      ['realm', 'r1'],
      ['otp', '123'],
    ],
  };
  const pw = oauthRequest(cfg, { type: 'password', username: 'u' }, { password: 'p' });
  assert.deepEqual(pw.fields.slice(-3), [
    ['realm', 'r1'],
    ['otp', '123'],
    ['client_id', 'c'],
  ]);
  const rf = oauthRequest(cfg, { type: 'refresh_token', refreshToken: 'rt' }, {});
  assert.equal(
    rf.fields.some(([k]) => k === 'realm' || k === 'otp'),
    false,
  );
});
