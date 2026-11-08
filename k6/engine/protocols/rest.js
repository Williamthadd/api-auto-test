// REST requests through k6/http.

import http from 'k6/http';
import encoding from 'k6/encoding';
import { buildCookies, buildHeaders, buildUrl, formUrlEncoded, setDefaultHeader, withUserInfo } from '../request.js';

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
 * Sends the configured request once and returns the k6 response. `auth` is the
 * VU's auth runtime (auth.js); it adds credentials to the request first.
 * opts.tolerate401: this attempt will be retried after a 401, so k6 should not
 * count that first 401 as a failed request.
 */
export function sendRest(config, resolver, auth, opts = {}) {
  const r = config.request;
  const { resolve } = resolver;
  const headers = buildHeaders(r.headers, resolve);
  const req = {
    url: buildUrl(resolve(r.url), r.queryParams, resolve),
    headers,
    cookies: buildCookies(r.cookies, resolve),
    digest: null,
  };
  const body = buildBody(r, resolve, headers);
  auth.apply(req);

  const settings = r.settings || {};
  const params = {
    headers: req.headers,
    cookies: req.cookies,
    timeout: `${settings.timeoutMs || 30000}ms`,
    redirects: settings.followRedirects === false ? 0 : (settings.maxRedirects ?? 10),
    tags: { name: r.name },
    responseType: config.needsBody ? 'text' : 'none',
  };
  if (opts.tolerate401) {
    params.responseCallback = http.expectedStatuses({ min: 200, max: 399 }, 401);
  }
  let url = req.url;
  if (req.digest) {
    // k6 reads digest credentials from the URL; debug output strips them again.
    params.auth = 'digest';
    url = withUserInfo(url, req.digest.user, req.digest.pass);
  }
  return http.request(r.method, url, body, params);
}
