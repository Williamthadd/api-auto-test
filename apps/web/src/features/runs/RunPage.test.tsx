import { act, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Route, Routes } from 'react-router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { MetricSample, Run } from '../../api/types';
import { must } from '../../test/must';
import { renderApp, routeFetch } from '../../test/utils';
import { RunPage } from './RunPage';

class FakeSocket {
  static instances: FakeSocket[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((e: { data: string }) => void) | null = null;
  onclose: ((e: { code: number }) => void) | null = null;
  closed = false;
  readonly url: string;
  constructor(url: string) {
    this.url = url;
    FakeSocket.instances.push(this);
  }
  close() {
    this.closed = true;
  }
  emit(event: unknown) {
    this.onmessage?.({ data: JSON.stringify(event) });
  }
}

const baseRun: Run = {
  id: '01M6WDQNRD0E05Q09886M7KB15',
  kind: 'load',
  status: 'running',
  requestId: 4,
  flowId: null,
  environmentId: 1,
  loadProfileId: null,
  targetHost: '127.0.0.1',
  exitCode: null,
  createdBy: 1,
  queuedAt: '2026-11-08T01:00:00Z',
  startedAt: '2026-11-08T01:00:01Z',
  finishedAt: null,
  abortRequested: false,
  logLinesDropped: 0,
  requestName: 'List items',
  load: {
    loadProfileId: null,
    name: 'Custom test',
    kind: 'custom',
    spec: { executor: 'constant-vus', thinkTime: { minMs: 0, maxMs: 0 } },
    thresholds: [],
  },
};
const finished: Run = {
  ...baseRun,
  status: 'passed',
  exitCode: 0,
  finishedAt: '2026-11-08T01:00:31Z',
  summary: {
    totalRequests: 5000,
    failedRequests: 0,
    errorRate: 0,
    avgRps: 166.7,
    maxVus: 5,
    durationMs: { avg: 1, p50: 1, p90: 2, p95: 2.5, p99: 4, max: 9 },
    dataSentBytes: 1024,
    dataReceivedBytes: 2048,
    scriptErrors: 0,
    thresholds: [{ metric: 'http_req_duration', expression: 'p(95)<500', ok: true }],
    checks: [{ name: 'status is 2xx', passes: 5000, fails: 0 }],
    statusCodes: { '200': 5000 },
  },
};
const sample = (t: number, over: Partial<MetricSample> = {}): MetricSample => ({
  t,
  vus: 5,
  requests: 100,
  failed: 0,
  rps: 100,
  avgMs: 1,
  p95Ms: 2,
  errorRate: 0,
  checksPassed: 100,
  checksFailed: 0,
  dataSent: 0,
  dataReceived: 0,
  ...over,
});

beforeEach(() => {
  FakeSocket.instances = [];
  vi.stubGlobal('WebSocket', FakeSocket);
});
afterEach(() => {
  vi.unstubAllGlobals();
});

function setup(initial: Run, extra: Record<string, (b: unknown) => unknown> = {}) {
  let current = initial;
  const api = routeFetch({
    'GET /me': () => ({ user: { id: 1 }, workspaces: [{ id: 1, name: 'W', role: 'editor' }] }),
    [`GET /workspaces/1/runs/${initial.id}`]: () => current,
    [`GET /workspaces/1/runs/${initial.id}/metrics`]: () => ({ items: [sample(0), sample(1)] }),
    [`GET /workspaces/1/runs/${initial.id}/logs`]: () => ({ items: [] }),
    ...extra,
  });
  renderApp(
    <Routes>
      <Route path="/w/:workspaceId/runs/:runId" element={<RunPage />} />
    </Routes>,
    `/w/1/runs/${initial.id}`,
  );
  return {
    api,
    setCurrent: (r: Run) => {
      current = r;
    },
  };
}

describe('RunPage', () => {
  it('shows a finished run from REST with its summary and opens no socket', async () => {
    setup(finished);
    expect(await screen.findByRole('heading', { level: 2 })).toHaveTextContent('Passed');
    expect(screen.getAllByText('5,000').length).toBeGreaterThan(0); // tile and check count
    const thresholds = screen.getByRole('table', { name: 'Thresholds' });
    expect(thresholds).toHaveTextContent('p(95)<500');
    expect(screen.getByRole('table', { name: 'Checks' })).toHaveTextContent('status is 2xx');
    expect(screen.getByRole('table', { name: 'Status codes' })).toHaveTextContent('200');
    expect(screen.queryByRole('button', { name: 'Abort' })).not.toBeInTheDocument();
    expect(FakeSocket.instances).toHaveLength(0);
  });

  it('streams a running run, then switches to the stored result when it finishes', async () => {
    const { setCurrent } = setup(baseRun);
    expect(await screen.findByRole('heading', { level: 2 })).toHaveTextContent('Running');
    await waitFor(() => {
      expect(FakeSocket.instances).toHaveLength(1);
    });
    const socket = must(FakeSocket.instances[0]);
    expect(socket.url).toMatch(
      /^ws:\/\/.*\/api\/v1\/workspaces\/1\/runs\/01M6WDQNRD0E05Q09886M7KB15\/stream$/,
    );

    act(() => {
      socket.onopen?.();
      socket.emit({ type: 'status', run: baseRun });
      socket.emit({
        type: 'metrics',
        samples: [sample(0), sample(1, { vus: 8, rps: 250, p95Ms: 12 })],
      });
    });
    expect(await screen.findByText('Live')).toBeInTheDocument();
    expect(screen.getByText('250 /s')).toBeInTheDocument();
    expect(screen.getByText('12 ms')).toBeInTheDocument();

    // The run finishes: the stored copy (with the summary) takes over.
    setCurrent(finished);
    act(() => {
      socket.emit({ type: 'status', run: finished });
      socket.onclose?.({ code: 1000 });
    });
    await waitFor(() => {
      expect(screen.getByRole('heading', { level: 2 })).toHaveTextContent('Passed');
    });
    expect(await screen.findByRole('table', { name: 'Thresholds' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Abort' })).not.toBeInTheDocument();
  });

  it('does not duplicate samples when the stream resends history after reconnecting', async () => {
    setup(baseRun);
    await waitFor(() => {
      expect(FakeSocket.instances).toHaveLength(1);
    });
    const socket = must(FakeSocket.instances[0]);
    act(() => {
      socket.emit({ type: 'metrics', samples: [sample(0), sample(1)] });
      socket.emit({ type: 'metrics', samples: [sample(0), sample(1), sample(2)] });
    });
    // 3 distinct seconds x 100 requests, not 5 x 100.
    expect(await screen.findByText('300')).toBeInTheDocument();
  });

  it('aborts a running run', async () => {
    const aborting: Run = { ...baseRun, abortRequested: true };
    const { api } = setup(baseRun, {
      [`POST /workspaces/1/runs/${baseRun.id}/abort`]: () => aborting,
    });
    await userEvent.click(await screen.findByRole('button', { name: 'Abort' }));
    await waitFor(() => {
      expect(api.calls.some((c) => c.method === 'POST' && c.path.endsWith('/abort'))).toBe(true);
    });
    expect(await screen.findByRole('button', { name: 'Stopping…' })).toBeDisabled();
  });
});
