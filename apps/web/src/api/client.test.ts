import { describe, expect, it } from 'vitest';
import { jsonResponse, mockFetch } from '../test/utils';
import { ApiError, apiFetch, apiStream } from './client';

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

describe('apiStream', () => {
  const chunks = (...parts: (string | Uint8Array)[]) =>
    new Response(
      new ReadableStream<Uint8Array>({
        start: (c) => {
          for (const p of parts) c.enqueue(typeof p === 'string' ? new TextEncoder().encode(p) : p);
          c.close();
        },
      }),
    );

  it('passes on whole lines, however they arrive', async () => {
    const euro = new TextEncoder().encode('{"t":"\u20ac"}\n');
    mockFetch(() =>
      Promise.resolve(chunks('{"a":1}\n{"b"', ':2}\n\n', euro.slice(0, 7), euro.slice(7))),
    );
    const lines: unknown[] = [];
    await apiStream('/x', { method: 'POST' }, (l) => lines.push(l));
    expect(lines).toEqual([{ a: 1 }, { b: 2 }, { t: '\u20ac' }]);
  });

  it('throws errors like apiFetch before the first line, and when it breaks off', async () => {
    mockFetch(() =>
      Promise.resolve(jsonResponse({ error: { code: 'conflict', message: 'busy' } }, 409)),
    );
    await expect(apiStream('/x', {}, () => undefined)).rejects.toMatchObject({ code: 'conflict' });
    const broken = new ReadableStream({
      start: (c) => {
        c.error(new TypeError('network'));
      },
    });
    mockFetch(() => Promise.resolve(new Response(broken)));
    await expect(apiStream('/x', {}, () => undefined)).rejects.toMatchObject({
      code: 'network_error',
    });
  });
});
