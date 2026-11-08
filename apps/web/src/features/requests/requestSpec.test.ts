import { describe, expect, it } from 'vitest';
import type { StoredRequest } from '../../api/types';
import {
  cleanSpec,
  compactKVs,
  describeCheck,
  isDirty,
  newCheck,
  newRequestSpec,
  parseStatusList,
  specOf,
} from './requestSpec';

function stored(): StoredRequest {
  return {
    ...newRequestSpec('List'),
    id: 4,
    collectionId: 2,
    sortOrder: 0,
    createdAt: '2026-01-01T00:00:00Z',
    updatedAt: '2026-01-01T00:00:00Z',
  };
}

describe('newRequestSpec', () => {
  it('has a URL the server accepts (it rejects empty ones)', () => {
    const spec = newRequestSpec('x');
    expect(spec.url).not.toBe('');
    expect(spec.url).toMatch(/\{\{\w+\}\}/);
    expect(spec.protocol).toBe('rest');
  });
});

describe('specOf', () => {
  it('keeps exactly the editable fields (the API rejects unknown ones)', () => {
    const spec = specOf(stored());
    expect(spec).not.toHaveProperty('id');
    expect(spec).not.toHaveProperty('collectionId');
    expect(spec).not.toHaveProperty('createdAt');
    expect(Object.keys(spec).sort()).toEqual(Object.keys(newRequestSpec('x')).sort());
  });
});

describe('isDirty', () => {
  it('is false without a draft or with an identical draft', () => {
    const saved = specOf(stored());
    expect(isDirty(undefined, saved)).toBe(false);
    expect(isDirty(structuredClone(saved), saved)).toBe(false);
  });

  it('is true after any edit, including nested ones', () => {
    const saved = specOf(stored());
    expect(isDirty({ ...saved, url: 'http://x' }, saved)).toBe(true);
    expect(isDirty({ ...saved, settings: { ...saved.settings, timeoutMs: 1000 } }, saved)).toBe(
      true,
    );
  });
});

describe('cleanSpec', () => {
  it('drops empty scratch rows and the body of body-less requests', () => {
    const spec = {
      ...newRequestSpec('x'),
      queryParams: [
        { key: 'a', value: '1', enabled: true },
        { key: '', value: '', enabled: true },
      ],
      bodyType: 'none' as const,
      body: 'left over',
    };
    const out = cleanSpec(spec);
    expect(out.queryParams).toEqual([{ key: 'a', value: '1', enabled: true }]);
    expect(out.body).toBeNull();
  });

  it('keeps rows that have only a value or only a key', () => {
    expect(
      compactKVs([
        { key: 'k', value: '', enabled: true },
        { key: '', value: 'v', enabled: false },
        { key: ' ', value: '', enabled: true },
      ]),
    ).toHaveLength(2);
  });
});

describe('parseStatusList', () => {
  it.each([
    ['200', [200]],
    ['200, 201 204', [200, 201, 204]],
    ['404,500', [404, 500]],
  ])('parses %s', (text, want) => {
    expect(parseStatusList(text)).toEqual(want);
  });

  it.each(['', 'abc', '20', '99', '600', '200,x', '2000'])('rejects %j', (text) => {
    expect(parseStatusList(text)).toBeNull();
  });
});

describe('checks', () => {
  it.each([
    ['status_range', { type: 'status_range', min: 200, max: 299 }],
    ['status_in', { type: 'status_in', statuses: [200] }],
    ['response_time_lt', { type: 'response_time_lt', maxMs: 500 }],
    ['body_contains', { type: 'body_contains', contains: '' }],
  ])('creates a default %s check', (type, want) => {
    expect(newCheck(type)).toEqual(want);
  });

  it('describes checks like the engine names them', () => {
    expect(describeCheck({ type: 'status_range', min: 200, max: 299 })).toBe('status 200–299');
    expect(describeCheck({ type: 'response_time_lt', maxMs: 300 })).toBe('response time < 300 ms');
    expect(describeCheck({ type: 'body_contains', contains: 'ok', name: 'custom' })).toBe('custom');
  });
});
