import { describe, expect, it } from 'vitest';
import { composeUrl, splitUrl } from './url';

const kv = (key: string, value: string, enabled = true) => ({ key, value, enabled });

describe('composeUrl', () => {
  it('appends the enabled params before any fragment', () => {
    const params = [kv('page', '1'), kv('off', 'x', false), kv('q', 'a b'), kv('flag', '')];
    expect(composeUrl('{{baseUrl}}/echo#top', params)).toBe(
      '{{baseUrl}}/echo?page=1&q=a b&flag#top',
    );
  });

  it('extends a query already in the URL', () => {
    expect(composeUrl('/a?x=1', [kv('y', '2')])).toBe('/a?x=1&y=2');
  });
});

describe('splitUrl', () => {
  it('moves the query into params and keeps disabled rows in place', () => {
    const old = [kv('page', '1'), kv('off', 'x', false), kv('limit', '10')];
    expect(splitUrl('{{baseUrl}}/echo?page=2&q=a+b%20c', old)).toEqual({
      url: '{{baseUrl}}/echo',
      queryParams: [kv('page', '2'), kv('off', 'x', false), kv('q', 'a b c')],
    });
  });

  it('round-trips characters that would otherwise split the query', () => {
    const params = [kv('a=b', 'c&d#e+f%41={{token}}')];
    expect(splitUrl(composeUrl('/x', params), params)).toEqual({ url: '/x', queryParams: params });
  });

  it('keeps a malformed escape as written', () => {
    expect(splitUrl('/x?a=100%', []).queryParams).toEqual([kv('a', '100%')]);
  });
});
