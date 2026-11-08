/**
 * Type definitions for the objects a hooks script receives. Registered with the
 * Monaco editor so `ctx.` and `res.` complete and hover with documentation.
 * Keep in sync with k6/engine/scripting.js, helpers.js and docs/scripting.md.
 */
export const CTX_DTS = `
/** Helpers available as ctx.helpers. They run inside k6; there is no network or file access. */
declare interface AatHelpers {
  /** A random RFC 4122 v4 UUID. */
  uuid(): string;
  /** A random integer between min and max, both included. */
  randomInt(min: number, max: number): number;
  /** A random string of len characters (letters and digits unless charset is given). */
  randomString(len: number, charset?: string): string;
  /** A random element of a non-empty array. */
  randomItem<T>(items: T[]): T;
  /** A random address at the reserved example.com domain. */
  randomEmail(): string;
  /** Milliseconds since the Unix epoch. */
  now(): number;
  /** The current time as an ISO 8601 string (UTC). */
  isoNow(): string;
  /** Pauses this virtual user for the given number of seconds. */
  sleep(seconds: number): void;
  base64Encode(text: string): string;
  base64Decode(base64: string): string;
  sha256Hex(text: string): string;
  hmacSha256Hex(key: string, text: string): string;
}

/** The context every hook receives. */
declare interface AatCtx {
  /** Virtual user id, starting at 1. */
  readonly vu: number;
  /** This virtual user's iteration number, starting at 0. */
  readonly iter: number;
  /** Iteration number across the whole test (all VUs), starting at 0. */
  readonly sequence: number;
  /** Name of the k6 scenario. */
  readonly scenario: string;
  /** Non-secret variables of the selected environment (read-only). */
  readonly env: Readonly<Record<string, string>>;
  /** Variables set with setVar (this VU), plus what beforeRequest returned for this iteration. */
  readonly vars: Readonly<Record<string, unknown>>;
  /** The current dataset row, or {} when no dataset is attached. Also {{$data.column}} in templates. */
  readonly data: Readonly<Record<string, unknown>>;
  /** What setup() returned (shared, read-only). */
  readonly setupData: any;
  /** A secret variable of the selected environment. Scripts can read the secrets of their own workspace. */
  secret(name: string): string | undefined;
  /** Sets a variable for this VU. It is available as {{name}} in later iterations. */
  setVar(name: string, value: unknown): void;
  /** Records a check in the run's results. Returns whether it passed. */
  check(name: string, fn: () => unknown): boolean;
  /** Writes a line to the run's logs (shown in the UI, masked and bounded). */
  log(...args: unknown[]): void;
  readonly helpers: AatHelpers;
}

/** What beforeRequest may return. Everything is optional. */
declare interface AatOverrides {
  /** Variables for this iteration, available as {{name}}. */
  vars?: Record<string, string | number | boolean>;
  /** Headers to set (replacing a header of the same name). */
  headers?: Record<string, string | number | boolean>;
  /** Query parameters to set (replacing parameters of the same name). */
  query?: Record<string, string | number | boolean>;
  /** Replaces the body: an object is sent as JSON, a string as is. */
  body?: string | object;
  /** Replaces the whole URL. With a workspace allowlist its host must be allowlisted. */
  url?: string;
}

/** The response passed to afterResponse. */
declare interface AatResponse {
  readonly status: number;
  readonly headers: Record<string, string>;
  /** The response body as text. */
  readonly body: string;
  readonly timings: Record<string, number>;
  /** Parses the body as JSON (throws if it is not JSON). */
  json(): any;
}
`;

