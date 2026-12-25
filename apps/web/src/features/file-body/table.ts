import {
  FileError,
  MAX_CELLS,
  MAX_ROWS,
  cellText,
  columnLetters,
  count,
  isEmptyCell,
  type RawRow,
  type Table,
} from './cells';

/** The key that holds a row's number, next to its columns. */
export const ROW_KEY = '_row';

const isEmptyRow = (r: RawRow) => r.cells.every(isEmptyCell);

/**
 * Splits rows into a header and the data under it. The header is the first row that is
 * not empty, unless `headerRow` names another one.
 */
export function buildTable(raw: readonly RawRow[], headerRow?: number): Table {
  const filled = raw.filter((r) => !isEmptyRow(r));
  if (filled.length === 0) throw new FileError('There is no data here: every cell is empty.');
  const at = headerRow === undefined ? 0 : filled.findIndex((r) => r.row === headerRow);
  const header = filled[at];
  if (!header)
    throw new FileError(`Row ${String(headerRow)} is empty, so it cannot be the header.`);
  const data = filled.slice(at + 1);
  if (data.length > MAX_ROWS) {
    throw new FileError(
      `This has ${count(data.length, 'row')}. The limit is ${count(MAX_ROWS, 'row')}: split the file into smaller ones.`,
    );
  }

  // A column is kept when it has a name or a value; the others are formatting leftovers.
  const used = new Set<number>();
  for (const r of [header, ...data]) {
    r.cells.forEach((c, i) => {
      if (!isEmptyCell(c)) used.add(i);
    });
  }
  const indexes = [...used].sort((a, b) => a - b);
  if (indexes.length * data.length > MAX_CELLS) {
    throw new FileError(
      `This has ${count(indexes.length * data.length, 'cell')}. The limit is ${count(MAX_CELLS, 'cell')}: split the file, or remove columns that you do not need.`,
    );
  }

  const taken = new Set<string>([ROW_KEY]);
  const unnamed: string[] = [];
  const renamed: string[] = [];
  const columns = indexes.map((i) => {
    const text = cellText(header.cells[i]).trim();
    const base = text === '' ? `column_${columnLetters(i)}` : text;
    let name = base;
    for (let n = 2; taken.has(name); n += 1) name = `${base}_${String(n)}`;
    taken.add(name);
    if (text === '') unnamed.push(name);
    else if (name !== base) renamed.push(`“${base}” → “${name}”`);
    return name;
  });

  const notices: string[] = [];
  if (unnamed.length > 0) {
    notices.push(
      `${count(unnamed.length, 'column has', 'columns have')} data but no name in the header row: ${unnamed.join(', ')}.`,
    );
  }
  if (renamed.length > 0) {
    notices.push(`Column names must be unique, so these were renamed: ${renamed.join(', ')}.`);
  }
  return {
    headerRow: header.row,
    columns,
    rows: data.map((r) => ({ row: r.row, cells: indexes.map((i) => r.cells[i] ?? null) })),
    notices,
  };
}
