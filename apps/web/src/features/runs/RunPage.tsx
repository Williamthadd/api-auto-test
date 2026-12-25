import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback } from 'react';
import { Link, useParams } from 'react-router';
import { abortRun, fetchRun, fetchRunLogs, fetchRunMetrics } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { MetricSample, Run, RunLog, RunSummary } from '../../api/types';
import { Alert, Badge, Button, ErrorAlert, Spinner } from '../../components/ui';
import {
  formatBytes,
  formatDateTime,
  formatDuration,
  formatInt,
  formatMs,
  formatPercent,
  formatRate,
} from '../../lib/format';
import { FlowRunView } from '../flows/FlowRunView';
import { useCanEdit, useWorkspaceId } from '../workspace/hooks';
import { MetricChart } from './MetricChart';
import { RunStatusBadge } from './RunStatusBadge';
import { isActive, latestTotals, mergeLogs } from './runState';
import { useRunStream, type Connection } from './useRunStream';

/** Route element for /w/:workspaceId/runs/:runId. */
export function RunPage() {
  const ws = useWorkspaceId();
  const { runId = '' } = useParams();
  const q = useQuery({ queryKey: qk.run(ws, runId), queryFn: () => fetchRun(ws, runId) });
  if (q.isPending) {
    return (
      <div className="p-6">
        <Spinner />
      </div>
    );
  }
  if (q.error) return <ErrorAlert error={q.error} className="m-6" />;
  if (q.data.kind === 'flow') return <FlowRunView key={runId} workspaceId={ws} runId={runId} />;
  return <RunView key={runId} workspaceId={ws} runId={runId} />;
}

function Tile({ label, value, sub }: { label: string; value: string; sub?: string }) {
  return (
    <div className="flex flex-col rounded-lg border border-zinc-200 bg-white px-3 py-2 dark:border-zinc-800 dark:bg-zinc-900">
      <dt className="text-xs text-zinc-500">{label}</dt>
      <dd className="text-xl font-semibold tabular-nums">{value}</dd>
      {sub && <dd className="text-xs text-zinc-500 tabular-nums">{sub}</dd>}
    </div>
  );
}

const connectionLabel: Record<Connection, string> = {
  connecting: 'Connecting to live stream…',
  open: 'Live',
  reconnecting: 'Connection lost, reconnecting…',
  closed: 'Live stream unavailable, refreshing every 5 s',
};

