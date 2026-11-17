// Applies a request's auth profile. Secrets come only from __ENV via the
// secret(name) lookup; they are never in config.json.
//
//   static:  none, bearer, basic, api_key, digest
//   dynamic: oauth2_client_credentials, oauth2_password, login_flow, cookie_session
//
// Dynamic types acquire a credential over HTTP. One `auth` runtime lives per
// VU (module scope is per VU in k6). Scope "once" acquires in setup() and
// every VU adopts that token, refreshing it itself when it expires; scope
// "per-vu" (and cookie sessions) log in on the VU's first iteration. After a
// 401 the caller invalidates and the next begin() acquires again.

import encoding from 'k6/encoding';
import http from 'k6/http';
import { setDefaultHeader, setHeader, appendQuery, buildHeaders, stripUserInfo } from './request.js';
import { applyCredential, encodeForm, expiryOf, extractCredential, isFresh, oauthRequest, parseOAuthResponse } from './tokens.js';

const DYNAMIC = new Set(['oauth2_client_credentials', 'oauth2_password', 'login_flow', 'cookie_session']);
const CALL_TIMEOUT = '30s';
const FAILURE_COOLDOWN_MS = 1000;

export function isDynamic(auth) {
  return !!auth && DYNAMIC.has(auth.type);
}

function required(secret, key, type) {
  const v = secret(key);
  if (v === undefined || v === '') throw new Error(`auth (${type}): secret "${key}" is missing`);
  return v;
}

/**
 * Static auth: mutates req = { url, headers, cookies, digest } for
 * auth = { type, config } using secret(name). resolve() expands templates in
 * non-secret config values.
 */
