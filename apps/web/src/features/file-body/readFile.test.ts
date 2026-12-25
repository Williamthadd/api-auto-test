import { describe, expect, it } from 'vitest';
import { xlsxFile } from '../../test/xlsx';
import { MAX_FILE_BYTES } from './cells';
import { openFile } from './readFile';

describe('openFile', () => {
  it('reads a CSV file', async () => {
    const f = await openFile(new File(['email,n\na@example.test,1\n'], 'Shifts.CSV'));
    expect(f).toMatchObject({ name: 'Shifts.CSV', sheets: [], activeSheet: '' });
    expect(f.read('')).toMatchObject({
      columns: ['email', 'n'],
      rows: [{ row: 2, cells: ['a@example.test', '1'] }],
    });
  });

  it('reads the sheets of a workbook', async () => {
    const row = (n: number) => `<sheetData><row r="1"><c><v>${String(n)}</v></c></row></sheetData>`;
    const bytes = xlsxFile({
      sheets: [
        { name: 'One', xml: row(1) },
        { name: 'Two', xml: row(2) },
      ],
    });
    const f = await openFile(new File([bytes], 'book.xlsx'));
    expect(f.sheets).toEqual(['One', 'Two']);
    expect(f.read('Two').columns).toEqual(['2']);
  });

  it.each([
    ['old.xls', 'x', 'Only .xlsx and .csv files'],
    ['macro.xlsm', 'x', 'Only .xlsx and .csv files'],
    ['noextension', 'x', 'Only .xlsx and .csv files'],
    ['empty.csv', '', 'This file is empty'],
    ['renamed.csv', 'PK\u0003\u0004', 'Rename it to .xlsx'],
    ['fake.xlsx', 'a,b', 'damaged or is not a workbook'],
  ])('refuses %s', async (name, content, message) => {
    await expect(openFile(new File([content], name))).rejects.toThrow(message);
  });

  it('refuses a file over the limit without reading it', async () => {
    const big = new File(['x'], 'big.csv');
    Object.defineProperty(big, 'size', { value: MAX_FILE_BYTES + 1 });
    await expect(openFile(big)).rejects.toThrow('The limit is 10 MB');
  });
});
