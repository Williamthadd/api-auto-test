import type { MetricSample, Run, RunEvent, RunLog, RunStatus, RunStep } from '../../api/types';

/** Everything the run page shows, built from REST and stream events. */
export interface RunViewState {
  run: Run | null;
  /** Per-second samples, ordered by t, one entry per second. */
  samples: MetricSample[];
  /** Captured log lines, ordered by seq, no duplicates. */
  logs: RunLog[];
  /** Steps of a flow run, ordered by seq. */
  steps: RunStep[];
}

export const emptyRunView: RunViewState = { run: null, samples: [], logs: [], steps: [] };

export function isActive(status: RunStatus): boolean {
  return status === 'queued' || status === 'running';
}

/**
 * Merges one stream event. Samples are keyed by t, so the history the server
 * resends after a reconnect replaces what is already shown instead of
 * duplicating it. Logs are keyed by seq for the same reason.
 */
export function applyRunEvent(state: RunViewState, event: RunEvent): RunViewState {
  switch (event.type) {
    case 'status':
      return { ...state, run: event.run };
    case 'metrics':
      return { ...state, samples: mergeSamples(state.samples, event.samples) };
    case 'log':
      return { ...state, logs: mergeLogs(state.logs, event.logs) };
    case 'steps':
      return { ...state, steps: mergeSteps(state.steps, event.steps) };
  }
}

export function mergeSamples(
  current: readonly MetricSample[],
  incoming: readonly MetricSample[],
): MetricSample[] {
  if (incoming.length === 0) return [...current];
  const byT = new Map<number, MetricSample>();
  for (const s of current) byT.set(s.t, s);
  for (const s of incoming) byT.set(s.t, s);
  return [...byT.values()].sort((a, b) => a.t - b.t);
}

export function mergeLogs(current: readonly RunLog[], incoming: readonly RunLog[]): RunLog[] {
  if (incoming.length === 0) return [...current];
  const bySeq = new Map<number, RunLog>();
  for (const l of current) bySeq.set(l.seq, l);
  for (const l of incoming) bySeq.set(l.seq, l);
  return [...bySeq.values()].sort((a, b) => a.seq - b.seq);
}

/** Steps are keyed by seq: an event carries the steps that changed, or all of them. */
export function mergeSteps(current: readonly RunStep[], incoming: readonly RunStep[]): RunStep[] {
  if (incoming.length === 0) return [...current];
  const bySeq = new Map<number, RunStep>();
  for (const s of current) bySeq.set(s.seq, s);
  for (const s of incoming) bySeq.set(s.seq, s);
  return [...bySeq.values()].sort((a, b) => a.seq - b.seq);
}

/** Last-known VU count and totals, for the stat tiles. */
export interface Totals {
  vus: number;
  requests: number;
  failed: number;
  errorRate: number;
  p95Ms: number;
  rps: number;
}

export function latestTotals(samples: readonly MetricSample[]): Totals | null {
  const last = samples[samples.length - 1];
  if (!last) return null;
  return {
    vus: last.vus,
    requests: samples.reduce((n, s) => n + s.requests, 0),
    failed: samples.reduce((n, s) => n + s.failed, 0),
    errorRate: last.errorRate,
    p95Ms: last.p95Ms,
    rps: last.rps,
  };
}

/** Backoff before reconnect attempt `n` (1-based): 1 s, 2 s, 4 s, capped at 8 s. */
export function reconnectDelayMs(attempt: number): number {
  return Math.min(8000, 1000 * 2 ** Math.max(0, attempt - 1));
}
