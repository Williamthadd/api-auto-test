import { useMutation } from '@tanstack/react-query';
import { useState } from 'react';
import { dryRunScript } from '../../api/endpoints';
import type { DebugIteration, DebugResult, RequestSpec } from '../../api/types';
import { Alert, Badge, Button, Checkbox, ErrorAlert, Field, Input } from '../../components/ui';
import { formatMs } from '../../lib/format';
import { DatasetPicker } from '../load/DatasetPicker';
import { datasetUse, type DatasetChoice } from '../load/datasetChoice';
import { statusTone } from '../requests/methods';
import { cleanSpec } from '../requests/requestSpec';
import { MAX_ITERATIONS } from './limits';

function Headers({ headers }: { headers: Record<string, string[]> }) {
  const entries = Object.entries(headers).sort(([a], [b]) => a.localeCompare(b));
  if (entries.length === 0) return null;
  return (
    <dl className="grid grid-cols-[max-content_1fr] gap-x-3 font-mono text-[12px]">
      {entries.flatMap(([k, vs]) =>
        vs.map((v, i) => (
          <div key={`${k}-${String(i)}`} className="contents">
            <dt className="font-medium">{k}</dt>
            <dd className="break-all">{v}</dd>
          </div>
        )),
      )}
    </dl>
  );
}

function Iteration({ it, sent }: { it: DebugIteration; sent: boolean }) {
  const status = it.response?.status;
  return (
    <details
      open
      className="rounded-lg border border-zinc-200 dark:border-zinc-800"
      aria-label={`Iteration ${String(it.iteration + 1)}`}
    >
      <summary className="flex cursor-pointer flex-wrap items-center gap-2 px-3 py-2 text-sm font-medium">
        Iteration {it.iteration + 1}
        {it.error ? (
          <Badge tone="error">script error</Badge>
        ) : sent && status !== undefined ? (
          <Badge tone={statusTone(status)}>{status}</Badge>
        ) : (
          <Badge>not sent</Badge>
        )}
        {it.response && (
          <span className="text-xs font-normal text-zinc-500">
            {formatMs(it.response.timings.duration ?? 0)}
          </span>
        )}
      </summary>
      <div className="flex flex-col gap-3 border-t border-zinc-200 px-3 py-3 dark:border-zinc-800">
        {it.error && <Alert>{it.error}</Alert>}
        {it.request && (
          <section aria-label="Resolved request" className="flex flex-col gap-1">
            <p className="font-mono text-[13px] break-all">
              <strong>{it.request.method}</strong> {it.request.url}
            </p>
            <Headers headers={it.request.headers} />
            {it.request.body && (
              <pre className="max-h-40 overflow-auto rounded-md bg-zinc-100 p-2 font-mono text-[12px] break-all whitespace-pre-wrap dark:bg-zinc-950">
                {it.request.body}
              </pre>
            )}
          </section>
        )}
        {it.response && (
          <section aria-label="Response" className="flex flex-col gap-1">
            <pre className="max-h-40 overflow-auto rounded-md bg-zinc-100 p-2 font-mono text-[12px] break-all whitespace-pre-wrap dark:bg-zinc-950">
              {it.response.body || '(empty body)'}
            </pre>
          </section>
        )}
        {it.checks.length > 0 && (
          <ul className="flex flex-col gap-1 text-sm">
            {it.checks.map((c) => (
              <li key={c.name} className="flex items-center gap-2">
                <Badge tone={c.passed ? 'ok' : 'error'}>{c.passed ? 'pass' : 'fail'}</Badge>
                {c.name}
              </li>
            ))}
          </ul>
        )}
        {it.warnings.length > 0 && (
          <ul className="list-disc pl-5 text-sm text-amber-800 dark:text-amber-300">
            {it.warnings.map((w) => (
              <li key={w}>{w}</li>
            ))}
          </ul>
        )}
      </div>
    </details>
  );
}

/** What a dry run returned: one card per iteration, then the script's log output. */
export function DryRunResult({ result, sent }: { result: DebugResult; sent: boolean }) {
  return (
    <div className="flex flex-col gap-3" aria-label="Dry run result">
      {result.iterations.length === 0 && (
        <Alert tone="warn">
          {result.error ??
            'The engine produced no output. Is a worker running (see the system status)?'}
        </Alert>
      )}
      {result.iterations.map((it) => (
        <Iteration key={it.iteration} it={it} sent={sent} />
      ))}
      {result.logs.length > 0 && (
        <section aria-label="Script logs" className="flex flex-col gap-1">
          <h4 className="text-xs font-semibold tracking-wide text-zinc-500 uppercase">
            Script logs
          </h4>
          <pre className="max-h-40 overflow-auto rounded-md bg-zinc-100 p-2 font-mono text-[12px] whitespace-pre-wrap dark:bg-zinc-950">
            {result.logs.join('\n')}
          </pre>
        </section>
      )}
    </div>
  );
}

/**
 * Runs the request's hooks for a few iterations through the same engine as a
 * real run. By default nothing is sent: it shows the requests the script would
 * produce. "Also send" sends them too (like Send, N times).
 */
export function DryRunPanel({
  workspaceId,
  requestId,
  environmentId,
  spec,
}: {
  workspaceId: number;
  requestId: number;
  environmentId: number | null;
  spec: RequestSpec;
}) {
  const [iterations, setIterations] = useState(3);
  const [send, setSend] = useState(false);
  const [dataset, setDataset] = useState<DatasetChoice | null>(null);
  const run = useMutation({
    mutationFn: () =>
      dryRunScript(workspaceId, requestId, {
        environmentId,
        request: cleanSpec(spec),
        iterations,
        send,
        ...datasetUse(dataset),
      }),
  });
  const valid = Number.isInteger(iterations) && iterations >= 1 && iterations <= MAX_ITERATIONS;

  return (
    <section
      aria-label="Dry-run script"
      className="flex flex-col gap-3 border-t border-zinc-200 pt-4 dark:border-zinc-800"
    >
      <h3 className="text-sm font-semibold">Dry-run</h3>
      <div className="flex flex-wrap items-end gap-4">
        <Field
          label="Iterations"
          className="w-28"
          error={valid ? undefined : `1 to ${String(MAX_ITERATIONS)}`}
        >
          {(id) => (
            <Input
              id={id}
              type="number"
              min={1}
              max={MAX_ITERATIONS}
              value={Number.isFinite(iterations) ? iterations : ''}
              onChange={(e) => {
                setIterations(e.target.value === '' ? NaN : Number(e.target.value));
              }}
            />
          )}
        </Field>
        <Checkbox
          label="Also send the requests to the target"
          checked={send}
          onChange={(e) => {
            setSend(e.target.checked);
          }}
        />
        <Button
          variant="primary"
          disabled={!valid || run.isPending}
          onClick={() => {
            run.mutate();
          }}
        >
          {run.isPending ? 'Running…' : 'Dry-run script'}
        </Button>
      </div>
      <details className="text-sm">
        <summary className="cursor-pointer text-zinc-600 dark:text-zinc-400">
          Dataset (optional)
        </summary>
        <div className="mt-2">
          <DatasetPicker workspaceId={workspaceId} value={dataset} onChange={setDataset} />
        </div>
      </details>
      <p className="text-xs text-zinc-500">
        {send
          ? 'Each iteration is sent to the target, like Send. Authentication is applied.'
          : 'Nothing is sent to the target and authentication is not applied: you see what the script would produce.'}
      </p>
      {run.error && <ErrorAlert error={run.error} />}
      {run.data && <DryRunResult result={run.data} sent={send} />}
    </section>
  );
}
