import { describe, expect, it } from 'vitest';
import { ApiError } from '../../api/client';
import { debugResult } from '../../test/fileBody';
import { outcomeOf, outcomeOfError } from './outcome';

describe('outcomeOf', () => {
  it.each([
    ['2xx', debugResult(201), 'ok'],
    ['a failed check', debugResult(200, { status: 'failed' }), 'failed'],
    ['4xx', debugResult(422, { status: 'failed' }), 'failed'],
    ['5xx that a check allows', debugResult(503), 'ok'],
    ['a timeout', debugResult(0, { status: 'failed' }, 1050), 'unknown'],
    ['a broken connection without a code', debugResult(0, { status: 'failed' }), 'unknown'],
    ['a refused connection', debugResult(0, { status: 'failed' }, 1212), 'notSent'],
    ['an unknown host', debugResult(0, { status: 'failed' }, 1101), 'notSent'],
    ['a blocked address', debugResult(0, { status: 'failed' }, 1110), 'notSent'],
    ['a bad certificate', debugResult(0, { status: 'failed' }, 1310), 'notSent'],
    [
      'a failed login',
      debugResult(0, { status: 'error', request: null, response: null, error: 'x' }),
      'notSent',
    ],
    ['no result after sending', debugResult(0, { status: 'error', response: null }), 'unknown'],
  ])('%s', (_, result, state) => {
    expect(outcomeOf(result).state).toBe(state);
  });
});

describe('outcomeOfError', () => {
  it.each([
    [
      new ApiError('too large', 400, 'validation_failed', undefined, {
        fields: [{ field: 'request.body', message: 'must be at most 1048576 bytes' }],
      }),
      'notSent',
      'too large: request.body: must be at most 1048576 bytes',
    ],
    [new ApiError('slow down', 429, 'rate_limited'), 'notSent', 'slow down'],
    [
      new ApiError('did not complete in time', 503, 'debug_timeout'),
      'unknown',
      'did not complete in time',
    ],
    [
      new ApiError('Cannot reach the API server.', 0, 'network_error'),
      'unknown',
      'Cannot reach the API server.',
    ],
    [new TypeError('x'), 'unknown', 'x'],
  ])('%s', (error, state, message) => {
    expect(outcomeOfError(error)).toEqual({ state, error: message });
  });
});
