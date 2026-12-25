import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Route, Routes } from 'react-router';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Run } from '../../api/types';
import { must } from '../../test/must';
import { renderApp, routeFetch } from '../../test/utils';
import { RunsPage } from './RunsPage';

function run(id: string, over: Partial<Run> = {}): Run {
  return {
    id,
    kind: 'load',
    status: 'passed',
    requestId: 1,
    flowId: null,
    environmentId: 1,
    loadProfileId: null,
    targetHost: '127.0.0.1',
    exitCode: 0,
    createdBy: 1,
    queuedAt: '2026-11-07T10:00:00Z',
    startedAt: '2026-11-07T10:00:01Z',
    finishedAt: '2026-11-07T10:00:31Z',
    abortRequested: false,
    logLinesDropped: 0,
    requestName: 'List items',
    load: {
      loadProfileId: null,
      name: 'Load test',
      kind: 'load',
      spec: { executor: 'constant-vus', thinkTime: { minMs: 0, maxMs: 0 } },
      thresholds: [],
    },
    summary: {
      totalRequests: 1234,
      failedRequests: 2,
      errorRate: 0.0016,
      avgRps: 41,
      maxVus: 10,
      durationMs: { avg: 2, p50: 2, p90: 3, p95: 4.5, p99: 8, max: 20 },
      dataSentBytes: 1,
      dataReceivedBytes: 2,
      scriptErrors: 0,
      thresholds: [],
      checks: [],
      statusCodes: {},
    },
    ...over,
  };
}

