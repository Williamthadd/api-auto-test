// ctx.helpers for user scripts (PROMPT.md §3.4). Portable: everything that needs
// a k6 module (crypto, encoding, sleep) is injected, so the Node tests can supply
// their own and no runtime network import is ever needed.

import { randomEmail, randomInt, randomItem, randomString, uuid } from './random.js';

/**
 * deps = {
 *   b64encode(str) → standard base64 of the UTF-8 string
 *   b64decode(b64) → string
 *   sha256Hex(str), hmacSha256Hex(key, str)
 *   sleep(seconds)
 *   now() → ms since epoch (tests); defaults to Date.now
 * }
 */
export function createHelpers(deps) {
  const now = deps.now || (() => Date.now());
  const text = (v, what) => {
    if (typeof v !== 'string') throw new Error(`${what} needs a string, got ${typeof v}`);
    return v;
  };
  return Object.freeze({
    uuid,
    randomInt,
    randomString,
    randomItem,
    randomEmail,
    /** Milliseconds since the Unix epoch. */
    now: () => now(),
    /** Current time as an ISO 8601 string (UTC). */
    isoNow: () => new Date(now()).toISOString(),
    /** Pauses the VU for `seconds` (fractions allowed). */
    sleep(seconds) {
      if (typeof seconds !== 'number' || !(seconds >= 0) || seconds > 3600) {
        throw new Error(`sleep(seconds) needs a number between 0 and 3600, got ${seconds}`);
      }
      deps.sleep(seconds);
    },
    base64Encode: (s) => deps.b64encode(text(s, 'base64Encode')),
    base64Decode: (s) => deps.b64decode(text(s, 'base64Decode')),
    sha256Hex: (s) => deps.sha256Hex(text(s, 'sha256Hex')),
    hmacSha256Hex: (key, s) => deps.hmacSha256Hex(text(key, 'hmacSha256Hex key'), text(s, 'hmacSha256Hex')),
  });
}
