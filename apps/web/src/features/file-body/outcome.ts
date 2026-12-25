import { ApiError } from '../../api/client';
import type { DebugResult } from '../../api/types';

/**
 * What happened to one request.
 * - `ok`: the server answered and every check passed.
 * - `failed`: the server answered, but a check failed (by default: the status is not 2xx).
 * - `notSent`: it never reached the server, so sending it again is safe.
 * - `unknown`: there was no answer, so it may have arrived. Sending it again could do it twice.
 */
export type OutcomeState = 'ok' | 'failed' | 'notSent' | 'unknown';

export interface Outcome {
  state: OutcomeState;
  result?: DebugResult;
  error?: string;
}

/** k6 error codes for a connection that was never made: DNS, blocked address, refused, TLS. */
function neverConnected(code: number | undefined): boolean {
  if (code === undefined) return false;
  return (
    (code >= 1100 && code < 1200) || (code >= 1210 && code < 1220) || (code >= 1300 && code < 1400)
  );
}

export function outcomeOf(result: DebugResult): Outcome {
  const res = result.response;
  if (res && res.status > 0) return { state: result.status === 'passed' ? 'ok' : 'failed', result };
  const sent = result.request !== null && !neverConnected(res?.errorCode);
  return { state: sent ? 'unknown' : 'notSent', result };
}

/** The app's own API failed. A 4xx is a refusal; anything else may have happened after sending. */
export function outcomeOfError(e: unknown): Outcome {
  if (e instanceof ApiError) {
    const details = e.fields.map((f) => `${f.field}: ${f.message}`);
    return {
      state: e.status >= 400 && e.status < 500 ? 'notSent' : 'unknown',
      error: details.length > 0 ? `${e.message}: ${details.join('; ')}` : e.message,
    };
  }
  return { state: 'unknown', error: e instanceof Error ? e.message : 'Something went wrong.' };
}
