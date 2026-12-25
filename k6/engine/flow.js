// Bichon Test k6 engine: fixed entry point of automation flows.
//
// Runs the steps of one flow in order, once, in a single VU, and passes values
// from one response into later requests. Like main.js it is copied verbatim into
// the run directory and never generated: all data comes from config.json, and
// secrets only from AAT_SECRET_* environment variables. The scripts of step N
// are in step-N/hooks.js.
//
// Everything is reported through emit() (debug.js), tagged with the step's
// position: 'step' when a step starts, retries and ends, and before the end its
// inputs, request, response, checks and auth calls. The worker stores and
// publishes each step as soon as it ends. Results are kept in the database, so
// credentials in them are scrubbed (see mask.js), not only the known secrets.

import { loadStepHooks, readFile } from './sandbox.js';
import crypto from 'k6/crypto';
import encoding from 'k6/encoding';
import http from 'k6/http';
import { sleep } from 'k6';
import { createAuth } from './auth.js';
import { textOf, textResponse } from './body.js';
import { evaluateChecks } from './checks.js';
import { emit, emitExchange, emitPrepared, setIteration, setMasker } from './debug.js';
import { createHelpers } from './helpers.js';
import { createMasker, credentialsIn, isSecretName } from './mask.js';
import { leftoverTemplates, readValue, valueText, variableValue } from './passing.js';
import { executeRest, prepareRest } from './protocols/rest.js';
import { createScripting } from './scripting.js';
import { createResolver } from './vars.js';

const config = JSON.parse(readFile('./config.json'));

export const options = config.options;

const MAX_SHOWN_INPUT = 1000;

const steps = config.steps;

function envLookup(mapping) {
  return (name) => {
    const envName = mapping && Object.prototype.hasOwnProperty.call(mapping, name) ? mapping[name] : undefined;
    return envName === undefined ? undefined : __ENV[envName];
  };
}

const secret = envLookup(config.secretVars);
const mask = createMasker((s) => encoding.b64encode(s));
setMasker(mask);

const helpers = createHelpers({
  b64encode: (s) => encoding.b64encode(s, 'std'),
  b64decode: (s) => encoding.b64decode(s, 'std', 's'),
  sha256Hex: (s) => crypto.sha256(s, 'hex'),
  hmacSha256Hex: (key, s) => crypto.hmac('sha256', key, s, 'hex'),
  sleep,
});

// Shared by all steps: values passed to a {{variable}} and whatever scripts set with ctx.setVar.
const vars = {};

const scripts = steps.map((step, i) =>
  createScripting({
    hooks: step.hooks ? loadStepHooks(i) : {},
    helpers,
    env: config.vars,
    secret,
    vars,
    log: (text) => console.log(mask.mask(text)),
    onError: (e) => console.error(mask.mask(`"${step.request.name}": script error in ${e.message}`)),
  }),
);

// One runtime per auth profile, so steps with the same profile share its token.
let currentResolver = null;
const authSecrets = config.auths.map((a) => envLookup(a.secretEnv));
const authRuntimes = config.auths.map((a, i) =>
  createAuth(a, {
    secret: authSecrets[i],
    resolve: (s) => (currentResolver ? currentResolver.resolve(s) : s),
    mask,
    onStep: (s) => emit('auth', s),
  }),
);
const noAuth = createAuth(null, { secret: () => undefined, resolve: (s) => s, mask });

// The last response of every step that a later step reads from.
const sources = {};
const isSource = new Set();
for (const step of steps) for (const input of step.inputs) isSource.add(input.fromStep);

function failure(e) {
  return String(e && e.message ? e.message : e);
}

function cookiesOf(res) {
  const out = {};
  try {
    // The jar also has the cookies set by redirects on the way.
    for (const [name, values] of Object.entries(http.cookieJar().cookiesForURL(res.url))) out[name] = values[0];
  } catch {
    // no usable URL: only the response's own cookies
  }
  for (const [name, list] of Object.entries(res.cookies || {})) if (list && list[0]) out[name] = list[0].value;
  return out;
}

