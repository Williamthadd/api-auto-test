// Passes values from one step of a flow to another: reads them from a response
// and sets them in a request. Portable (k6 + Node).
//
// Integers beyond 2^53 (64-bit ids are common) do not survive JSON.parse. They
// are kept as marked strings while a body is an object, and written back as the
// digits they were, so an id is never rounded.

import { parsePath, query } from './jsonpath.js';

const BIG = /^\u0001(-?\d+)\u0001$/;
const BIG_IN_JSON = /"\\u0001(-?\d+)\\u0001"/g;
const JSON_TOKEN = /"(?:[^"\\]|\\.)*"|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?/g;
const STRING_OR_TEMPLATE = /"(?:[^"\\]|\\.)*"|\{\{[^{}]*\}\}/g;

/** JSON.parse that keeps large integers exact. Throws like JSON.parse. */
export function parseExact(text) {
  if (!/\d{16}/.test(text)) return JSON.parse(text);
  JSON.parse(text); // refuse invalid JSON before touching it
  return JSON.parse(
    text.replace(JSON_TOKEN, (t) =>
      t[0] !== '"' && /^-?\d+$/.test(t) && !Number.isSafeInteger(Number(t)) ? `"\\u0001${t}\\u0001"` : t,
    ),
  );
}

/** JSON.stringify for values from parseExact. */
export function stringifyExact(value) {
  const text = JSON.stringify(value);
  return text.includes('\\u0001') ? text.replace(BIG_IN_JSON, '$1') : text;
}

/** The value as text, for a query parameter, header or form field. */
export function valueText(value) {
  if (typeof value === 'string') {
    const m = BIG.exec(value);
    return m ? m[1] : value;
  }
  return value !== null && typeof value === 'object' ? stringifyExact(value) : String(value);
}

/** The value as a variable: its JSON type is kept unless that would round a large integer. */
export function variableValue(value) {
  if (value === null || typeof value !== 'object') return typeof value === 'string' ? valueText(value) : value;
  const text = stringifyExact(value);
  return text === JSON.stringify(value) ? value : text;
}

function headerOf(headers, name) {
  const lower = name.toLowerCase();
  const key = Object.keys(headers || {}).find((k) => k.toLowerCase() === lower);
  if (key === undefined) return undefined;
  const v = headers[key];
  return Array.isArray(v) ? v.join(', ') : String(v);
}

/**
 * Reads what input = { from, path } asks for in source =
 * { name, status, headers, cookies, body } (null when the step got no response).
 * Throws an Error saying what is missing: a step is never sent with an empty value.
 */
export function readValue(input, source, name) {
  const label = { body: input.path, header: `header ${input.path}`, cookie: `cookie ${input.path}`, status: 'the status code' }[
    input.from
  ];
  if (!source) throw new Error(`"${name}" got no response to take ${label} from`);
  let value;
  switch (input.from) {
    case 'status':
      return source.status;
    case 'header':
      value = headerOf(source.headers, input.path);
      break;
    case 'cookie':
      value = Object.prototype.hasOwnProperty.call(source.cookies || {}, input.path) ? source.cookies[input.path] : undefined;
      break;
    case 'body': {
      if (source.json === undefined) {
        try {
          source.json = { value: parseExact(source.body) };
        } catch {
          source.json = { invalid: true };
        }
      }
      if (source.json.invalid)
        throw new Error(`the response of "${name}" (HTTP ${source.status}) is not JSON, so ${label} could not be read`);
      const r = query(source.json.value, input.path);
      value = r.found ? r.value : undefined;
      break;
    }
    default:
      throw new Error(`unknown source "${input.from}"`);
  }
  if (value === undefined) throw new Error(`${label} is not in the response of "${name}" (HTTP ${source.status})`);
  if (value === null || value === '') throw new Error(`${label} is empty in the response of "${name}" (HTTP ${source.status})`);
  return value;
}

function put(container, key, value) {
  // defineProperty, so a key like __proto__ is an ordinary field.
  Object.defineProperty(container, key, { value, enumerable: true, configurable: true, writable: true });
}

/** Sets the value at path inside root, creating missing objects and lists on the way. */
export function setPath(root, path, value) {
  const keys = parsePath(path);
  let cur = root;
  let at = '$';
  keys.forEach((k, i) => {
    if (typeof k === 'number') {
      if (!Array.isArray(cur)) throw new Error(`${path} cannot be set: ${at} is not a list`);
      if (k > cur.length) throw new Error(`${path} cannot be set: ${at} has only ${cur.length} items`);
    } else if (cur === null || typeof cur !== 'object' || Array.isArray(cur)) {
      throw new Error(`${path} cannot be set: ${at} is not an object`);
    }
    if (i === keys.length - 1) {
      put(cur, k, value);
      return;
    }
    const next = Object.prototype.hasOwnProperty.call(cur, k) ? cur[k] : undefined;
    if (next === undefined || next === null) put(cur, k, typeof keys[i + 1] === 'number' ? [] : {});
    cur = cur[k];
    at += typeof k === 'number' ? `[${k}]` : `.${k}`;
  });
  return root;
}

/**
 * Sets values = [{ path, value }] in a resolved JSON body. An unquoted template
 * without a value ({"id": {{caseId}}}) may be exactly what is being set, so it
 * is quoted to make the body readable; the caller reports the ones that remain.
 */
export function setInJson(text, values) {
  let root;
  try {
    root = parseExact(text.trim() === '' ? '{}' : text);
  } catch {
    try {
      root = parseExact(text.replace(STRING_OR_TEMPLATE, (t) => (t[0] === '"' ? t : JSON.stringify(t))));
    } catch {
      throw new Error('the request body is not valid JSON, so no value can be set in it');
    }
  }
  for (const v of values) setPath(root, v.path, v.value);
  return stringifyExact(root);
}

function decoded(url) {
  try {
    return decodeURIComponent(url);
  } catch {
    return url;
  }
}

/** Which of names (unresolved templates) are still part of prepared = { displayUrl, headers, params, body }. */
export function leftoverTemplates(prepared, names) {
  const url = prepared.displayUrl || prepared.url || '';
  const parts = [url, decoded(url)];
  for (const map of [prepared.headers, prepared.params && prepared.params.cookies]) {
    for (const [k, v] of Object.entries(map || {})) parts.push(k, String(v));
  }
  if (typeof prepared.body === 'string') parts.push(prepared.body, decoded(prepared.body));
  else if (prepared.body && typeof prepared.body === 'object') {
    for (const [k, v] of Object.entries(prepared.body)) parts.push(k, typeof v === 'string' ? v : '');
  }
  const text = parts.join('\n');
  return names.filter((n) => new RegExp(`\\{\\{\\s*${n.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\\s*\\}\\}`).test(text));
}
