// Masks secret values that only exist at run time (access tokens, session
// ids obtained from a login). The worker's redactor knows the stored secrets
// but cannot know these, so the engine masks them before anything is emitted.
// Portable (k6 + Node): base64 comes from the caller.

const MIN_LENGTH = 4; // masking shorter strings would mangle unrelated text
export const MASK = '***';

/**
 * Creates a masker. `b64(str)` returns standard base64 (k6/encoding in k6,
 * Buffer in Node). A value is masked in its plain, URL-encoded and base64 form.
 */
export function createMasker(b64) {
  let needles = [];

  function add(value) {
    if (typeof value !== 'string' || value.length < MIN_LENGTH) return;
    const forms = new Set([value, encodeURIComponent(value)]);
    if (b64) forms.add(b64(value));
    let changed = false;
    for (const f of forms) {
      if (f.length >= MIN_LENGTH && !needles.includes(f)) {
        needles.push(f);
        changed = true;
      }
    }
    // Longest first, so a secret that contains another one is masked whole.
    if (changed) needles.sort((a, b) => b.length - a.length);
  }

  function mask(text) {
    if (typeof text !== 'string' || needles.length === 0) return text;
    let out = text;
    for (const n of needles) {
      if (out.indexOf(n) >= 0) out = out.split(n).join(MASK);
    }
    return out;
  }

  /** Masks every string in a JSON-like value (also object keys are left untouched). */
  function maskDeep(value) {
    if (typeof value === 'string') return mask(value);
    if (Array.isArray(value)) return value.map(maskDeep);
    if (value !== null && typeof value === 'object') {
      const out = {};
      for (const [k, v] of Object.entries(value)) out[k] = maskDeep(v);
      return out;
    }
    return value;
  }

  return { add, mask, maskDeep, size: () => needles.length };
}

const SECRET_KEY = /token|secret|passw|session|jwt|api[_-]?key|authorization|credential|bearer|cookie/i;
// Descriptive fields that contain "token" but are not credentials.
const PLAIN_KEY = /^(token[_-]?type|expires[_-]?in|expires[_-]?at|token[_-]?use)$/i;

/** True for names of fields, headers and parameters that usually hold a credential. */
export function isSecretName(name) {
  return SECRET_KEY.test(name) && !PLAIN_KEY.test(name);
}

/**
 * Display-only scrubbing for responses that can carry secrets the engine did
 * not extract (refresh tokens, ids, extra session fields): those of token and
 * login endpoints, and everything a flow run stores. A JSON body keeps its
 * shape but values under token-like keys become ***. Other bodies are returned
 * unchanged (the masker handles the values it knows).
 */
export function scrubBody(body) {
  if (typeof body !== 'string' || body === '') return body;
  let json;
  try {
    json = JSON.parse(body);
  } catch {
    return body;
  }
  let masked = false;
  const walk = (v, keyIsSecret) => {
    if (Array.isArray(v)) return v.map((x) => walk(x, keyIsSecret));
    if (v !== null && typeof v === 'object') {
      const out = {};
      for (const [k, x] of Object.entries(v)) out[k] = walk(x, keyIsSecret || isSecretName(k));
      return out;
    }
    if (!keyIsSecret || v === null || v === '') return v;
    masked = true;
    return MASK;
  };
  const out = walk(json, false);
  return masked ? JSON.stringify(out) : body; // untouched bodies keep their formatting and large numbers
}

/** scrubBody for key=value&key=value text (form bodies and query strings). */
export function scrubPairs(text) {
  return text
    .split('&')
    .map((pair) => {
      const eq = pair.indexOf('=');
      if (eq < 0 || eq === pair.length - 1) return pair;
      let key = pair.slice(0, eq);
      try {
        key = decodeURIComponent(key);
      } catch {
        // keep the raw name
      }
      return isSecretName(key) ? `${pair.slice(0, eq + 1)}${MASK}` : pair;
    })
    .join('&');
}

