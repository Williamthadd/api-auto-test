import { describe, expect, it } from 'vitest';
import { decodeText, detectDelimiter, parseCsv, readCsv } from './csv';

const bytes = (text: string) => new TextEncoder().encode(text);
const cells = (text: string, delimiter = ',') => parseCsv(text, delimiter).map((r) => r.cells);

describe('parseCsv', () => {
  it.each([
    [
      'plain',
      'a,b\n1,2\n',
      [
        ['a', 'b'],
        ['1', '2'],
      ],
    ],
    [
      'no newline at the end',
      'a,b\n1,2',
      [
        ['a', 'b'],
        ['1', '2'],
      ],
    ],
    ['Windows and old Mac newlines', 'a\r\nb\rc', [['a'], ['b'], ['c']]],
    [
      'empty fields',
      ',\nx,',
      [
        ['', ''],
        ['x', ''],
      ],
    ],
    ['quotes', '"a,b","say ""hi""",c', [['a,b', 'say "hi"', 'c']]],
    [
      'a newline inside quotes',
      '"a\nb",c\nd,e',
      [
        ['a\nb', 'c'],
        ['d', 'e'],
      ],
    ],
    ['a quote inside plain text', '5" pipe,x', [['5" pipe', 'x']]],
    ['text after a closing quote', '"a"b,c', [['ab', 'c']]],
    ['spaces are kept', ' a , b', [[' a ', ' b']]],
    ['an empty file', '', []],
  ])('%s', (_, text, want) => {
    expect(cells(text)).toEqual(want);
  });

  it('numbers rows like a spreadsheet: blank lines count, a multi-line cell is one row', () => {
    const rows = parseCsv('h\n"a\nb"\n\nc\n', ',');
    expect(rows.map((r) => [r.row, r.cells])).toEqual([
      [1, ['h']],
      [2, ['a\nb']],
      [3, ['']],
      [4, ['c']],
    ]);
  });

  it('refuses a quote that is never closed instead of swallowing the rest', () => {
    expect(() => parseCsv('a,b\n1,"2\n3,4\n', ',')).toThrow(
      'Row 2 has a quote (") that is never closed',
    );
  });
});

describe('detectDelimiter', () => {
  it.each([
    ['a,b,c\n1,2,3', ','],
    ['a;b;c\n1,5;2,5;3', ';'],
    ['a\tb\n1\t2', '\t'],
    ['a|b|c\n1|2|3', '|'],
    ['name;note\nx;"a, b, c, d"\ny;z', ';'],
    ['email\na@example.test\n', ','],
  ])('%j', (text, want) => {
    expect(detectDelimiter(text)).toBe(want);
  });
});

describe('decodeText', () => {
  it('removes the UTF-8 byte order mark that Excel writes', () => {
    expect(decodeText(new Uint8Array([0xef, 0xbb, 0xbf, 0x61]))).toEqual({ text: 'a' });
  });

  it('reads UTF-16 in both byte orders', () => {
    expect(decodeText(new Uint8Array([0xff, 0xfe, 0x61, 0, 0xe9, 0]))).toEqual({ text: 'aé' });
    expect(decodeText(new Uint8Array([0xfe, 0xff, 0, 0x61]))).toEqual({ text: 'a' });
  });

  it('falls back to Windows-1252 and says so', () => {
    const out = decodeText(new Uint8Array([0x63, 0x61, 0x66, 0xe9]));
    expect(out.text).toBe('café');
    expect(out.notice).toContain('not UTF-8');
  });

  it('refuses a file that is not text', () => {
    expect(() => decodeText(new Uint8Array([0x61, 0, 0, 0x62]))).toThrow('not a text file');
  });
});

describe('readCsv', () => {
  it('follows the sep= hint and does not count it as a row', () => {
    expect(readCsv(bytes('sep=;\r\na;b,c\r\n1;2')).rows).toEqual([
      { row: 1, cells: ['a', 'b,c'] },
      { row: 2, cells: ['1', '2'] },
    ]);
  });

  it('keeps every value as text', () => {
    expect(readCsv(bytes('id,ok\n007,true')).rows[1]?.cells).toEqual(['007', 'true']);
  });
});