/** A starting point for a new script; JSDoc types give completion without TypeScript. */
export const SCRIPT_TEMPLATE = `// Hooks run inside k6 (not Node): no require() and no file access. All exports are optional.
// Helpers: ctx.helpers.uuid(), randomInt(min, max), randomString(len), randomItem(arr), sha256Hex(text), ...

/**
 * Runs once before the test starts. The return value is shared with every VU as ctx.setupData.
 * @param {AatCtx} ctx
 */
export function setup(ctx) {
  return {};
}

/**
 * Runs before every request. Return overrides: vars, headers, query, body (object => JSON) or url.
 * @param {AatCtx} ctx
 * @returns {AatOverrides | void}
 */
export function beforeRequest(ctx) {
  return {
    headers: { 'X-Trace-Id': ctx.helpers.uuid() },
  };
}

/**
 * Runs after every response.
 * @param {AatCtx} ctx
 * @param {AatResponse} res
 */
export function afterResponse(ctx, res) {
  ctx.check('status is 200', () => res.status === 200);
}
`;

/** Completion entries for the objects scripts receive, offered even without JSDoc types. */
export const COMPLETIONS: Record<string, { name: string; doc: string; snippet?: string }[]> = {
  'ctx.': [
    { name: 'vu', doc: 'Virtual user id, starting at 1.' },
    { name: 'iter', doc: "This VU's iteration number, starting at 0." },
    { name: 'sequence', doc: 'Iteration number across the whole test, starting at 0.' },
    { name: 'scenario', doc: 'Name of the k6 scenario.' },
    { name: 'env', doc: 'Non-secret environment variables (read-only).' },
    { name: 'vars', doc: 'Variables set with setVar, plus this iteration’s overrides.' },
    { name: 'data', doc: 'The current dataset row.' },
    { name: 'setupData', doc: 'What setup() returned.' },
    { name: 'secret', doc: 'Reads a secret environment variable.', snippet: "secret('${1:name}')" },
    {
      name: 'setVar',
      doc: 'Sets a variable for this VU.',
      snippet: "setVar('${1:name}', ${2:value})",
    },
    { name: 'check', doc: 'Records a check.', snippet: "check('${1:name}', () => ${2:true})" },
    { name: 'log', doc: "Writes a line to the run's logs.", snippet: 'log(${1})' },
    { name: 'helpers', doc: 'uuid(), randomInt(), randomString(), …' },
  ],
  'ctx.helpers.': [
    { name: 'uuid', doc: 'A random UUID v4.', snippet: 'uuid()' },
    {
      name: 'randomInt',
      doc: 'A random integer in [min, max].',
      snippet: 'randomInt(${1:1}, ${2:100})',
    },
    { name: 'randomString', doc: 'A random string.', snippet: 'randomString(${1:12})' },
    { name: 'randomItem', doc: 'A random array element.', snippet: 'randomItem(${1:items})' },
    { name: 'randomEmail', doc: 'A random example.com address.', snippet: 'randomEmail()' },
    { name: 'now', doc: 'Milliseconds since the epoch.', snippet: 'now()' },
    { name: 'isoNow', doc: 'Current time, ISO 8601.', snippet: 'isoNow()' },
    { name: 'sleep', doc: 'Pause this VU (seconds).', snippet: 'sleep(${1:1})' },
    { name: 'base64Encode', doc: 'Base64 of a string.', snippet: 'base64Encode(${1:text})' },
    { name: 'base64Decode', doc: 'Decode base64 to a string.', snippet: 'base64Decode(${1:b64})' },
    { name: 'sha256Hex', doc: 'SHA-256 as hex.', snippet: 'sha256Hex(${1:text})' },
    {
      name: 'hmacSha256Hex',
      doc: 'HMAC-SHA256 as hex.',
      snippet: 'hmacSha256Hex(${1:key}, ${2:text})',
    },
  ],
  'res.': [
    { name: 'status', doc: 'HTTP status code.' },
    { name: 'headers', doc: 'Response headers.' },
    { name: 'body', doc: 'Response body as text.' },
    { name: 'timings', doc: 'k6 timings (duration, waiting, …).' },
    { name: 'json', doc: 'Parses the body as JSON.', snippet: 'json()' },
  ],
};
