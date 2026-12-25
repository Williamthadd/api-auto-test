import { unzipSync } from 'fflate';
import { FileError, count, type Cell, type RawRow } from './cells';
import { attributes, scanXml } from './xml';

// Reads the cells of an .xlsx workbook: values only, as openpyxl gives them with
// data_only=True. Styles matter only to tell a date from a number, because the file
// stores both as numbers.

/** A small file can unpack to gigabytes, so the unpacked size is limited too. */
const MAX_PART_BYTES = 100 * 1024 * 1024;

export interface Workbook {
  sheets: string[];
  /** The sheet that was open when the file was saved. */
  active: string;
  read: (sheet: string) => { rows: RawRow[]; notices: string[] };
}

const DAMAGED =
  'This .xlsx file is damaged or is not a workbook. Open it in Excel and save it again.';

export function openXlsx(bytes: Uint8Array): Workbook {
  // The old .xls format and password-protected workbooks share this signature.
  if (bytes[0] === 0xd0 && bytes[1] === 0xcf) {
    throw new FileError(
      'This workbook is password-protected or in the old .xls format. Open it in Excel, remove the password, and save it as .xlsx.',
    );
  }
  const part = partReader(bytes);

  const root = [...relationships(part('_rels/.rels') ?? '', '').values()];
  const workbookPath = root.find((r) => r.type.endsWith('/officeDocument'))?.target;
  const path = workbookPath ?? 'xl/workbook.xml';
  const workbookXml = part(path);
  if (workbookXml === undefined) throw new FileError(DAMAGED);

  const folder = path.slice(0, path.lastIndexOf('/') + 1);
  const relsPath = `${folder}_rels/${path.slice(folder.length)}.rels`;
  const rels = relationships(part(relsPath) ?? '', folder);
  const byType = (type: string) => [...rels.values()].find((r) => r.type.endsWith(type))?.target;

  let date1904 = false;
  let activeTab = 0;
  const all: { name: string; path: string; hidden: boolean; tab: number }[] = [];
  let tab = 0;
  scanXml(workbookXml, {
    open: (name, raw) => {
      if (name === 'workbookPr') {
        date1904 = isTrue(attributes(raw).date1904);
      } else if (name === 'workbookView') {
        activeTab = Number(attributes(raw).activeTab ?? 0);
      } else if (name === 'sheet') {
        const a = attributes(raw);
        const rel = rels.get(a.id ?? '');
        // Chart sheets have no cells.
        if (rel?.type.endsWith('/worksheet')) {
          const hidden = a.state === 'hidden' || a.state === 'veryHidden';
          all.push({ name: a.name ?? '', path: rel.target, hidden, tab });
        }
        tab += 1;
      }
    },
  });
  const visible = all.filter((s) => !s.hidden);
  const sheets = visible.length > 0 ? visible : all;
  const first = sheets[0];
  if (!first) throw new FileError('This workbook has no worksheet.');

  let shared: string[] | undefined;
  let formats: CellFormat[] | undefined;
  return {
    sheets: sheets.map((s) => s.name),
    active: (sheets.find((s) => s.tab === activeTab) ?? first).name,
    read: (name) => {
      const sheet = sheets.find((s) => s.name === name);
      const xml = sheet && part(sheet.path);
      if (xml === undefined) throw new FileError(DAMAGED);
      shared ??= sharedStrings(
        part(byType('/sharedStrings') ?? `${folder}sharedStrings.xml`) ?? '',
      );
      formats ??= cellFormats(part(byType('/styles') ?? `${folder}styles.xml`) ?? '');
      return readSheet(xml, shared, formats, date1904);
    },
  };
}

const isTrue = (v: string | undefined) => v === '1' || v === 'true';

