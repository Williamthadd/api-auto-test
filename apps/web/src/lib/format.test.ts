import { describe, expect, it } from 'vitest';
import { prettyBody } from './format';

describe('prettyBody', () => {
  it('keeps numbers exactly as written', () => {
    const body = '{"id":1234567890123456789,"rate":1.10,"big":1e400,"neg":-0}';
    expect(prettyBody(body)).toBe(
      '{\n  "id": 1234567890123456789,\n  "rate": 1.10,\n  "big": 1e400,\n  "neg": -0\n}',
    );
  });

  it.each([
    '{"a":[1,{"b":null}],"c":{},"d":[],"e":[[]],"f":"x: {y}, [z] \\" \\\\","g":true}',
    ' [ ] ',
    '"text"',
    '12',
    '{"a":"\\u003cb\\u003e \\u00e9 \\n"}',
    '[{"a":1},{"a":2}]',
  ])('lays out %s like JSON.stringify', (body) => {
    expect(prettyBody(body)).toBe(JSON.stringify(JSON.parse(body), null, 2));
  });

  it('keeps the order of fields and repeated names', () => {
    expect(prettyBody('{"10":1,"2":2,"2":3}')).toBe('{\n  "10": 1,\n  "2": 2,\n  "2": 3\n}');
  });

  it('returns anything else unchanged', () => {
    for (const text of ['', '{"a":', '<p>', '{"id": {{caseId}}}'])
      expect(prettyBody(text)).toBe(text);
  });
});
