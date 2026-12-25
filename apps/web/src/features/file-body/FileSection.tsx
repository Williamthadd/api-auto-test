import { useRef, useState } from 'react';
import { Alert, Button, Field, Input, Select, Spinner } from '../../components/ui';
import { formatBytes, formatInt } from '../../lib/format';
import { cellText, type Table } from './cells';
import { ACCEPTED_FILES } from './readFile';
import { chooseFile, chooseHeaderRow, chooseSheet, type FileSession } from './session';

const PREVIEW_ROWS = 20;

/** Step 1: choose the file, and see how its rows were read. */
export function FileSection({
  requestId,
  session,
  busy,
}: {
  requestId: number;
  session: FileSession;
  /** While sending, the file cannot be replaced. */
  busy: boolean;
}) {
  const { file, reading, sheet, table, fileError } = session;
  const input = useRef<HTMLInputElement>(null);
  const [over, setOver] = useState(false);
  const pick = (files: FileList | null) => {
    const first = files?.[0];
    if (first && !busy) void chooseFile(requestId, first);
  };

  return (
    <div className="flex flex-col gap-3">
      <div
        onDragOver={(e) => {
          e.preventDefault();
          setOver(true);
        }}
        onDragLeave={() => {
          setOver(false);
        }}
        onDrop={(e) => {
          e.preventDefault();
          setOver(false);
          pick(e.dataTransfer.files);
        }}
        className={`flex flex-wrap items-center gap-3 rounded-md border border-dashed px-4 py-3 text-sm ${
          over
            ? 'border-indigo-500 bg-indigo-50 dark:bg-indigo-950/40'
            : 'border-zinc-300 dark:border-zinc-700'
        }`}
      >
        <input
          ref={input}
          type="file"
          accept={ACCEPTED_FILES}
          aria-label="Spreadsheet file"
          disabled={busy}
          className="sr-only"
          tabIndex={-1}
          onChange={(e) => {
            pick(e.target.files);
            e.target.value = ''; // the same file can be chosen again after a change
          }}
        />
        <Button
          variant={file ? 'secondary' : 'primary'}
          disabled={busy || reading !== null}
          onClick={() => {
            input.current?.click();
          }}
        >
          {file ? 'Choose another file' : 'Choose a file'}
        </Button>
        {reading !== null ? (
          <Spinner label={`Reading ${reading}`} />
        ) : file ? (
          <p>
            <strong>{file.name}</strong>{' '}
            <span className="text-zinc-500">
              {formatBytes(file.size)}
              {table &&
                ` · ${formatInt(table.rows.length)} ${table.rows.length === 1 ? 'row' : 'rows'} · ${formatInt(table.columns.length)} ${table.columns.length === 1 ? 'column' : 'columns'}`}
            </span>
          </p>
        ) : (
          <p className="text-zinc-600 dark:text-zinc-400">
            or drop it here. Excel (.xlsx) or CSV, up to 10 MB. The file stays in your browser: only
            the JSON made from it is sent.
          </p>
        )}
      </div>

      {file && (
        <div className="flex flex-wrap items-end gap-3">
          {file.sheets.length > 1 && (
            <Field label="Sheet">
              {(id) => (
                <Select
                  id={id}
                  className="w-56"
                  value={sheet}
                  disabled={busy}
                  onChange={(e) => {
                    chooseSheet(requestId, e.target.value);
                  }}
                >
                  {file.sheets.map((s) => (
                    <option key={s}>{s}</option>
                  ))}
                </Select>
              )}
            </Field>
          )}
          <Field label="Header row">
            {(id) => (
              <Input
                // A new sheet or file starts from its own header row.
                key={`${file.name}-${sheet}-${String(table?.headerRow)}`}
                id={id}
                type="number"
                min={1}
                className="w-24"
                defaultValue={session.headerRow ?? table?.headerRow ?? 1}
                disabled={busy}
                onBlur={(e) => {
                  const row = Number(e.target.value);
                  if (Number.isInteger(row) && row > 0 && row !== table?.headerRow) {
                    chooseHeaderRow(requestId, row);
                  }
                }}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') e.currentTarget.blur();
                }}
              />
            )}
          </Field>
          <p className="pb-2 text-xs text-zinc-500">
            The row with the column names. The rows below it are the data.
          </p>
        </div>
      )}

      {fileError !== null && <Alert>{fileError}</Alert>}
      {table && table.notices.length > 0 && (
        <Alert tone="warn">
          <ul className="list-disc pl-4">
            {table.notices.map((n) => (
              <li key={n}>{n}</li>
            ))}
          </ul>
        </Alert>
      )}
      {table && <Preview table={table} />}
    </div>
  );
}

function Preview({ table }: { table: Table }) {
  if (table.rows.length === 0) {
    return (
      <p className="text-sm text-zinc-500">There are no rows under the header row, only names.</p>
    );
  }
  return (
    <div className="flex flex-col gap-1">
      <div className="max-h-64 overflow-auto rounded-md border border-zinc-200 dark:border-zinc-800">
        <table className="w-full text-left text-[13px]" aria-label="Rows of the file">
          <thead className="sticky top-0 bg-zinc-100 text-xs dark:bg-zinc-900">
            <tr>
              <th className="px-2 py-1 text-right font-medium text-zinc-500">_row</th>
              {table.columns.map((c) => (
                <th key={c} className="px-2 py-1 font-medium whitespace-nowrap">
                  {c}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {table.rows.slice(0, PREVIEW_ROWS).map((r) => (
              <tr key={r.row} className="border-t border-zinc-200 dark:border-zinc-800">
                <td className="px-2 py-1 text-right font-mono text-zinc-500">{r.row}</td>
                {r.cells.map((c, i) => (
                  <td
                    key={table.columns[i]}
                    className="max-w-80 truncate px-2 py-1 font-mono"
                    title={cellText(c)}
                  >
                    {cellText(c)}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {table.rows.length > PREVIEW_ROWS && (
        <p className="text-xs text-zinc-500">
          First {PREVIEW_ROWS} of {formatInt(table.rows.length)} rows. The script gets all of them.
        </p>
      )}
    </div>
  );
}
