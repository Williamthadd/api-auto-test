import { ApiError } from '../../api/client';
import type { DependencyStatus } from '../../api/health';
import { StatusDot, type Tone } from '../../components/StatusDot';
import { useHealth } from './useHealth';

const labels: Record<string, string> = {
  mysql: 'MySQL',
  redis: 'Redis',
};

function toneFor(status: DependencyStatus): Tone {
  return status === 'ok' ? 'ok' : 'error';
}

interface Row {
  name: string;
  tone: Tone;
  detail: string;
}

function Rows({ rows }: { rows: Row[] }) {
  return (
    <ul className="divide-y divide-zinc-200 dark:divide-zinc-800">
      {rows.map((row) => (
        <li key={row.name} className="flex items-center justify-between gap-4 py-2.5">
          <span className="flex items-center gap-2.5 font-medium">
            <StatusDot tone={row.tone} />
            {row.name}
          </span>
          <span className="text-sm text-zinc-600 tabular-nums dark:text-zinc-400">
            {row.detail}
          </span>
        </li>
      ))}
    </ul>
  );
}

/** Shows whether the API and its dependencies (MySQL, Redis, workers) are reachable. */
export function SystemStatus() {
  const { data, error, isPending, isFetching, refetch } = useHealth();

  let summary: { tone: Tone; text: string };
  let rows: Row[] = [];

  if (isPending) {
    summary = { tone: 'pending', text: 'Checking…' };
  } else if (error) {
    const unreachable = !(error instanceof ApiError) || error.status === 0 || error.status >= 500;
    summary = { tone: 'error', text: unreachable ? 'API unreachable' : 'API error' };
    rows = [{ name: 'API', tone: 'error', detail: error.message }];
  } else {
    summary =
      data.status === 'ok'
        ? { tone: 'ok', text: 'All systems operational' }
        : { tone: 'warn', text: 'Degraded' };
    rows = [
      { name: 'API', tone: 'ok', detail: `${data.version.version} · ${data.env}` },
      ...data.checks.map((c) => ({
        name: labels[c.name] ?? c.name,
        tone: toneFor(c.status),
        detail: c.status === 'ok' ? `${c.latencyMs} ms` : 'unavailable',
      })),
    ];
    if (data.workers) {
      const n = data.workers.active;
      rows.push({
        name: 'Workers',
        tone: n > 0 ? 'ok' : 'warn',
        detail: n > 0 ? `${n} active` : 'none running',
      });
    }
  }

  return (
    <section
      aria-labelledby="system-status-heading"
      className="rounded-xl border border-zinc-200 bg-white p-5 shadow-sm dark:border-zinc-800 dark:bg-zinc-900"
    >
      <div className="mb-3 flex items-center justify-between gap-4">
        <h2 id="system-status-heading" className="text-base font-semibold">
          System status
        </h2>
        <button
          type="button"
          onClick={() => void refetch()}
          disabled={isFetching}
          className="rounded-md px-2.5 py-1 text-sm text-zinc-700 hover:bg-zinc-100 focus-visible:ring-2 focus-visible:ring-indigo-500 focus-visible:outline-none disabled:opacity-50 dark:text-zinc-300 dark:hover:bg-zinc-800"
        >
          {isFetching ? 'Refreshing…' : 'Refresh'}
        </button>
      </div>
      <p role="status" className="mb-2 flex items-center gap-2 text-sm">
        <StatusDot tone={summary.tone} />
        {summary.text}
      </p>
      <Rows rows={rows} />
    </section>
  );
}
