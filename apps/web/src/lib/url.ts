// The URL bar shows the stored URL together with the enabled query params, and
// editing it writes the query back into the params. Values are shown as typed;
// only characters that would change how the text splits are percent-encoded.

import type { KV } from '../api/types';

/** Params the URL bar shows. Disabled and blank rows live in the table only. */
function shown(p: KV): boolean {
  return p.enabled && (p.key !== '' || p.value !== '');
}

function escape(text: string): string {
  return text
    .replace(/%(?=[0-9a-f]{2})/gi, '%25')
    .replace(/&/g, '%26')
    .replace(/#/g, '%23')
    .replace(/\+/g, '%2B');
}

/** "+" means a space in a query string; a malformed escape is kept as written. */
function unescape(text: string): string {
  return text.replace(/\+/g, ' ').replace(/(%[0-9a-f]{2})+/gi, (run) => {
    try {
      return decodeURIComponent(run);
    } catch {
      return run;
    }
  });
}

/** The URL as the URL bar shows it. */
export function composeUrl(url: string, params: readonly KV[]): string {
  const query = params
    .filter(shown)
    .map((p) => {
      const key = escape(p.key).replace(/=/g, '%3D');
      return p.value === '' ? key : `${key}=${escape(p.value)}`;
    })
    .join('&');
  if (query === '') return url;
  const hash = url.indexOf('#');
  const base = hash >= 0 ? url.slice(0, hash) : url;
  const sep = base.includes('?') ? (base.endsWith('?') || base.endsWith('&') ? '' : '&') : '?';
  return base + sep + query + (hash >= 0 ? url.slice(hash) : '');
}

/**
 * Splits URL bar text into the stored URL and query params. Rows the bar does
 * not show keep their place.
 */
export function splitUrl(text: string, params: readonly KV[]): { url: string; queryParams: KV[] } {
  const hash = text.indexOf('#');
  const head = hash >= 0 ? text.slice(0, hash) : text;
  const fragment = hash >= 0 ? text.slice(hash) : '';
  const mark = head.indexOf('?');
  const base = mark >= 0 ? head.slice(0, mark) : head;
  const parsed: KV[] = (mark >= 0 ? head.slice(mark + 1) : '')
    .split('&')
    .filter((pair) => pair !== '')
    .map((pair) => {
      const eq = pair.indexOf('=');
      return {
        key: unescape(eq >= 0 ? pair.slice(0, eq) : pair),
        value: eq >= 0 ? unescape(pair.slice(eq + 1)) : '',
        enabled: true,
      };
    });
  const queryParams: KV[] = [];
  let next = 0;
  for (const row of params) {
    if (!shown(row)) {
      queryParams.push(row);
      continue;
    }
    const replacement = parsed[next++];
    if (replacement) queryParams.push(replacement);
  }
  queryParams.push(...parsed.slice(next));
  return { url: base + fragment, queryParams };
}
