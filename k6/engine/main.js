// API Auto Test k6 engine — fixed entry point.
//
// This file is copied verbatim into every run directory; it is never
// generated or string-interpolated with user input. All run data comes from
// config.json (written by the worker, no secrets); secrets come only from
// environment variables (AAT_SECRET_*), referenced by name in config.json.

import encoding from 'k6/encoding';
import exec from 'k6/execution';
import { check, sleep } from 'k6';
// User hooks (phase 5). The worker always writes this module, as an empty
// stub when the request has no script.
import * as hooks from './hooks.js'; // eslint-disable-line no-unused-vars
import { createAuth } from './auth.js';
import { evaluateChecks } from './checks.js';
import { emit, emitExchange, setMasker } from './debug.js';
import { createMasker } from './mask.js';
import { sendRest } from './protocols/rest.js';
import { createResolver } from './vars.js';

const config = JSON.parse(open('./config.json'));

export const options = config.options;

function envLookup(mapping) {
  return (name) => {
    const envName = mapping && mapping[name];
    return envName === undefined ? undefined : __ENV[envName];
  };
}

const secret = envLookup(config.secretVars);
const authSecret = envLookup(config.auth && config.auth.secretEnv);
const debug = config.mode === 'debug';

// Credentials obtained at run time (access tokens, sessions) are not known to
// the worker's redactor, so the engine masks them before emitting anything.
const mask = createMasker((s) => encoding.b64encode(s));
setMasker(mask);

// Auth templates resolve through whichever resolver belongs to the current iteration.
let currentResolver = null;
const resolveNow = (s) => (currentResolver ? currentResolver.resolve(s) : s);

// One auth runtime per VU (k6 module scope is per VU).
let authRuntime = null;
function auth() {
  if (!authRuntime) {
    authRuntime = createAuth(config.auth, {
      secret: authSecret,
      resolve: resolveNow,
      mask,
      onStep: debug ? (s) => emit('auth', s) : undefined,
    });
  }
  return authRuntime;
}

function newResolver(vu, iteration, sequence) {
  return createResolver({
    vars: {},
    data: null,
    env: config.vars,
    secret,
    auth: authSecret,
    vu,
    iteration,
    sequence,
  });
}

// Scope "once": acquire a token (or login) a single time; every VU adopts it.
export function setup() {
  if (config.authTest) return {}; // "Test auth" acquires in its single iteration so the exchange is shown
  currentResolver = newResolver(0, 0, 0);
  const state = auth().acquireInSetup();
  return state ? { auth: state } : {};
}

function thinkTime() {
  const t = config.thinkTime || {};
  if (!t.maxMs) return;
  const ms = t.minMs + Math.random() * (t.maxMs - t.minMs);
  if (ms > 0) sleep(ms / 1000);
}

function failure(e) {
  return String(e && e.message ? e.message : e);
}

export default function (data) {
  const resolver = newResolver(exec.vu.idInTest, exec.vu.iterationInScenario, exec.scenario.iterationInTest);
  currentResolver = resolver;
  const rt = auth();
  const setupAuth = data && data.auth;

  if (config.authTest) {
    try {
      rt.begin(undefined);
      const ex = rt.lastExchange();
      if (ex) emitExchange(ex, [], config.debug.maxBodyBytes, { scrub: true });
      else emit('warning', 'this auth type has nothing to acquire: its credentials are static');
    } catch (e) {
      const ex = rt.lastExchange();
      if (ex) emitExchange(ex, [], config.debug.maxBodyBytes, { scrub: true });
      emit('error', failure(e));
    }
    return;
  }

  let res;
  try {
    rt.begin(setupAuth);
    const retryable = rt.canRefresh();
    res = sendRest(config, resolver, rt, { tolerate401: retryable });
    // A rejected credential (revoked, or expired earlier than announced): log in
    // again and retry the request once.
    if (res.status === 401 && retryable) {
      rt.invalidate();
      rt.begin(setupAuth);
      if (debug) emit('auth', { step: 'retry after 401', ok: true });
      res = sendRest(config, resolver, rt);
    }
  } catch (e) {
    if (debug) {
      emit('error', failure(e));
      return;
    }
    throw e;
  }

  const results = evaluateChecks(config.request.checks, {
    status: res.status,
    body: res.body,
    durationMs: res.timings ? res.timings.duration : 0,
  });
  const named = {};
  for (const r of results) named[r.name] = () => r.passed;
  check(res, named);

  if (debug) {
    emitExchange(res, results, config.debug.maxBodyBytes);
    for (const name of resolver.unresolved()) emit('warning', `unresolved variable {{${name}}}`);
    return;
  }
  thinkTime();
}

export function handleSummary(data) {
  return { 'summary.json': JSON.stringify(data) };
}
