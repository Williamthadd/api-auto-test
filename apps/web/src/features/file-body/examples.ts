import type { FileScriptLanguage } from '../../api/types';
import type { Table } from './cells';

/** `rows`: one request for every row. `all`: one request with every row in an array. */
export type ExampleShape = 'rows' | 'all';

const FALLBACK = ['email', 'name'];

/** Names of columns, quoted for either language. */
const quote = (name: string) => JSON.stringify(name);

function hasDates(table: Table | null): boolean {
  return (
    table?.rows
      .slice(0, 100)
      .some((r) =>
        r.cells.some((c) => c !== null && typeof c === 'object' && c.kind !== 'integer'),
      ) ?? false
  );
}

/** A script that works for the chosen file as it is, to start from. */
export function exampleScript(
  language: FileScriptLanguage,
  shape: ExampleShape,
  table: Table | null,
): string {
  const columns = table?.columns ?? FALLBACK;
  return language === 'python'
    ? pythonExample(shape, columns, hasDates(table))
    : javaScriptExample(shape, columns);
}

function pythonExample(shape: ExampleShape, columns: readonly string[], dates: boolean): string {
  const value = (c: string) => (dates ? `text(row[${quote(c)}])` : `row[${quote(c)}]`);
  const fields = (indent: string) =>
    columns.map((c) => `${indent}${quote(c)}: ${value(c)},`).join('\n');
  const first = quote(columns[0] ?? '');
  const helper = `from datetime import datetime, time, timedelta


def text(value):
    """JSON has no dates, so dates and times are sent as text."""
    if isinstance(value, datetime):
        return value.strftime("%Y-%m-%d" if value.time() == time() else "%Y-%m-%dT%H:%M:%S")
    if isinstance(value, time):
        return value.strftime("%H:%M")
    if isinstance(value, timedelta):
        return str(value)
    return value


`;
  const body =
    shape === 'rows'
      ? `def transform(rows, ctx):
    """Makes one request for every row."""
    items = []
    for row in rows:
        if row[${first}] in (None, ""):
            ctx.skip(f"row {row['_row']}", "the first column is empty")
            continue
        items.append({
            "label": f"row {row['_row']}",
            "body": {
${fields('                ')}
            },
        })
    return items
`
      : `def transform(rows, ctx):
    """Makes one request with every row in an array."""
    body = []
    for row in rows:
        if row[${first}] in (None, ""):
            ctx.skip(f"row {row['_row']}", "the first column is empty")
            continue
        body.append({
${fields('            ')}
        })
    if not body:
        return []
    return [{"label": f"{len(body)} rows", "body": body}]
`;
  return `${dates ? helper : ''}${body}`;
}

function javaScriptExample(shape: ExampleShape, columns: readonly string[]): string {
  const fields = (indent: string) =>
    columns.map((c) => `${indent}${quote(c)}: row[${quote(c)}],`).join('\n');
  const first = quote(columns[0] ?? '');
  return shape === 'rows'
    ? `// Makes one request for every row.
function transform(rows, ctx) {
  const items = [];
  for (const row of rows) {
    if (row[${first}] === null || row[${first}] === '') {
      ctx.skip(\`row \${row._row}\`, 'the first column is empty');
      continue;
    }
    items.push({
      label: \`row \${row._row}\`,
      body: {
${fields('        ')}
      },
    });
  }
  return items;
}
`
    : `// Makes one request with every row in an array.
function transform(rows, ctx) {
  const body = [];
  for (const row of rows) {
    if (row[${first}] === null || row[${first}] === '') {
      ctx.skip(\`row \${row._row}\`, 'the first column is empty');
      continue;
    }
    body.push({
${fields('      ')}
    });
  }
  if (body.length === 0) return [];
  return [{ label: \`\${body.length} rows\`, body }];
}
`;
}
