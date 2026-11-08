// Bichon Test k6 engine — fixed entry point.
//
// This file is copied verbatim into every run directory; it is never
// generated or string-interpolated with user input. All run data comes from
// config.json (written by the worker, no secrets); secrets come only from
// environment variables (AAT_SECRET_*), referenced by name in config.json.
// The user's code is hooks.js, imported as a module and called through
// scripting.js; the dataset (if any) is dataset.json.

import { readFile } from './sandbox.js';
import crypto from 'k6/crypto';
import { SharedArray } from 'k6/data';
import encoding from 'k6/encoding';
import exec from 'k6/execution';
import { check, sleep } from 'k6';
import { Counter } from 'k6/metrics';
import * as hooks from './hooks.js';
import { createAuth } from './auth.js';
import { textOf, textResponse } from './body.js';
import { evaluateChecks } from './checks.js';
import { pickIndex, secretColumns } from './dataset.js';
import { emit, emitExchange, emitPrepared, setIteration, setMasker } from './debug.js';
import { createHelpers } from './helpers.js';
import { createMasker } from './mask.js';
import { prepareRest, executeRest } from './protocols/rest.js';
import { runWebSocket } from './protocols/websocket.js';
import { createScripting, ScriptError } from './scripting.js';
import { createResolver } from './vars.js';

const config = JSON.parse(readFile('./config.json'));

export const options = config.options;

// Counts errors thrown by user hooks (also usable in thresholds).
const scriptErrors = new Counter('script_errors');

const debug = config.mode === 'debug';
const dryRun = debug && config.debug.send === false;
const rows = config.dataset ? new SharedArray('aat-dataset', () => JSON.parse(readFile('./dataset.json'))) : null;
const sensitiveColumns = config.dataset ? secretColumns(config.dataset.columns) : [];

function envLookup(mapping) {
  return (name) => {
    const envName = mapping && mapping[name];
    return envName === undefined ? undefined : __ENV[envName];
  };
}

const secret = envLookup(config.secretVars);
const authSecret = envLookup(config.auth && config.auth.secretEnv);

// Credentials obtained at run time (access tokens, sessions) and sensitive
// dataset columns are not known to the worker's redactor, so the engine masks
// them before emitting anything.
const mask = createMasker((s) => encoding.b64encode(s));
setMasker(mask);

const helpers = createHelpers({
  b64encode: (s) => encoding.b64encode(s, 'std'),
  b64decode: (s) => encoding.b64decode(s, 'std', 's'),
  sha256Hex: (s) => crypto.sha256(s, 'hex'),
  hmacSha256Hex: (key, s) => crypto.hmac('sha256', key, s, 'hex'),
  sleep,
});

// One scripting runtime and one auth runtime per VU (k6 module scope is per VU).
const scripting = createScripting({
  hooks,
  helpers,
  env: config.vars,
  secret,
  log: (text) => console.log(text),
  onError: (e) => {
    scriptErrors.add(1);
    console.error(`script error in ${e.message}`);
  },
});

// Auth templates resolve through whichever resolver belongs to the current iteration.
let currentResolver = null;
const resolveNow = (s) => (currentResolver ? currentResolver.resolve(s) : s);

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

function newResolver(vars, data, vu, iteration, sequence) {
  return createResolver({
    vars,
    data,
    env: config.vars,
    secret,
    auth: authSecret,
    vu,
    iteration,
    sequence,
  });
}

