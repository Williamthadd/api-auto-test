// API Auto Test k6 engine — fixed entry point.
//
// This file is copied verbatim into every run directory; it is never
// generated or string-interpolated with user input. All run data comes from
// config.json (written by the worker, no secrets); secrets come only from
// environment variables (AAT_SECRET_*), referenced by name in config.json.

import exec from 'k6/execution';
import { check, sleep } from 'k6';
// User hooks (phase 5). The worker always writes this module, as an empty
// stub when the request has no script.
import * as hooks from './hooks.js'; // eslint-disable-line no-unused-vars
import { evaluateChecks } from './checks.js';
import { emit, emitExchange } from './debug.js';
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

export function setup() {
  return {};
}

function thinkTime() {
  const t = config.thinkTime || {};
  if (!t.maxMs) return;
  const ms = t.minMs + Math.random() * (t.maxMs - t.minMs);
  if (ms > 0) sleep(ms / 1000);
}

export default function () {
  const resolver = createResolver({
    vars: {},
    data: null,
    env: config.vars,
    secret,
    auth: authSecret,
    vu: exec.vu.idInTest,
    iteration: exec.vu.iterationInScenario,
    sequence: exec.scenario.iterationInTest,
  });
  const debug = config.mode === 'debug';

  let res;
  try {
    res = sendRest(config, resolver, authSecret);
  } catch (e) {
    if (debug) {
      emit('error', String(e && e.message ? e.message : e));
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
