// Structured output for debug sends, parsed by the worker from the console
// output file. The worker masks secrets and truncates bodies again.

import encoding from 'k6/encoding';
import { bodyView } from './body.js';
import { scrubBody, scrubSetCookie } from './mask.js';
import { stripUserInfo } from './request.js';

export const DEBUG_PREFIX = '__AAT_DEBUG__ ';

let masker = null;
let iteration = 0;

/** Registers the run-time masker; everything emitted passes through it. */
export function setMasker(m) {
  masker = m;
}

/** Tags every following event with the (0-based) iteration of a multi-iteration dry run. */
export function setIteration(n) {
  iteration = n;
}

export function emit(type, data) {
  console.log(DEBUG_PREFIX + JSON.stringify({ type, iteration, data: masker ? masker.maskDeep(data) : data }));
}

function truncate(s, max) {
  if (typeof s !== 'string') return { body: '', truncated: false };
  return s.length > max ? { body: s.slice(0, max), truncated: true } : { body: s, truncated: false };
}

function listHeaders(h) {
  const out = {};
  for (const [k, v] of Object.entries(h || {})) out[k] = Array.isArray(v) ? v.map(String) : [String(v)];
  return out;
}

/** Emits a request that was resolved but not sent (dry run). */
export function emitPrepared(p, maxBody) {
  const text = typeof p.body === 'string' ? p.body : '';
  const body = truncate(text, maxBody);
  emit('request', {
    method: p.method,
    url: stripUserInfo(p.displayUrl || p.url),
    headers: listHeaders(p.headers),
    body: body.body,
    bodyTruncated: body.truncated,
  });
}

/**
 * Emits the request as sent, the response and the check results. With
 * opts.scrub (credential-acquisition exchanges) token-like JSON fields and
 * Set-Cookie values in the response are masked as well. Binary response bodies
 * (images, documents, ...) are sent base64-encoded with bodyEncoding "base64" and
 * bodyMime set to the type the bytes announce; they are cut at opts.maxBinary bytes.
 */
export function emitExchange(res, checks, maxBody, opts = {}) {
  const sent = res.request || {};
  const reqBody = truncate(typeof sent.body === 'string' ? sent.body : '', maxBody);
  emit('request', {
    method: sent.method,
    url: stripUserInfo(sent.url),
    headers: listHeaders(sent.headers),
    body: reqBody.body,
    bodyTruncated: reqBody.truncated,
  });
  const responseHeaders = listHeaders(res.headers);
  if (opts.scrub) {
    for (const [k, v] of Object.entries(responseHeaders)) {
      if (k.toLowerCase() === 'set-cookie') responseHeaders[k] = v.map(scrubSetCookie);
    }
  }
  const view = bodyView(res, (b) => encoding.b64encode(b), opts.maxBinary);
  const text = opts.scrub && view.encoding === 'text' ? scrubBody(view.text) : view.text;
  // Text is cut at maxBody here; a binary body was already cut to maxBinary bytes by bodyView.
  const body = view.encoding === 'base64' ? { body: text, truncated: view.truncated } : truncate(text, maxBody);
  emit('response', {
    status: res.status,
    proto: res.proto || '',
    headers: responseHeaders,
    body: body.body,
    bodyBytes: view.bytes,
    bodyTruncated: body.truncated,
    bodyEncoding: view.encoding,
    bodyMime: view.mime,
    timings: res.timings || {},
    error: res.error || '',
    errorCode: res.error_code || 0,
  });
  emit('checks', checks);
}