/** Unpacks one file of the zip at a time. Names are matched without case, as Excel does. */
function partReader(bytes: Uint8Array): (path: string) => string | undefined {
  return (path) => {
    const wanted = path.toLowerCase();
    const large: string[] = [];
    let files: Record<string, Uint8Array>;
    try {
      files = unzipSync(bytes, {
        filter: (f) => {
          if (f.name.replace(/^\//, '').toLowerCase() !== wanted) return false;
          if (f.originalSize <= MAX_PART_BYTES) return true;
          large.push(f.name);
          return false;
        },
      });
    } catch {
      throw new FileError(DAMAGED);
    }
    if (large.length > 0) {
      throw new FileError('This workbook is too large when unpacked. Split it into smaller files.');
    }
    const data = Object.values(files)[0];
    return data === undefined ? undefined : new TextDecoder().decode(data);
  };
}

function relationships(xml: string, folder: string): Map<string, { type: string; target: string }> {
  const out = new Map<string, { type: string; target: string }>();
  scanXml(xml, {
    open: (name, raw) => {
      if (name !== 'Relationship') return;
      const a = attributes(raw);
      const target = a.Target ?? '';
      out.set(a.Id ?? '', {
        type: a.Type ?? '',
        target: target.startsWith('/') ? target.slice(1) : joinPath(folder, target),
      });
    },
  });
  return out;
}

function joinPath(folder: string, target: string): string {
  const out: string[] = [];
  for (const p of `${folder}${target}`.split('/')) {
    if (p === '..') out.pop();
    else if (p !== '.' && p !== '') out.push(p);
  }
  return out.join('/');
}

/** Excel writes characters that XML cannot hold as _x000D_. */
function unescapeText(text: string): string {
  return text.replace(/_x([0-9a-f]{4})_/gi, (_, hex: string) =>
    String.fromCharCode(parseInt(hex, 16)),
  );
}

function sharedStrings(xml: string): string[] {
  const out: string[] = [];
  let text = '';
  let inText = false;
  let phonetic = false; // reading hints for Japanese, not part of the text
  scanXml(xml, {
    open: (name) => {
      if (name === 'si') text = '';
      else if (name === 'rPh') phonetic = true;
      else if (name === 't') inText = !phonetic;
    },
    close: (name) => {
      if (name === 'si') out.push(unescapeText(text));
      else if (name === 'rPh') phonetic = false;
      else if (name === 't') inText = false;
    },
    text: (t) => {
      if (inText) text += t;
    },
  });
  return out;
}

type CellFormat = 'number' | 'date' | 'duration';

/** The built-in formats that have no text in the file. 27–36 and 50–58 are East Asian dates. */
function builtInFormat(id: number): CellFormat {
  if (id === 46) return 'duration';
  const date =
    (id >= 14 && id <= 22) ||
    (id >= 27 && id <= 36) ||
    (id >= 45 && id <= 47) ||
    (id >= 50 && id <= 58);
  return date ? 'date' : 'number';
}

/** The same rules as openpyxl: look for date letters outside quotes, colors and locales. */
export function formatOf(code: string): CellFormat {
  const first = code.split(';')[0] ?? '';
  if (/\[hh?\](:mm(:ss(\.0*)?)?)?|\[mm?\](:ss(\.0*)?)?|\[ss?\](\.0*)?/i.test(first)) {
    return 'duration';
  }
  const plain = first.replace(/".*?"|\[(?!hh?\]|mm?\]|ss?\])[^\]]*\]/gi, '');
  return /(?<![_\\])[dmhys]/i.test(plain) ? 'date' : 'number';
}

/** What each cell style shows, by style index. */
function cellFormats(xml: string): CellFormat[] {
  const custom = new Map<number, CellFormat>();
  const out: CellFormat[] = [];
  let inCells = false;
  scanXml(xml, {
    open: (name, raw) => {
      if (name === 'cellXfs') {
        inCells = true;
      } else if (name === 'numFmt') {
        const a = attributes(raw);
        custom.set(Number(a.numFmtId), formatOf(a.formatCode ?? ''));
      } else if (name === 'xf' && inCells) {
        const id = Number(attributes(raw).numFmtId ?? 0);
        out.push(custom.get(id) ?? builtInFormat(id));
      }
    },
    close: (name) => {
      if (name === 'cellXfs') inCells = false;
    },
  });
  return out;
}

const DAY_MS = 86_400_000;
const LAST_MS = Date.UTC(10_000, 0, 1); // Excel knows no date after 9999-12-31

const isoText = (ms: number) => new Date(ms).toISOString().replace(/(\.000)?Z$/, '');

/** A date in a workbook is a number of days. Returns null when the number is not a date. */
export function fromSerial(value: number, date1904: boolean): Cell {
  if (value < 0) return null;
  let day = Math.floor(value);
  const ms = Math.round((value - day) * DAY_MS);
  if (day === 0 && ms < DAY_MS) return { kind: 'time', iso: isoText(ms).slice(11) };
  // Excel believes that 1900 was a leap year.
  if (day < 60 && !date1904) day += 1;
  const epoch = date1904 ? Date.UTC(1904, 0, 1) : Date.UTC(1899, 11, 30);
  const at = epoch + day * DAY_MS + ms;
  return at < LAST_MS ? { kind: 'datetime', iso: isoText(at) } : null;
}

function fromDays(value: number): Cell {
  const ms = Math.round(value * DAY_MS);
  return Math.abs(ms) < LAST_MS ? { kind: 'duration', seconds: ms / 1000 } : null;
}

