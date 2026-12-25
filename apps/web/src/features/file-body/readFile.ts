import { FileError, MAX_FILE_BYTES, type RawRow, type Table } from './cells';
import { readCsv } from './csv';
import { buildTable } from './table';
import { openXlsx } from './xlsx';

/** A file that was read. It stays in the browser: only the bodies made from it are sent. */
export interface OpenedFile {
  name: string;
  size: number;
  /** Worksheet names; empty for a CSV file. */
  sheets: string[];
  activeSheet: string;
  /** The rows of a sheet under its header row (default: the first row with data). */
  read: (sheet: string, headerRow?: number) => Table;
}

export const ACCEPTED_FILES = '.xlsx,.csv';

export async function openFile(file: File): Promise<OpenedFile> {
  const extension = /\.([^.]+)$/.exec(file.name)?.[1]?.toLowerCase();
  if (extension !== 'xlsx' && extension !== 'csv') {
    throw new FileError(
      'Only .xlsx and .csv files can be used. In Excel or Google Sheets, save or download the sheet in one of these formats.',
    );
  }
  if (file.size === 0) throw new FileError('This file is empty.');
  if (file.size > MAX_FILE_BYTES) {
    throw new FileError(
      `This file is ${(file.size / 1024 / 1024).toFixed(1)} MB. The limit is ${String(MAX_FILE_BYTES / 1024 / 1024)} MB: split it into smaller files.`,
    );
  }
  const bytes = new Uint8Array(await file.arrayBuffer());
  const zipped = bytes[0] === 0x50 && bytes[1] === 0x4b;

  const cache = new Map<string, { rows: RawRow[]; notices: string[] }>();
  const reader = (load: (sheet: string) => { rows: RawRow[]; notices: string[] }) => {
    return (sheet: string, headerRow?: number): Table => {
      let raw = cache.get(sheet);
      if (!raw) {
        raw = load(sheet);
        cache.set(sheet, raw);
      }
      const table = buildTable(raw.rows, headerRow);
      return { ...table, notices: [...raw.notices, ...table.notices] };
    };
  };

  if (extension === 'csv') {
    if (zipped) {
      throw new FileError('This is a workbook with a .csv name. Rename it to .xlsx and try again.');
    }
    return {
      name: file.name,
      size: file.size,
      sheets: [],
      activeSheet: '',
      read: reader(() => readCsv(bytes)),
    };
  }
  const book = openXlsx(bytes);
  return {
    name: file.name,
    size: file.size,
    sheets: book.sheets,
    activeSheet: book.active,
    read: reader(book.read),
  };
}
