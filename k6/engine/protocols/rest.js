// REST and GraphQL requests through k6/http.

import http from 'k6/http';
import encoding from 'k6/encoding';
import { graphqlParts, graphqlQuery, isMutation } from './graphql.js';
import {
  buildCookies,
  buildHeaders,
  buildUrl,
  formUrlEncoded,
  hostOf,
  setDefaultHeader,
  setHeader,
  setQuery,
  withUserInfo,
} from '../request.js';

function buildBody(r, resolve, headers) {
  switch (r.bodyType) {
    case 'json':
      setDefaultHeader(headers, 'Content-Type', 'application/json');
      return resolve(r.body || '');
    case 'raw':
      return resolve(r.body || '');
    case 'form_urlencoded':
      setDefaultHeader(headers, 'Content-Type', 'application/x-www-form-urlencoded');
      return formUrlEncoded(r.form, resolve);
    case 'multipart': {
      // k6 builds the multipart body (and boundary) from an object.
      const body = {};
      for (const f of r.form || []) {
        if (!f.enabled || f.key === '') continue;
        const key = resolve(f.key);
        body[key] =
          f.type === 'file'
            ? http.file(encoding.b64decode(f.contentBase64 || '', 'std'), f.fileName, f.contentType || 'application/octet-stream')
            : resolve(f.value || '');
      }
      return body;
    }
    case 'binary':
      setDefaultHeader(headers, 'Content-Type', 'application/octet-stream');
      return encoding.b64decode(r.body || '', 'std');
    default:
      return null;
  }
}

/**
 * Resolves the configured request into everything k6 needs, without sending it.
 *
 *   opts.overrides   what beforeRequest returned (normalized): headers, query, body, url
 *   opts.skipAuth    dry runs do not acquire or apply credentials
 *   opts.needBody    read the response body (a hook or check needs it)
 *   opts.tolerate401 this attempt will be retried after a 401: do not count that 401 as failed
 *
 * When config.allowedHosts is set (a workspace allowlist is required) the final
 * URL's host must be one of them, so a hook cannot redirect the load elsewhere.
 */
export function prepareRest(config, resolver, auth, opts = {}) {
  const r = config.request;
  const { resolve } = resolver;
  const ov = opts.overrides || {};
  const headers = buildHeaders(r.headers, resolve);
  let url = ov.url !== undefined ? ov.url : buildUrl(resolve(r.url), r.queryParams, resolve);
  if (ov.query) url = setQuery(url, ov.query);
  for (const [k, v] of Object.entries(ov.headers || {})) setHeader(headers, k, v);

  let method = r.method;
  let body;
  if (r.protocol === 'graphql') {
    const parts = graphqlParts(r.graphql, resolve);
    setDefaultHeader(headers, 'Accept', 'application/json');
    const useGet = r.settings && r.settings.graphqlMethod === 'GET' && !isMutation(parts.query);
    if (useGet) {
      method = 'GET';
      url = setQuery(url, graphqlQuery(parts));
      body = null;
    } else {
      method = 'POST';
      setDefaultHeader(headers, 'Content-Type', 'application/json');
      body = JSON.stringify(parts);
    }
  } else if (ov.body) {
    body = ov.body.text;
    if (ov.body.json) setDefaultHeader(headers, 'Content-Type', 'application/json');
  } else {
    body = buildBody(r, resolve, headers);
  }

  const req = { url, headers, cookies: buildCookies(r.cookies, resolve), digest: null };
  if (!opts.skipAuth) auth.apply(req);

  if (Array.isArray(config.allowedHosts)) {
    const host = hostOf(req.url);
    if (!config.allowedHosts.includes(host)) {
      throw new Error(`the request URL's host "${host}" is not on this workspace's allowlist, so the request was not sent`);
    }
  }

  const settings = r.settings || {};
  const params = {
    headers: req.headers,
    cookies: req.cookies,
    timeout: `${settings.timeoutMs || 30000}ms`,
    redirects: settings.followRedirects === false ? 0 : (settings.maxRedirects ?? 10),
    tags: { name: r.name },
    // Debug sends read bytes, so images and other binary responses survive (see body.js).
    responseType: config.mode === 'debug' ? 'binary' : config.needsBody || opts.needBody ? 'text' : 'none',
  };
  if (opts.tolerate401) {
    params.responseCallback = http.expectedStatuses({ min: 200, max: 399 }, 401);
  }
  let target = req.url;
  if (req.digest) {
    // k6 reads digest credentials from the URL; debug output strips them again.
    params.auth = 'digest';
    target = withUserInfo(target, req.digest.user, req.digest.pass);
  }
  return { method, url: target, displayUrl: req.url, headers: req.headers, body, params };
}

/** Sends a prepared request and returns the k6 response. */
export function executeRest(p) {
  return http.request(p.method, p.url, p.body, p.params);
}

/** Prepares and sends the configured request once. */
export function sendRest(config, resolver, auth, opts = {}) {
  return executeRest(prepareRest(config, resolver, auth, opts));
}
