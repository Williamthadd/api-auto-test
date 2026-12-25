import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { Link, useNavigate } from 'react-router';
import { deleteRuns, fetchRuns, type RunListFilter } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { Run } from '../../api/types';
import { Button, EmptyState, ErrorAlert, Field, Input, Select, Spinner } from '../../components/ui';
import {
  formatDateTime,
  formatDuration,
  formatInt,
  formatMs,
  formatPercent,
} from '../../lib/format';
import { useCanEdit, useWorkspaceId } from '../workspace/hooks';
import { RunStatusBadge } from './RunStatusBadge';
import { isActive } from './runState';

const STATUSES = ['', 'queued', 'running', 'passed', 'failed', 'aborted', 'error'] as const;
const PAGE_SIZES = [20, 50, 100] as const;
const noRuns: Run[] = [];

function runDuration(r: Run): string {
  if (!r.startedAt) return '–';
  const end = r.finishedAt ? new Date(r.finishedAt) : new Date();
  return formatDuration((end.getTime() - new Date(r.startedAt).getTime()) / 1000);
}

/** Route element for /w/:workspaceId/runs: run history, newest first, a page at a time. */
export function RunsPage() {
  const ws = useWorkspaceId();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const canEdit = useCanEdit();
  const [status, setStatus] = useState<string>('');
  const [kind, setKind] = useState<string>('load');
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState<number>(50);
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());

  const filter: RunListFilter = { kind, status, page, limit: pageSize };
  const q = useQuery({
    queryKey: qk.runs(ws, filter),
    queryFn: () => fetchRuns(ws, filter),
    // Keep the current rows on screen while the next page loads.
    placeholderData: keepPreviousData,
    // Keep the list current while something is still running.
    refetchInterval: (query) =>
      query.state.data?.items.some((r) => isActive(r.status)) ? 5000 : false,
  });
  const runs = q.data?.items ?? noRuns;
  const total = q.data?.total ?? 0;
  const pages = Math.max(1, Math.ceil(total / pageSize));
  const flows = kind === 'flow';
  const deletable = runs.filter((r) => !isActive(r.status));

  /** Moves to another page (or filter), dropping the selection, which is per page. */
  const go = (next: number) => {
    setPage(Math.min(Math.max(1, next), pages));
    setSelected(new Set());
  };

  const remove = useMutation({
    mutationFn: (ids: string[]) => deleteRuns(ws, ids),
    onSuccess: (_, ids) => {
      setSelected(new Set());
      for (const id of ids) qc.removeQueries({ queryKey: qk.run(ws, id) });
      // Deleting the last rows of the last page moves back to the new last page.
      const last = Math.max(1, Math.ceil((total - ids.length) / pageSize));
      if (page > last) setPage(last);
      void qc.invalidateQueries({ queryKey: qk.runs(ws) });
      // A flow's last run may be among them.
      void qc.invalidateQueries({ queryKey: qk.flows(ws) });
      void qc.invalidateQueries({ queryKey: qk.anyFlow(ws) });
    },
  });
  const confirmDelete = (ids: string[]) => {
    const what = ids.length === 1 ? 'this run' : `${String(ids.length)} runs`;
    if (window.confirm(`Delete ${what} with all results and logs? This cannot be undone.`)) {
      remove.mutate(ids);
    }
  };

  const toggle = (id: string) => {
    const next = new Set(selected);
    if (next.has(id)) next.delete(id);
    else next.add(id);
    setSelected(next);
  };
  const allSelected = deletable.length > 0 && deletable.every((r) => selected.has(r.id));
  const someSelected = deletable.some((r) => selected.has(r.id));

  const from = total === 0 ? 0 : (page - 1) * pageSize + 1;
  const to = Math.min(total, page * pageSize);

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
                  go(1);
                }}
              >
                <option value="load">Load tests</option>
                <option value="flow">Automation tests</option>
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
                  go(1);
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
      {remove.error && <ErrorAlert error={remove.error} />}
      {q.isSuccess && total === 0 && (
        <EmptyState title="No runs yet">
          {kind === 'flow' ? (
            <>
              Open <strong>Automation</strong>, choose a test and run it.
            </>
          ) : (
            <>
              Open a request, switch to <strong>Load test</strong> and start one.
            </>
          )}
        </EmptyState>
      )}

      {canEdit && selected.size > 0 && (
        <div className="flex flex-wrap items-center gap-3 rounded-md border border-zinc-200 bg-zinc-50 px-3 py-2 text-sm dark:border-zinc-800 dark:bg-zinc-900">
          <span>{selected.size} selected</span>
          <Button
            size="sm"
            variant="danger"
            disabled={remove.isPending}
            onClick={() => {
              confirmDelete([...selected]);
            }}
          >
            {remove.isPending ? 'Deleting…' : 'Delete selected'}
          </Button>
          <Button
            size="sm"
            variant="ghost"
            onClick={() => {
              setSelected(new Set());
            }}
          >
            Clear selection
          </Button>
        </div>
      )}

      {runs.length > 0 && (
        <div className="overflow-x-auto rounded-lg border border-zinc-200 dark:border-zinc-800">
          <table className="w-full min-w-[52rem] text-sm">
            <thead className="bg-zinc-100 text-left text-xs text-zinc-600 dark:bg-zinc-900 dark:text-zinc-400">
              <tr>
                {canEdit && (
                  <th className="w-8 px-3 py-2">
                    <input
                      type="checkbox"
                      aria-label="Select all finished runs on this page"
                      className="size-4"
                      checked={allSelected}
                      disabled={deletable.length === 0}
                      ref={(el) => {
                        if (el) el.indeterminate = someSelected && !allSelected;
                      }}
                      onChange={() => {
                        setSelected(allSelected ? new Set() : new Set(deletable.map((r) => r.id)));
                      }}
                    />
                  </th>
                )}
                <th className="px-3 py-2 font-medium">Status</th>
                <th className="px-3 py-2 font-medium">{flows ? 'Automation test' : 'Request'}</th>
                {!flows && <th className="px-3 py-2 font-medium">Profile</th>}
                <th className="px-3 py-2 font-medium">Queued</th>
                <th className="px-3 py-2 font-medium">Duration</th>
                {flows ? (
                  <th className="px-3 py-2 text-right font-medium">Steps passed</th>
                ) : (
                  <>
                    <th className="px-3 py-2 text-right font-medium">Requests</th>
                    <th className="px-3 py-2 text-right font-medium">p95</th>
                    <th className="px-3 py-2 text-right font-medium">Errors</th>
                  </>
                )}
                {canEdit && (
                  <th className="px-3 py-2">
                    <span className="sr-only">Actions</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {runs.map((r) => {
                const active = isActive(r.status);
                const label = `${r.requestName || 'Deleted request'} at ${formatDateTime(r.queuedAt)}`;
                return (
                  <tr
                    key={r.id}
                    className="cursor-pointer border-t border-zinc-200 hover:bg-zinc-50 dark:border-zinc-800 dark:hover:bg-zinc-900/60"
                    onClick={() => {
                      void navigate(`/w/${String(ws)}/runs/${r.id}`);
                    }}
                  >
                    {canEdit && (
                      <td
                        className="px-3 py-2"
                        onClick={(e) => {
                          e.stopPropagation();
                        }}
                      >
                        <input
                          type="checkbox"
                          aria-label={`Select run ${label}`}
                          className="size-4"
                          checked={selected.has(r.id)}
                          disabled={active}
                          title={active ? 'Abort the run before deleting it' : undefined}
                          onChange={() => {
                            toggle(r.id);
                          }}
                        />
                      </td>
                    )}
                    <td className="px-3 py-2">
                      <RunStatusBadge status={r.status} kind={r.kind} />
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
                    {!flows && (
                      <td className="px-3 py-2">
                        {r.load?.name ?? (r.kind === 'debug' ? 'Send' : '–')}
                      </td>
                    )}
                    <td className="px-3 py-2 whitespace-nowrap">{formatDateTime(r.queuedAt)}</td>
                    <td className="px-3 py-2">{runDuration(r)}</td>
                    {flows ? (
                      <td className="px-3 py-2 text-right tabular-nums">
                        {r.steps ? `${String(r.steps.passed)} of ${String(r.steps.total)}` : '–'}
                      </td>
                    ) : (
                      <>
                        <td className="px-3 py-2 text-right tabular-nums">
                          {r.summary ? formatInt(r.summary.totalRequests) : '–'}
                        </td>
                        <td className="px-3 py-2 text-right tabular-nums">
                          {r.summary ? formatMs(r.summary.durationMs.p95) : '–'}
                        </td>
                        <td className="px-3 py-2 text-right tabular-nums">
                          {r.summary ? formatPercent(r.summary.errorRate) : '–'}
                        </td>
                      </>
                    )}
                    {canEdit && (
                      <td className="px-3 py-2 text-right">
                        {/* A plain button: the ghost Button's text colour would win over red. */}
                        <button
                          type="button"
                          aria-label={`Delete run ${label}`}
                          title={active ? 'Abort the run before deleting it' : 'Delete this run'}
                          disabled={active || remove.isPending}
                          className="rounded-md px-2 py-1 text-xs font-medium text-red-600 hover:bg-red-50 focus-visible:ring-2 focus-visible:ring-indigo-500 focus-visible:outline-none disabled:cursor-not-allowed disabled:opacity-40 dark:text-red-400 dark:hover:bg-red-950/40"
                          onClick={(e) => {
                            e.stopPropagation();
                            confirmDelete([r.id]);
                          }}
                        >
                          Delete
                        </button>
                      </td>
                    )}
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}

      {total > 0 && (
        <nav
          aria-label="Pagination"
          className="flex flex-wrap items-center justify-between gap-3 text-sm"
        >
          <p className="text-zinc-600 dark:text-zinc-400">
            {formatInt(from)}–{formatInt(to)} of {formatInt(total)}
          </p>
          <div className="flex flex-wrap items-center gap-2">
            <label className="flex items-center gap-2 text-zinc-600 dark:text-zinc-400">
              Per page
              <Select
                className="w-20"
                value={String(pageSize)}
                onChange={(e) => {
                  setPageSize(Number(e.target.value));
                  setPage(1);
                  setSelected(new Set());
                }}
              >
                {PAGE_SIZES.map((n) => (
                  <option key={n} value={n}>
                    {n}
                  </option>
                ))}
              </Select>
            </label>
            <Button
              size="sm"
              aria-label="First page"
              disabled={page <= 1}
              onClick={() => {
                go(1);
              }}
            >
              «
            </Button>
            <Button
              size="sm"
              disabled={page <= 1}
              onClick={() => {
                go(page - 1);
              }}
            >
              ‹ Previous
            </Button>
            <label className="flex items-center gap-1.5 text-zinc-600 dark:text-zinc-400">
              Page
              {/* Uncontrolled and keyed by page: typing does not refetch; Enter or leaving does. */}
              <Input
                key={page}
                type="number"
                min={1}
                max={pages}
                defaultValue={page}
                className="w-20"
                onKeyDown={(e) => {
                  if (e.key === 'Enter') go(Number(e.currentTarget.value) || 1);
                }}
                onBlur={(e) => {
                  const n = Number(e.currentTarget.value) || 1;
                  if (n !== page) go(n);
                }}
              />
              of {formatInt(pages)}
            </label>
            <Button
              size="sm"
              disabled={page >= pages}
              onClick={() => {
                go(page + 1);
              }}
            >
              Next ›
            </Button>
            <Button
              size="sm"
              aria-label="Last page"
              disabled={page >= pages}
              onClick={() => {
                go(pages);
              }}
            >
              »
            </Button>
          </div>
        </nav>
      )}
    </div>
  );
}