/** Reads the step's inputs: { shown, values: { query, headers, body } }. Variables go into vars. */
function receive(step, shown) {
  const values = { query: {}, headers: {}, body: [] };
  for (const input of step.inputs) {
    const value = readValue(input, sources[input.fromStep], steps[input.fromStep].request.name);
    const text = valueText(value);
    // Tokens and session ids travel between steps too; from here on they are masked everywhere.
    const lastKey =
      input.path
        .split(/[.[\]']+/)
        .filter(Boolean)
        .pop() || '';
    const secretLike = input.from === 'cookie' || isSecretName(lastKey) || isSecretName(input.name);
    if (secretLike && typeof value === 'string') mask.add(text);
    shown.push({
      fromStep: input.fromStep,
      from: input.from,
      path: input.path,
      to: input.to,
      name: input.name,
      value: text.length > MAX_SHOWN_INPUT ? `${text.slice(0, MAX_SHOWN_INPUT)}…` : text,
    });
    switch (input.to) {
      case 'query':
        values.query[input.name] = text;
        break;
      case 'header':
        if (/[\r\n]/.test(text)) throw new Error(`the value for header ${input.name} contains a line break`);
        values.headers[input.name] = text;
        break;
      case 'variable':
        vars[input.name] = variableValue(value);
        break;
      default:
        values.body.push({ name: input.name, path: input.name[0] === '$' ? input.name : `$.${input.name}`, value });
    }
  }
  return values;
}

/** Registers the credentials of a request or response, before a script or a result can show them. */
function learn(message) {
  for (const v of credentialsIn(message)) mask.add(v);
}

function maskSecretVars() {
  for (const [name, value] of Object.entries(vars)) if (isSecretName(name) && typeof value === 'string') mask.add(value);
}

/**
 * Runs a step once. Returns { error, status, durationMs, show } with error '' when it passed.
 * status is null when nothing was sent, and 0 when no response came.
 */
function attempt(i) {
  const step = steps[i];
  const scripting = scripts[i];
  const auth = step.auth === null ? noAuth : authRuntimes[step.auth];
  const request = { request: step.request, mode: config.mode, allowedHosts: config.allowedHosts };
  const base = { vu: 1, iter: 0, sequence: 0, scenario: 'flow', data: null, setupData: setupData[i] };
  const shown = [];
  let res = null;
  let checks = [];
  let prepared = null;
  let error = '';
  sources[i] = null;

  try {
    const values = receive(step, shown);
    const before = scripting.beforeRequest(base);
    checks = before.checks;
    const overrides = before.overrides;
    const resolver = createResolver({
      vars: { ...vars, ...(overrides.vars || {}) },
      env: config.vars,
      secret,
      auth: step.auth === null ? undefined : authSecrets[step.auth],
      vu: 1,
      iteration: 0,
      sequence: 0,
    });
    currentResolver = resolver;
    auth.begin(undefined);
    const prepare = (opts) => prepareRest(request, resolver, auth, { overrides, values, ...opts });
    const retryable = auth.canRefresh();
    prepared = prepare({ tolerate401: retryable });
    learn(prepared);
    const missing = leftoverTemplates(prepared, resolver.unresolved());
    if (missing.length > 0) {
      throw new Error(
        `${missing.map((n) => `{{${n}}}`).join(', ')} ${missing.length === 1 ? 'has' : 'have'} no value, so the request was not sent`,
      );
    }
    res = executeRest(prepared);
    if (res.status === 401 && retryable) {
      auth.invalidate();
      auth.begin(undefined);
      emit('auth', { step: 'retry after 401', ok: true });
      res = executeRest(prepare({}));
    }
    const body = textOf(res);
    const cookies = cookiesOf(res);
    learn({ headers: { ...res.headers, Cookie: Object.values(cookies).map((v) => `c=${v}`) }, body });
    if (isSource.has(i) && res.status > 0) sources[i] = { status: res.status, headers: res.headers, cookies, body };
    checks = checks.concat(scripting.afterResponse(base, overrides.vars, textResponse(res)));
  } catch (e) {
    error = failure(e);
  }
  maskSecretVars();

  if (res) {
    const evaluated = evaluateChecks(step.request.checks, {
      status: res.status,
      body: textOf(res),
      durationMs: res.timings ? res.timings.duration : 0,
    });
    checks = evaluated.concat(checks);
    if (error === '') error = verdict(res, checks);
  }
  return {
    error,
    status: res ? res.status : null,
    durationMs: res && res.timings ? res.timings.duration : 0,
    show() {
      const scrub = { scrub: true, scrubRequest: true, maxBinary: config.debug.maxBinaryBytes };
      emit('inputs', shown);
      if (res) emitExchange(res, checks, config.debug.maxBodyBytes, scrub);
      else if (prepared) emitPrepared(prepared, config.debug.maxBodyBytes, scrub);
    },
  };
}

function verdict(res, checks) {
  if (res.status === 0) return `the request failed: ${res.error || 'no response'}`;
  const failed = checks.filter((c) => !c.passed).map((c) => `"${c.name}"`);
  if (failed.length === 0) return '';
  const what = failed.length === 1 ? `check failed: ${failed[0]}` : `${failed.length} checks failed: ${failed.join(', ')}`;
  return `${what} (HTTP ${res.status})`;
}

const setupData = {};

function runStep(i) {
  const step = steps[i];
  setIteration(i);
  emit('step', { status: 'running', attempts: 1 });
  if (step.delayMs > 0) sleep(step.delayMs / 1000);
  let result;
  let attempts = 0;
  try {
    // A request's setup() runs once, right before its first use.
    setupData[i] = scripts[i].runSetup({ vu: 1, iter: 0, sequence: 0, scenario: 'flow', data: null, setupData: undefined });
    for (;;) {
      attempts++;
      result = attempt(i);
      if (result.error === '' || attempts > step.retries) break;
      sleep(step.retryDelayMs / 1000);
      emit('step', { status: 'running', attempts: attempts + 1 });
    }
  } catch (e) {
    result = { error: failure(e), status: null, durationMs: 0, show() {} };
  }
  result.show();
  emit('step', {
    status: result.error === '' ? 'passed' : 'failed',
    attempts: Math.max(attempts, 1),
    httpStatus: result.status,
    durationMs: result.durationMs,
    error: result.error,
  });
  return result.error === '';
}

export default function () {
  for (let i = 0; i < steps.length; i++) {
    if (!runStep(i) && steps[i].onFailure !== 'continue') break;
  }
  // Without this line the worker knows that k6 cut the flow short (time limit).
  emit('done', {});
}

export function handleSummary() {
  return {};
}