/** Serves the run list by page; `items(page, limit)` builds each page. */
function setup({
  total,
  items,
  role = 'editor',
}: {
  total: number;
  items: (page: number, limit: number) => Run[];
  role?: string;
}) {
  const api = routeFetch({
    'GET /me': () => ({ user: { id: 1 }, workspaces: [{ id: 1, name: 'W', role }] }),
    'GET /workspaces/1/runs': (_, url) => {
      const page = Number(url.searchParams.get('page'));
      const limit = Number(url.searchParams.get('limit'));
      return { items: items(page, limit), nextBefore: null, total, page, pageSize: limit };
    },
    'POST /workspaces/1/runs/delete': (body) => ({
      deleted: (body as { ids: string[] }).ids.length,
    }),
  });
  renderApp(
    <Routes>
      <Route path="/w/:workspaceId/runs" element={<RunsPage />} />
      <Route path="/w/:workspaceId/runs/:runId" element={<p>detail page</p>} />
    </Routes>,
    '/w/1/runs',
  );
  return api;
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe('RunsPage', () => {
  it('lists finished runs with their results', async () => {
    setup({ total: 2, items: () => [run('R2'), run('R1', { status: 'failed' })] });
    expect(await screen.findAllByText('List items')).toHaveLength(2);
    expect(screen.getByText('Passed')).toBeInTheDocument();
    expect(screen.getByText('Thresholds failed')).toBeInTheDocument();
    expect(screen.getAllByText('1,234').length).toBeGreaterThan(0);
    expect(screen.getAllByText('4.5 ms').length).toBeGreaterThan(0);
    expect(screen.getByText('1–2 of 2')).toBeInTheDocument();
  });

  it('lists runs of automation tests with their passed steps', async () => {
    const asked: string[] = [];
    const flowRun = run('F1', {
      kind: 'flow',
      status: 'failed',
      requestId: null,
      flowId: 7,
      requestName: 'Smoke',
      load: undefined,
      summary: undefined,
      steps: { total: 5, passed: 3, failed: 1, skipped: 1 },
    });
    routeFetch({
      'GET /me': () => ({
        user: { id: 1 },
        workspaces: [{ id: 1, name: 'W', role: 'viewer' }],
      }),
      'GET /workspaces/1/runs': (_, url) => {
        asked.push(url.searchParams.get('kind') ?? '');
        const items = asked.at(-1) === 'flow' ? [flowRun] : [run('R1')];
        return { items, nextBefore: null, total: 1, page: 1, pageSize: 25 };
      },
    });
    renderApp(
      <Routes>
        <Route path="/w/:workspaceId/runs" element={<RunsPage />} />
      </Routes>,
      '/w/1/runs',
    );
    await screen.findByText('List items');
    await userEvent.selectOptions(screen.getByLabelText('Kind'), 'Automation tests');
    const row = must((await screen.findByRole('link', { name: 'Smoke' })).closest('tr'));
    expect(asked).toEqual(['load', 'flow']);
    expect(screen.getByRole('columnheader', { name: 'Steps passed' })).toBeInTheDocument();
    expect(screen.queryByRole('columnheader', { name: 'p95' })).not.toBeInTheDocument();
    expect(row).toHaveTextContent('3 of 5');
    // Thresholds belong to load tests.
    expect(within(row).getByText('Failed')).toBeInTheDocument();
  });

  it('shows an empty state', async () => {
    setup({ total: 0, items: () => [] });
    expect(await screen.findByText('No runs yet')).toBeInTheDocument();
    expect(screen.queryByRole('navigation', { name: 'Pagination' })).not.toBeInTheDocument();
  });

  it('pages by number, with first, previous, next, last, a page field and a page size', async () => {
    setup({
      total: 120,
      items: (page) => [run(`P${String(page)}`, { requestName: `Run on page ${String(page)}` })],
    });
    const user = userEvent.setup();
    expect(await screen.findByText('Run on page 1')).toBeInTheDocument();
    const nav = screen.getByRole('navigation', { name: 'Pagination' });
    expect(nav).toHaveTextContent('1–50 of 120');
    expect(nav).toHaveTextContent('of 3');
    expect(within(nav).getByRole('button', { name: '‹ Previous' })).toBeDisabled();

    await user.click(within(nav).getByRole('button', { name: 'Next ›' }));
    expect(await screen.findByText('Run on page 2')).toBeInTheDocument();
    expect(nav).toHaveTextContent('51–100 of 120');

    await user.click(within(nav).getByRole('button', { name: 'Last page' }));
    expect(await screen.findByText('Run on page 3')).toBeInTheDocument();
    expect(within(nav).getByRole('button', { name: 'Next ›' })).toBeDisabled();

    const field = within(nav).getByRole('spinbutton');
    await user.clear(field);
    await user.type(field, '2{Enter}');
    expect(await screen.findByText('Run on page 2')).toBeInTheDocument();

    await user.selectOptions(within(nav).getByRole('combobox'), '100');
    expect(await screen.findByText('Run on page 1')).toBeInTheDocument();
    expect(nav).toHaveTextContent('1–100 of 120');

    expect(fetchArgs().map((a) => a.page)).toEqual(['1', '2', '3', '2', '1']);
  });

  it('asks for the page and page size it shows', async () => {
    setup({ total: 120, items: () => [run('R1')] });
    await screen.findByText('List items');
    await userEvent.click(screen.getByRole('button', { name: 'Next ›' }));
    await waitFor(() => {
      expect(fetchArgs().at(-1)).toEqual({ page: '2', limit: '50', kind: 'load' });
    });
  });

  it('opens the run detail when a row is clicked', async () => {
    setup({ total: 1, items: () => [run('R1')] });
    await userEvent.click(await screen.findByText('List items'));
    expect(await screen.findByText('detail page')).toBeInTheDocument();
  });

  it('deletes one finished run after confirming, and protects active runs', async () => {
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true);
    const api = setup({
      total: 2,
      items: () => [
        run('R2', { status: 'running', requestName: 'Busy' }),
        run('R1', { requestName: 'Done' }),
      ],
    });
    await screen.findByText('Done');
    expect(screen.getByRole('button', { name: /^Delete run Busy/ })).toBeDisabled();

    await userEvent.click(screen.getByRole('button', { name: /^Delete run Done/ }));
    await waitFor(() => {
      expect(api.calls.some((c) => c.path.endsWith('/runs/delete'))).toBe(true);
    });
    expect(api.calls.find((c) => c.path.endsWith('/runs/delete'))?.body).toEqual({
      ids: ['R1'],
    });
    expect(confirm).toHaveBeenCalledWith(expect.stringMatching(/cannot be undone/));
  });

  it('does nothing when the confirmation is cancelled', async () => {
    vi.spyOn(window, 'confirm').mockReturnValue(false);
    const api = setup({ total: 1, items: () => [run('R1')] });
    await screen.findByText('List items');
    await userEvent.click(screen.getByRole('button', { name: /^Delete run/ }));
    expect(api.calls.some((c) => c.path.endsWith('/runs/delete'))).toBe(false);
  });

  it('deletes the selected finished runs of a page at once', async () => {
    vi.spyOn(window, 'confirm').mockReturnValue(true);
    const api = setup({
      total: 3,
      items: () => [
        run('R3', { requestName: 'Third' }),
        run('R2', { status: 'queued', requestName: 'Waiting' }),
        run('R1', { requestName: 'First' }),
      ],
    });
    await screen.findByText('Third');
    expect(screen.getByRole('checkbox', { name: /^Select run Waiting/ })).toBeDisabled();

    await userEvent.click(
      screen.getByRole('checkbox', { name: 'Select all finished runs on this page' }),
    );
    expect(screen.getByText('2 selected')).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Delete selected' }));
    await waitFor(() => {
      expect(api.calls.find((c) => c.path.endsWith('/runs/delete'))?.body).toEqual({
        ids: ['R3', 'R1'],
      });
    });
  });

  it('shows no delete controls to viewers', async () => {
    setup({ total: 1, items: () => [run('R1')], role: 'viewer' });
    await screen.findByText('List items');
    await waitFor(() => {
      expect(screen.queryByRole('button', { name: /^Delete run/ })).not.toBeInTheDocument();
    });
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument();
  });
});

/** Query parameters of each run-list request, in order. */
function fetchArgs(): Record<string, string>[] {
  const fetchMock = vi.mocked(fetch);
  const out: Record<string, string>[] = [];
  for (const [input] of fetchMock.mock.calls) {
    const url = new URL(
      typeof input === 'string' ? input : input instanceof URL ? input.href : input.url,
      'http://x',
    );
    if (url.pathname.endsWith('/workspaces/1/runs')) out.push(Object.fromEntries(url.searchParams));
  }
  return out;
}
