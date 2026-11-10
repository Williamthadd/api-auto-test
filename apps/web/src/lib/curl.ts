// Parses a cURL command (as copied from a browser, API docs or a terminal) into the fields of a
// request. It understands bash quoting ('…', "…", $'…', backslash line continuations) and the
// Windows cmd form that browsers produce with "Copy as cURL (cmd)" (^ escapes).
//
// Nothing here runs the command or reads files: options that need a file, a proxy or a client
// certificate are reported as warnings and left out.

import type { BodyType, FormField, KV, RequestSpec } from '../api/types';

/** The methods a request can use (the API accepts no others). */
export const CURL_METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS'] as const;

const MAX_TIMEOUT_MS = 600_000;
const MIN_TIMEOUT_MS = 100;
const MAX_REDIRECTS = 20;

/** A command that cannot be imported; the message says why. */
export class CurlParseError extends Error {
  constructor(message: string) {
    super(message);
    this.name = 'CurlParseError';
  }
}

/** What a cURL command sets on a request. */
export interface CurlImport {
  /** A suggested request name, e.g. "POST /v1/items". */
  name: string;
  method: string;
  url: string;
  headers: KV[];
  cookies: KV[];
  bodyType: BodyType;
  body: string | null;
  form: FormField[];
  insecureSkipTlsVerify: boolean;
  timeoutMs?: number;
  followRedirects?: boolean;
  maxRedirects?: number;
  /** Things that were left out or need attention, in plain language. */
  warnings: string[];
}

/** True when text looks like a cURL command (so a paste can be imported instead of inserted). */
export function looksLikeCurl(text: string): boolean {
  // A path before "curl" may have a drive letter (C:\tools\curl.exe) but no other colon, so a
  // URL such as https://x.test/curl is never mistaken for a command.
  return /^\s*(?:[a-z]:)?(?:[^\s:]*[\\/])?curl(?:\.exe)?(?:\s|$)/i.test(text);
}

// --- tokenizing --------------------------------------------------------------------------

interface Tokens {
  words: string[];
  /** Shell text after a pipe, redirect or command separator, which is not part of curl. */
  rest?: string;
}

const ANSI_SIMPLE: Record<string, string> = {
  n: '\n',
  t: '\t',
  r: '\r',
  a: '\x07',
  b: '\b',
  e: '\x1b',
  E: '\x1b',
  f: '\f',
  v: '\v',
  '\\': '\\',
  "'": "'",
  '"': '"',
  '?': '?',
};

/** Reads a bash $'…' string starting after the opening quote; returns the text and the next index. */
function readAnsiC(src: string, start: number): [string, number] {
  let out = '';
  let bytes: number[] = [];
  const flush = () => {
    if (bytes.length > 0) {
      out += new TextDecoder().decode(new Uint8Array(bytes));
      bytes = [];
    }
  };
  let i = start;
  while (i < src.length) {
    const c = src.charAt(i);
    if (c === "'") {
      flush();
      return [out, i + 1];
    }
    if (c !== '\\') {
      flush();
      out += c;
      i++;
      continue;
    }
    const n = src.charAt(i + 1);
    const simple = ANSI_SIMPLE[n];
    if (simple !== undefined) {
      flush();
      out += simple;
      i += 2;
      continue;
    }
    if (n === 'x') {
      const m = /^[0-9a-fA-F]{1,2}/.exec(src.slice(i + 2));
      if (m) {
        bytes.push(parseInt(m[0], 16));
        i += 2 + m[0].length;
        continue;
      }
    }
    if (n === 'u' || n === 'U') {
      const m = (n === 'u' ? /^[0-9a-fA-F]{1,4}/ : /^[0-9a-fA-F]{1,8}/).exec(src.slice(i + 2));
      if (m) {
        flush();
        out += String.fromCodePoint(parseInt(m[0], 16));
        i += 2 + m[0].length;
        continue;
      }
    }
    const oct = /^[0-7]{1,3}/.exec(src.slice(i + 1));
    if (oct) {
      bytes.push(parseInt(oct[0], 8) & 0xff);
      i += 1 + oct[0].length;
      continue;
    }
    flush();
    out += '\\' + n;
    i += 2;
  }
  throw new CurlParseError("A $'…' string is not closed.");
}

