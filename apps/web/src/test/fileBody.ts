import type { DebugResult } from '../api/types';

/** The result of a Send that was answered with `status` (0: no answer). */
export function debugResult(
  status: number,
  over: Partial<DebugResult> = {},
  errorCode?: number,
): DebugResult {
  return {
    runId: 'R1',
    status: 'passed',
    durationMs: 300,
    request: {
      method: 'POST',
      url: 'http://127.0.0.1:8090/shifts',
      headers: { 'Content-Type': ['application/json'] },
      body: '{}',
      bodyTruncated: false,
    },
    response: {
      status,
      proto: 'HTTP/1.1',
      headers: { 'Content-Type': ['application/json'] },
      body: '{"received":true}',
      bodyBytes: 17,
      bodyTruncated: false,
      timings: { duration: 2 },
      ...(errorCode !== undefined && { errorCode, error: 'no connection' }),
    },
    checks: [{ name: 'status is 2xx', passed: status >= 200 && status < 300 }],
    auth: [],
    iterations: [],
    logs: [],
    warnings: [],
    ...over,
  };
}
