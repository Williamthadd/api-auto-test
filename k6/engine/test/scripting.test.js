import assert from 'node:assert/strict';
import test from 'node:test';
import { createScripting, normalizeOverrides, responseView, ScriptError } from '../scripting.js';

function make(hooks, extra = {}) {
  const logs = [];
  const errors = [];
  const s = createScripting({
    hooks,
    helpers: { marker: 'helpers' },
    env: { baseUrl: 'http://x' },
    secret: (n) => ({ apiToken: 's3cret' })[n],
    log: (t) => logs.push(t),
    onError: (e) => errors.push(e),
    ...extra,
  });
  return { s, logs, errors };
}
const base = { vu: 3, iter: 7, sequence: 42, scenario: 'main', data: { user: 'ann' }, setupData: { shared: 1 } };

test('a module without hooks does nothing', () => {
  const { s } = make({});
  assert.equal(s.hasSetup || s.hasBeforeRequest || s.hasAfterResponse, false);
  assert.equal(s.runSetup(base), undefined);
  assert.deepEqual(s.beforeRequest(base), { overrides: {}, checks: [] });
  assert.deepEqual(s.afterResponse(base, {}, { status: 200, body: '' }), []);
});

test('non-function exports are ignored', () => {
  const { s } = make({ beforeRequest: 'nope', setup: 42, helper: () => 1 });
  assert.equal(s.hasBeforeRequest, false);
  assert.equal(s.hasSetup, false);
});

test('ctx carries the documented fields', () => {
  let seen;
  const { s } = make({ beforeRequest: (ctx) => void (seen = ctx) });
  s.beforeRequest(base);
  assert.equal(seen.vu, 3);
  assert.equal(seen.iter, 7);
  assert.equal(seen.sequence, 42);
  assert.equal(seen.scenario, 'main');
  assert.deepEqual(seen.env, { baseUrl: 'http://x' });
  assert.deepEqual(seen.data, { user: 'ann' });
  assert.deepEqual(seen.setupData, { shared: 1 });
  assert.equal(seen.secret('apiToken'), 's3cret');
  assert.equal(seen.secret('missing'), undefined);
  assert.equal(seen.helpers.marker, 'helpers');
  for (const fn of ['setVar', 'check', 'log']) assert.equal(typeof seen[fn], 'function');
});

test('ctx and its parts are read-only', () => {
  let seen;
  const { s } = make({ beforeRequest: (ctx) => void (seen = ctx) });
  s.beforeRequest(base);
  assert.throws(() => {
    seen.vu = 1;
  }, TypeError);
  assert.throws(() => {
    seen.env.baseUrl = 'x';
  }, TypeError);
  assert.throws(() => {
    seen.vars.x = 1;
  }, TypeError);
  assert.throws(() => {
    seen.data.user = 'bob';
  }, TypeError);
});

test('setVar persists for the VU and is visible in later hooks', () => {
  const seen = [];
  const { s } = make({
    beforeRequest: (ctx) => void seen.push({ ...ctx.vars }),
    afterResponse: (ctx) => ctx.setVar('orderId', 42),
  });
  s.beforeRequest(base);
  s.afterResponse(base, {}, { status: 200, body: '{}' });
  s.beforeRequest(base);
  assert.deepEqual(seen, [{}, { orderId: 42 }]);
  assert.deepEqual(s.vars(), { orderId: 42 });
});

test('setVar validates its name', () => {
  const { s, errors } = make({ afterResponse: (ctx) => ctx.setVar('', 1) });
  assert.throws(() => s.afterResponse(base, {}, { status: 200, body: '' }), ScriptError);
  assert.match(errors[0].message, /afterResponse: setVar\(name, value\) needs a name/);
});

test('setup returns JSON-serializable data and rejects the rest', () => {
  assert.deepEqual(make({ setup: () => ({ n: [1, 2], when: new Date(0) }) }).s.runSetup(base), {
    n: [1, 2],
    when: '1970-01-01T00:00:00.000Z',
  });
  assert.equal(make({ setup: () => undefined }).s.runSetup(base), undefined);
  const circular = {};
  circular.self = circular;
  const { s, errors } = make({ setup: () => circular });
  assert.throws(() => s.runSetup(base), ScriptError);
  assert.equal(errors.length, 1);
});

test('beforeRequest overrides are normalized', () => {
  const { s } = make({
    beforeRequest: (ctx) => ({
      vars: { userId: ctx.helpers && 5, flag: true },
      headers: { 'X-Trace-Id': 'abc', 'X-N': 3, skip: undefined },
      query: { page: 2 },
      body: { name: 'user-7' },
      url: 'http://other/x',
    }),
  });
  const { overrides } = s.beforeRequest(base);
  assert.deepEqual(overrides, {
    vars: { userId: '5', flag: 'true' },
    headers: { 'X-Trace-Id': 'abc', 'X-N': '3' },
    query: { page: '2' },
    body: { text: '{"name":"user-7"}', json: true },
    url: 'http://other/x',
  });
});

