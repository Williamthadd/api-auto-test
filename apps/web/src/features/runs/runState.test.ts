import { describe, expect, it } from 'vitest';
import type { MetricSample, Run, RunStep } from '../../api/types';
import {
  applyRunEvent,
  emptyRunView,
  isActive,
  latestTotals,
  mergeLogs,
  mergeSamples,
  mergeSteps,
  reconnectDelayMs,
} from './runState';

function sample(t: number, over: Partial<MetricSample> = {}): MetricSample {
  return {
    t,
    vus: 5,
    requests: 10,
    failed: 1,
    rps: 10,
    avgMs: 2,
    p95Ms: 4,
    errorRate: 0.1,
    checksPassed: 9,
    checksFailed: 1,
    dataSent: 0,
    dataReceived: 0,
    ...over,
  };
}
const run = { id: 'R1', status: 'running' } as Run;

describe('steps of a flow run', () => {
  const step = (seq: number, status: RunStep['status']) => ({ seq, status }) as RunStep;

  it('updates only the steps an event carries, in the order of the run', () => {
    let s = applyRunEvent(emptyRunView, {
      type: 'steps',
      steps: [step(2, 'pending'), step(0, 'pending'), step(1, 'pending')],
    });
    s = applyRunEvent(s, { type: 'steps', steps: [step(0, 'passed'), step(1, 'running')] });
    expect(s.steps.map((x) => x.status)).toEqual(['passed', 'running', 'pending']);
  });

  it('accepts a change before the list of all steps', () => {
    const early = mergeSteps([], [step(1, 'running')]);
    const all = mergeSteps([step(0, 'passed'), step(1, 'pending'), step(2, 'pending')], early);
    expect(all.map((x) => x.status)).toEqual(['passed', 'running', 'pending']);
  });
});

describe('applyRunEvent', () => {
  it('replaces the run on status events', () => {
    const s = applyRunEvent(emptyRunView, { type: 'status', run });
    expect(s.run).toBe(run);
  });

  it('merges metrics sorted by t', () => {
    let s = applyRunEvent(emptyRunView, { type: 'metrics', samples: [sample(2), sample(0)] });
    s = applyRunEvent(s, { type: 'metrics', samples: [sample(1)] });
    expect(s.samples.map((x) => x.t)).toEqual([0, 1, 2]);
  });

  it('does not duplicate history that is resent after a reconnect', () => {
    const first = applyRunEvent(emptyRunView, { type: 'metrics', samples: [sample(0), sample(1)] });
    const again = applyRunEvent(first, {
      type: 'metrics',
      samples: [sample(0), sample(1), sample(2)],
    });
    expect(again.samples).toHaveLength(3);
  });

  it('lets a later sample for the same second win', () => {
    const a = mergeSamples([sample(1, { rps: 1 })], [sample(1, { rps: 9 })]);
    expect(a).toHaveLength(1);
    expect(a[0]?.rps).toBe(9);
  });

  it('merges logs by sequence number', () => {
    const l = (seq: number) => ({
      seq,
      tOffsetMs: 0,
      level: 'info',
      source: 'console',
      message: String(seq),
    });
    expect(mergeLogs([l(2), l(1)], [l(2), l(3)]).map((x) => x.seq)).toEqual([1, 2, 3]);
  });
});

describe('latestTotals', () => {
  it('is null without samples', () => {
    expect(latestTotals([])).toBeNull();
  });

  it('sums per-second counts and reads the latest gauges', () => {
    const t = latestTotals([sample(0), sample(1, { vus: 8, p95Ms: 9, rps: 12 })]);
    expect(t).toMatchObject({ vus: 8, requests: 20, failed: 2, p95Ms: 9, rps: 12 });
  });
});

describe('helpers', () => {
  it.each([
    ['queued', true],
    ['running', true],
    ['passed', false],
    ['failed', false],
    ['aborted', false],
    ['error', false],
  ] as const)('isActive(%s) = %s', (status, want) => {
    expect(isActive(status)).toBe(want);
  });

  it('backs off 1s, 2s, 4s and caps at 8s', () => {
    expect([1, 2, 3, 4, 5, 9].map(reconnectDelayMs)).toEqual([1000, 2000, 4000, 8000, 8000, 8000]);
  });
});
