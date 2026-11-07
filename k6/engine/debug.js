// Structured output for debug sends, parsed by the worker from the console
// output file. The worker masks secrets and truncates bodies again.

export const DEBUG_PREFIX = '__AAT_DEBUG__ ';

export function emit(type, data) {
  console.log(DEBUG_PREFIX + JSON.stringify({ type, data }));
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

/** Emits the request as sent, the response and the check results. */
export function emitExchange(res, checks, maxBody) {
  const sent = res.request || {};
  const reqBody = truncate(typeof sent.body === 'string' ? sent.body : '', maxBody);
  emit('request', {
    method: sent.method,
    url: sent.url,
    headers: listHeaders(sent.headers),
    body: reqBody.body,
    bodyTruncated: reqBody.truncated,
  });
  const body = truncate(typeof res.body === 'string' ? res.body : '', maxBody);
  emit('response', {
    status: res.status,
    proto: res.proto || '',
    headers: listHeaders(res.headers),
    body: body.body,
    bodyBytes: typeof res.body === 'string' ? res.body.length : 0,
    bodyTruncated: body.truncated,
    timings: res.timings || {},
    error: res.error || '',
    errorCode: res.error_code || 0,
  });
  emit('checks', checks);
}