function fromIso(text: string): Cell {
  const m = /^(\d{4}-\d\d-\d\d)?T?(\d\d:\d\d(?::\d\d(?:\.\d+)?)?)?/.exec(text.trim());
  const [, date, clock] = m ?? [];
  const time = clock === undefined ? '00:00:00' : clock.length === 5 ? `${clock}:00` : clock;
  if (date !== undefined) return { kind: 'datetime', iso: `${date}T${time}` };
  return clock === undefined ? text : { kind: 'time', iso: time };
}

function columnIndex(ref: string): number {
  let n = 0;
  for (let i = 0; i < ref.length; i += 1) {
    const c = ref.charCodeAt(i) & ~32; // upper case
    if (c < 65 || c > 90) break;
    n = n * 26 + (c - 64);
  }
  return n - 1;
}

function readSheet(
  xml: string,
  shared: readonly string[],
  formats: readonly CellFormat[],
  date1904: boolean,
): { rows: RawRow[]; notices: string[] } {
  const rows: RawRow[] = [];
  const found = { formulas: 0, errors: 0, dates: 0, hidden: 0, merged: false };
  let inData = false;
  let current: RawRow | undefined;
  let row = 0;
  let column = -1;
  let type = '';
  let format: CellFormat = 'number';
  let formula = false;
  let collecting = false;
  let phonetic = false;
  let text: string | undefined;

  const value = (): Cell => {
    if (text === undefined) {
      if (formula) found.formulas += 1;
      return null;
    }
    switch (type) {
      case 's':
        return shared[Number(text)] ?? null;
      case 'str':
      case 'inlineStr':
        return unescapeText(text);
      case 'b':
        return isTrue(text.trim());
      case 'e':
        found.errors += 1;
        return text;
      case 'd':
        return fromIso(text);
    }
    const digits = text.trim();
    if (digits === '') return null;
    const n = Number(digits);
    if (!Number.isFinite(n)) return digits;
    if (format !== 'number') {
      const date = format === 'date' ? fromSerial(n, date1904) : fromDays(n);
      if (date !== null) return date;
      found.dates += 1;
    }
    return /^-?\d+$/.test(digits) && !Number.isSafeInteger(n) ? { kind: 'integer', digits } : n;
  };

  scanXml(xml, {
    open: (name, raw) => {
      if (name === 'sheetData') inData = true;
      if (name === 'mergeCell') found.merged = true;
      if (!inData) return;
      switch (name) {
        case 'row': {
          const a = attributes(raw);
          row = a.r === undefined ? row + 1 : Number(a.r);
          column = -1;
          current = { row, cells: [] };
          rows.push(current);
          if (isTrue(a.hidden)) found.hidden += 1;
          break;
        }
        case 'c': {
          const a = attributes(raw);
          column = a.r === undefined ? column + 1 : columnIndex(a.r);
          type = a.t ?? 'n';
          format = formats[Number(a.s ?? 0)] ?? 'number';
          formula = false;
          text = undefined;
          break;
        }
        case 'f':
          formula = true;
          break;
        case 'rPh':
          phonetic = true;
          break;
        case 'v':
        case 't':
          collecting = !phonetic;
          if (collecting) text ??= '';
          break;
      }
    },
    close: (name) => {
      if (name === 'sheetData') inData = false;
      else if (name === 'rPh') phonetic = false;
      else if (name === 'v' || name === 't') collecting = false;
      else if (name === 'c' && inData && current && column >= 0) {
        const v = value();
        if (v === null) return;
        current.cells[column] = v; // leaves holes: a cell in column XFD must not cost 16,383 more
      }
    },
    text: (t) => {
      if (collecting) text = (text ?? '') + t;
    },
  });

  const notices: string[] = [];
  if (found.formulas > 0) {
    notices.push(
      `${count(found.formulas, 'formula has', 'formulas have')} no saved result and will be empty. Open the file in Excel and save it to fix this.`,
    );
  }
  if (found.errors > 0) {
    notices.push(
      `${count(found.errors, 'cell contains', 'cells contain')} an Excel error such as #N/A. The script gets it as text.`,
    );
  }
  if (found.dates > 0) {
    notices.push(
      `${count(found.dates, 'cell is', 'cells are')} formatted as a date or time but the value is not one. The script gets the number.`,
    );
  }
  if (found.hidden > 0) {
    notices.push(
      `${count(found.hidden, 'row is', 'rows are')} hidden in the workbook (by a filter, for example) and included here.`,
    );
  }
  if (found.merged) {
    notices.push('This sheet has merged cells. Only the first cell of each has the value.');
  }
  return { rows, notices };
}
