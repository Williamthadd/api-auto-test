import { ApiError, apiFetch } from './client';

export type DependencyStatus = 'ok' | 'unavailable';

export interface CheckResult {
  name: string;
  status: DependencyStatus;
  latencyMs: number;
}

export interface HealthResponse {
  status: 'ok' | 'degraded';
  env: string;
  version: { version: string; commit?: string; go: string };
  time: string;
  checks: CheckResult[];
  workers?: { status: DependencyStatus; active: number };
}

function isHealthResponse(v: unknown): v is HealthResponse {
  if (typeof v !== 'object' || v === null) return false;
  return (
    'status' in v &&
    typeof v.status === 'string' &&
    'checks' in v &&
    Array.isArray(v.checks) &&
    'version' in v &&
    typeof v.version === 'object'
  );
}

/** GET /api/v1/health — always 200 while the API is up, even when dependencies are down. */
export async function fetchHealth(signal?: AbortSignal): Promise<HealthResponse> {
  const body = await apiFetch('/health', signal ? { signal } : undefined);
  if (!isHealthResponse(body)) {
    throw new ApiError('Unexpected health response from the API.', 200, 'bad_response');
  }
  return body;
}