function RunView({ workspaceId: ws, runId }: { workspaceId: number; runId: string }) {
  const qc = useQueryClient();
  const canEdit = useCanEdit();
  const runQ = useQuery({ queryKey: qk.run(ws, runId), queryFn: () => fetchRun(ws, runId) });
  const stored = runQ.data;
  const storedActive = stored ? isActive(stored.status) : false;

  const onFinished = useCallback(
    (final: Run) => {
      qc.setQueryData(qk.run(ws, runId), final);
      void qc.invalidateQueries({ queryKey: qk.run(ws, runId) });
      void qc.invalidateQueries({ queryKey: qk.runs(ws) });
    },
    [qc, ws, runId],
  );
  const stream = useRunStream(ws, runId, storedActive, onFinished);

  // While live, the stream is fresher than the cached run; once the cache says
  // the run finished, the stored copy (with its summary) wins.
  const run = stream.run && storedActive ? stream.run : stored;
  const active = run ? isActive(run.status) : false;

  const pollFallback = active && stream.connection === 'closed';
  useQuery({
    queryKey: [...qk.run(ws, runId), 'poll'],
    queryFn: async () => {
      const r = await fetchRun(ws, runId);
      qc.setQueryData(qk.run(ws, runId), r);
      return r;
    },
    enabled: pollFallback,
    refetchInterval: 5000,
  });

  const metricsQ = useQuery({
    queryKey: qk.runMetrics(ws, runId),
    queryFn: () => fetchRunMetrics(ws, runId),
    enabled: !active || pollFallback,
    refetchInterval: pollFallback ? 5000 : false,
  });
  const logsQ = useQuery({
    queryKey: qk.runLogs(ws, runId),
    queryFn: () => fetchRunLogs(ws, runId, 0, 1000),
    refetchInterval: active ? 3000 : false,
  });

  const abort = useMutation({
    mutationFn: () => abortRun(ws, runId),
    onSuccess: (r) => {
      qc.setQueryData(qk.run(ws, runId), r);
    },
  });

  if (!run) return null;
  const samples: MetricSample[] =
    active && !pollFallback ? stream.samples : (metricsQ.data ?? stream.samples);
  const logs: RunLog[] = mergeLogs(logsQ.data ?? [], stream.logs);

  return (
    <div className="flex flex-col gap-5 p-4">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex flex-col gap-1">
          <p className="text-xs text-zinc-500">
            <Link to={`/w/${String(ws)}/runs`} className="underline-offset-2 hover:underline">
              Runs
            </Link>{' '}
            / <span className="font-mono">{run.id}</span>
          </p>
          <h2 className="flex flex-wrap items-center gap-2 text-lg font-semibold">
            {run.requestId !== null ? (
              <Link
                to={`/w/${String(ws)}/r/${String(run.requestId)}`}
                className="underline-offset-2 hover:underline"
              >
                {run.requestName || 'Request'}
              </Link>
            ) : (
              run.requestName || 'Deleted request'
            )}
            <RunStatusBadge status={run.status} />
            {run.load && <Badge>{run.load.name}</Badge>}
          </h2>
          <p className="text-sm text-zinc-500">
            {run.targetHost} · queued {formatDateTime(run.queuedAt)}
            {run.startedAt && ` · started ${formatDateTime(run.startedAt)}`}
            {run.finishedAt && ` · finished ${formatDateTime(run.finishedAt)}`}
            {run.exitCode !== null && ` · k6 exit ${String(run.exitCode)}`}
          </p>
        </div>
        <div className="flex items-center gap-3">
          {active && (
            <span role="status" className="flex items-center gap-2 text-sm text-zinc-500">
              <span
                aria-hidden="true"
                className={`size-2 rounded-full ${stream.connection === 'open' ? 'animate-pulse bg-emerald-500' : 'bg-amber-500'}`}
              />
              {connectionLabel[stream.connection]}
            </span>
          )}
          {active && canEdit && (
            <Button
              variant="danger"
              disabled={abort.isPending || run.abortRequested}
              onClick={() => {
                abort.mutate();
              }}
            >
              {run.abortRequested ? 'Stopping…' : 'Abort'}
            </Button>
          )}
        </div>
      </header>

      {abort.error && <ErrorAlert error={abort.error} />}
      {run.error && <Alert>{run.error}</Alert>}
      {run.status === 'queued' && (
        <Alert tone="info">Waiting for a free worker slot. The run starts automatically.</Alert>
      )}

      {run.summary && !active ? (
        <SummaryTiles summary={run.summary} />
      ) : (
        <LiveTiles samples={samples} run={run} />
      )}

      <section aria-label="Charts" className="grid gap-3 lg:grid-cols-2">
        <MetricChart
          title="Virtual users and throughput"
          samples={samples}
          series={[
            { key: 'vus', label: 'VUs', color: '#6366f1' },
            { key: 'rps', label: 'Requests/s', color: '#10b981', right: true },
          ]}
          format={(v) => formatInt(v)}
        />
        <MetricChart
          title="Response time"
          samples={samples}
          series={[
            { key: 'avgMs', label: 'Average', color: '#0ea5e9' },
            { key: 'p95Ms', label: 'p95', color: '#f59e0b' },
          ]}
          format={formatMs}
        />
        <MetricChart
          title="Errors"
          samples={samples}
          series={[
            { key: 'errorRate', label: 'Error rate', color: '#ef4444' },
            { key: 'failed', label: 'Failed requests', color: '#a855f7', right: true },
          ]}
          format={formatPercent}
          formatRight={(v) => formatInt(v)}
          leftMax={0.05}
          rightMax={4}
        />
        <MetricChart
          title="Checks per second"
          samples={samples}
          series={[
            { key: 'checksPassed', label: 'Passed', color: '#10b981' },
            { key: 'checksFailed', label: 'Failed', color: '#ef4444' },
          ]}
          format={(v) => formatInt(v)}
        />
        <ExtraCharts samples={samples} />
      </section>

      {run.summary && !active && <SummaryTables summary={run.summary} />}

      <section aria-labelledby="logs-heading" className="flex flex-col gap-2">
        <h3 id="logs-heading" className="text-sm font-semibold">
          Logs{' '}
          {logs.length > 0 && <span className="font-normal text-zinc-500">({logs.length})</span>}
        </h3>
        {run.logLinesDropped > 0 && (
          <Alert tone="warn">
            {formatInt(run.logLinesDropped)} further log lines were dropped (per-run limit).
          </Alert>
        )}
        {logs.length === 0 ? (
          <p className="text-sm text-zinc-500">No log output.</p>
        ) : (
          <pre className="max-h-72 overflow-auto rounded-md bg-zinc-100 p-3 font-mono text-[12px] leading-relaxed whitespace-pre-wrap dark:bg-zinc-950">
            {logs
              .map(
                (l) =>
                  `${formatDuration(l.tOffsetMs / 1000).padStart(7)} ${l.level.padEnd(5)} [${l.source}] ${l.message}`,
              )
              .join('\n')}
          </pre>
        )}
      </section>

      {run.load && (
        <details className="text-sm">
          <summary className="cursor-pointer font-semibold">Load configuration</summary>
          <pre className="mt-2 overflow-auto rounded-md bg-zinc-100 p-3 font-mono text-[12px] dark:bg-zinc-950">
            {JSON.stringify(run.load, null, 2)}
          </pre>
        </details>
      )}
    </div>
  );
}

