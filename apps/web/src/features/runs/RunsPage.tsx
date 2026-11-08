import { useInfiniteQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { Link, useNavigate } from 'react-router';
import { fetchRuns } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { Run } from '../../api/types';
import { Button, EmptyState, ErrorAlert, Field, Select, Spinner } from '../../components/ui';
import {
  formatDateTime,
  formatDuration,
  formatInt,
  formatMs,
  formatPercent,
} from '../../lib/format';
import { useWorkspaceId } from '../workspace/hooks';
import { RunStatusBadge } from './RunStatusBadge';
import { isActive } from './runState';

const STATUSES = ['', 'queued', 'running', 'passed', 'failed', 'aborted', 'error'] as const;

function runDuration(r: Run): string {
  if (!r.startedAt) return '–';
  const end = r.finishedAt ? new Date(r.finishedAt) : new Date();
  return formatDuration((end.getTime() - new Date(r.startedAt).getTime()) / 1000);
}

/** Route element for /w/:workspaceId/runs: history of load runs, newest first. */
export function RunsPage() {
  const ws = useWorkspaceId();
  const navigate = useNavigate();
  const [status, setStatus] = useState<string>('');
  const [kind, setKind] = useState<string>('load');
  const filter = { status, kind };

  const q = useInfiniteQuery({
    queryKey: qk.runs(ws, filter),
    queryFn: ({ pageParam }) => fetchRuns(ws, { ...filter, before: pageParam, limit: 50 }),
    initialPageParam: undefined as number | undefined,
    getNextPageParam: (last) => last.nextBefore ?? undefined,
    // Keep the list current while something is still running.
    refetchInterval: (query) =>
      query.state.data?.pages.some((p) => p.items.some((r) => isActive(r.status))) ? 5000 : false,
  });
  const runs = q.data?.pages.flatMap((p) => p.items) ?? [];

  return (
    <div className="flex flex-col gap-4 p-4">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <h2 className="text-lg font-semibold">Runs</h2>
        <div className="flex flex-wrap gap-3">
          <Field label="Kind">
            {(id) => (
              <Select
                id={id}
                value={kind}
                onChange={(e) => {
                  setKind(e.target.value);
                }}
              >
                <option value="load">Load tests</option>
                <option value="debug">Debug sends</option>
              </Select>
            )}
          </Field>
          <Field label="Status">
            {(id) => (
              <Select
                id={id}
                value={status}
                onChange={(e) => {
                  setStatus(e.target.value);
                }}
              >
                {STATUSES.map((s) => (
                  <option key={s} value={s}>
                    {s === '' ? 'Any' : s}
                  </option>
                ))}
              </Select>
            )}
          </Field>
        </div>
      </div>

      {q.isPending && <Spinner />}
      {q.error && <ErrorAlert error={q.error} />}
      {q.isSuccess && runs.length === 0 && (
        <EmptyState title="No runs yet">
          Open a request, switch to <strong>Load test</strong> and start one.
        </EmptyState>
      )}
      {runs.length > 0 && (
        <div className="overflow-x-auto rounded-lg border border-zinc-200 dark:border-zinc-800">
          <table className="w-full min-w-[48rem] text-sm">
            <thead className="bg-zinc-100 text-left text-xs text-zinc-600 dark:bg-zinc-900 dark:text-zinc-400">
              <tr>
                <th className="px-3 py-2 font-medium">Status</th>
                <th className="px-3 py-2 font-medium">Request</th>
                <th className="px-3 py-2 font-medium">Profile</th>
                <th className="px-3 py-2 font-medium">Queued</th>
                <th className="px-3 py-2 font-medium">Duration</th>
                <th className="px-3 py-2 text-right font-medium">Requests</th>
                <th className="px-3 py-2 text-right font-medium">p95</th>
                <th className="px-3 py-2 text-right font-medium">Errors</th>
              </tr>
            </thead>
            <tbody>
              {runs.map((r) => (
                <tr
                  key={r.id}
                  className="cursor-pointer border-t border-zinc-200 hover:bg-zinc-50 dark:border-zinc-800 dark:hover:bg-zinc-900/60"
                  onClick={() => {
                    void navigate(`/w/${String(ws)}/runs/${r.id}`);
                  }}
                >
                  <td className="px-3 py-2">
                    <RunStatusBadge status={r.status} />
                  </td>
                  <td className="px-3 py-2">
                    <Link
                      to={`/w/${String(ws)}/runs/${r.id}`}
                      className="font-medium underline-offset-2 hover:underline"
                      onClick={(e) => {
                        e.stopPropagation();
                      }}
                    >
                      {r.requestName || 'Deleted request'}
                    </Link>
                    <span className="block text-xs text-zinc-500">{r.targetHost}</span>
                  </td>
                  <td className="px-3 py-2">
                    {r.load?.name ?? (r.kind === 'debug' ? 'Send' : '–')}
                  </td>
                  <td className="px-3 py-2 whitespace-nowrap">{formatDateTime(r.queuedAt)}</td>
                  <td className="px-3 py-2">{runDuration(r)}</td>
                  <td className="px-3 py-2 text-right tabular-nums">
                    {r.summary ? formatInt(r.summary.totalRequests) : '–'}
                  </td>
                  <td className="px-3 py-2 text-right tabular-nums">
                    {r.summary ? formatMs(r.summary.durationMs.p95) : '–'}
                  </td>
                  <td className="px-3 py-2 text-right tabular-nums">
                    {r.summary ? formatPercent(r.summary.errorRate) : '–'}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {q.hasNextPage && (
        <div>
          <Button
            disabled={q.isFetchingNextPage}
            onClick={() => {
              void q.fetchNextPage();
            }}
          >
            {q.isFetchingNextPage ? 'Loading…' : 'Load more'}
          </Button>
        </div>
      )}
    </div>
  );
}
