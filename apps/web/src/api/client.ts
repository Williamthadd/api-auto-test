/** Base path of the versioned HTTP API. In development Vite proxies it to the Go API. */
export const API_BASE = '/api/v1';

/** Error thrown for any failed API call. `status` is 0 when the server could not be reached. */
export interface FieldError {
  field: string;
  message: string;
}

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly requestId: string | undefined;
  /** Per-field validation messages (400 validation_failed); empty otherwise. */
  readonly fields: readonly FieldError[];

  constructor(
    message: string,
    status: number,
    code: string,
    requestId?: string,
    options?: ErrorOptions & { fields?: readonly FieldError[] },
  ) {
    super(message, options);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
    this.requestId = requestId;
    this.fields = options?.fields ?? [];
  }
}

interface ErrorEnvelope {
  error: {
    code: string;
    message: string;
    requestId?: string;
    fields?: FieldError[];
  };
}

function fieldErrors(v: unknown): FieldError[] {
  if (!Array.isArray(v)) return [];
  return (v as unknown[]).filter(
    (f): f is FieldError =>
      typeof f === 'object' &&
      f !== null &&
      'field' in f &&
      typeof f.field === 'string' &&
      'message' in f &&
      typeof f.message === 'string',
  );
}

function isErrorEnvelope(v: unknown): v is ErrorEnvelope {
  if (typeof v !== 'object' || v === null || !('error' in v)) return false;
  const e = v.error;
  return (
    typeof e === 'object' &&
    e !== null &&
    'code' in e &&
    typeof e.code === 'string' &&
    'message' in e &&
    typeof e.message === 'string'
  );
}

/** Calls the API and returns the response if it is a success, else throws an ApiError. */
async function request(path: string, accept: string, init?: RequestInit): Promise<Response> {
  const headers = new Headers(init?.headers);
  headers.set('Accept', accept);

  let res: Response;
  try {
    res = await fetch(API_BASE + path, { ...init, headers });
  } catch (cause) {
    throw new ApiError('Cannot reach the API server.', 0, 'network_error', undefined, { cause });
  }

  if (!res.ok) {
    const requestId = res.headers.get('X-Request-ID') ?? undefined;
    const body: unknown = await res.json().catch(() => undefined);
    if (isErrorEnvelope(body)) {
      throw new ApiError(
        body.error.message,
        res.status,
        body.error.code,
        body.error.requestId ?? requestId,
        { fields: fieldErrors(body.error.fields) },
      );
    }
    // No JSON envelope: typically the dev proxy failing to reach the API.
    throw new ApiError(
      `The API responded with HTTP ${res.status}.`,
      res.status,
      'http_error',
      requestId,
    );
  }
  return res;
}

/**
 * Calls the API and returns the parsed JSON body. Non-2xx responses and
 * network failures are thrown as ApiError. The caller is responsible for
 * validating the shape of the returned value.
 */
export async function apiFetch(path: string, init?: RequestInit): Promise<unknown> {
  const res = await request(path, 'application/json', init);
  return res.json().catch(() => undefined);
}

/**
 * Calls the API and passes on every line of an application/x-ndjson response as it
 * arrives. It returns when the response has ended, and throws like apiFetch.
 */
export async function apiStream(
  path: string,
  init: RequestInit,
  onLine: (line: unknown) => void,
): Promise<void> {
  const res = await request(path, 'application/x-ndjson', init);
  const reader = res.body?.getReader();
  if (!reader) return;
  const decoder = new TextDecoder();
  let rest = '';
  for (;;) {
    let chunk: ReadableStreamReadResult<Uint8Array>;
    try {
      chunk = await reader.read();
    } catch (cause) {
      throw new ApiError('The connection to the app broke off.', 0, 'network_error', undefined, {
        cause,
      });
    }
    rest += decoder.decode(chunk.value, { stream: !chunk.done });
    const lines = rest.split('\n');
    rest = lines.pop() ?? '';
    for (const line of lines) if (line !== '') onLine(JSON.parse(line));
    if (chunk.done) return;
  }
}
