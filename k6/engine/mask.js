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

/**
 * Display-only scrubbing for credential-acquisition responses (token and login
 * endpoints), whose bodies and cookies can carry secrets the engine did not
 * extract (refresh tokens, ids, extra session fields). A JSON body keeps its
 * shape but values under token-like keys become ***. Non-JSON bodies are
 * returned unchanged (the masker handles the values it knows).
 */
export function scrubBody(body) {
  if (typeof body !== 'string' || body === '') return body;
  let json;
  try {
    json = JSON.parse(body);
  } catch {
    return body;
  }
  const walk = (v, keyIsSecret) => {
    if (Array.isArray(v)) return v.map((x) => walk(x, keyIsSecret));
    if (v !== null && typeof v === 'object') {
      const out = {};
      for (const [k, x] of Object.entries(v)) out[k] = walk(x, keyIsSecret || (SECRET_KEY.test(k) && !PLAIN_KEY.test(k)));
      return out;
    }
    return keyIsSecret && v !== null && v !== '' ? MASK : v;
  };
  return JSON.stringify(walk(json, false));
}

/** Replaces the value of every cookie in a Set-Cookie header (keeps name and attributes). */
export function scrubSetCookie(value) {
  return typeof value === 'string' ? value.replace(/^([^=;\s]+)=[^;]*/, `$1=${MASK}`) : value;
}
