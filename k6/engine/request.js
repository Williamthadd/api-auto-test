// Request building helpers (URL, headers, cookies, form bodies). Portable.

/** Appends enabled query params (resolved) to url, before any #fragment. */
export function buildUrl(url, params, resolve) {
  const enabled = (params || []).filter((p) => p.enabled && p.key !== '');
  if (enabled.length === 0) return url;
  const hash = url.indexOf('#');
  const base = hash >= 0 ? url.slice(0, hash) : url;
  const frag = hash >= 0 ? url.slice(hash) : '';
  const qs = enabled.map((p) => `${encodeURIComponent(resolve(p.key))}=${encodeURIComponent(resolve(p.value))}`).join('&');
  const sep = base.includes('?') ? (base.endsWith('?') || base.endsWith('&') ? '' : '&') : '?';
  return base + sep + qs + frag;
}

/** Resolves enabled headers; repeated names are joined with ", ". */
export function buildHeaders(headers, resolve) {
  const out = {};
  for (const h of headers || []) {
    if (!h.enabled || h.key === '') continue;
    const name = resolve(h.key);
    const value = resolve(h.value);
    const existing = findHeader(out, name);
    if (existing) out[existing] = `${out[existing]}, ${value}`;
    else out[name] = value;
  }
  return out;
}

/** Resolves enabled cookies into { name: value }. */
export function buildCookies(cookies, resolve) {
  const out = {};
  for (const c of cookies || []) {
    if (c.enabled && c.key !== '') out[resolve(c.key)] = resolve(c.value);
  }
  return out;
}

/** application/x-www-form-urlencoded body from enabled text fields. */
export function formUrlEncoded(fields, resolve) {
  return (fields || [])
    .filter((f) => f.enabled && f.key !== '' && (f.type || 'text') === 'text')
    .map((f) => `${encodeURIComponent(resolve(f.key))}=${encodeURIComponent(resolve(f.value || ''))}`)
    .join('&');
}

/** Returns the existing header name matching name case-insensitively, or undefined. */
export function findHeader(headers, name) {
  const lower = name.toLowerCase();
  return Object.keys(headers).find((k) => k.toLowerCase() === lower);
}

/** Sets a header unless one with the same name (any case) exists. */
export function setDefaultHeader(headers, name, value) {
  if (!findHeader(headers, name)) headers[name] = value;
}

/** Sets a header, replacing any existing one with the same name (any case). */
export function setHeader(headers, name, value) {
  const existing = findHeader(headers, name);
  if (existing) delete headers[existing];
  headers[name] = value;
}

/** Appends one query parameter. */
export function appendQuery(url, key, value) {
  return buildUrl(url, [{ key, value, enabled: true }], (s) => s);
}

/** Adds user:pass@ to an http(s) URL (k6 reads digest credentials from the URL). */
export function withUserInfo(url, user, pass) {
  const i = url.indexOf('://');
  if (i < 0) return url;
  return `${url.slice(0, i + 3)}${encodeURIComponent(user)}:${encodeURIComponent(pass)}@${url.slice(i + 3)}`;
}

/** Removes any user:pass@ from a URL, for display in debug output. */
export function stripUserInfo(url) {
  return typeof url === 'string' ? url.replace(/^([a-z][a-z0-9+.-]*:\/\/)[^/?#@]*@/i, '$1') : url;
}

/**
 * Sets query parameters from an object, replacing existing parameters of the
 * same name (all occurrences) and appending new ones. Values are stringified.
 */
export function setQuery(url, params) {
  const keys = Object.keys(params || {});
  if (keys.length === 0) return url;
  const hash = url.indexOf('#');
  const frag = hash >= 0 ? url.slice(hash) : '';
  const noHash = hash >= 0 ? url.slice(0, hash) : url;
  const q = noHash.indexOf('?');
  const base = q >= 0 ? noHash.slice(0, q) : noHash;
  const kept =
    q >= 0
      ? noHash
          .slice(q + 1)
          .split('&')
          .filter(Boolean)
      : [];
  const names = new Set(keys.map(encodeURIComponent));
  const remaining = kept.filter((pair) => !names.has(pair.split('=')[0]));
  for (const k of keys) remaining.push(`${encodeURIComponent(k)}=${encodeURIComponent(String(params[k]))}`);
  return `${base}?${remaining.join('&')}${frag}`;
}

/** Lower-cased hostname of an http(s)/ws(s) URL ("" when there is none). */
export function hostOf(url) {
  const m = /^[a-z][a-z0-9+.-]*:\/\/(?:[^/?#@]*@)?(\[[^\]]+\]|[^/?#:]*)/i.exec(url);
  return m ? m[1].toLowerCase().replace(/\.$/, '') : '';
}