/** Splits a bash command line into words. Unquoted |, ;, <, > and && end the curl command. */
function tokenizeBash(src: string): Tokens {
  const words: string[] = [];
  let cur = '';
  let inWord = false;
  const push = () => {
    if (inWord) words.push(cur);
    cur = '';
    inWord = false;
  };
  let i = 0;
  while (i < src.length) {
    const c = src.charAt(i);
    if (c === '\\') {
      const n = src.charAt(i + 1);
      if (n === '\n') {
        i += 2; // line continuation
      } else if (n === '\r' && src.charAt(i + 2) === '\n') {
        i += 3;
      } else {
        cur += n;
        inWord = true;
        i += 2;
      }
      continue;
    }
    if (/\s/.test(c)) {
      push();
      i++;
      continue;
    }
    if (c === "'") {
      const end = src.indexOf("'", i + 1);
      if (end < 0) throw new CurlParseError("A single quote (') is not closed.");
      cur += src.slice(i + 1, end);
      inWord = true;
      i = end + 1;
      continue;
    }
    if (c === '$' && src.charAt(i + 1) === "'") {
      const [text, next] = readAnsiC(src, i + 2);
      cur += text;
      inWord = true;
      i = next;
      continue;
    }
    if (c === '"') {
      i++;
      let closed = false;
      while (i < src.length) {
        const d = src.charAt(i);
        if (d === '"') {
          closed = true;
          i++;
          break;
        }
        if (d === '\\') {
          const n = src.charAt(i + 1);
          if (n === '\n') {
            i += 2;
            continue;
          }
          if (n !== '' && '"\\$`'.includes(n)) {
            cur += n;
            i += 2;
            continue;
          }
        }
        cur += d;
        i++;
      }
      if (!closed) throw new CurlParseError('A double quote (") is not closed.');
      inWord = true;
      continue;
    }
    // Only at the start of a word: an unquoted URL like a?x=1&y=2 keeps its "&".
    if (!inWord && (c === '|' || c === ';' || c === '<' || c === '>' || src.startsWith('&&', i))) {
      return { words, rest: src.slice(i).trim() };
    }
    if (!inWord && c === '#') {
      const nl = src.indexOf('\n', i);
      i = nl < 0 ? src.length : nl;
      continue;
    }
    cur += c;
    inWord = true;
    i++;
  }
  push();
  return { words };
}

/** Splits a Windows cmd command line: ^ escapes (and continues lines), then MSVC quoting. */
function tokenizeCmd(src: string): Tokens {
  let s = '';
  for (let i = 0; i < src.length; i++) {
    const c = src.charAt(i);
    if (c !== '^') {
      s += c;
      continue;
    }
    const n = src.charAt(i + 1);
    if (n === '\r' && src.charAt(i + 2) === '\n') i += 2;
    else if (n === '\n') i += 1;
    else {
      s += n;
      i += 1;
    }
  }
  const words: string[] = [];
  let cur = '';
  let inWord = false;
  let quoted = false;
  for (let i = 0; i < s.length; i++) {
    const c = s.charAt(i);
    if (c === '\\') {
      let n = 0;
      while (s.charAt(i + n) === '\\') n++;
      if (s.charAt(i + n) === '"') {
        cur += '\\'.repeat(Math.floor(n / 2));
        if (n % 2 === 1) cur += '"';
        else quoted = !quoted;
        i += n;
      } else {
        cur += '\\'.repeat(n);
        i += n - 1;
      }
      inWord = true;
      continue;
    }
    if (c === '"') {
      quoted = !quoted;
      inWord = true;
      continue;
    }
    if (!quoted && /\s/.test(c)) {
      if (inWord) words.push(cur);
      cur = '';
      inWord = false;
      continue;
    }
    cur += c;
    inWord = true;
  }
  if (quoted) throw new CurlParseError('A double quote (") is not closed.');
  if (inWord) words.push(cur);
  return { words };
}

/** Splits a command line into words, choosing cmd rules when the text uses ^ escapes. */
export function tokenizeCommand(text: string): Tokens {
  return /\^"|\^\r?\n/.test(text) ? tokenizeCmd(text) : tokenizeBash(text);
}

// --- options ---------------------------------------------------------------------------

const SHORT_TO_LONG: Record<string, string> = {
  X: 'request',
  H: 'header',
  d: 'data',
  F: 'form',
  u: 'user',
  b: 'cookie',
  A: 'user-agent',
  e: 'referer',
  m: 'max-time',
  x: 'proxy',
  U: 'proxy-user',
  E: 'cert',
  T: 'upload-file',
  K: 'config',
  o: 'output',
  w: 'write-out',
  D: 'dump-header',
  c: 'cookie-jar',
  r: 'range',
  C: 'continue-at',
  y: 'speed-time',
  Y: 'speed-limit',
  z: 'time-cond',
  Q: 'quote',
  t: 'telnet-option',
  P: 'ftp-port',
  k: 'insecure',
  L: 'location',
  G: 'get',
  I: 'head',
  s: 'silent',
  S: 'show-error',
  v: 'verbose',
  i: 'include',
  f: 'fail',
  g: 'globoff',
  N: 'no-buffer',
  '#': 'progress-bar',
  O: 'remote-name',
  J: 'remote-header-name',
  R: 'remote-time',
  j: 'junk-session-cookies',
  n: 'netrc',
  l: 'list-only',
  Z: 'parallel',
  B: 'use-ascii',
  p: 'proxytunnel',
  q: 'disable',
  '0': 'http1.0',
  '1': 'tlsv1',
  '4': 'ipv4',
  '6': 'ipv6',
};

