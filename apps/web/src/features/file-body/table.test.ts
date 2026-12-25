import { describe, expect, it } from 'vitest';
import { MAX_ROWS, cellText, columnLetters, durationText, type RawRow } from './cells';
import { buildTable } from './table';

const raw = (...rows: RawRow['cells'][]): RawRow[] =>
  rows.map((cells, i) => ({ row: i + 1, cells }));

describe('buildTable', () => {
  it('uses the first row with data as the header and keeps spreadsheet row numbers', () => {
    const t = buildTable(
      raw([], [null, ' '], [' email ', 'n'], ['a@example.test', 1], [null, ''], ['b', 2]),
    );
    expect(t.headerRow).toBe(3);
    expect(t.columns).toEqual(['email', 'n']);
    expect(t.rows).toEqual([
      { row: 4, cells: ['a@example.test', 1] },
      { row: 6, cells: ['b', 2] },
    ]);
    expect(t.notices).toEqual([]);
  });

  it('can start from another header row', () => {
    const t = buildTable(raw(['Report of November'], ['email'], ['a']), 2);
    expect(t.columns).toEqual(['email']);
    expect(t.rows).toEqual([{ row: 3, cells: ['a'] }]);
    expect(() => buildTable(raw(['x'], [null], ['y']), 2)).toThrow('Row 2 is empty');
  });

  it('gives a value to every column and drops columns that are fully empty', () => {
    const sparse: RawRow['cells'] = [];
    sparse[4] = 'far';
    const t = buildTable(raw(['a', null, 'c', ''], ['1'], sparse));
    expect(t.columns).toEqual(['a', 'c', 'column_E']);
    expect(t.rows.map((r) => r.cells)).toEqual([
      ['1', null, null],
      [null, null, 'far'],
    ]);
    expect(t.notices[0]).toContain('1 column has data but no name in the header row: column_E');
  });

  it('makes column names unique, and keeps _row for the row number', () => {
    const t = buildTable(raw(['a', 'a', '_row', 'a_2'], [1, 2, 3, 4]));
    expect(t.columns).toEqual(['a', 'a_2', '_row_2', 'a_2_2']);
    expect(t.notices[0]).toContain('“a” → “a_2”');
  });

  it('refuses an empty sheet and too many rows', () => {
    expect(() => buildTable([])).toThrow('no data');
    const many = Array.from({ length: MAX_ROWS + 2 }, (_, i) => ({ row: i + 1, cells: ['x'] }));
    expect(() => buildTable(many)).toThrow('The limit is 50,000 rows');
  });

  it('accepts a header without rows', () => {
    expect(buildTable(raw(['a'])).rows).toEqual([]);
  });
});

describe('cell text', () => {
  it.each([
    [null, ''],
    [true, 'true'],
    [0.5, '0.5'],
    [{ kind: 'datetime', iso: '2026-11-16T00:00:00' } as const, '2026-11-16'],
    [{ kind: 'datetime', iso: '2026-11-16T08:30:00' } as const, '2026-11-16 08:30:00'],
    [{ kind: 'time', iso: '08:00:00' } as const, '08:00:00'],
    [{ kind: 'duration', seconds: 95_400 } as const, '26:30:00'],
    [{ kind: 'integer', digits: '12345678901234567890' } as const, '12345678901234567890'],
  ])('%j', (cell, want) => {
    expect(cellText(cell)).toBe(want);
  });

  it('shows negative durations and column letters', () => {
    expect(durationText(-90)).toBe('-00:01:30');
    expect([0, 25, 26, 701, 702].map(columnLetters)).toEqual(['A', 'Z', 'AA', 'ZZ', 'AAA']);
  });
});
