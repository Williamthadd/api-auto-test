// Minimal JSONPath: $ followed by .name, ['name'] or [index]. Portable.
// Mirrors the subset accepted by the API (domain.ValidJSONPath).

const TOKEN = /\.([A-Za-z_$][A-Za-z0-9_$-]*)|\[(\d+)\]|\['([^'\\]*)'\]/y;

/** Parses a path into keys; throws on unsupported syntax. */
export function parsePath(path) {
  if (typeof path !== 'string' || path[0] !== '$') throw new Error(`unsupported JSONPath: ${path}`);
  const keys = [];
  TOKEN.lastIndex = 1;
  while (TOKEN.lastIndex < path.length) {
    const start = TOKEN.lastIndex;
    const m = TOKEN.exec(path);
    if (!m || m.index !== start) throw new Error(`unsupported JSONPath: ${path}`);
    if (m[1] !== undefined) keys.push(m[1]);
    else if (m[2] !== undefined) keys.push(Number(m[2]));
    else keys.push(m[3]);
  }
  return keys;
}

/** Returns { found, value } for path in obj. */
export function query(obj, path) {
  let cur = obj;
  for (const k of parsePath(path)) {
    if (cur === null || typeof cur !== 'object') return { found: false, value: undefined };
    if (typeof k === 'number' ? !Array.isArray(cur) || k >= cur.length : !Object.prototype.hasOwnProperty.call(cur, k)) {
      return { found: false, value: undefined };
    }
    cur = cur[k];
  }
  return { found: true, value: cur };
}

/** Structural equality for JSON values. */
export function deepEqual(a, b) {
  if (a === b) return true;
  if (typeof a !== typeof b || a === null || b === null || typeof a !== 'object') return false;
  if (Array.isArray(a) !== Array.isArray(b)) return false;
  if (Array.isArray(a)) return a.length === b.length && a.every((v, i) => deepEqual(v, b[i]));
  const ka = Object.keys(a);
  const kb = Object.keys(b);
  return ka.length === kb.length && ka.every((k) => Object.prototype.hasOwnProperty.call(b, k) && deepEqual(a[k], b[k]));
}