/** Long options that take a value. */
const WITH_VALUE = new Set([
  'request',
  'header',
  'data',
  'data-raw',
  'data-ascii',
  'data-binary',
  'data-urlencode',
  'json',
  'form',
  'form-string',
  'user',
  'cookie',
  'user-agent',
  'referer',
  'max-time',
  'url',
  'max-redirs',
  'oauth2-bearer',
  'proxy',
  'proxy-user',
  'cert',
  'key',
  'cacert',
  'capath',
  'upload-file',
  'config',
  'output',
  'write-out',
  'dump-header',
  'cookie-jar',
  'range',
  'continue-at',
  'speed-time',
  'speed-limit',
  'time-cond',
  'quote',
  'telnet-option',
  'ftp-port',
  'connect-timeout',
  'retry',
  'retry-delay',
  'retry-max-time',
  'limit-rate',
  'resolve',
  'connect-to',
  'interface',
  'unix-socket',
  'abstract-unix-socket',
  'aws-sigv4',
  'cert-type',
  'key-type',
  'pass',
  'ciphers',
  'tls-max',
  'dns-servers',
  'preproxy',
  'noproxy',
  'local-port',
  'max-filesize',
  'keepalive-time',
  'expect100-timeout',
  'request-target',
  'trace',
  'trace-ascii',
  'stderr',
  'happy-eyeballs-timeout-ms',
  'output-dir',
  'variable',
  'url-query',
  'proxy-header',
  'pinnedpubkey',
  'hostpubmd5',
  'netrc-file',
  'login-options',
  'sasl-authzid',
]);

/** Options that change nothing the request stores (output, progress, protocol tuning). */
const NO_EFFECT = new Set([
  'compressed',
  'silent',
  'show-error',
  'verbose',
  'include',
  'fail',
  'fail-with-body',
  'globoff',
  'no-buffer',
  'progress-bar',
  'no-progress-meter',
  'remote-name',
  'remote-header-name',
  'remote-time',
  'output',
  'output-dir',
  'create-dirs',
  'write-out',
  'dump-header',
  'cookie-jar',
  'junk-session-cookies',
  'connect-timeout',
  'retry',
  'retry-delay',
  'retry-max-time',
  'retry-connrefused',
  'retry-all-errors',
  'limit-rate',
  'keepalive-time',
  'no-keepalive',
  'tcp-nodelay',
  'trace',
  'trace-ascii',
  'stderr',
  'styled-output',
  'no-styled-output',
  'http1.0',
  'http1.1',
  'http2',
  'http2-prior-knowledge',
  'http3',
  'http3-only',
  'tlsv1',
  'tlsv1.0',
  'tlsv1.1',
  'tlsv1.2',
  'tlsv1.3',
  'tls-max',
  'ssl-no-revoke',
  'ssl-revoke-best-effort',
  'ipv4',
  'ipv6',
  'path-as-is',
  'raw',
  'location-trusted',
  'disable',
  'parallel',
  'use-ascii',
  'list-only',
  'expect100-timeout',
  'happy-eyeballs-timeout-ms',
  'max-filesize',
  'speed-time',
  'speed-limit',
  'ciphers',
  'local-port',
  'tr-encoding',
  'suppress-connect-headers',
  'no-alpn',
  'no-npn',
  'no-sessionid',
  'basic',
]);

