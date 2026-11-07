// Response checks configured on a request (domain.Check). Portable.

import { deepEqual, query } from './jsonpath.js';

export const DEFAULT_CHECK = { type: 'status_range', name: 'status is 2xx', min: 200, max: 299 };

/** Human-readable, stable check name (used as the k6 check tag). */
export function checkName(c) {
  if (c.name) return c.name;
  switch (c.type) {
    case 'status_in':
      return `status in [${(c.statuses || []).join(', ')}]`;
    case 'status_range':
      return `status ${c.min}-${c.max}`;
    case 'response_time_lt':
      return `response time < ${c.maxMs}ms`;
    case 'body_contains':
      return `body contains ${JSON.stringify(c.contains)}`;
    case 'jsonpath_equals':
      return `${c.path} == ${JSON.stringify(c.equals)}`;
    case 'graphql_no_errors':
      return 'no GraphQL errors';
    default:
      return c.type;
  }
}

function parseBody(res, cache) {
  if (!('json' in cache)) {
    try {
      cache.json = typeof res.body === 'string' ? JSON.parse(res.body) : undefined;
    } catch {
      cache.json = undefined;
    }
  }
  return cache.json;
}

function passes(c, res, cache) {
  switch (c.type) {
    case 'status_in':
      return (c.statuses || []).includes(res.status);
    case 'status_range':
      return res.status >= c.min && res.status <= c.max;
    case 'response_time_lt':
      return res.durationMs < c.maxMs;
    case 'body_contains':
      return typeof res.body === 'string' && res.body.includes(c.contains);
    case 'jsonpath_equals': {
      const body = parseBody(res, cache);
      if (body === undefined) return false;
      const r = query(body, c.path);
      return r.found && deepEqual(r.value, c.equals);
    }
    case 'graphql_no_errors': {
      const body = parseBody(res, cache);
      if (body === null || typeof body !== 'object' || Array.isArray(body)) return false;
      return !('errors' in body) || (Array.isArray(body.errors) && body.errors.length === 0);
    }
    default:
      return false;
  }
}

/**
 * Evaluates checks against res = { status, body, durationMs }. With no
 * configured checks the default "status is 2xx" applies.
 * Returns [{ name, passed }] with unique names.
 */
export function evaluateChecks(checks, res) {
  const list = checks && checks.length > 0 ? checks : [DEFAULT_CHECK];
  const cache = {};
  const seen = {};
  return list.map((c) => {
    let name = checkName(c);
    seen[name] = (seen[name] || 0) + 1;
    if (seen[name] > 1) name = `${name} #${seen[name]}`;
    let passed = false;
    try {
      passed = passes(c, res, cache);
    } catch {
      passed = false;
    }
    return { name, passed };
  });
}
