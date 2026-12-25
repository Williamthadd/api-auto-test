import type { Check, KV, RequestSettings, RequestSpec, StoredRequest } from '../../api/types';
import { deepEqual } from '../../lib/deepEqual';

export const HTTP_METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS'] as const;

/** The methods whose body can be made from a file. */
export const FILE_BODY_METHODS: readonly string[] = ['POST', 'PUT', 'PATCH'];

export const defaultSettings: RequestSettings = {
  timeoutMs: 30_000,
  followRedirects: true,
  maxRedirects: 10,
  graphqlMethod: 'POST',
};

/** A new REST request with the server's defaults. */
export function newRequestSpec(name: string): RequestSpec {
  return {
    name,
    protocol: 'rest',
    method: 'GET',
    // The server rejects an empty URL; a templated one is valid and points at the environment.
    url: '{{baseUrl}}/',
    queryParams: [],
    headers: [],
    cookies: [],
    bodyType: 'none',
    body: null,
    form: [],
    graphql: null,
    ws: null,
    checks: [],
    settings: { ...defaultSettings },
    insecureSkipTlsVerify: false,
    authMode: 'inherit',
    authProfileId: null,
    hooksScript: null,
    fileScript: null,
  };
}

/**
 * The editable part of a stored request: exactly the RequestSpec fields, so a
 * PUT never carries unknown fields (the API rejects them).
 */
export function specOf(r: StoredRequest): RequestSpec {
  return {
    name: r.name,
    protocol: r.protocol,
    method: r.method,
    url: r.url,
    queryParams: r.queryParams,
    headers: r.headers,
    cookies: r.cookies,
    bodyType: r.bodyType,
    body: r.body ?? null,
    form: r.form,
    graphql: r.graphql ?? null,
    ws: r.ws ?? null,
    checks: r.checks,
    settings: { ...defaultSettings, ...r.settings },
    insecureSkipTlsVerify: r.insecureSkipTlsVerify,
    authMode: r.authMode,
    authProfileId: r.authProfileId ?? null,
    hooksScript: r.hooksScript ?? null,
    fileScript: r.fileScript ?? null,
  };
}

/** True when the draft differs from the saved definition. */
export function isDirty(draft: RequestSpec | undefined, saved: RequestSpec): boolean {
  return draft !== undefined && !deepEqual(draft, saved);
}

export function emptyKV(): KV {
  return { key: '', value: '', enabled: true };
}

/** Rows with neither key nor value are editor scratch space and are not stored. */
export function compactKVs(rows: readonly KV[]): KV[] {
  return rows.filter((r) => r.key.trim() !== '' || r.value !== '');
}

/** Removes empty scratch rows before saving or sending. */
export function cleanSpec(spec: RequestSpec): RequestSpec {
  return {
    ...spec,
    queryParams: compactKVs(spec.queryParams),
    headers: compactKVs(spec.headers),
    cookies: compactKVs(spec.cookies),
    form: spec.form.filter((f) => f.key.trim() !== '' || (f.value ?? '') !== ''),
    body: spec.bodyType === 'none' ? null : spec.body,
  };
}

/** Parses "200, 201 204" into status codes; null when any entry is invalid. */
export function parseStatusList(text: string): number[] | null {
  const parts = text.split(/[\s,]+/).filter(Boolean);
  if (parts.length === 0) return null;
  const out: number[] = [];
  for (const p of parts) {
    if (!/^\d{3}$/.test(p)) return null;
    const n = Number(p);
    if (n < 100 || n > 599) return null;
    out.push(n);
  }
  return out;
}

export const CHECK_TYPES = [
  { type: 'status_range', label: 'Status in range' },
  { type: 'status_in', label: 'Status is one of' },
  { type: 'response_time_lt', label: 'Response time below' },
  { type: 'body_contains', label: 'Body contains' },
  { type: 'jsonpath_equals', label: 'JSONPath equals' },
] as const;

/** A fresh check of the given type with sensible defaults. */
export function newCheck(type: string): Check {
  switch (type) {
    case 'status_in':
      return { type, statuses: [200] };
    case 'response_time_lt':
      return { type, maxMs: 500 };
    case 'body_contains':
      return { type, contains: '' };
    case 'jsonpath_equals':
      return { type, path: '$.', equals: '' };
    case 'graphql_no_errors':
      return { type };
    default:
      return { type: 'status_range', min: 200, max: 299 };
  }
}

/** One-line description of a check, matching the names the engine reports. */
export function describeCheck(c: Check): string {
  if (c.name) return c.name;
  switch (c.type) {
    case 'status_in':
      return `status in ${(c.statuses ?? []).join(', ')}`;
    case 'status_range':
      return `status ${String(c.min ?? 0)}–${String(c.max ?? 0)}`;
    case 'response_time_lt':
      return `response time < ${String(c.maxMs ?? 0)} ms`;
    case 'body_contains':
      return `body contains "${c.contains ?? ''}"`;
    case 'jsonpath_equals':
      return `${c.path ?? ''} == ${JSON.stringify(c.equals)}`;
    case 'graphql_no_errors':
      return 'no GraphQL errors';
    default:
      return c.type;
  }
}
