// @vitest-environment node
import { describe, expect, it } from 'vitest';
import { xlsxFile } from '../../test/xlsx';
import type { Cell } from './cells';
import { formatOf, fromSerial, openXlsx } from './xlsx';

const sheet = (rows: string, extra = '') => `<sheetData>${rows}</sheetData>${extra}`;

/** Reads the cells of the first row of a one-sheet workbook. */
function firstRow(rowXml: string, options: Partial<Parameters<typeof xlsxFile>[0]> = {}): Cell[] {
  const file = xlsxFile({
    sheets: [{ name: 'S', xml: sheet(`<row r="1">${rowXml}</row>`) }],
    ...options,
  });
  return openXlsx(file).read('S').rows[0]?.cells ?? [];
}

describe('openXlsx', () => {
  it('lists the visible worksheets and the one that was open', () => {
    const book = openXlsx(
      xlsxFile({
        workbook: '<bookViews><workbookView activeTab="2"/></bookViews>',
        sheets: [
          { name: 'Shifts &amp; more', xml: sheet('') },
          { name: 'Lists', xml: sheet(''), state: 'hidden' },
          { name: 'Second', xml: sheet('') },
        ],
      }),
    );
    expect(book.sheets).toEqual(['Shifts & more', 'Second']);
    expect(book.active).toBe('Second');
  });

  it('reads every type of cell', () => {
    expect(
      firstRow(
        '<c r="A1" t="s"><v>0</v></c><c r="B1"><v>45.899999999999999</v></c><c r="C1" t="b"><v>1</v></c>' +
          '<c r="D1" t="str"><f>A1&amp;"x"</f><v>made x</v></c><c r="E1" t="inlineStr"><is><t>in </t><t>line</t></is></c>' +
          '<c r="F1" t="e"><v>#N/A</v></c><c r="H1"><v>12345678901234567890</v></c><c r="I1" s="1"/>' +
          '<c r="J1" t="d"><v>2026-11-16T08:00</v></c>',
        { strings: ['<t>text</t>'] },
      ),
    ).toEqual([
      'text',
      45.9,
      true,
      'made x',
      'in line',
      '#N/A',
      undefined,
      { kind: 'integer', digits: '12345678901234567890' },
      undefined,
      { kind: 'datetime', iso: '2026-11-16T08:00:00' },
    ]);
  });

  it('joins formatted text, skips reading hints, and decodes escapes', () => {
    const strings = [
      '<r><t>bold </t></r><r><rPr><b/></rPr><t xml:space="preserve">and plain</t></r>',
      '<t>東京</t><rPh sb="0" eb="2"><t>トウキョウ</t></rPh>',
      '<t>a &lt;b&gt; &amp;amp; &#233;&#x1F600; line_x000D_\r\nnext _x005F_x0041_</t>',
      '<t><![CDATA[<raw> & text]]></t>',
      '<t/>',
    ];
    const row = strings.map((_, i) => `<c t="s"><v>${String(i)}</v></c>`).join('');
    expect(firstRow(row, { strings })).toEqual([
      'bold and plain',
      '東京',
      'a <b> &amp; é😀 line\r\nnext _x0041_',
      '<raw> & text',
      '',
    ]);
  });

  it('tells dates, times and durations from numbers by their format', () => {
    const styles =
      '<numFmts><numFmt numFmtId="164" formatCode="yyyy\\-mm\\-dd"/><numFmt numFmtId="165" formatCode="[h]:mm"/>' +
      '<numFmt numFmtId="166" formatCode="0 &quot;days&quot;"/></numFmts>' +
      '<cellStyleXfs><xf numFmtId="14"/></cellStyleXfs>' +
      '<cellXfs><xf numFmtId="0"/><xf numFmtId="14"/><xf numFmtId="164"/><xf numFmtId="20"/><xf numFmtId="165"/><xf numFmtId="166"/></cellXfs>';
    const row =
      '<c><v>46342</v></c><c s="1"><v>46342</v></c><c s="2"><v>46342.708333333336</v></c>' +
      '<c s="3"><v>0.33333333333333331</v></c><c s="4"><v>1.1041666666666667</v></c><c s="5"><v>3</v></c><c s="1"><v>-5</v></c>';
    expect(firstRow(row, { styles })).toEqual([
      46342,
      { kind: 'datetime', iso: '2026-11-16T00:00:00' },
      { kind: 'datetime', iso: '2026-11-16T17:00:00' },
      { kind: 'time', iso: '08:00:00' },
      { kind: 'duration', seconds: 95_400 },
      3,
      -5,
    ]);
  });

  it('follows the 1904 date system of old Mac workbooks', () => {
    expect(
      firstRow('<c s="1"><v>44880</v></c>', {
        workbook: '<workbookPr date1904="1"/>',
        styles: '<cellXfs><xf numFmtId="0"/><xf numFmtId="14"/></cellXfs>',
      }),
    ).toEqual([{ kind: 'datetime', iso: '2026-11-16T00:00:00' }]);
  });

  it('reads files with namespace prefixes and without cell addresses', () => {
    const file = xlsxFile({
      sheets: [
        {
          name: 'S',
          xml: '<x:sheetData><x:row><x:c><x:v>1</x:v></x:c><x:c><x:v>2</x:v></x:c></x:row><x:row r="5"><x:c r="b5"><x:v>3</x:v></x:c></x:row></x:sheetData>',
        },
      ],
    });
    const { rows } = openXlsx(file).read('S');
    expect(rows.map((r) => r.row)).toEqual([1, 5]);
    expect(rows[0]?.cells).toEqual([1, 2]);
    expect(rows[1]?.cells[1]).toBe(3);
  });

  it('says what the user should know about the sheet', () => {
    const file = xlsxFile({
      sheets: [
        {
          name: 'S',
          xml: sheet(
            '<row r="1"><c><f>1+1</f></c><c><f>1+1</f><v>2</v></c><c t="e"><v>#REF!</v></c></row><row r="2" hidden="1"><c><v>1</v></c></row>',
            '<mergeCells count="1"><mergeCell ref="A1:B1"/></mergeCells><extLst><f>ignored</f></extLst>',
          ),
        },
      ],
    });
    const { notices } = openXlsx(file).read('S');
    expect(notices.join('\n')).toMatch(
      /1 formula has no saved result[\s\S]*1 cell contains an Excel error[\s\S]*1 row is hidden[\s\S]*merged cells/,
    );
  });

  it('explains files that it cannot read', () => {
    expect(() => openXlsx(new Uint8Array([0xd0, 0xcf, 0x11, 0xe0]))).toThrow('password-protected');
    expect(() => openXlsx(new TextEncoder().encode('<html>not a workbook'))).toThrow('damaged');
    expect(() => openXlsx(xlsxFile({ sheets: [] }))).toThrow('no worksheet');
    const cut = xlsxFile({ sheets: [{ name: 'S', xml: '<sheetData><row r="1"' }] });
    expect(() => openXlsx(cut).read('S')).toThrow('damaged');
  });

  it('refuses a document type, so entities cannot expand without end', () => {
    const file = xlsxFile({
      sheets: [{ name: 'S', xml: '<!DOCTYPE x [<!ENTITY a "aaaa">]><sheetData/>' }],
    });
    expect(() => openXlsx(file).read('S')).toThrow('damaged');
  });
});

describe('number formats', () => {
  it.each([
    ['General', 'number'],
    ['0 "days"', 'number'],
    ['[Red]0.00', 'number'],
    ['[$Rp-421]#,##0', 'number'],
    ['\\d0', 'number'],
    ['0;[Red]"d"', 'number'],
    ['[$-409]d mmm', 'date'],
    ['h:mm AM/PM', 'date'],
    ['[mm]:ss', 'duration'],
  ])('%s is a %s', (code, want) => {
    expect(formatOf(code)).toBe(want);
  });

  it.each([
    [0, { kind: 'time', iso: '00:00:00' }],
    [0.999988425925926, { kind: 'time', iso: '23:59:59' }],
    [1, { kind: 'datetime', iso: '1900-01-01T00:00:00' }],
    [61, { kind: 'datetime', iso: '1900-03-01T00:00:00' }],
    [45000.000005, { kind: 'datetime', iso: '2023-03-15T00:00:00.432' }],
    [3_000_000, null],
  ])('day %d', (value, want) => {
    expect(fromSerial(value, false)).toEqual(want);
  });
});
