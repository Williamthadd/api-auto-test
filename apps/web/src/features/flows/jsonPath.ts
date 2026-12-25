// The JSONPath subset of the engine and the API: $ followed by .name, ['name'] or [index].

export type PathKey = string | number;

const VALID = /^\$(\.[A-Za-z_$][A-Za-z0-9_$-]*|\[\d+\]|\['[^'\\]*'\])*$/;
const PLAIN_NAME = /^[A-Za-z_$][A-Za-z0-9_$-]*$/;

export function validJSONPath(path: string): boolean {
  return path.length <= 512 && VALID.test(path);
}

/** The path to a place in a JSON document, or null when a name cannot be written in the subset. */
export function pathOf(keys: readonly PathKey[]): string | null {
  let out = '$';
  for (const k of keys) {
    if (typeof k === 'number') out += `[${String(k)}]`;
    else if (PLAIN_NAME.test(k)) out += `.${k}`;
    else if (!/['\\]/.test(k)) out += `['${k}']`;
    else return null;
  }
  return validJSONPath(out) ? out : null;
}

type Reviver = (key: string, value: unknown, context?: { source?: string }) => unknown;

/**
 * Parses JSON for display. Integers beyond 2^53 (64-bit ids) become bigints where the
 * browser reports their digits, so an id is not shown rounded. Undefined when it is not JSON.
 */
export function parseForDisplay(text: string): { value: unknown } | undefined {
  const exact: Reviver = (_key, value, context) =>
    typeof value === 'number' &&
    !Number.isSafeInteger(value) &&
    context?.source !== undefined &&
    /^-?\d+$/.test(context.source)
      ? BigInt(context.source)
      : value;
  try {
    return { value: JSON.parse(text, exact) as unknown };
  } catch {
    return undefined;
  }
}

const STRING_OR_TEMPLATE = /"(?:[^"\\]|\\.)*"|\{\{[^{}]*\}\}/g;

/**
 * Names of the fields in a JSON request body, as a mapping writes them (user.id, items[0].id).
 * Unquoted templates ({"id": {{caseId}}}) are allowed, as in the engine.
 */
export function jsonFieldNames(body: string, limit = 100): string[] {
  const quoted = body.replace(STRING_OR_TEMPLATE, (t) => (t.startsWith('"') ? t : '""'));
  const parsed = parseForDisplay(quoted);
  const out: string[] = [];
  const visit = (v: unknown, keys: PathKey[]) => {
    if (out.length >= limit) return;
    if (typeof v === 'object' && v !== null) {
      if (Array.isArray(v)) {
        v.forEach((item, i) => {
          visit(item, [...keys, i]);
        });
      } else {
        for (const [k, item] of Object.entries(v)) visit(item, [...keys, k]);
      }
      return;
    }
    const path = keys.length > 0 ? pathOf(keys) : null;
    // $.user.id is written user.id; other starts ($[0], $['a b']) keep the full path.
    if (path !== null) out.push(path.startsWith('$.') ? path.slice(2) : path);
  };
  if (parsed) visit(parsed.value, []);
  return out;
}

/** Text of a JSON value on one line. */
export function valuePreview(v: unknown): string {
  if (typeof v === 'string') return JSON.stringify(v);
  if (Array.isArray(v)) return `[ ${String(v.length)} ${v.length === 1 ? 'item' : 'items'} ]`;
  if (typeof v === 'object' && v !== null) {
    const n = Object.keys(v).length;
    return `{ ${String(n)} ${n === 1 ? 'field' : 'fields'} }`;
  }
  return String(v);
}
