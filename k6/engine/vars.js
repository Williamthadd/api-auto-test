// Template resolution for {{...}} expressions. Portable (k6 + Node).
//
//   {{name}}               hook vars → dataset row → environment variables → secrets
//   {{$data.column}}       current dataset row
//   {{$auth.name}}         secret of the request's auth profile (login flows)
//   {{$uuid}} {{$timestamp}} {{$timestampMs}} {{$isoTimestamp}}
//   {{$iteration}} {{$vu}} {{$sequence}}
//   {{$randomInt(min,max)}} {{$randomString(len)}} {{$randomEmail}} {{$randomItem(a,b,c)}}
//
// Unknown expressions are left untouched and reported via unresolved().
// Values are substituted verbatim (no JSON escaping), like Postman.

import { randomEmail, randomInt, randomItem, randomString, uuid } from './random.js';

const TEMPLATE = /\{\{\s*([^{}]+?)\s*\}\}/g;
const CALL = /^\$([A-Za-z]+)(?:\((.*)\))?$/;
const INT = /^-?\d+$/;

function hasOwn(obj, key) {
  return obj !== null && typeof obj === 'object' && Object.prototype.hasOwnProperty.call(obj, key);
}

function str(v) {
  if (v === undefined) return undefined;
  if (v === null) return 'null';
  return typeof v === 'object' ? JSON.stringify(v) : String(v);
}

function intArgs(args, n) {
  const parts = args === undefined ? [] : args.split(',').map((s) => s.trim());
  if (parts.length !== n || !parts.every((p) => INT.test(p))) return undefined;
  return parts.map(Number);
}

/**
 * scope: {
 *   vars, data, env       plain objects (any may be null)
 *   secret(name), auth(name)   lookups returning undefined when missing
 *   vu, iteration, sequence    numbers from k6/execution
 *   now()                      Date factory (tests); defaults to new Date()
 * }
 */
export function createResolver(scope) {
  const unresolved = new Set();
  const now = scope.now || (() => new Date());

  function variable(name) {
    if (hasOwn(scope.vars, name)) return str(scope.vars[name]);
    if (hasOwn(scope.data, name)) return str(scope.data[name]);
    if (hasOwn(scope.env, name)) return str(scope.env[name]);
    return scope.secret ? scope.secret(name) : undefined;
  }

  function builtin(expr) {
    if (expr.startsWith('$data.')) {
      const col = expr.slice(6);
      return hasOwn(scope.data, col) ? str(scope.data[col]) : undefined;
    }
    if (expr.startsWith('$auth.')) {
      return scope.auth ? scope.auth(expr.slice(6)) : undefined;
    }
    const m = CALL.exec(expr);
    if (!m) return undefined;
    const [, fn, args] = m;
    try {
      switch (fn) {
        case 'uuid':
          return args === undefined ? uuid() : undefined;
        case 'timestamp':
          return String(Math.floor(now().getTime() / 1000));
        case 'timestampMs':
          return String(now().getTime());
        case 'isoTimestamp':
          return now().toISOString();
        case 'iteration':
          return str(scope.iteration);
        case 'vu':
          return str(scope.vu);
        case 'sequence':
          return str(scope.sequence);
        case 'randomEmail':
          return randomEmail();
        case 'randomInt': {
          const a = intArgs(args, 2);
          return a ? String(randomInt(a[0], a[1])) : undefined;
        }
        case 'randomString': {
          const a = intArgs(args, 1);
          return a ? randomString(a[0]) : undefined;
        }
        case 'randomItem': {
          if (args === undefined || args.trim() === '') return undefined;
          return randomItem(args.split(',').map((s) => s.trim()));
        }
        default:
          return undefined;
      }
    } catch {
      return undefined; // invalid arguments: leave the template visible
    }
  }

  function evaluate(expr) {
    return expr.startsWith('$') ? builtin(expr) : variable(expr);
  }

  /** Resolves every template in input; non-strings are returned unchanged. */
  function resolve(input) {
    if (typeof input !== 'string' || input.indexOf('{{') < 0) return input;
    return input.replace(TEMPLATE, (whole, expr) => {
      const v = evaluate(expr.trim());
      if (v === undefined) {
        unresolved.add(expr.trim());
        return whole;
      }
      return v;
    });
  }

  return { resolve, unresolved: () => Array.from(unresolved) };
}