/** Options that would change the request but cannot be imported. */
const UNSUPPORTED: Record<string, string> = {
  proxy: 'a proxy',
  'proxy-user': 'proxy credentials',
  preproxy: 'a proxy',
  proxytunnel: 'a proxy tunnel',
  'proxy-header': 'proxy headers',
  cert: 'a client certificate',
  key: 'a client certificate key',
  'cert-type': 'a client certificate',
  'key-type': 'a client certificate key',
  pass: 'a client certificate passphrase',
  cacert: 'a custom CA certificate',
  capath: 'a custom CA certificate',
  'upload-file': 'an uploaded file',
  config: 'a config file',
  netrc: 'credentials from .netrc',
  'netrc-file': 'credentials from .netrc',
  'unix-socket': 'a Unix socket',
  'abstract-unix-socket': 'a Unix socket',
  'aws-sigv4': 'AWS request signing',
  resolve: 'a custom DNS resolution',
  'connect-to': 'a custom connection target',
  'dns-servers': 'custom DNS servers',
  interface: 'a network interface',
  range: 'a byte range',
  'continue-at': 'a resumed transfer',
  'time-cond': 'a time condition',
  'request-target': 'a custom request target',
  variable: 'curl variables',
  'url-query': 'curl --url-query',
  quote: 'FTP commands',
  'telnet-option': 'telnet options',
  'ftp-port': 'FTP options',
  ntlm: 'NTLM authentication',
  negotiate: 'Negotiate (Kerberos) authentication',
  anyauth: 'automatic authentication',
};

// --- assembly --------------------------------------------------------------------------

/** "a=1; b=2" → cookie rows. */
function cookiePairs(text: string): KV[] {
  const out: KV[] = [];
  for (const part of text.split(';')) {
    const p = part.trim();
    if (p === '') continue;
    const eq = p.indexOf('=');
    const key = (eq < 0 ? p : p.slice(0, eq)).trim();
    if (key !== '') out.push({ key, value: eq < 0 ? '' : p.slice(eq + 1).trim(), enabled: true });
  }
  return out;
}

/**
 * Splits a URL-encoded body into form fields, or returns null when the body is not plainly
 * key=value pairs (JSON, XML, free text), so it stays a raw body sent byte for byte.
 */
