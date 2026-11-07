// Applies a request's auth profile. Secrets come only from __ENV via the
// secret(name) lookup; they are never in config.json.
// Phase 2: none, bearer, basic, api_key. OAuth2, digest, login flows and
// cookie sessions arrive in phase 4.

import encoding from 'k6/encoding';
import { appendQuery, setHeader } from './request.js';

function required(secret, key, type) {
  const v = secret(key);
  if (v === undefined || v === '') throw new Error(`auth (${type}): secret "${key}" is missing`);
  return v;
}

/**
 * Mutates req = { url, headers } for auth = { type, config } using
 * secret(name). resolve() expands templates in non-secret config values.
 */
export function applyAuth(auth, secret, resolve, req) {
  if (!auth || auth.type === 'none') return;
  const cfg = auth.config || {};
  switch (auth.type) {
    case 'bearer': {
      const token = required(secret, 'token', 'bearer');
      const prefix = cfg.prefix === undefined ? 'Bearer' : cfg.prefix;
      setHeader(req.headers, cfg.headerName || 'Authorization', prefix ? `${prefix} ${token}` : token);
      return;
    }
    case 'basic': {
      const password = required(secret, 'password', 'basic');
      const user = resolve(cfg.username || '');
      setHeader(req.headers, 'Authorization', `Basic ${encoding.b64encode(`${user}:${password}`)}`);
      return;
    }
    case 'api_key': {
      const value = required(secret, 'value', 'api_key');
      if (cfg.in === 'query') req.url = appendQuery(req.url, cfg.name, value);
      else setHeader(req.headers, cfg.name, value);
      return;
    }
    default:
      throw new Error(`auth type ${auth.type} is not supported by this engine version`);
  }
}
