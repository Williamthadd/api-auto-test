import { useState, type ReactNode } from 'react';
import type {
  DebugAuthStep,
  DebugCheck,
  DebugRequest,
  DebugResponse,
  DebugResult,
} from '../../api/types';
import { Alert, Badge, EmptyState, ErrorAlert, Spinner, TabList } from '../../components/ui';
import { base64ToBytes, downloadName, mediaTypeOf } from '../../lib/binary';
import { formatBytes, formatMs, prettyBody } from '../../lib/format';
import { statusTone } from './methods';

type Tab = 'body' | 'headers' | 'checks' | 'request' | 'timings' | 'logs';

function headerValue(headers: Record<string, string[]>, name: string): string {
  const k = Object.keys(headers).find((h) => h.toLowerCase() === name);
  return k ? (headers[k] ?? []).join(', ') : '';
}

function HeadersTable({ headers, label }: { headers: Record<string, string[]>; label: string }) {
  const entries = Object.entries(headers).sort(([a], [b]) => a.localeCompare(b));
  if (entries.length === 0) return <p className="text-sm text-zinc-500">No headers.</p>;
  return (
    <table className="w-full text-sm" aria-label={label}>
      <tbody>
        {entries.flatMap(([k, vs]) =>
          vs.map((v, i) => (
            <tr
              key={`${k}-${String(i)}`}
              className="border-t border-zinc-200 align-top dark:border-zinc-800"
            >
              <th
                scope="row"
                className="w-1/3 py-1 pr-3 text-left font-mono text-[13px] font-medium"
              >
                {k}
              </th>
              <td className="py-1 font-mono text-[13px] break-all">{v}</td>
            </tr>
          )),
        )}
      </tbody>
    </table>
  );
}

/**
 * Saves decoded binary data as a file. The object URL exists only for the click, and is
 * released afterwards.
 */
function saveBinary(base64: string, mime: string, name: string) {
  const url = URL.createObjectURL(
    new Blob([base64ToBytes(base64)], { type: mime || 'application/octet-stream' }),
  );
  const link = document.createElement('a');
  link.href = url;
  link.download = name;
  link.click();
  window.setTimeout(() => {
    URL.revokeObjectURL(url);
  }, 60_000);
}

/** A binary response: a PDF is shown inline, and any file can be downloaded under its name. */
function BinaryFile({
  base64,
  mime,
  name,
  total,
}: {
  base64: string;
  mime: string;
  name: string;
  total: number;
}) {
  return (
    <figure className="flex flex-col items-start gap-3">
      {mime === 'application/pdf' ? (
        <iframe
          src={`data:application/pdf;base64,${base64}`}
          title="PDF response"
          className="h-[60vh] w-full rounded-md border border-zinc-200 bg-white dark:border-zinc-800"
        />
      ) : (
        <Alert tone="warn">
          Binary response ({mime || 'unknown type'}, {formatBytes(total)}) is not shown as text.
        </Alert>
      )}
      <figcaption className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
        <span className="text-zinc-600 dark:text-zinc-400">
          {mime || 'unknown type'} · {formatBytes(total)}
        </span>
        <button
          type="button"
          onClick={() => {
            saveBinary(base64, mime, name);
          }}
          className="font-medium underline underline-offset-2"
        >
          Download {name}
        </button>
      </figcaption>
    </figure>
  );
}