function formFields(body: string): FormField[] | null {
  const out: FormField[] = [];
  for (const pair of body.split('&')) {
    if (pair === '') continue;
    const eq = pair.indexOf('=');
    if (eq <= 0) return null;
    const rawKey = pair.slice(0, eq);
    const rawValue = pair.slice(eq + 1);
    if (/[\s{}"]/.test(rawKey) || /\s/.test(rawValue)) return null;
    try {
      out.push({
        key: decodeURIComponent(rawKey.replace(/\+/g, ' ')),
        type: 'text',
        value: decodeURIComponent(rawValue.replace(/\+/g, ' ')),
        enabled: true,
      });
    } catch {
      return null; // malformed percent-encoding
    }
  }
  return out.length > 0 ? out : null;
}

function looksLikeJson(text: string): boolean {
  const t = text.trim();
  if (!t.startsWith('{') && !t.startsWith('[')) return false;
  try {
    JSON.parse(t);
    return true;
  } catch {
    return false;
  }
}

function utf8Base64(text: string): string {
  let bin = '';
  for (const b of new TextEncoder().encode(text)) bin += String.fromCharCode(b);
  return btoa(bin);
}

function headerIndex(headers: KV[], name: string): number {
  const lower = name.toLowerCase();
  return headers.findIndex((h) => h.key.toLowerCase() === lower);
}

function setDefaultHeader(headers: KV[], key: string, value: string) {
  if (headerIndex(headers, key) < 0) headers.push({ key, value, enabled: true });
}

const SENSITIVE_HEADER =
  /^(?:authorization|proxy-authorization)$|token|secret|api[-_]?key|password|session/i;

/** A short request name from the method and the URL's path. */
function suggestName(method: string, url: string): string {
  try {
    const u = new URL(url);
    let path = u.pathname;
    try {
      path = decodeURIComponent(path);
    } catch {
      // keep it encoded
    }
    const label = path === '/' || path === '' ? u.host : path;
    return `${method} ${label}`.slice(0, 120);
  } catch {
    return `${method} request`;
  }
}

/** Parses a cURL command. Throws CurlParseError when it cannot be imported. */
export function parseCurl(text: string): CurlImport {
  const { words, rest } = tokenizeCommand(text.trim());
  const warnings: string[] = [];
  const first = words[0];
  if (first === undefined || !looksLikeCurl(first)) {
    throw new CurlParseError('This is not a cURL command: it must start with "curl".');
  }
  if (rest) warnings.push(`Ignored the shell text after the command: ${rest.slice(0, 60)}`);

  const urls: string[] = [];
  const headers: KV[] = [];
  const cookies: KV[] = [];
  const data: string[] = [];
  const form: FormField[] = [];
  // Headers the command removes with "Name:" (e.g. -H 'Content-Type:' sends none at all).
  const removed = new Set<string>();
  let method: string | undefined;
  let user: string | undefined;
  let authScheme = '';
  // Set inside handle(); an object, so the checks below are not narrowed to the initial false.
  const flags = { json: false, get: false, head: false };
  let insecure = false;
  let timeoutMs: number | undefined;
  let followRedirects: boolean | undefined;
  let maxRedirects: number | undefined;

  const fromFile = (option: string, value: string) => {
    warnings.push(
      `${option} ${value} reads from a file, which is not possible here; that part was left out.`,
    );
  };

  const formPart = (value: string, literal: boolean) => {
    const eq = value.indexOf('=');
    if (eq <= 0) {
      warnings.push(`Ignored the form field "${value}": it has no name=value.`);
      return;
    }
    const key = value.slice(0, eq);
    let v = value.slice(eq + 1);
    if (!literal) {
      if (v.startsWith('@') || v.startsWith('<')) {
        warnings.push(
          `The file in form field "${key}" (${v}) cannot be read here; add it in the Body tab.`,
        );
        return;
      }
      const quoted = /^"((?:[^"\\]|\\.)*)"/.exec(v);
      if (quoted) v = (quoted[1] ?? '').replace(/\\(.)/g, '$1');
      else v = v.replace(/;(?:type|filename|headers|encoder)=.*$/, '');
    }
    form.push({ key, type: 'text', value: v, enabled: true });
  };

  const handle = (name: string, value: string | undefined) => {
    const v = value ?? '';
    switch (name) {
      case 'url':
        urls.push(v);
        return;
      case 'request':
        method = v.toUpperCase();
        return;
      case 'header': {
        if (v.startsWith('@')) {
          fromFile('--header', v);
          return;
        }
        const colon = v.indexOf(':');
        if (colon < 0) {
          // "Name;" sends a header with an empty value.
          if (v.endsWith(';') && v.length > 1) {
            headers.push({ key: v.slice(0, -1).trim(), value: '', enabled: true });
          } else {
            warnings.push(`Ignored the header "${v}": it has no "Name: value".`);
          }
          return;
        }
        const key = v.slice(0, colon).trim();
        const hv = v.slice(colon + 1).trim();
        if (key === '') return;
        // "Name:" with nothing after it removes a header curl would add: nothing to store.
        if (hv === '') removed.add(key.toLowerCase());
        else headers.push({ key, value: hv, enabled: true });
        return;
      }
      case 'data':
      case 'data-ascii':
      case 'data-binary':
      case 'json':
        if (name === 'json') flags.json = true;
        if (v.startsWith('@')) fromFile(`--${name}`, v);
        else data.push(name === 'data' || name === 'data-ascii' ? v.replace(/\r?\n/g, '') : v);
        return;
      case 'data-raw':
        data.push(v);
        return;
      case 'data-urlencode': {
        const at = v.indexOf('@');
        const eq = v.indexOf('=');
        if (at >= 0 && (eq < 0 || at < eq)) {
          fromFile('--data-urlencode', v);
          return;
        }
        if (eq < 0) data.push(encodeURIComponent(v));
        else if (eq === 0) data.push(encodeURIComponent(v.slice(1)));
        else data.push(`${v.slice(0, eq)}=${encodeURIComponent(v.slice(eq + 1))}`);
        return;
      }
      case 'form':
        formPart(v, false);
        return;
      case 'form-string':
        formPart(v, true);
        return;
      case 'user':
        user = v;
        return;
      case 'oauth2-bearer':
        headers.push({ key: 'Authorization', value: `Bearer ${v}`, enabled: true });
        return;
      case 'cookie':
        if (v.includes('=')) cookies.push(...cookiePairs(v));
        else fromFile('--cookie', v);
        return;
      case 'user-agent':
        headers.push({ key: 'User-Agent', value: v, enabled: true });
        return;
      case 'referer':
        headers.push({ key: 'Referer', value: v.replace(/;auto$/, ''), enabled: true });
        return;
      case 'max-time': {
        const secs = Number(v);
        if (!Number.isFinite(secs) || secs <= 0) {
          warnings.push(`Ignored --max-time ${v}: it is not a number of seconds.`);
          return;
        }
        const ms = Math.round(secs * 1000);
        timeoutMs = Math.min(MAX_TIMEOUT_MS, Math.max(MIN_TIMEOUT_MS, ms));
        if (timeoutMs !== ms) {
          warnings.push(
            `The timeout was set to ${String(timeoutMs)} ms, the nearest allowed value.`,
          );
        }
        return;
      }
      case 'max-redirs': {
        const n = Number(v);
        maxRedirects = !Number.isInteger(n) || n < 0 ? MAX_REDIRECTS : Math.min(n, MAX_REDIRECTS);
        return;
      }
      case 'insecure':
        insecure = true;
        return;
      case 'location':
        followRedirects = true;
        return;
      case 'get':
        flags.get = true;
        return;
      case 'head':
        flags.head = true;
        return;
      case 'digest':
        authScheme = 'digest';
        return;
    }
    const what = UNSUPPORTED[name];
    if (what !== undefined) {
      warnings.push(`--${name} uses ${what}, which is not supported; it was ignored.`);
    } else if (!NO_EFFECT.has(name)) {
      warnings.push(`Ignored the unknown option --${name}.`);
    }
  };

  for (let i = 1; i < words.length; i++) {
    const w = words[i] ?? '';
    if (w.startsWith('--') && w.length > 2) {
      const name = w.slice(2);
      if (WITH_VALUE.has(name)) {
        handle(name, words[i + 1]);
        i++;
      } else handle(name, undefined);
      continue;
    }
    if (w.startsWith('-') && w.length > 1) {
      // Short options can be grouped (-sSL) and take a value attached or as the next word (-XPOST).
      for (let j = 1; j < w.length; j++) {
        const flag = w.charAt(j);
        const name = SHORT_TO_LONG[flag];
        if (name === undefined) {
          warnings.push(`Ignored the unknown option -${flag}.`);
          continue;
        }
        if (WITH_VALUE.has(name)) {
          const attached = w.slice(j + 1);
          if (attached !== '') handle(name, attached);
          else {
            handle(name, words[i + 1]);
            i++;
          }
          break;
        }
        handle(name, undefined);
      }
      continue;
    }
    urls.push(w);
  }

  let url = urls[0]?.trim();
  if (url === undefined || url === '') throw new CurlParseError('The command has no URL.');
  if (urls.length > 1) warnings.push('The command has several URLs; only the first was imported.');
  // Like curl, a URL without a scheme is http://, unless it starts with a {{variable}}
  // (such as {{baseUrl}}), which supplies the scheme when the request is sent.
  if (!/^[a-z][a-z0-9+.-]*:\/\//i.test(url) && !url.startsWith('{{')) url = `http://${url}`;

  // Cookie headers become cookie rows; a length header is computed when the request is sent.
  const kept: KV[] = [];
  for (const h of headers) {
    const lower = h.key.toLowerCase();
    if (lower === 'cookie') cookies.push(...cookiePairs(h.value));
    else if (lower !== 'content-length') kept.push(h);
  }

  if (user !== undefined) {
    if (authScheme === 'digest') {
      warnings.push(
        'The command uses Digest authentication. Its credentials were not imported: create a Digest auth profile and select it in the Auth tab.',
      );
    } else if (headerIndex(kept, 'Authorization') < 0) {
      const credentials = user.includes(':') ? user : `${user}:`;
      kept.push({
        key: 'Authorization',
        value: `Basic ${utf8Base64(credentials)}`,
        enabled: true,
      });
    }
  }

  let body = data.join('&');
  const hasData = data.length > 0;
  if (flags.get && hasData) {
    url += (url.includes('?') ? '&' : '?') + body;
    body = '';
  }
  const sendsBody = (hasData && !flags.get) || form.length > 0;
  method ??= flags.head ? 'HEAD' : sendsBody ? 'POST' : 'GET';
  if (!(CURL_METHODS as readonly string[]).includes(method)) {
    throw new CurlParseError(
      `The method ${method} is not supported. Use one of ${CURL_METHODS.join(', ')}.`,
    );
  }

  if (flags.json) {
    setDefaultHeader(kept, 'Content-Type', 'application/json');
    setDefaultHeader(kept, 'Accept', 'application/json');
  }

  let bodyType: BodyType = 'none';
  let bodyText: string | null = null;
  let fields: FormField[] = [];
  if (form.length > 0) {
    if (hasData)
      warnings.push('The command mixes -d and -F; only the -F form fields were imported.');
    bodyType = 'multipart';
    fields = form;
    // The boundary is generated when the request is sent; a copied one would not match.
    const ct = headerIndex(kept, 'Content-Type');
    if (ct >= 0 && (kept[ct]?.value.toLowerCase().startsWith('multipart/') ?? false)) {
      kept.splice(ct, 1);
    }
  } else if (hasData && !flags.get) {
    const ctIndex = headerIndex(kept, 'Content-Type');
    const ct = ctIndex >= 0 ? (kept[ctIndex]?.value.toLowerCase() ?? '') : '';
    if (ct === '' && removed.has('content-type')) {
      // The command sends this body with no Content-Type: keep it exactly so.
      bodyType = 'raw';
      bodyText = body;
    } else if (ct.includes('json')) {
      bodyType = 'json';
      bodyText = body;
    } else if (ct === '' || ct.startsWith('application/x-www-form-urlencoded')) {
      const parsed = formFields(body);
      if (parsed) {
        bodyType = 'form_urlencoded';
        fields = parsed;
      } else {
        bodyType = 'raw';
        bodyText = body;
        if (ct === '') {
          // What curl sends for -d without a Content-Type.
          kept.push({
            key: 'Content-Type',
            value: 'application/x-www-form-urlencoded',
            enabled: true,
          });
          if (looksLikeJson(body)) {
            warnings.push(
              'The body is JSON but the command sends no Content-Type, so curl sends it as form data. If the API expects JSON, set Content-Type to application/json.',
            );
          }
        }
      }
    } else {
      bodyType = 'raw';
      bodyText = body;
    }
  }

  const sensitive = kept.filter((h) => SENSITIVE_HEADER.test(h.key)).map((h) => h.key);
  if (cookies.length > 0) sensitive.push('cookies');
  if (/^[a-z][a-z0-9+.-]*:\/\/[^/@]*@/i.test(url)) sensitive.push('the URL');
  if (sensitive.length > 0) {
    warnings.push(
      `Credentials are stored as plain text in this request (${[...new Set(sensitive)].join(', ')}). To keep them encrypted, use an auth profile or a secret environment variable such as {{apiKey}}.`,
    );
  }

  return {
    name: suggestName(method, url),
    method,
    url,
    headers: kept,
    cookies,
    bodyType,
    body: bodyText,
    form: fields,
    insecureSkipTlsVerify: insecure,
    timeoutMs,
    followRedirects,
    maxRedirects,
    warnings,
  };
}