// Scope "once": acquire a token (or login) a single time, and run the hooks'
// setup(); every VU gets the results.
export function setup() {
  if (config.authTest) return {}; // "Test auth" acquires in its single iteration so the exchange is shown
  currentResolver = newResolver({}, null, 0, 0, 0);
  const out = {};
  const state = auth().acquireInSetup();
  if (state) out.auth = state;
  const shared = scripting.runSetup({ vu: 0, iter: 0, scenario: 'setup', data: null, setupData: undefined });
  if (shared !== undefined) out.hooks = shared;
  return out;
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

/** The dataset row for this iteration; stop is true when a unique-once dataset ran out. */
function pickRow(iteration, vu) {
  if (!rows) return { row: null, stop: false };
  const d = config.dataset;
  const { index, exhausted } = pickIndex(
    { strategy: d.strategy, onExhausted: d.onExhausted, size: rows.length },
    { vu, iteration },
  );
  if (exhausted && d.onExhausted !== 'wrap') return { row: null, stop: true };
  const row = rows[index];
  for (const col of sensitiveColumns) mask.add(row[col] === undefined ? undefined : String(row[col]));
  return { row, stop: false };
}

/** Distinct check names: a repeated name gets a " #n" suffix. */
function checkSet(results) {
  const named = {};
  const seen = {};
  for (const r of results) {
    const n = (seen[r.name] = (seen[r.name] || 0) + 1);
    named[n === 1 ? r.name : `${r.name} #${n}`] = () => r.passed;
  }
  return named;
}

export default function (data) {
  const iteration = exec.scenario.iterationInTest;
  const vu = exec.vu.idInTest;
  setIteration(iteration);

  const picked = pickRow(iteration, vu);
  if (picked.stop) {
    // unique-once with "stop": every row was used; send nothing more without spinning.
    if (iteration === config.dataset.rows) console.log('dataset exhausted: every row was used once, no more requests are sent');
    sleep(1);
    return;
  }
  const base = {
    vu,
    iter: exec.vu.iterationInScenario,
    sequence: iteration,
    scenario: exec.scenario.name,
    data: picked.row,
    setupData: data ? data.hooks : undefined,
  };
  const rt = auth();
  const setupAuth = data ? data.auth : undefined;

  let res = null;
  let hookChecks = [];
  let resolver = null;
  try {
    const before = scripting.beforeRequest(base);
    hookChecks = before.checks;
    const overrides = before.overrides;
    resolver = newResolver({ ...scripting.vars(), ...(overrides.vars || {}) }, picked.row, vu, base.iter, iteration);
    currentResolver = resolver;

    if (config.authTest) {
      rt.begin(undefined);
      const ex = rt.lastExchange();
      if (ex) emitExchange(ex, [], config.debug.maxBodyBytes, { scrub: true, maxBinary: config.debug.maxBinaryBytes });
      else emit('warning', 'this auth type has nothing to acquire: its credentials are static');
      return;
    }

    if (dryRun) {
      emitPrepared(prepareRest(config, resolver, rt, { overrides, skipAuth: true }), config.debug.maxBodyBytes);
      emit('warning', 'dry run: the request was resolved but not sent, and authentication was not applied');
      for (const c of hookChecks) emit('warning', `check "${c.name}" ran in beforeRequest: ${c.passed ? 'passed' : 'failed'}`);
      for (const name of resolver.unresolved()) emit('warning', `unresolved variable {{${name}}}`);
      return;
    }

    if (config.request.protocol === 'websocket') {
      rt.begin(setupAuth);
      // The session finishes on its socket events; think time would block them.
      runWebSocket(config, resolver, rt, { debug, maxBodyBytes: config.debug.maxBodyBytes });
      return;
    }

    rt.begin(setupAuth);
    const needBody = scripting.hasAfterResponse;
    const retryable = rt.canRefresh();
    res = executeRest(prepareRest(config, resolver, rt, { overrides, needBody, tolerate401: retryable }));
    // A rejected credential (revoked, or expired earlier than announced): log in
    // again and retry the request once.
    if (res.status === 401 && retryable) {
      rt.invalidate();
      rt.begin(setupAuth);
      if (debug) emit('auth', { step: 'retry after 401', ok: true });
      res = executeRest(prepareRest(config, resolver, rt, { overrides, needBody }));
    }
    hookChecks = hookChecks.concat(scripting.afterResponse(base, overrides.vars, textResponse(res)));
  } catch (e) {
    if (e instanceof ScriptError) {
      // Already counted and logged by the scripting runtime: this iteration ends here.
      if (debug) emit('error', failure(e));
      return;
    }
    if (debug) {
      emit('error', failure(e));
      return;
    }
    throw e;
  }

  const results = evaluateChecks(config.request.checks, {
    status: res.status,
    body: textOf(res),
    durationMs: res.timings ? res.timings.duration : 0,
  }).concat(hookChecks);
  check(res, checkSet(results));

  if (debug) {
    emitExchange(res, results, config.debug.maxBodyBytes, { maxBinary: config.debug.maxBinaryBytes });
    for (const name of resolver.unresolved()) emit('warning', `unresolved variable {{${name}}}`);
    return;
  }
  thinkTime();
}

export function handleSummary(data) {
  return { 'summary.json': JSON.stringify(data) };
}
