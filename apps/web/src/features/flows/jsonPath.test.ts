import { describe, expect, it } from 'vitest';
import { jsonFieldNames, parseForDisplay, pathOf, validJSONPath } from './jsonPath';

describe('pathOf', () => {
  it.each([
    [[], '$'],
    [['data', 0, 'id'], '$.data[0].id'],
    [['x-request-id'], '$.x-request-id'],
    [['first name', 'a.b'], "$['first name']['a.b']"],
    [['1st'], "$['1st']"],
  ])('%j is %s', (keys, want) => {
    expect(pathOf(keys)).toBe(want);
    expect(validJSONPath(want)).toBe(true);
  });

  it('has no path for a name the engine cannot read', () => {
    expect(pathOf(["it's"])).toBeNull();
    expect(pathOf(['a\\b'])).toBeNull();
  });
});

describe('validJSONPath', () => {
  it.each(['data.id', '$.', '$..id', '$.items[*]', '$.a b', ''])('refuses %j', (p) => {
    expect(validJSONPath(p)).toBe(false);
  });
});

describe('parseForDisplay', () => {
  it('does not round 64-bit ids', () => {
    const v = parseForDisplay('{"id":9007199254740993,"n":1.5}')?.value as Record<string, unknown>;
    expect(String(v.id)).toBe('9007199254740993');
    expect(v.n).toBe(1.5);
  });

  it('is undefined for text that is not JSON', () => {
    expect(parseForDisplay('<html>')).toBeUndefined();
  });
});

describe('jsonFieldNames', () => {
  it('lists the fields of a body, also with unquoted templates', () => {
    expect(
      jsonFieldNames('{"id": {{caseId}}, "user": {"name": "{{who}}"}, "tags": ["a"], "a b": 1}'),
    ).toEqual(['id', 'user.name', 'tags[0]', "$['a b']"]);
  });

  it('is empty for anything else', () => {
    expect(jsonFieldNames('a=b')).toEqual([]);
    expect(jsonFieldNames('"text"')).toEqual([]);
  });
});