/**
 * Applies an import to a request: everything a cURL command describes is replaced (the protocol
 * becomes REST), while the name, checks, auth choice and hooks of the request are kept.
 */
export function applyCurl(spec: RequestSpec, imp: CurlImport): RequestSpec {
  return {
    ...spec,
    protocol: 'rest',
    method: imp.method,
    url: imp.url,
    queryParams: [],
    headers: imp.headers,
    cookies: imp.cookies,
    bodyType: imp.bodyType,
    body: imp.body,
    form: imp.form,
    graphql: null,
    ws: null,
    insecureSkipTlsVerify: imp.insecureSkipTlsVerify,
    settings: {
      ...spec.settings,
      ...(imp.timeoutMs !== undefined && { timeoutMs: imp.timeoutMs }),
      ...(imp.followRedirects !== undefined && { followRedirects: imp.followRedirects }),
      ...(imp.maxRedirects !== undefined && { maxRedirects: imp.maxRedirects }),
    },
  };
}

/** A one-line summary of an import, e.g. "4 headers · 1 cookie · JSON body". */
export function describeImport(imp: CurlImport): string {
  const plural = (n: number, word: string) => `${String(n)} ${word}${n === 1 ? '' : 's'}`;
  const body: Record<BodyType, string> = {
    none: 'no body',
    json: 'JSON body',
    raw: 'raw body',
    form_urlencoded: `form body (${plural(imp.form.length, 'field')})`,
    multipart: `multipart body (${plural(imp.form.length, 'field')})`,
    binary: 'binary body',
  };
  return [
    plural(imp.headers.length, 'header'),
    plural(imp.cookies.length, 'cookie'),
    body[imp.bodyType],
  ].join(' · ');
}

