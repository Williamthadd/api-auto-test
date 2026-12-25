import { useMemo, useRef } from 'react';
import type { FileScript, FileScriptLanguage } from '../../api/types';
import { CodeEditor, type Completions } from '../../components/CodeEditor';
import { Alert, Button, Select, Spinner } from '../../components/ui';
import { exampleScript, type ExampleShape } from './examples';
import { cancelScript, type FileSession } from './session';

const LANGUAGES: Record<FileScriptLanguage, string> = {
  python: 'Python',
  javascript: 'JavaScript',
};

const COMPLETIONS: Record<FileScriptLanguage, Completions> = {
  python: {
    'ctx.': [
      {
        name: 'skip',
        doc: 'Reports a row or group that you leave out, with the reason.',
        snippet: 'skip(${1:label}, ${2:reason})',
      },
      { name: 'file_name', doc: 'The name of the file.' },
      { name: 'sheet', doc: 'The name of the sheet; empty for a CSV file.' },
    ],
  },
  javascript: {
    'ctx.': [
      {
        name: 'skip',
        doc: 'Reports a row or group that you leave out, with the reason.',
        snippet: 'skip(${1:label}, ${2:reason})',
      },
      { name: 'fileName', doc: 'The name of the file.' },
      { name: 'sheet', doc: 'The name of the sheet; empty for a CSV file.' },
    ],
  },
};

/** Step 2: the script that turns rows into bodies. It is part of the request and saved with it. */
export function ScriptSection({
  requestId,
  session,
  script,
  readOnly,
  modKey,
  onChange,
  onGenerate,
}: {
  requestId: number;
  session: FileSession;
  script: FileScript;
  readOnly: boolean;
  /** "⌘" or "Ctrl". */
  modKey: string;
  onChange: (script: FileScript) => void;
  onGenerate: () => void;
}) {
  const { table, phase, generated, sending } = session;
  // Switching language keeps what was written in the other one.
  const other = useRef<Partial<Record<FileScriptLanguage, string>>>({});
  const empty = script.source.trim() === '';
  const error = generated?.error;
  const sameScript =
    generated?.script.source === script.source && generated.script.language === script.language;
  const markers = useMemo(
    () =>
      error?.line !== undefined && sameScript
        ? [{ line: error.line, column: error.column ?? 1, message: error.message }]
        : [],
    [error, sameScript],
  );
  const insert = (shape: ExampleShape) => {
    onChange({ ...script, source: exampleScript(script.language, shape, table) });
  };

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-3 text-sm">
        <Select
          aria-label="Script language"
          className="w-36"
          value={script.language}
          disabled={readOnly || phase !== null}
          onChange={(e) => {
            const language = e.target.value as FileScriptLanguage;
            other.current[script.language] = script.source;
            onChange({ language, source: other.current[language] ?? '' });
          }}
        >
          {Object.entries(LANGUAGES).map(([id, label]) => (
            <option key={id} value={id}>
              {label}
            </option>
          ))}
        </Select>
        <p className="text-zinc-600 dark:text-zinc-400">
          Write a function <code>transform(rows, ctx)</code> that returns a list of{' '}
          <code>{'{"label": …, "body": …}'}</code>. Each item becomes one request.
        </p>
      </div>
      {empty && !readOnly && (
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <span className="text-zinc-600 dark:text-zinc-400">
            Start from an example{table ? ' for your columns' : ''}:
          </span>
          <Button
            size="sm"
            onClick={() => {
              insert('rows');
            }}
          >
            One request per row
          </Button>
          <Button
            size="sm"
            onClick={() => {
              insert('all');
            }}
          >
            One request with all rows
          </Button>
        </div>
      )}
      <CodeEditor
        label="File script"
        language={script.language}
        completions={COMPLETIONS[script.language]}
        value={script.source}
        readOnly={readOnly}
        markers={markers}
        height="24rem"
        onChange={(source) => {
          onChange({ ...script, source });
        }}
      />
      <Reference language={script.language} />

      <div className="flex flex-wrap items-center gap-3">
        <Button
          variant={generated && !generated.error ? 'secondary' : 'primary'}
          disabled={!table || empty || phase !== null || sending !== null}
          title={`Run the script (${modKey}+Enter). Nothing is sent.`}
          onClick={onGenerate}
        >
          Generate requests
        </Button>
        {phase !== null && (
          <>
            <Spinner
              label={
                phase === 'running'
                  ? 'Running the script'
                  : `Starting ${LANGUAGES[script.language]}`
              }
            />
            <Button
              size="sm"
              onClick={() => {
                cancelScript(requestId);
              }}
            >
              Cancel
            </Button>
          </>
        )}
        {phase === null && (
          <p className="text-sm text-zinc-500">
            {!table
              ? 'Choose a file first.'
              : empty
                ? 'Write a script first.'
                : 'Runs the script in your browser. Nothing is sent yet.'}
          </p>
        )}
      </div>

      {error && phase === null && (
        <Alert>
          <p className="font-medium break-words">
            {error.line !== undefined && `Line ${String(error.line)}: `}
            {error.message}
          </p>
          {error.hint !== undefined && <p className="mt-1">{error.hint}</p>}
          {error.details !== undefined && (
            <pre className="mt-2 max-h-60 overflow-auto font-mono text-xs whitespace-pre-wrap">
              {error.details}
            </pre>
          )}
        </Alert>
      )}
      {generated && phase === null && generated.output !== '' && (
        <details open className="text-sm">
          <summary className="cursor-pointer font-medium">Output of the script</summary>
          <pre className="mt-1 max-h-48 overflow-auto rounded-md bg-zinc-100 p-3 font-mono text-xs whitespace-pre-wrap dark:bg-zinc-900">
            {generated.output}
          </pre>
        </details>
      )}
    </div>
  );
}

/** What a script receives and returns. */
function Reference({ language }: { language: FileScriptLanguage }) {
  const python = language === 'python';
  return (
    <details className="text-sm text-zinc-600 dark:text-zinc-400">
      <summary className="cursor-pointer font-medium text-zinc-700 dark:text-zinc-300">
        What the script gets and returns
      </summary>
      <ul className="mt-2 flex list-disc flex-col gap-1 pl-5">
        <li>
          <code>rows</code>: one {python ? 'dict' : 'object'} per row, with the column names as
          keys. <code>_row</code> is the row number in the spreadsheet.
        </li>
        <li>
          {python ? (
            <>
              Excel cells keep their type: a date is a <code>datetime</code>, a time is a{' '}
              <code>time</code>, an empty cell is <code>None</code>.
            </>
          ) : (
            <>
              Excel dates and times are text: <code>2026-11-16</code>,{' '}
              <code>2026-11-16T08:00:00</code>, <code>08:00:00</code>. An empty cell is{' '}
              <code>null</code>.
            </>
          )}{' '}
          In a CSV file every cell is text.
        </li>
        <li>
          <code>ctx.skip(label, reason)</code> reports a row or group that you leave out.{' '}
          <code>{python ? 'print(…)' : 'console.log(…)'}</code> shows text here.
        </li>
        <li>
          Return an empty list to send nothing. To send all rows in one request, return one item
          with a list as its <code>body</code>.
        </li>
        <li>
          {python
            ? 'Python’s standard library is available. Other packages, such as pandas, are not.'
            : 'It is plain JavaScript, without imports.'}{' '}
          The script has no access to the network, your files or this app.
        </li>
      </ul>
    </details>
  );
}
