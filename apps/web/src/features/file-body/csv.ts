import { FileError, type RawRow } from './cells';

const DELIMITERS = [',', ';', '\t', '|'] as const;

/** Decodes a text file. Excel on Windows often saves CSV files in an older encoding. */
export function decodeText(bytes: Uint8Array): { text: string; notice?: string } {
  // A TextDecoder removes the byte order mark of its own encoding.
  if (bytes[0] === 0xff && bytes[1] === 0xfe) {
    return { text: new TextDecoder('utf-16le').decode(bytes) };
  }
  if (bytes[0] === 0xfe && bytes[1] === 0xff) {
    return { text: new TextDecoder('utf-16be').decode(bytes) };
  }
  let text: string;
  let notice: string | undefined;
  try {
    text = new TextDecoder('utf-8', { fatal: true }).decode(bytes);
  } catch {
    text = new TextDecoder('windows-1252').decode(bytes);
    notice =
      'This file is not UTF-8, so it was read as Windows-1252. If letters look wrong, save it again as “CSV UTF-8”.';
  }
  if (text.includes('\0')) throw new FileError('This is not a text file, so it cannot be a CSV.');
  return notice === undefined ? { text } : { text, notice };
}

/**
 * Splits CSV text into records (RFC 4180, and the same leniency as Python's csv module).
 * `limit` stops early, for looking at the start of a file.
 */
export function parseCsv(text: string, delimiter: string, limit = Infinity): RawRow[] {
  const out: RawRow[] = [];
  const n = text.length;
  let i = 0;
  let row = 0;
  while (i < n && out.length < limit) {
    row += 1;
    const cells: string[] = [];
    let endOfRecord = false;
    while (!endOfRecord) {
      let value = '';
      if (text[i] === '"') {
        i += 1;
        for (;;) {
          const close = text.indexOf('"', i);
          if (close === -1) {
            throw new FileError(
              `Row ${String(row)} has a quote (") that is never closed, so the rest of the file cannot be read.`,
            );
          }
          value += text.slice(i, close);
          i = close + 1;
          if (text[i] !== '"') break;
          value += '"';
          i += 1;
        }
      }
      const start = i;
      while (i < n && text[i] !== delimiter && text[i] !== '\n' && text[i] !== '\r') i += 1;
      cells.push(value + text.slice(start, i));
      if (text[i] === delimiter) {
        i += 1;
      } else {
        i += text[i] === '\r' && text[i + 1] === '\n' ? 2 : 1;
        endOfRecord = true;
      }
    }
    out.push({ row, cells });
  }
  return out;
}

/** Picks the character that splits the first records into the most even columns. */
export function detectDelimiter(text: string): string {
  let best = { delimiter: ',', even: 0, width: 1 };
  for (const delimiter of DELIMITERS) {
    let records: RawRow[];
    try {
      records = parseCsv(text, delimiter, 20).filter((r) => r.cells.some((c) => c !== ''));
    } catch {
      continue; // quotes only line up with the right delimiter
    }
    const width = records[0]?.cells.length ?? 1;
    if (width < 2) continue;
    const even = records.filter((r) => r.cells.length === width).length / records.length;
    if (even > best.even || (even === best.even && width > best.width)) {
      best = { delimiter, even, width };
    }
  }
  return best.delimiter;
}

/** Reads a CSV file. Every cell is text, as with Python's csv.DictReader. */
export function readCsv(bytes: Uint8Array): { rows: RawRow[]; notices: string[] } {
  const { text, notice } = decodeText(bytes);
  const notices = notice === undefined ? [] : [notice];
  // Excel's own hint, which it hides: the header under it is row 1.
  const hint = /^sep=(.)(\r\n|\r|\n)/i.exec(text);
  const body = hint ? text.slice(hint[0].length) : text;
  return { rows: parseCsv(body, hint?.[1] ?? detectDelimiter(body)), notices };
}
