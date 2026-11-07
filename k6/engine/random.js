// Random value helpers shared by template variables and (phase 5) ctx.helpers.
// Portable: runs in k6 and in Node (unit tests). Not for cryptographic use.

const ALNUM = 'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789';
const LOWER_ALNUM = 'abcdefghijklmnopqrstuvwxyz0123456789';

export const MAX_RANDOM_STRING = 10000;

/** RFC 4122 v4 UUID. */
export function uuid() {
  return crypto.randomUUID();
}

/** Integer in [min, max] (inclusive). */
export function randomInt(min, max) {
  if (!Number.isSafeInteger(min) || !Number.isSafeInteger(max) || min > max) {
    throw new Error(`randomInt(min, max) needs integers with min <= max, got ${min}, ${max}`);
  }
  return min + Math.floor(Math.random() * (max - min + 1));
}

/** Random string of len characters from charset (default letters and digits). */
export function randomString(len, charset = ALNUM) {
  if (!Number.isSafeInteger(len) || len < 0 || len > MAX_RANDOM_STRING) {
    throw new Error(`randomString(len) needs 0 <= len <= ${MAX_RANDOM_STRING}, got ${len}`);
  }
  if (typeof charset !== 'string' || charset.length === 0) {
    throw new Error('randomString charset must be a non-empty string');
  }
  let out = '';
  for (let i = 0; i < len; i++) {
    out += charset.charAt(Math.floor(Math.random() * charset.length));
  }
  return out;
}

/** Random element of a non-empty array. */
export function randomItem(items) {
  if (!Array.isArray(items) || items.length === 0) {
    throw new Error('randomItem needs a non-empty array');
  }
  return items[Math.floor(Math.random() * items.length)];
}

/** Random address at the reserved example.com domain. */
export function randomEmail() {
  return `user_${randomString(12, LOWER_ALNUM)}@example.com`;
}
