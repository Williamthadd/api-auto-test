import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import { fetchMcpActivities, type McpActivityFilter } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { McpActivity } from '../../api/types';
import { Pagination } from '../../components/Pagination';
import {
  Badge,
  EmptyState,
  ErrorAlert,
  Field,
  Select,
  Spinner,
  type Tone,
} from '../../components/ui';
import { formatDateTime, formatMs } from '../../lib/format';
import { useWorkspaceId } from '../workspace/hooks';
import { ActivityDetail } from './ActivityDetail';

const REFRESH_MS = 5000;

const FILTERS: Record<McpActivityFilter['filter'], string> = {
  '': 'Everything',
  changes: 'Changes only',
  reads: 'Reads only',
  problems: 'Refused or failed',
};

/** What happened in one or two words. */
function resultOf(a: McpActivity): { tone: Tone; label: string } {
  switch (a.status) {
    case 'started':
      return { tone: 'info', label: 'Running' };
    case 'unchanged':
      return { tone: 'neutral', label: 'No change' };
    case 'refused':
      return { tone: 'error', label: 'Refused' };
    case 'failed':
      return { tone: 'error', label: 'Failed' };
    case 'interrupted':
      return { tone: 'error', label: 'Interrupted' };
    case 'done':
      switch (a.action) {
        case 'create':
          return { tone: 'ok', label: 'Added' };
        case 'update':
          return { tone: 'info', label: 'Changed' };
        case 'delete':
          return { tone: 'warn', label: 'Deleted' };
        default:
          return { tone: 'neutral', label: 'Read' };
      }
  }
}

/** Route element for /w/:workspaceId/ai-activity: what AI tools did through the MCP server. */
export function AiActivityPage() {
  const ws = useWorkspaceId();
  const qc = useQueryClient();
  const [filter, setFilter] = useState<McpActivityFilter['filter']>('');
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(50);
  const [open, setOpen] = useState<ReadonlySet<number>>(new Set());

  const f: McpActivityFilter = { filter, page, limit: pageSize };
  const q = useQuery({
    queryKey: qk.mcpActivities(ws, f),
    queryFn: () => fetchMcpActivities(ws, f),
    placeholderData: keepPreviousData,
    // The page is there to watch an AI at work.
    refetchInterval: REFRESH_MS,
    refetchOnWindowFocus: 'always',
  });
  const items = q.data?.items ?? [];
  const total = q.data?.total ?? 0;

  // The AI did something: the collections beside this page and opened requests
  // are out of date.
  const progress = q.data
    ? `${String(total)} ${String(items.filter((a) => a.status === 'started').length)}`
    : '';
  useEffect(() => {
    if (progress === '') return;
    void qc.invalidateQueries({ queryKey: qk.tree(ws) });
    void qc.invalidateQueries({ queryKey: qk.anyRequest(ws) });
    void qc.invalidateQueries({ queryKey: qk.flows(ws) });
    void qc.invalidateQueries({ queryKey: qk.anyFlow(ws) });
  }, [progress, qc, ws]);

  const toggle = (id: number) => {
    const next = new Set(open);
    if (!next.delete(id)) next.add(id);
    setOpen(next);
  };

  return (
    <div className="flex flex-col gap-4 p-4">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div className="max-w-2xl">
          <h2 className="text-lg font-semibold">AI activity</h2>
          <p className="text-sm text-zinc-600 dark:text-zinc-400">
            What the AI chat and AI tools connected to the MCP server did here, newest first.
            Passwords and tokens are shown as [[hidden]]. The list updates by itself.
          </p>
        </div>
        <Field label="Show">
          {(id) => (
            <Select
              id={id}
              value={filter}
              onChange={(e) => {
                setFilter(e.target.value as McpActivityFilter['filter']);
                setPage(1);
              }}
            >
              {Object.entries(FILTERS).map(([value, label]) => (
                <option key={value} value={value}>
                  {label}
                </option>
              ))}
            </Select>
          )}
        </Field>
      </div>

      {q.isPending && <Spinner />}
      {q.error && <ErrorAlert error={q.error} />}
      {q.isSuccess &&
        total === 0 &&
        (filter === '' ? (
          <EmptyState title="No AI activity yet">
            <p>
              When an AI reads, adds, changes or deletes requests here, you see it on this page. Use
              the AI chat on the right, or connect Claude Code from another project with:
            </p>
            <code className="mt-2 block rounded-md bg-zinc-100 p-2 text-left font-mono text-xs break-all text-zinc-700 dark:bg-zinc-900 dark:text-zinc-300">
              claude mcp add --transport http --scope user bichon-test {window.location.origin}
              /api/mcp
            </code>
          </EmptyState>
        ) : (
          <EmptyState title="Nothing here">No activity matches “{FILTERS[filter]}”.</EmptyState>
        ))}

      {items.length > 0 && (
        <ul
          aria-label="AI activity"
          className="divide-y divide-zinc-200 rounded-lg border border-zinc-200 dark:divide-zinc-800 dark:border-zinc-800"
        >
          {items.map((a) => {
            const result = resultOf(a);
            const expanded = open.has(a.id);
            const panel = `activity-${String(a.id)}`;
            return (
              <li key={a.id}>
                <button
                  type="button"
                  aria-expanded={expanded}
                  aria-controls={panel}
                  className="flex w-full items-start gap-3 px-3 py-2 text-left text-sm hover:bg-zinc-50 focus-visible:ring-2 focus-visible:ring-indigo-500 focus-visible:outline-none focus-visible:ring-inset dark:hover:bg-zinc-900/60"
                  onClick={() => {
                    toggle(a.id);
                  }}
                >
                  <span aria-hidden="true" className="w-3 shrink-0 text-zinc-400">
                    {expanded ? '▾' : '▸'}
                  </span>
                  <span className="w-20 shrink-0">
                    <Badge tone={result.tone}>{result.label}</Badge>
                  </span>
                  <span className="min-w-0 flex-1">
                    <span className="block break-words">{a.summary}</span>
                    <span className="block text-xs text-zinc-500">
                      <span className="sm:hidden">{formatDateTime(a.createdAt)} · </span>
                      {[
                        a.client || 'Unknown AI tool',
                        a.tool,
                        a.durationMs === null ? '' : formatMs(a.durationMs),
                      ]
                        .filter((part) => part !== '')
                        .join(' · ')}
                    </span>
                  </span>
                  <time
                    dateTime={a.createdAt}
                    className="shrink-0 text-xs whitespace-nowrap text-zinc-500 max-sm:hidden"
                  >
                    {formatDateTime(a.createdAt)}
                  </time>
                </button>
                {expanded && (
                  <div
                    id={panel}
                    className="border-t border-zinc-100 px-3 py-3 sm:pl-9 dark:border-zinc-900"
                  >
                    <ActivityDetail activity={a} />
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      )}

      {total > 0 && (
        <Pagination
          page={page}
          pageSize={pageSize}
          total={total}
          onPage={setPage}
          onPageSize={(n) => {
            setPageSize(n);
            setPage(1);
          }}
        />
      )}
    </div>
  );
}
