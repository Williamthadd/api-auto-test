// Token handling for OAuth2 and login flows. Pure functions (portable, Node-tested);
// the HTTP calls live in auth.js.

import { query } from './jsonpath.js';

/** Refresh slightly before expiry: 20% of the lifetime, at most 30 s. */
export function skewMs(lifetimeMs) {
  return Math.min(30000, Math.floor(lifetimeMs * 0.2));
}

/**
 * Expiry (ms since epoch) of a token acquired at `now`, or 0 when it does not
 * expire. An explicit ttlSeconds wins over the server's expires_in.
 */
export function expiryOf(now, { expiresInSec, ttlSeconds }) {
  const sec = ttlSeconds > 0 ? ttlSeconds : expiresInSec;
  return typeof sec === 'number' && sec > 0 ? now + sec * 1000 : 0;
}

/** True while the token can still be used (never-expiring tokens always can). */
export function isFresh(token, now) {
  if (!token || !token.value) return false;
  if (!token.expiresAt) return true;
  return now < token.expiresAt - skewMs(token.expiresAt - token.acquiredAt);
}

/**
 * Parses an OAuth2 token endpoint response body. Never throws; returns
 * { ok: false, error } with a message that contains no token or secret.
 */
export function parseOAuthResponse(status, body) {
  let json;
  try {
    json = JSON.parse(body);
  } catch {
    return { ok: false, error: `token endpoint answered HTTP ${status} with a non-JSON body` };
  }
  if (status !== 200 || json === null || typeof json !== 'object') {
    const code = json && typeof json.error === 'string' ? `: ${json.error}` : '';
    return { ok: false, error: `token endpoint answered HTTP ${status}${code}` };
  }
  if (typeof json.access_token !== 'string' || json.access_token === '') {
    return { ok: false, error: 'token response has no access_token' };
  }
  const expiresIn = Number(json.expires_in);
  return {
    ok: true,
    accessToken: json.access_token,
    refreshToken: typeof json.refresh_token === 'string' && json.refresh_token !== '' ? json.refresh_token : '',
    expiresInSec: Number.isFinite(expiresIn) && expiresIn > 0 ? expiresIn : 0,
  };
}

/**
 * Form fields of an OAuth2 token request. clientAuth 'basic' sends the client
 * credentials as an Authorization header instead of form fields.
 * Returns { fields: [[name, value]], basic: { id, secret } | null }.
 */
export function oauthRequest(cfg, grant, secrets) {
  const fields = [['grant_type', grant.type]];
  if (grant.type === 'password') {
    fields.push(['username', grant.username], ['password', secrets.password]);
  }
  if (grant.type === 'refresh_token') fields.push(['refresh_token', grant.refreshToken]);
  if (cfg.scope) fields.push(['scope', cfg.scope]);
  if (cfg.audience) fields.push(['audience', cfg.audience]);
  // Further fields the token endpoint needs ([[name, value]], already resolved); a refresh
  // carries only the refresh token.
  if (grant.type !== 'refresh_token') {
    for (const [name, value] of cfg.extraParams || []) fields.push([name, value]);
  }
  let basic = null;
  if (cfg.clientAuth === 'basic') {
    basic = { id: cfg.clientId, secret: secrets.clientSecret || '' };
  } else {
    fields.push(['client_id', cfg.clientId]);
    if (secrets.clientSecret) fields.push(['client_secret', secrets.clientSecret]);
  }
  return { fields, basic };
}

/** application/x-www-form-urlencoded from [[name, value]] pairs. */
export function encodeForm(fields) {
  return fields.map(([k, v]) => `${encodeURIComponent(k)}=${encodeURIComponent(v)}`).join('&');
}

/**
 * Extracts the credential from a login response.
 * extract = { from: 'json'|'header'|'cookie', path?, name? }
 * res = { body, headers: {name: value}, cookies: {name: value} }
 * Returns { ok: true, value } or { ok: false, error } (no secrets in the message).
 */
export function extractCredential(extract, res) {
  switch (extract.from) {
    case 'json': {
      let json;
      try {
        json = JSON.parse(res.body);
      } catch {
        return { ok: false, error: 'login response is not JSON' };
      }
      const r = query(json, extract.path);
      if (!r.found || (typeof r.value !== 'string' && typeof r.value !== 'number')) {
        return { ok: false, error: `login response has no value at ${extract.path}` };
      }
      return { ok: true, value: String(r.value) };
    }
    case 'header': {
      const key = Object.keys(res.headers || {}).find((k) => k.toLowerCase() === String(extract.name).toLowerCase());
      const v = key === undefined ? undefined : res.headers[key];
      return v ? { ok: true, value: String(v) } : { ok: false, error: `login response has no header ${extract.name}` };
    }
    case 'cookie': {
      const v = res.cookies ? res.cookies[extract.name] : undefined;
      return v ? { ok: true, value: String(v) } : { ok: false, error: `login response set no cookie ${extract.name}` };
    }
    default:
      return { ok: false, error: `unknown extract source ${extract.from}` };
  }
}

/**
 * How an extracted credential is attached to requests.
 * apply = { as: 'bearer'|'header'|'cookie', name?, prefix? }
 * Returns { header: [name, value] } or { cookie: [name, value] }.
 */
export function applyCredential(apply, value) {
  switch (apply.as) {
    case 'cookie':
      return { cookie: [apply.name, value] };
    case 'header': {
      const v = apply.prefix ? `${apply.prefix} ${value}` : value;
      return { header: [apply.name, v] };
    }
    default: {
      const prefix = apply.prefix === undefined || apply.prefix === '' ? 'Bearer' : apply.prefix;
      return { header: ['Authorization', `${prefix} ${value}`] };
    }
  }
}