test('a string body is sent as is, an array body as JSON', () => {
  assert.deepEqual(normalizeOverrides({ body: 'raw text' }).body, { text: 'raw text', json: false });
  assert.deepEqual(normalizeOverrides({ body: [1, 2] }).body, { text: '[1,2]', json: true });
});

test('invalid return values are rejected with a clear message', () => {
  const bad = [
    ['a string', 'x', /must return an object/],
    ['an array', [], /must return an object/],
    ['headers that are not an object', { headers: 'x' }, /headers must be an object/],
    ['a header with a line break', { headers: { 'X-A': 'a\r\nInjected: 1' } }, /line break/],
    ['an object header value', { headers: { 'X-A': {} } }, /headers\.X-A must be a string/],
    ['a number body', { body: 5 }, /body must be a string/],
    ['an empty url', { url: '' }, /url must be a non-empty string/],
    ['vars with nested values', { vars: { a: { b: 1 } } }, /vars\.a must be/],
  ];
  for (const [name, value, want] of bad) {
    assert.throws(() => normalizeOverrides(value), want, name);
  }
  assert.deepEqual(normalizeOverrides(undefined), {});
  assert.deepEqual(normalizeOverrides(null), {});
  assert.deepEqual(normalizeOverrides({}), {});
});

test('errors thrown by user code become ScriptErrors, are reported once and carry the hook name', () => {
  const { s, errors } = make({
    beforeRequest() {
      const e = new Error('kaboom');
      e.stack = 'Error: kaboom\n\tat beforeRequest (file:///run/hooks.js:9:13(5))';
      throw e;
    },
  });
  assert.throws(
    () => s.beforeRequest(base),
    (e) => e instanceof ScriptError && e.hook === 'beforeRequest' && /kaboom \(hooks\.js:9:13\)/.test(e.message),
  );
  assert.equal(errors.length, 1);
  assert.match(errors[0].message, /^beforeRequest: kaboom \(hooks\.js:9:13\)$/);
});

test('checks recorded in hooks are returned, a throwing check fails and logs', () => {
  const { s, logs } = make({
    beforeRequest: (ctx) => void ctx.check('has user', () => !!ctx.data.user),
    afterResponse: (ctx, res) => {
      ctx.check('ok status', () => res.status === 200);
      ctx.check('has id', () => !!res.json().id);
      ctx.check('boom', () => {
        throw new Error('inside check');
      });
    },
  });
  assert.deepEqual(s.beforeRequest(base).checks, [{ name: 'has user', passed: true }]);
  assert.deepEqual(s.afterResponse(base, {}, { status: 200, body: '{"id":5}' }), [
    { name: 'ok status', passed: true },
    { name: 'has id', passed: true },
    { name: 'boom', passed: false },
  ]);
  assert.match(logs[0], /check "boom" threw: inside check/);
});

test('ctx.log joins its arguments and stringifies objects', () => {
  const { s, logs } = make({ beforeRequest: (ctx) => ctx.log('user', 7, { a: 1 }, [1], null) });
  s.beforeRequest(base);
  assert.deepEqual(logs, ['user 7 {"a":1} [1] null']);
});

test('afterResponse sees the iteration vars from beforeRequest', () => {
  let vars;
  const { s } = make({ afterResponse: (ctx) => void (vars = ctx.vars) });
  s.afterResponse(base, { userId: '5' }, { status: 200, body: '' });
  assert.deepEqual(vars, { userId: '5' });
});

test('responseView exposes status, headers, body and a cached json()', () => {
  const raw = { status: 201, headers: { 'Content-Type': 'application/json' }, body: '{"a":[1,2]}', timings: { duration: 3 } };
  const r = responseView(raw);
  assert.equal(r.status, 201);
  assert.equal(r.headers['Content-Type'], 'application/json');
  assert.equal(r.body, '{"a":[1,2]}');
  assert.deepEqual(r.timings, { duration: 3 });
  assert.equal(r.json(), r.json()); // parsed once
  assert.deepEqual(r.json(), { a: [1, 2] });
});

test('json() on a non-JSON body throws a plain message', () => {
  assert.throws(() => responseView({ status: 200, body: '<html>' }).json(), /not valid JSON/);
  assert.equal(responseView({ status: 200, body: null }).body, '');
});

test('a throwing afterResponse is a ScriptError', () => {
  const { s, errors } = make({ afterResponse: (ctx, res) => res.json() });
  assert.throws(() => s.afterResponse(base, {}, { status: 200, body: 'oops' }), ScriptError);
  assert.match(errors[0].message, /afterResponse: response body is not valid JSON/);
});