/** Protocol-specific charts (filled in by the GraphQL/WebSocket phases). */
function ExtraCharts(_props: { samples: readonly MetricSample[] }) {
  return null;
}

function LiveTiles({ samples, run }: { samples: readonly MetricSample[]; run: Run }) {
  const t = latestTotals(samples);
  const last = samples[samples.length - 1];
  return (
    <dl className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-6">
      <Tile label="VUs" value={t ? formatInt(t.vus) : '–'} />
      <Tile
        label="Requests"
        value={t ? formatInt(t.requests) : '–'}
        sub={t ? `${formatInt(t.failed)} failed` : undefined}
      />
      <Tile label="Throughput" value={t ? formatRate(t.rps) : '–'} sub="last second" />
      <Tile label="p95" value={t ? formatMs(t.p95Ms) : '–'} sub="last second" />
      <Tile label="Error rate" value={t ? formatPercent(t.errorRate) : '–'} sub="last second" />
      <Tile
        label="Elapsed"
        value={last ? formatDuration(last.t + 1) : run.status === 'queued' ? 'queued' : '–'}
      />
    </dl>
  );
}

function SummaryTiles({ summary: s }: { summary: RunSummary }) {
  return (
    <dl className="grid grid-cols-2 gap-2 sm:grid-cols-4 xl:grid-cols-7">
      <Tile
        label="Requests"
        value={formatInt(s.totalRequests)}
        sub={`${formatInt(s.failedRequests)} failed`}
      />
      <Tile label="Error rate" value={formatPercent(s.errorRate)} />
      <Tile label="Avg throughput" value={formatRate(s.avgRps)} />
      <Tile label="Max VUs" value={formatInt(s.maxVus)} />
      <Tile
        label="p95 / p99"
        value={formatMs(s.durationMs.p95)}
        sub={`p99 ${formatMs(s.durationMs.p99)}`}
      />
      <Tile
        label="Avg / max"
        value={formatMs(s.durationMs.avg)}
        sub={`max ${formatMs(s.durationMs.max)}`}
      />
      <Tile
        label="Data received"
        value={formatBytes(s.dataReceivedBytes)}
        sub={`sent ${formatBytes(s.dataSentBytes)}`}
      />
    </dl>
  );
}

function SummaryTables({ summary: s }: { summary: RunSummary }) {
  const codes = Object.entries(s.statusCodes).sort(([a], [b]) => a.localeCompare(b));
  return (
    <section className="grid gap-4 lg:grid-cols-3">
      <div>
        <h3 className="mb-2 text-sm font-semibold">Thresholds</h3>
        {s.thresholds.length === 0 ? (
          <p className="text-sm text-zinc-500">None configured.</p>
        ) : (
          <table className="w-full text-sm" aria-label="Thresholds">
            <tbody>
              {s.thresholds.map((t) => (
                <tr
                  key={`${t.metric}-${t.expression}`}
                  className="border-t border-zinc-200 dark:border-zinc-800"
                >
                  <td className="py-1">
                    <Badge tone={t.ok ? 'ok' : 'error'}>{t.ok ? 'pass' : 'fail'}</Badge>
                  </td>
                  <td className="py-1 font-mono text-[13px]">{t.metric}</td>
                  <td className="py-1 font-mono text-[13px]">{t.expression}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
      <div>
        <h3 className="mb-2 text-sm font-semibold">Checks</h3>
        {s.checks.length === 0 ? (
          <p className="text-sm text-zinc-500">No checks ran.</p>
        ) : (
          <table className="w-full text-sm" aria-label="Checks">
            <thead>
              <tr className="text-left text-xs text-zinc-500">
                <th className="py-1 font-normal">Check</th>
                <th className="py-1 text-right font-normal">Passed</th>
                <th className="py-1 text-right font-normal">Failed</th>
              </tr>
            </thead>
            <tbody>
              {s.checks.map((c) => (
                <tr key={c.name} className="border-t border-zinc-200 dark:border-zinc-800">
                  <td className="py-1">{c.name}</td>
                  <td className="py-1 text-right tabular-nums">{formatInt(c.passes)}</td>
                  <td
                    className={`py-1 text-right tabular-nums ${c.fails > 0 ? 'text-red-600 dark:text-red-400' : ''}`}
                  >
                    {formatInt(c.fails)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
      <div>
        <h3 className="mb-2 text-sm font-semibold">Status codes</h3>
        {codes.length === 0 ? (
          <p className="text-sm text-zinc-500">No responses.</p>
        ) : (
          <table className="w-full text-sm" aria-label="Status codes">
            <tbody>
              {codes.map(([code, n]) => (
                <tr key={code} className="border-t border-zinc-200 dark:border-zinc-800">
                  <td className="py-1 font-mono">{code === '0' ? 'no response' : code}</td>
                  <td className="py-1 text-right tabular-nums">{formatInt(n)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
    </section>
  );
}
