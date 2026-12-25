/** A piece of a template string: literal text or a `{{...}}` placeholder. */
export type TemplateSegment =
  | { kind: 'text'; text: string }
  | { kind: 'var'; text: string; name: string; status: VariableStatus };

/**
 * `known`: defined in the selected environment. `builtin`: a `{{$...}}`
 * built-in (uuid, timestamp, randomInt, ...). `unknown`: nothing defines it.
 */
export type VariableStatus = 'known' | 'builtin' | 'unknown';

const placeholder = /\{\{\s*([^{}]*?)\s*\}\}/g;

/** Splits a template into text and placeholders, classifying each placeholder. */
export function tokenizeTemplate(input: string, known: ReadonlySet<string>): TemplateSegment[] {
  const out: TemplateSegment[] = [];
  let last = 0;
  for (const m of input.matchAll(placeholder)) {
    const start = m.index;
    if (start > last) out.push({ kind: 'text', text: input.slice(last, start) });
    const name = m[1] ?? '';
    out.push({ kind: 'var', text: m[0], name, status: statusOf(name, known) });
    last = start + m[0].length;
  }
  if (last < input.length) out.push({ kind: 'text', text: input.slice(last) });
  return out;
}

function statusOf(name: string, known: ReadonlySet<string>): VariableStatus {
  if (name.startsWith('$')) return 'builtin';
  return known.has(name) ? 'known' : 'unknown';
}

/** Names of the plain `{{name}}` placeholders in a template (no built-ins). */
export function templateVariables(input: string): string[] {
  const names: string[] = [];
  for (const m of input.matchAll(placeholder)) {
    const name = m[1] ?? '';
    if (name && !name.startsWith('$')) names.push(name);
  }
  return names;
}

/**
 * Fills in variables for display, such as the address behind {{baseUrl}}. Like the engine, it
 * does so once: a value that contains {{…}} is not filled in again. Names that are not in
 * `values` stay as they are, so a secret or an unknown variable is still visible as one.
 */
export function fillTemplate(input: string, values: ReadonlyMap<string, string>): string {
  return input.replace(placeholder, (whole, name: string) => values.get(name) ?? whole);
}
