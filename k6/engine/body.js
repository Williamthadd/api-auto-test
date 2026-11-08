// Response bodies for debug output and checks (portable). A debug send reads every response
// as bytes, so images, documents and other binary data survive: textual bodies are decoded to
// text, anything else is base64-encoded so it can travel as JSON and be shown or downloaded by
// the UI. Checks and hooks always see text (binary bodies read as empty text).
//
// A missing or generic Content-Type (application/octet-stream) is not trusted on its own: the
// real type is sniffed from the first bytes, so a PDF or Word file served without a label is
// still recognized as one.

const TEXTUAL = /^(text\/|application\/(json|xml|javascript|graphql|x-www-form-urlencoded)$|[^;\s]*\+(json|xml)$)/i;
const GENERIC = new Set(['', 'application/octet-stream', 'binary/octet-stream', 'application/binary', 'application/unknown']);
const SNIFF_BYTES = 4096;
const NUL_SCAN_BYTES = 8192;

// Office Open XML files are zip archives; the part names inside tell the formats apart.
const OOXML = [
  ['word/', 'application/vnd.openxmlformats-officedocument.wordprocessingml.document'],
  ['xl/', 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet'],
  ['ppt/', 'application/vnd.openxmlformats-officedocument.presentationml.presentation'],
];

// Leading bytes of common binary formats, one character per byte.
const SIGNATURES = [
  ['%PDF-', 'application/pdf'],
  ['\x89PNG\r\n\x1a\n', 'image/png'],
  ['\xff\xd8\xff', 'image/jpeg'],
  ['GIF87a', 'image/gif'],
  ['GIF89a', 'image/gif'],
  ['\x1f\x8b', 'application/gzip'],
  ['\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1', 'application/x-ole-storage'], // legacy .doc, .xls, .ppt
  ['PK\x03\x04', 'application/zip'],
];

/** The media type without parameters, lower-cased. */
function mediaType(contentType) {
  return (contentType || '').split(';')[0].trim().toLowerCase();
}

/** True for media types whose bodies are text. An unknown type (empty) counts as text. */
export function isTextual(contentType) {
  const mime = mediaType(contentType);
  return mime === '' || TEXTUAL.test(mime);
}

export function isImage(contentType) {
  return mediaType(contentType).startsWith('image/');
}

export function headerValue(headers, name) {
  const key = Object.keys(headers || {}).find((k) => k.toLowerCase() === name);
  if (key === undefined) return '';
  const v = headers[key];
  return Array.isArray(v) ? String(v[0] ?? '') : String(v ?? '');
}

/** Bytes [from, to) as a string with one character per byte. */
function ascii(u, from, to) {
  let s = '';
  for (let i = from; i < to && i < u.length; i++) s += String.fromCharCode(u[i]);
  return s;
}

/** The media type a binary body's leading bytes announce, or '' when they announce none. */
export function sniffMime(u) {
  for (const [sig, mime] of SIGNATURES) {
    if (ascii(u, 0, sig.length) !== sig) continue;
    if (mime !== 'application/zip') return mime;
    const head = ascii(u, 0, SNIFF_BYTES);
    const office = OOXML.find(([part]) => head.includes(part));
    return office ? office[1] : mime;
  }
  if (ascii(u, 0, 4) === 'RIFF' && ascii(u, 8, 12) === 'WEBP') return 'image/webp';
  return '';
}

/** True when the start of the body holds a NUL byte, which text does not. */
function looksBinary(u) {
  const end = Math.min(u.length, NUL_SCAN_BYTES);
  for (let i = 0; i < end; i++) if (u[i] === 0) return true;
  return false;
}

/**
 * The media type to show for a body: the declared type when it is specific, otherwise what the
 * bytes say. '' means text, or a body whose type cannot be told.
 */
export function effectiveMime(declared, u) {
  const mime = mediaType(declared);
  if (mime !== '' && !GENERIC.has(mime)) return mime;
  const sniffed = sniffMime(u);
  if (sniffed !== '') return sniffed;
  return looksBinary(u) ? 'application/octet-stream' : '';
}

/** Decodes UTF-8 bytes to a string. Invalid sequences become U+FFFD. */
export function utf8Decode(input) {
  const u = input instanceof Uint8Array ? input : new Uint8Array(input);
  const isCont = (b) => b !== undefined && (b & 0xc0) === 0x80;
  let out = '';
  let i = 0;
  while (i < u.length) {
    const c = u[i];
    let cp = 0xfffd;
    let n = 1;
    if (c < 0x80) {
      cp = c;
    } else if (c >= 0xc2 && c <= 0xdf && isCont(u[i + 1])) {
      cp = ((c & 0x1f) << 6) | (u[i + 1] & 0x3f);
      n = 2;
    } else if (c >= 0xe0 && c <= 0xef && isCont(u[i + 1]) && isCont(u[i + 2])) {
      const v = ((c & 0x0f) << 12) | ((u[i + 1] & 0x3f) << 6) | (u[i + 2] & 0x3f);
      if (v >= 0x800 && (v < 0xd800 || v > 0xdfff)) {
        cp = v;
        n = 3;
      }
    } else if (c >= 0xf0 && c <= 0xf4 && isCont(u[i + 1]) && isCont(u[i + 2]) && isCont(u[i + 3])) {
      const v = ((c & 0x07) << 18) | ((u[i + 1] & 0x3f) << 12) | ((u[i + 2] & 0x3f) << 6) | (u[i + 3] & 0x3f);
      if (v >= 0x10000 && v <= 0x10ffff) {
        cp = v;
        n = 4;
      }
    }
    out += String.fromCodePoint(cp);
    i += n;
  }
  return out;
}

/**
 * What a debug send shows for a response body:
 *   { text, encoding: 'text' | 'base64', bytes, mime, truncated }
 * b64(buffer) encodes binary data; the caller supplies it (k6/encoding in k6). A binary body is
 * cut to maxBinary bytes before it is encoded, and `truncated` says so.
 */
export function bodyView(res, b64, maxBinary = Infinity) {
  const body = res.body;
  if (typeof body === 'string') return { text: body, encoding: 'text', bytes: body.length, mime: '', truncated: false };
  if (body === undefined || body === null) return { text: '', encoding: 'text', bytes: 0, mime: '', truncated: false };
  const u = body instanceof Uint8Array ? body : new Uint8Array(body);
  const bytes = u.byteLength;
  const mime = effectiveMime(headerValue(res.headers, 'content-type'), u);
  if (!isImage(mime) && isTextual(mime)) {
    return { text: utf8Decode(u), encoding: 'text', bytes, mime, truncated: false };
  }
  const truncated = bytes > maxBinary;
  const part = truncated ? body.slice(0, maxBinary) : body;
  return { text: b64 ? b64(part) : '', encoding: 'base64', bytes, mime, truncated };
}

/** The body as text for checks and hooks. Binary bodies read as empty text. */
export function textOf(res) {
  const v = bodyView(res, null);
  return v.encoding === 'text' ? v.text : '';
}

/** The response as hooks see it: status, headers, text body, timings. */
export function textResponse(res) {
  return { status: res.status, headers: res.headers || {}, body: textOf(res), timings: res.timings || {} };
}
