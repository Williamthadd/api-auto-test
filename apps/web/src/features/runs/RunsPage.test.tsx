import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Route, Routes } from 'react-router';
import { describe, expect, it } from 'vitest';
import type { Run } from '../../api/types';
import { renderApp, routeFetch } from '../../test/utils';
import { RunsPage } from './RunsPage';

function run(id: string, over: Partial<Run> = {}): Run {
  return {
    id,
    kind: 'load',
    status: 'passed',
    requestId: 1,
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

function setup(pages: { items: Run[]; nextBefore: number | null }[]) {
  let n = 0;
  const api = routeFetch({
    'GET /workspaces/1/runs': () => pages[Math.min(n++, pages.length - 1)],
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

describe('RunsPage', () => {
  it('lists finished runs with their results', async () => {
    setup([{ items: [run('R2'), run('R1', { status: 'failed' })], nextBefore: null }]);
    expect(await screen.findAllByText('List items')).toHaveLength(2);
    expect(screen.getByText('Passed')).toBeInTheDocument();
    expect(screen.getByText('Thresholds failed')).toBeInTheDocument();
    expect(screen.getAllByText('1,234').length).toBeGreaterThan(0);
    expect(screen.getAllByText('4.5 ms').length).toBeGreaterThan(0);
  });

  it('shows an empty state', async () => {
    setup([{ items: [], nextBefore: null }]);
    expect(await screen.findByText('No runs yet')).toBeInTheDocument();
  });

  it('pages with the nextBefore cursor', async () => {
    const api = setup([
      { items: [run('R2')], nextBefore: 5 },
      { items: [run('R1', { requestName: 'Older run' })], nextBefore: null },
    ]);
    await screen.findByText('List items');
    await userEvent.click(screen.getByRole('button', { name: 'Load more' }));
    expect(await screen.findByText('Older run')).toBeInTheDocument();
    expect(api.calls.length).toBe(2);
    expect(screen.queryByRole('button', { name: 'Load more' })).not.toBeInTheDocument();
  });

  it('opens the run detail when a row is clicked', async () => {
    setup([{ items: [run('R1')], nextBefore: null }]);
    await userEvent.click(await screen.findByText('List items'));
    expect(await screen.findByText('detail page')).toBeInTheDocument();
  });
});
