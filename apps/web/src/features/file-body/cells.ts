/**
 * A value read from a file. It follows what openpyxl gives a Python script: a date
 * cell is a date and time, a time-only cell is a time, and an empty cell is null.
 */
export type Cell =
  | null
  | string
  | number
  | boolean
  /** "2026-11-16T08:00:00"; a date cell has the time 00:00:00. */
  | { kind: 'datetime'; iso: string }
  /** "08:00:00" */
  | { kind: 'time'; iso: string }
  /** A [h]:mm cell, which can be longer than a day. */
  | { kind: 'duration'; seconds: number }
  /** A whole number that JavaScript cannot hold exactly. */
  | { kind: 'integer'; digits: string };

/**
 * One row of a sheet as it was read. `row` is its number in the spreadsheet (the first is 1).
 * `cells` can have holes where the file has no cell.
 */
export interface RawRow {
  row: number;
  cells: Cell[];
}

/** Rows under a header row, ready for a script. */
export interface Table {
  headerRow: number;
  columns: string[];
  /** `cells` has one value for each column. */
  rows: RawRow[];
  /** What the user should know about how the file was read. */
  notices: string[];
}

/** A problem with the user's file, worded for the user. */
export class FileError extends Error {
  override name = 'FileError';
}

export const MAX_FILE_BYTES = 10 * 1024 * 1024;
export const MAX_ROWS = 50_000;
export const MAX_CELLS = 1_000_000;

const pad = (n: number) => String(n).padStart(2, '0');

/** Hours can pass 24: 26:30:00. */
export function durationText(seconds: number): string {
  const total = Math.round(Math.abs(seconds));
  const text = `${pad(Math.floor(total / 3600))}:${pad(Math.floor(total / 60) % 60)}:${pad(total % 60)}`;
  return seconds < 0 && total > 0 ? `-${text}` : text;
}

/** A cell as shown in the preview, and as used for a column name. */
export function cellText(cell: Cell | undefined): string {
  if (cell === null || cell === undefined) return '';
  if (typeof cell !== 'object') return String(cell);
  switch (cell.kind) {
    case 'datetime':
      return cell.iso.replace(/T00:00:00$/, '').replace('T', ' ');
    case 'time':
      return cell.iso;
    case 'duration':
      return durationText(cell.seconds);
    case 'integer':
      return cell.digits;
  }
}

export function isEmptyCell(cell: Cell | undefined): boolean {
  return (
    cell === null || cell === undefined || (typeof cell === 'string' && cell.trim().length === 0)
  );
}

/** 0 → "A", 26 → "AA". */
export function columnLetters(index: number): string {
  let out = '';
  for (let n = index + 1; n > 0; n = Math.floor((n - 1) / 26)) {
    out = String.fromCharCode(65 + ((n - 1) % 26)) + out;
  }
  return out;
}

/** "3 cells", "1 cell". */
export function count(n: number, one: string, many = `${one}s`): string {
  return `${n.toLocaleString('en-US')} ${n === 1 ? one : many}`;
}
