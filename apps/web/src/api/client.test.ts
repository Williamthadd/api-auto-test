import { describe, expect, it } from 'vitest';
import { jsonResponse, mockFetch } from '../test/utils';
import { ApiError, apiFetch } from './client';

describe('apiFetch', () => {
  it('prefixes the API base path and asks for JSON', async () => {
    const fetch = mockFetch(() => Promise.resolve(jsonResponse({ ok: true })));
    await expect(apiFetch('/thing')).resolves.toEqual({ ok: true });

    const [url, init] = fetch.mock.calls[0] ?? [];
    expect(url).toBe('/api/v1/thing');
    expect(new Headers(init?.headers).get('Accept')).toBe('application/json');
  });

  it('maps the error envelope to ApiError', async () => {
    mockFetch(() =>
      Promise.resolve(
        jsonResponse(
          { error: { code: 'not_found', message: 'route not found', requestId: 'req-1' } },
          404,
        ),
      ),
    );
    const err: unknown = await apiFetch('/missing').catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({
      status: 404,
      code: 'not_found',
      message: 'route not found',
      requestId: 'req-1',
    });
  });

  it('handles non-JSON error responses (e.g. dev proxy failure)', async () => {
    mockFetch(() =>
      Promise.resolve(
        new Response('Bad Gateway', { status: 502, headers: { 'X-Request-ID': 'r2' } }),
      ),
    );
    await expect(apiFetch('/health')).rejects.toMatchObject({
      status: 502,
      code: 'http_error',
      requestId: 'r2',
    });
  });

  it('reports network failures with status 0', async () => {
    mockFetch(() => Promise.reject(new TypeError('Failed to fetch')));
    await expect(apiFetch('/health')).rejects.toMatchObject({ status: 0, code: 'network_error' });
  });
});
