// Runs the user's hooks module (PROMPT.md §3.4). Portable: logging, error
// accounting and secret lookup are injected, so this is unit-tested in Node.
//
//   export function setup(ctx)                 once per test; the return value becomes ctx.setupData
//   export function beforeRequest(ctx)         may return { vars, headers, query, body, url }
//   export function afterResponse(ctx, res)    res = { status, headers, body, json(), timings }
//
// Errors thrown by user code become ScriptError with the line number in the
// user's own file; the caller counts them (script_errors) and skips the iteration.

import { describe } from './errloc.js';

export class ScriptError extends Error {
  constructor(hook, message) {
    super(`${hook}: ${message}`);
    this.name = 'ScriptError';
    this.hook = hook;
  }
}

const isObject = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
const scalar = (v) => typeof v === 'string' || typeof v === 'number' || typeof v === 'boolean';

function stringMap(raw, what) {
  if (!isObject(raw)) throw new Error(`${what} must be an object`);
  const out = {};
  for (const [k, v] of Object.entries(raw)) {
    if (v === undefined || v === null) continue;
    if (!scalar(v)) throw new Error(`${what}.${k} must be a string, number or boolean`);
    out[k] = String(v);
  }
  return out;
}

/** Validates what beforeRequest returned and normalizes it. Throws Error with a plain message. */
export function normalizeOverrides(raw) {
  if (raw === undefined || raw === null) return {};
  if (!isObject(raw)) throw new Error('beforeRequest must return an object (or nothing)');
  const out = {};
  if (raw.vars !== undefined) out.vars = stringMap(raw.vars, 'vars');
  if (raw.headers !== undefined) {
    out.headers = stringMap(raw.headers, 'headers');
    for (const [k, v] of Object.entries(out.headers)) {
      if (/[\r\n]/.test(k) || /[\r\n]/.test(v) || k === '') throw new Error(`headers.${k} contains a line break or is empty`);
    }
  }
  if (raw.query !== undefined) out.query = stringMap(raw.query, 'query');
  if (raw.body !== undefined && raw.body !== null) {
    if (typeof raw.body === 'string') out.body = { text: raw.body, json: false };
    else if (isObject(raw.body) || Array.isArray(raw.body)) out.body = { text: JSON.stringify(raw.body), json: true };
    else throw new Error('body must be a string (sent as is) or an object (sent as JSON)');
  }
  if (raw.url !== undefined && raw.url !== null) {
    if (typeof raw.url !== 'string' || raw.url === '') throw new Error('url must be a non-empty string');
    out.url = raw.url;
  }
  return out;
}

function fmt(v) {
  if (typeof v === 'string') return v;
  try {
    const s = JSON.stringify(v);
    return s === undefined ? String(v) : s;
  } catch {
    return String(v);
  }
}

/** The response as hooks see it. json() parses the body once and throws if it is not JSON. */
export function responseView(raw) {
  let parsed;
  let parsedOk = false;
  return Object.freeze({
    status: raw.status,
    headers: raw.headers || {},
    body: typeof raw.body === 'string' ? raw.body : '',
    timings: raw.timings || {},
    json() {
      if (!parsedOk) {
        try {
          parsed = JSON.parse(typeof raw.body === 'string' ? raw.body : '');
        } catch {
          throw new Error('response body is not valid JSON');
        }
        parsedOk = true;
      }
      return parsed;
    },
  });
}

/**
 * deps = {
 *   hooks        the hooks module namespace (any export may be missing)
 *   helpers      ctx.helpers (helpers.js)
 *   env          non-secret environment variables
 *   secret(name) secret lookup (AAT_SECRET_*), undefined when missing
 *   log(text)    captured log line
 *   onError(e)   called with every ScriptError (counts script_errors, logs it)
 *   vars         where ctx.setVar stores variables (flows share one object between steps)
 * }
 */
export function createScripting(deps) {
  const { hooks } = deps;
  const vuVars = deps.vars || {}; // VU-scoped; changed only through ctx.setVar
  const env = Object.freeze({ ...(deps.env || {}) });

  const has = (name) => typeof hooks[name] === 'function';

  function makeCtx(base, iterVars, checks) {
    return Object.freeze({
      vu: base.vu,
      iter: base.iter,
      sequence: base.sequence,
      scenario: base.scenario,
      env,
      vars: Object.freeze({ ...vuVars, ...(iterVars || {}) }),
      data: Object.freeze({ ...(base.data || {}) }),
      setupData: base.setupData,
      secret: (name) => deps.secret(String(name)),
      setVar(name, value) {
        if (typeof name !== 'string' || name === '') throw new Error('setVar(name, value) needs a name');
        vuVars[name] = value;
      },
      check(name, fn) {
        let passed = false;
        try {
          passed = !!(typeof fn === 'function' ? fn() : fn);
        } catch (e) {
          deps.log(`check "${name}" threw: ${describe(e)}`);
        }
        checks.push({ name: String(name), passed });
        return passed;
      },
      log: (...args) => {
        deps.log(args.map(fmt).join(' '));
      },
      helpers: deps.helpers,
    });
  }

  function guarded(hook, fn) {
    try {
      return fn();
    } catch (e) {
      const err = new ScriptError(hook, describe(e));
      deps.onError(err);
      throw err;
    }
  }

  return {
    hasSetup: has('setup'),
    hasBeforeRequest: has('beforeRequest'),
    hasAfterResponse: has('afterResponse'),
    /** The VU's variables set with ctx.setVar. */
    vars: () => ({ ...vuVars }),

    /** Runs setup once; the (JSON-serializable) return value is shared with every VU. */
    runSetup(base) {
      if (!has('setup')) return undefined;
      return guarded('setup', () => {
        const out = hooks.setup(makeCtx(base, {}, []));
        return out === undefined ? undefined : JSON.parse(JSON.stringify(out));
      });
    },

    /** Runs beforeRequest. Returns { overrides, checks } (empty when there is no hook). */
    beforeRequest(base) {
      const checks = [];
      if (!has('beforeRequest')) return { overrides: {}, checks };
      const overrides = guarded('beforeRequest', () => normalizeOverrides(hooks.beforeRequest(makeCtx(base, {}, checks))));
      return { overrides, checks };
    },

    /** Runs afterResponse with the iteration's variables. Returns the checks it recorded. */
    afterResponse(base, iterVars, raw) {
      const checks = [];
      if (!has('afterResponse')) return checks;
      guarded('afterResponse', () => {
        hooks.afterResponse(makeCtx(base, iterVars, checks), responseView(raw));
      });
      return checks;
    },
  };
}