function Body({
  text,
  contentType,
  disposition,
  truncated,
  total,
  encoding,
}: {
  text: string;
  contentType: string;
  disposition: string;
  truncated: boolean;
  total: number;
  encoding?: string;
}) {
  if (encoding === 'base64') {
    const mime = mediaTypeOf(contentType);
    if (truncated) {
      return (
        <Alert tone="warn">
          Binary response ({mime || 'unknown type'}, {formatBytes(total)}) was cut at the display
          limit, so it cannot be shown or downloaded.
        </Alert>
      );
    }
    if (mime.startsWith('image/')) {
      return (
        <figure className="flex flex-col items-start gap-2">
          <img
            src={`data:${mime};base64,${text}`}
            alt="Response image"
            className="max-h-[50vh] max-w-full rounded-md border border-zinc-200 bg-white object-contain dark:border-zinc-800"
          />
          <figcaption className="text-xs text-zinc-500">
            {mime} · {formatBytes(total)}
          </figcaption>
        </figure>
      );
    }
    return (
      <BinaryFile base64={text} mime={mime} name={downloadName(disposition, mime)} total={total} />
    );
  }
  const json = contentType.includes('json') || /^\s*[[{]/.test(text);
  const shown = json && !truncated ? prettyBody(text) : text;
  return (
    <div className="flex min-h-0 flex-col gap-2">
      {truncated && (
        <Alert tone="warn">
          Showing the first {formatBytes(new TextEncoder().encode(text).length)} of{' '}
          {formatBytes(total)}. The full body was received by k6 but is not returned to the browser.
        </Alert>
      )}
      {text === '' ? (
        <p className="text-sm text-zinc-500">Empty body.</p>
      ) : (
        <pre className="max-h-[50vh] overflow-auto rounded-md bg-zinc-100 p-3 font-mono text-[13px] leading-relaxed break-all whitespace-pre-wrap dark:bg-zinc-950">
          {shown}
        </pre>
      )}
    </div>
  );
}

function AuthSteps({ steps }: { steps: DebugAuthStep[] }) {
  return (
    <section aria-label="Authentication" className="flex flex-col gap-1 text-sm">
      <h3 className="text-xs font-semibold tracking-wide text-zinc-500 uppercase">
        Authentication
      </h3>
      <ul className="flex flex-col gap-1">
        {steps.map((s, i) => (
          <li key={i} className="flex flex-wrap items-center gap-x-2">
            <Badge tone={s.ok ? 'ok' : 'error'}>{s.ok ? 'ok' : 'failed'}</Badge>
            <span className="font-medium">{s.step}</span>
            {s.method && s.url && (
              <span className="font-mono text-[12px] break-all text-zinc-600 dark:text-zinc-400">
                {s.method} {s.url}
              </span>
            )}
            {s.status ? <span>→ {s.status}</span> : null}
            {s.durationMs ? <span className="text-zinc-500">{formatMs(s.durationMs)}</span> : null}
            {s.expiresInSec ? (
              <span className="text-zinc-500">token valid for {s.expiresInSec} s</span>
            ) : null}
            {s.ttlSeconds ? (
              <span className="text-zinc-500">refreshed every {s.ttlSeconds} s</span>
            ) : null}
            {s.message && <span className="text-red-700 dark:text-red-400">{s.message}</span>}
          </li>
        ))}
      </ul>
    </section>
  );
}

/** Shows the result of a debug Send. Secret values arrive already masked as ***. */
export function ResponseViewer({
  result,
  pending,
  error,
}: {
  result: DebugResult | undefined;
  pending: boolean;
  error: unknown;
}) {
  if (pending) {
    return (
      <div className="p-6">
        <Spinner label="Sending" />
      </div>
    );
  }
  if (error) return <ErrorAlert error={error} className="m-4" />;
  if (!result) {
    return (
      <EmptyState title="No response yet">
        Press <kbd className="rounded border px-1">Ctrl</kbd>/
        <kbd className="rounded border px-1">⌘</kbd>+
        <kbd className="rounded border px-1">Enter</kbd> or <strong>Send</strong> to run the request
        once.
      </EmptyState>
    );
  }

  return (
    <ExchangeView
      exchange={result}
      logs={result.logs}
      note={<>total {formatMs(result.durationMs)} incl. k6 start-up</>}
    />
  );
}

/** What was sent and received, by a debug Send or by a step of an automation test. */
export interface Exchange {
  request: DebugRequest | null;
  response: DebugResponse | null;
  checks: DebugCheck[];
  auth: DebugAuthStep[];
  warnings: string[];
  error?: string;
}

export function ExchangeView({
  exchange: result,
  logs,
  note,
  noRequest = 'The request was not sent.',
}: {
  exchange: Exchange;
  /** Log output; the Logs tab is left out without it. */
  logs?: string[];
  /** Shown after the response's size and time. */
  note?: ReactNode;
  /** Shown in place of the request when there is none. */
  noRequest?: string;
}) {
  const [tab, setTab] = useState<Tab>('body');
  const res = result.response;
  const errorText =
    result.error !== undefined && result.error !== '' ? result.error : (res?.error ?? '');
  const passed = result.checks.filter((c) => c.passed).length;
  const tabs = [
    { id: 'body' as const, label: 'Body' },
    { id: 'headers' as const, label: 'Headers', count: res ? Object.keys(res.headers).length : 0 },
    { id: 'checks' as const, label: 'Checks', count: result.checks.length },
    { id: 'request' as const, label: 'Request' },
    { id: 'timings' as const, label: 'Timings' },
    ...(logs
      ? [{ id: 'logs' as const, label: 'Logs', count: logs.length + result.warnings.length }]
      : []),
  ];

  return (
    <section aria-label="Response" className="flex min-h-0 flex-col gap-3 p-4">
      <div role="status" className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
        {res && res.status > 0 ? (
          <Badge tone={statusTone(res.status)}>{res.status}</Badge>
        ) : (
          <Badge tone="error">No response</Badge>
        )}
        {res && <span>{formatMs(res.timings.duration ?? 0)}</span>}
        {res && <span>{formatBytes(res.bodyBytes)}</span>}
        {res?.proto && <span className="text-zinc-500">{res.proto}</span>}
        {result.checks.length > 0 && (
          <Badge tone={passed === result.checks.length ? 'ok' : 'error'}>
            {passed}/{result.checks.length} checks passed
          </Badge>
        )}
        {note !== undefined && <span className="text-zinc-500">{note}</span>}
      </div>

      {errorText !== '' && (
        <Alert>
          {errorText}
          {res?.errorCode ? ` (k6 error ${String(res.errorCode)})` : ''}
        </Alert>
      )}
      {result.warnings.length > 0 && (
        <Alert tone="warn">
          <ul className="list-disc pl-4">
            {result.warnings.map((w) => (
              <li key={w}>{w}</li>
            ))}
          </ul>
        </Alert>
      )}

      {result.auth.length > 0 && <AuthSteps steps={result.auth} />}

      <TabList label="Response sections" tabs={tabs} value={tab} onChange={setTab} />
      <div role="tabpanel" id={`panel-Response sections-${tab}`} className="min-h-0">
        {tab === 'body' &&
          (res ? (
            <Body
              text={res.body}
              contentType={res.bodyMime ?? headerValue(res.headers, 'content-type')}
              disposition={headerValue(res.headers, 'content-disposition')}
              truncated={res.bodyTruncated}
              total={res.bodyBytes}
              encoding={res.bodyEncoding}
            />
          ) : (
            <p className="text-sm text-zinc-500">No response was received.</p>
          ))}
        {tab === 'headers' && res && (
          <HeadersTable headers={res.headers} label="Response headers" />
        )}
        {tab === 'checks' &&
          (result.checks.length === 0 ? (
            <p className="text-sm text-zinc-500">No checks ran.</p>
          ) : (
            <ul className="flex flex-col gap-1 text-sm">
              {result.checks.map((c) => (
                <li key={c.name} className="flex items-center gap-2">
                  <Badge tone={c.passed ? 'ok' : 'error'}>{c.passed ? 'pass' : 'fail'}</Badge>
                  {c.name}
                </li>
              ))}
            </ul>
          ))}
        {tab === 'request' &&
          (result.request ? (
            <div className="flex flex-col gap-3">
              <p className="font-mono text-[13px] break-all">
                <strong>{result.request.method}</strong> {result.request.url}
              </p>
              <HeadersTable headers={result.request.headers} label="Request headers" />
              {result.request.body && (
                <Body
                  text={result.request.body}
                  contentType={headerValue(result.request.headers, 'content-type')}
                  disposition=""
                  truncated={result.request.bodyTruncated}
                  total={result.request.body.length}
                />
              )}
            </div>
          ) : (
            <p className="text-sm text-zinc-500">{noRequest}</p>
          ))}
        {tab === 'timings' && res && (
          <table className="text-sm" aria-label="Timings">
            <tbody>
              {Object.entries(res.timings).map(([k, v]) => (
                <tr key={k} className="border-t border-zinc-200 dark:border-zinc-800">
                  <th
                    scope="row"
                    className="py-1 pr-6 text-left font-normal text-zinc-600 dark:text-zinc-400"
                  >
                    {k}
                  </th>
                  <td className="py-1 text-right tabular-nums">{formatMs(v)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        {tab === 'logs' &&
          (!logs || logs.length === 0 ? (
            <p className="text-sm text-zinc-500">No log output.</p>
          ) : (
            <pre className="max-h-[40vh] overflow-auto rounded-md bg-zinc-100 p-3 font-mono text-[12px] whitespace-pre-wrap dark:bg-zinc-950">
              {logs.join('\n')}
            </pre>
          ))}
      </div>
    </section>
  );
}
