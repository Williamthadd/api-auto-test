// Matching of expected WebSocket messages (portable).

import { deepEqual, query } from './jsonpath.js';

/**
 * match = { type: 'contains' | 'regex' | 'jsonpath_equals', value?, path?, equals? }.
 * Returns true when the text satisfies the match. Invalid regular expressions never match.
 */
export function matches(match, text) {
  if (!match || typeof text !== 'string') return false;
  switch (match.type) {
    case 'contains':
      return text.includes(match.value || '');
    case 'regex':
      try {
        return new RegExp(match.value || '').test(text);
      } catch {
        return false;
      }
    case 'jsonpath_equals': {
      let json;
      try {
        json = JSON.parse(text);
      } catch {
        return false;
      }
      const r = query(json, match.path);
      return r.found && deepEqual(r.value, match.equals);
    }
    default:
      return false;
  }
}

/** Index of the first message at or after `from` that matches, or -1. */
export function findFrom(match, messages, from) {
  for (let i = from; i < messages.length; i++) {
    if (matches(match, messages[i])) return i;
  }
  return -1;
}

/** A short description of a match for check names, e.g. contains "ok". */
export function describeMatch(match) {
  if (!match) return '(no match)';
  switch (match.type) {
    case 'regex':
      return `matches /${match.value || ''}/`;
    case 'jsonpath_equals':
      return `${match.path || ''} == ${JSON.stringify(match.equals)}`;
    default:
      return `contains ${JSON.stringify(match.value || '')}`;
  }
}
