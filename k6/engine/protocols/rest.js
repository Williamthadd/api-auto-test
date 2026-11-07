// REST requests through k6/http.

import http from 'k6/http';
import encoding from 'k6/encoding';
import { applyAuth } from '../auth.js';
import { buildCookies, buildHeaders, buildUrl, formUrlEncoded, setDefaultHeader } from '../request.js';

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

/** Sends the configured request once and returns the k6 response. */
export function sendRest(config, resolver, authSecret) {
  const r = config.request;
  const { resolve } = resolver;
  const headers = buildHeaders(r.headers, resolve);
  const req = { url: buildUrl(resolve(r.url), r.queryParams, resolve), headers };
  const body = buildBody(r, resolve, headers);
  applyAuth(config.auth, authSecret, resolve, req);

  const settings = r.settings || {};
  const params = {
    headers: req.headers,
    cookies: buildCookies(r.cookies, resolve),
    timeout: `${settings.timeoutMs || 30000}ms`,
    redirects: settings.followRedirects === false ? 0 : (settings.maxRedirects ?? 10),
    tags: { name: r.name },
    responseType: config.needsBody ? 'text' : 'none',
  };
  return http.request(r.method, req.url, body, params);
}