// --- export ----------------------------------------------------------------------------

/** A command made from a request, and what it could not carry. */
export interface CurlExport {
  command: string;
  notes: string[];
}

/** Quotes text for bash: '…', with each ' written as '\''. */
function shellQuote(text: string): string {
  return `'${text.replace(/'/g, "'\\''")}'`;
}

/** Percent-encodes query text as the engine does, but leaves {{variables}} readable. */
function encodeQuery(text: string): string {
  return text
    .split(/(\{\{[^}]*\}\})/)
    .map((part) => (/^\{\{[^}]*\}\}$/.test(part) ? part : encodeURIComponent(part)))
    .join('');
}

/**
 * Builds a bash cURL command that sends what the request sends. {{variables}} are kept as
 * written, so the command can be pasted back into this app. Authentication from an auth profile
 * is not included (its secrets never leave the server); the caller says so.
 */
export function toCurl(spec: RequestSpec): CurlExport {
  if (spec.protocol === 'websocket') {
    throw new CurlParseError('A WebSocket request cannot be written as a cURL command.');
  }
  const notes: string[] = [];
  const args: string[] = [];
  const headers = spec.headers.filter((h) => h.enabled && h.key.trim() !== '');
  const hasHeader = (name: string) => headerIndex(headers, name) >= 0;
  const extraHeaders: KV[] = [];

  let url = spec.url;
  const params = spec.queryParams.filter((p) => p.enabled && p.key !== '');
  if (params.length > 0) {
    const hash = url.indexOf('#');
    const base = hash >= 0 ? url.slice(0, hash) : url;
    const qs = params.map((p) => `${encodeQuery(p.key)}=${encodeQuery(p.value)}`).join('&');
    const sep = base.includes('?') ? (base.endsWith('?') || base.endsWith('&') ? '' : '&') : '?';
    url = base + sep + qs + (hash >= 0 ? url.slice(hash) : '');
  }

  const data: string[] = [];
  let method = spec.method;
  if (spec.protocol === 'graphql') {
    const g = spec.graphql ?? { query: '', variables: '', operationName: '' };
    const operation = g.operationName ? `,"operationName":${JSON.stringify(g.operationName)}` : '';
    const body = `{"query":${JSON.stringify(g.query)},"variables":${g.variables.trim() || '{}'}${operation}}`;
    method = 'POST';
    if (!hasHeader('Content-Type'))
      extraHeaders.push({ key: 'Content-Type', value: 'application/json', enabled: true });
    if (!hasHeader('Accept'))
      extraHeaders.push({ key: 'Accept', value: 'application/json', enabled: true });
    data.push(`--data-raw ${shellQuote(body)}`);
    if (spec.settings.graphqlMethod === 'GET')
      notes.push('The GraphQL request is written as a POST.');
  } else {
    const body = spec.body ?? '';
    const fields = spec.form.filter((f) => f.enabled && f.key !== '');
    switch (spec.bodyType) {
      case 'json':
        if (body !== '') {
          if (!hasHeader('Content-Type'))
            extraHeaders.push({ key: 'Content-Type', value: 'application/json', enabled: true });
          data.push(`--data-raw ${shellQuote(body)}`);
        }
        break;
      case 'raw':
        if (body !== '') {
          // The app sends a raw body without a Content-Type unless one is set; curl would add one.
          if (!hasHeader('Content-Type')) data.push(`-H ${shellQuote('Content-Type:')}`);
          data.push(`--data-raw ${shellQuote(body)}`);
        }
        break;
      case 'form_urlencoded':
        for (const f of fields) {
          if (f.type === 'text') {
            data.push(`--data-urlencode ${shellQuote(`${f.key}=${f.value ?? ''}`)}`);
          }
        }
        break;
      case 'multipart':
        for (const f of fields) {
          if (f.type === 'file') {
            const name = f.fileName ?? 'file';
            data.push(`-F ${shellQuote(`${f.key}=@${name}`)}`);
            notes.push(
              `The file in form field "${f.key}" is written as @${name}; it must exist where the command runs.`,
            );
          } else {
            data.push(`--form-string ${shellQuote(`${f.key}=${f.value ?? ''}`)}`);
          }
        }
        break;
      case 'binary':
        if (body !== '') {
          if (!hasHeader('Content-Type'))
            extraHeaders.push({
              key: 'Content-Type',
              value: 'application/octet-stream',
              enabled: true,
            });
          data.push(`--data-binary @body.bin`);
          notes.push(
            'The binary body is written as @body.bin; save the file there before running the command.',
          );
        }
        break;
      case 'none':
        break;
    }
  }

  const sendsBody = data.some((d) => !d.startsWith('-H '));
  if (method === 'HEAD') args.push('--head');
  else if (!(method === 'GET' && !sendsBody) && !(method === 'POST' && sendsBody))
    args.push(`-X ${method}`);
  for (const h of [...headers, ...extraHeaders]) {
    args.push(`-H ${shellQuote(h.value === '' ? `${h.key};` : `${h.key}: ${h.value}`)}`);
  }
  const cookies = spec.cookies.filter((c) => c.enabled && c.key.trim() !== '');
  if (cookies.length > 0)
    args.push(`-b ${shellQuote(cookies.map((c) => `${c.key}=${c.value}`).join('; '))}`);
  args.push(...data);
  if (spec.insecureSkipTlsVerify) args.push('-k');
  if (spec.settings.followRedirects)
    args.push('-L', `--max-redirs ${String(spec.settings.maxRedirects)}`);
  if (spec.settings.timeoutMs !== 30_000) args.push(`-m ${String(spec.settings.timeoutMs / 1000)}`);

  const command = [`curl ${shellQuote(url)}`, ...args].join(' \\\n  ');
  if (/\{\{[^}]*\}\}/.test(command)) {
    notes.push(
      '{{variables}} are kept as written: they work when the command is pasted back into this app; replace them to run it elsewhere.',
    );
  }
  if ((spec.hooksScript ?? '').trim() !== '' || spec.checks.length > 0) {
    notes.push('Scripts and checks are not part of a cURL command.');
  }
  return { command, notes };
}