/** Masks token-like query parameters of a URL. */
export function scrubUrl(url) {
  if (typeof url !== 'string') return url;
  const q = url.indexOf('?');
  if (q < 0) return url;
  const hash = url.indexOf('#', q);
  const end = hash < 0 ? url.length : hash;
  return `${url.slice(0, q + 1)}${scrubPairs(url.slice(q + 1, end))}${url.slice(end)}`;
}

/** Masks the values of credential headers in { name: [values] }; an auth scheme stays visible. */
export function scrubHeaders(headers) {
  const out = {};
  for (const [name, values] of Object.entries(headers || {})) {
    const lower = name.toLowerCase();
    if (lower === 'set-cookie') out[name] = values.map(scrubSetCookie);
    else if (lower === 'cookie') out[name] = values.map((v) => v.replace(/=[^;]*/g, `=${MASK}`));
    else if (isSecretName(name))
      out[name] = values.map((v) => (/^(basic|bearer|digest|token) /i.test(v) ? `${v.split(' ')[0]} ${MASK}` : MASK));
    else out[name] = values;
  }
  return out;
}

/** Replaces the value of every cookie in a Set-Cookie header (keeps name and attributes). */
export function scrubSetCookie(value) {
  return typeof value === 'string' ? value.replace(/^([^=;\s]+)=[^;]*/, `$1=${MASK}`) : value;
}

const MAX_LEARNED = 200;

// Fields such as "session": "active" are not worth masking everywhere, so only
// values that look like a credential count: long, or shorter with a digit.
function looksLikeCredential(v) {
  return typeof v === 'string' && !/\s/.test(v) && (v.length >= 16 || (v.length >= 6 && /\d/.test(v)));
}

function pairsOf(text) {
  return text.split('&').map((pair) => {
    const eq = pair.indexOf('=');
    const part = (s) => {
      try {
        return decodeURIComponent(s.replace(/\+/g, ' '));
      } catch {
        return s;
      }
    };
    return eq < 0 ? [part(pair), ''] : [part(pair.slice(0, eq)), part(pair.slice(eq + 1))];
  });
}

/**
 * The credentials in a request or response { url, headers, body }: values of
 * token-like fields, headers, cookies and parameters. A flow registers them with
 * its masker as soon as it sees them, so a script that logs one, or a server that
 * echoes one, does not put it into the stored results.
 */
export function credentialsIn({ url, headers, body }) {
  const found = new Set();
  const add = (v) => {
    if (found.size < MAX_LEARNED && looksLikeCredential(v)) found.add(v);
  };
  const addPairs = (text) => {
    for (const [k, v] of pairsOf(text)) if (isSecretName(k)) add(v);
  };
  const walk = (v, isSecret) => {
    if (v !== null && typeof v === 'object') {
      for (const [k, x] of Object.entries(v)) walk(x, isSecret || (!Array.isArray(v) && isSecretName(k)));
    } else if (isSecret) {
      add(v);
    }
  };
  const q = typeof url === 'string' ? url.indexOf('?') : -1;
  if (q >= 0) addPairs(url.slice(q + 1).split('#')[0]);
  for (const [name, raw] of Object.entries(headers || {})) {
    if (!isSecretName(name)) continue;
    const lower = name.toLowerCase();
    for (const v of (Array.isArray(raw) ? raw : [raw]).map(String)) {
      if (lower === 'set-cookie') add(v.split(';')[0].replace(/^[^=]*=/, ''));
      else if (lower === 'cookie') v.split(';').forEach((c) => add(c.replace(/^[^=]*=/, '').trim()));
      else add(v.replace(/^(basic|bearer|digest|token) /i, ''));
    }
  }
  if (typeof body === 'string') {
    let json;
    try {
      json = JSON.parse(body);
    } catch {
      if (!/[\s<{]/.test(body)) addPairs(body);
    }
    walk(json, false);
  } else if (body !== null && typeof body === 'object') {
    walk(body, false); // multipart fields
  }
  return Array.from(found);
}