export function applyStatic(auth, secret, resolve, req) {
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
    case 'digest': {
      // k6 performs the challenge/response itself when given credentials and auth: 'digest'.
      req.digest = { user: resolve(cfg.username || ''), pass: required(secret, 'password', 'digest') };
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

/**
 * Creates the auth runtime of one VU.
 *   deps.secret(name)  auth-profile secret lookup
 *   deps.resolve(str)  template resolver (variables, {{$auth.name}})
 *   deps.mask          run-time masker; every acquired credential is registered
 *   deps.onStep(step)  called for every acquisition HTTP call (debug output)
 */
export function createAuth(auth, deps) {
  const { secret, resolve, mask, onStep } = deps;
  const type = auth ? auth.type : 'none';
  const cfg = (auth && auth.config) || {};
  const dynamic = isDynamic(auth);

  let token = null; // { value, acquiredAt, expiresAt, refreshToken }
  let loggedIn = false; // cookie sessions: cookies live in the VU's jar
  let last = null; // the last acquisition response (k6 Response)
  let failure = null; // { at, message } of the last failed acquisition

  const loginRequest = type === 'cookie_session' ? cfg.login : cfg.request;
  const hasLogin = type !== 'cookie_session' || !!(cfg.login && cfg.login.url);

  function scope() {
    if (type === 'login_flow') return cfg.scope === 'per-vu' ? 'per-vu' : 'once';
    if (type === 'cookie_session') return 'per-vu';
    return 'once';
  }

  // tolerate: extra statuses k6 should not count as failed requests (a refresh
  // attempt may legitimately be refused; the caller falls back to a full grant).
  function call(method, url, body, headers, label, tolerate) {
    if (url.indexOf('{{') >= 0) throw new Error(`auth (${type}): the ${label} URL has an unresolved variable`);
    const params = {
      headers,
      tags: { name: label },
      timeout: CALL_TIMEOUT,
      responseType: 'text',
    };
    if (tolerate) params.responseCallback = http.expectedStatuses({ min: 200, max: 399 }, ...tolerate);
    const res = http.request(method, url, body, params);
    last = res;
    return res;
  }

  // Every cookie a login sets is a credential, whether or not we extract it.
  function maskCookies(res) {
    for (const list of Object.values(res.cookies || {})) {
      for (const c of list || []) mask.add(c.value);
    }
  }

  function step(label, res, extra) {
    if (!onStep) return;
    const sent = res.request || {};
    onStep({
      step: label,
      method: sent.method || '',
      url: stripUserInfo(sent.url || ''),
      status: res.status,
      durationMs: res.timings ? res.timings.duration : 0,
      error: res.error || '',
      ...extra,
    });
  }

  function remember(value) {
    mask.add(value.value);
    mask.add(value.refreshToken);
    token = value;
  }

  // --- OAuth2 -------------------------------------------------------------------

  function acquireOAuth() {
    const tokenUrl = resolve(cfg.tokenUrl);
    const clientId = resolve(cfg.clientId);
    const secrets = { password: secret('password'), clientSecret: secret('clientSecret') };
    if (type === 'oauth2_password') required(secret, 'password', type);
    if (cfg.clientAuth === 'basic') mask.add(encoding.b64encode(`${clientId}:${secrets.clientSecret || ''}`));

    const grants = [];
    if (token && token.refreshToken) grants.push({ type: 'refresh_token', refreshToken: token.refreshToken });
    grants.push(
      type === 'oauth2_password' ? { type: 'password', username: resolve(cfg.username || '') } : { type: 'client_credentials' },
    );

    let failure = 'no grant attempted';
    for (const grant of grants) {
      const extraParams = (cfg.extraParams || [])
        .filter((p) => p.enabled && p.key !== '')
        .map((p) => [resolve(p.key), resolve(p.value || '')]);
      const { fields, basic } = oauthRequest({ ...cfg, clientId, extraParams }, grant, secrets);
      const headers = { 'Content-Type': 'application/x-www-form-urlencoded', Accept: 'application/json' };
      if (basic) headers.Authorization = `Basic ${encoding.b64encode(`${basic.id}:${basic.secret}`)}`;
      const tolerate = grant.type === 'refresh_token' ? [400, 401] : undefined;
      const res = call('POST', tokenUrl, encodeForm(fields), headers, 'auth: token', tolerate);
      const parsed = parseOAuthResponse(res.status, res.body);
      if (!parsed.ok) {
        failure = parsed.error;
        step('oauth2 ' + grant.type, res, { ok: false, message: failure });
        continue;
      }
      const now = Date.now();
      remember({
        value: parsed.accessToken,
        acquiredAt: now,
        expiresAt: expiryOf(now, { expiresInSec: parsed.expiresInSec, ttlSeconds: 0 }),
        refreshToken: parsed.refreshToken,
      });
      step('oauth2 ' + grant.type, res, { ok: true, expiresInSec: parsed.expiresInSec });
      return;
    }
    throw new Error(`auth (${type}): ${failure}`);
  }

  // --- login flow / cookie session ---------------------------------------------------

  function acquireLogin() {
    const lr = loginRequest;
    const headers = buildHeaders(lr.headers, resolve);
    let body = null;
    switch (lr.bodyType) {
      case 'json':
        setDefaultHeader(headers, 'Content-Type', 'application/json');
        body = resolve(lr.body || '');
        break;
      case 'form_urlencoded':
        setDefaultHeader(headers, 'Content-Type', 'application/x-www-form-urlencoded');
        body = resolve(lr.body || '');
        break;
      case 'raw':
        body = resolve(lr.body || '');
        break;
      default:
        break;
    }
    const res = call(lr.method || 'POST', resolve(lr.url), body, headers, 'auth: login');
    if (res.status < 200 || res.status >= 300) {
      step('login', res, { ok: false, message: `login answered HTTP ${res.status}` });
      throw new Error(`auth (${type}): login answered HTTP ${res.status}`);
    }
    if (type === 'cookie_session') {
      maskCookies(res);
      loggedIn = true;
      step('login', res, { ok: true });
      return;
    }
    const cookies = {};
    for (const [name, list] of Object.entries(res.cookies || {})) cookies[name] = list && list[0] ? list[0].value : '';
    maskCookies(res);
    const got = extractCredential(cfg.extract, { body: res.body, headers: res.headers, cookies });
    if (!got.ok) {
      step('login', res, { ok: false, message: got.error });
      throw new Error(`auth (login_flow): ${got.error}`);
    }
    const now = Date.now();
    remember({
      value: got.value,
      acquiredAt: now,
      expiresAt: expiryOf(now, { expiresInSec: 0, ttlSeconds: cfg.ttlSeconds || 0 }),
      refreshToken: '',
    });
    step('login', res, { ok: true, ttlSeconds: cfg.ttlSeconds || 0 });
  }

  function acquire() {
    // After a failure, repeat the same error for a moment instead of hitting the
    // auth server again on every iteration of every VU.
    if (failure && Date.now() - failure.at < FAILURE_COOLDOWN_MS) throw new Error(failure.message);
    try {
      if (type === 'login_flow' || type === 'cookie_session') acquireLogin();
      else acquireOAuth();
      failure = null;
    } catch (e) {
      failure = { at: Date.now(), message: String(e && e.message ? e.message : e) };
      throw e;
    }
  }

  function ready() {
    if (type === 'cookie_session') return loggedIn || !hasLogin;
    return isFresh(token, Date.now());
  }

  return {
    dynamic,
    scope,
    /** Credential state to hand from setup() to the VUs, or undefined. */
    exportState() {
      return token ? { ...token } : undefined;
    },
    /** Acquires in setup() (scope "once"). Returns the state to pass to the VUs. */
    acquireInSetup() {
      if (!dynamic || scope() !== 'once' || !hasLogin) return undefined;
      acquire();
      return this.exportState();
    },
    /** Makes sure a usable credential exists; may perform HTTP calls. */
    begin(setupState) {
      if (!dynamic) return;
      if (!token && setupState && scope() === 'once') remember({ ...setupState });
      if (!ready()) acquire();
    },
    /** True if a 401 is worth a re-login and one retry. */
    canRefresh() {
      return dynamic && hasLogin;
    },
    /** Forces the next begin() to acquire again (a refresh token is tried first). */
    invalidate() {
      if (token) token = { ...token, value: '', expiresAt: 1, acquiredAt: 0 };
      loggedIn = false;
    },
    /** Adds the credential to req = { url, headers, cookies, digest }. */
    apply(req) {
      if (!dynamic) {
        applyStatic(auth, secret, resolve, req);
        return;
      }
      if (type === 'cookie_session' || !token) return;
      if (type === 'login_flow') {
        const a = applyCredential(cfg.apply, token.value);
        if (a.header) setHeader(req.headers, a.header[0], a.header[1]);
        if (a.cookie) req.cookies[a.cookie[0]] = a.cookie[1];
        return;
      }
      setHeader(req.headers, 'Authorization', `Bearer ${token.value}`);
    },
    /** The last acquisition response (for "Test auth"), or null. */
    lastExchange() {
      return last;
    },
  };
}
