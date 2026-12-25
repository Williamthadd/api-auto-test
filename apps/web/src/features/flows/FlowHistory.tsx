import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { fetchRuns } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import { Button, ErrorAlert, Spinner } from '../../components/ui';
import { formatDateTime } from '../../lib/format';
import { RunStatusBadge } from '../runs/RunStatusBadge';
import { useEnvironments } from '../workspace/hooks';
import { runTime } from './runText';

const PAGE_SIZE = 20;

/** Past runs of one automation test, newest first. Choosing one shows its steps and times. */
export function FlowHistory({
  workspaceId: ws,
  flowId,
  shown,
  onShow,
}: {
  workspaceId: number;
  flowId: number;
  shown: string | null;
  onShow: (runId: string) => void;
}) {
  const [page, setPage] = useState(1);
  const filter = { kind: 'flow', flowId, page, limit: PAGE_SIZE };
  const q = useQuery({
    queryKey: qk.runs(ws, filter),
    queryFn: () => fetchRuns(ws, filter),
    placeholderData: keepPreviousData,
  });
  const environments = useEnvironments(ws).data;
  const environmentName = (id: number | null) =>
    id === null
      ? 'No environment'
      : (environments?.find((e) => e.id === id)?.name ?? 'Deleted environment');

  if (q.isPending)
    return (
      <div className="p-4">
        <Spinner />
      </div>
    );
  if (q.error) return <ErrorAlert error={q.error} className="m-4" />;
  const total = q.data.total ?? 0;
  const pages = Math.max(1, Math.ceil(total / PAGE_SIZE));
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-2 overflow-y-auto p-3">
      <table className="w-full text-sm" aria-label="Past runs">
        <thead className="text-left text-xs text-zinc-500">
          <tr>
            <th className="px-2 py-1 font-medium">Result</th>
            <th className="px-2 py-1 font-medium">Started</th>
            <th className="px-2 py-1 font-medium">Environment</th>
            <th className="px-2 py-1 text-right font-medium">Steps passed</th>
            <th className="px-2 py-1 text-right font-medium">Total time</th>
          </tr>
        </thead>
        <tbody>
          {q.data.items.map((r) => (
            <tr
              key={r.id}
              className={`border-t border-zinc-200 dark:border-zinc-800 ${r.id === shown ? 'bg-zinc-100 dark:bg-zinc-800/60' : ''}`}
            >
              <td className="px-2 py-1.5">
                <RunStatusBadge status={r.status} kind="flow" />
              </td>
              <td className="px-2 py-1.5 whitespace-nowrap">
                <button
                  type="button"
                  aria-current={r.id === shown ? 'true' : undefined}
                  className="underline underline-offset-2"
                  onClick={() => {
                    onShow(r.id);
                  }}
                >
                  {formatDateTime(r.startedAt ?? r.queuedAt)}
                </button>
              </td>
              <td className="px-2 py-1.5">{environmentName(r.environmentId)}</td>
              <td className="px-2 py-1.5 text-right tabular-nums">
                {r.steps ? `${String(r.steps.passed)} of ${String(r.steps.total)}` : '–'}
              </td>
              <td className="px-2 py-1.5 text-right tabular-nums">{runTime(r) ?? '–'}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {pages > 1 && (
        <nav aria-label="Pages of past runs" className="flex items-center gap-2 text-sm">
          <Button
            size="sm"
            disabled={page <= 1}
            onClick={() => {
              setPage(page - 1);
            }}
          >
            Newer
          </Button>
          <span className="text-zinc-500">
            Page {page} of {pages}
          </span>
          <Button
            size="sm"
            disabled={page >= pages}
            onClick={() => {
              setPage(page + 1);
            }}
          >
            Older
          </Button>
        </nav>
      )}
    </div>
  );
}
