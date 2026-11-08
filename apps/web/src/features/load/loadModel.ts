import type {
  LoadKind,
  LoadProfile,
  LoadProfileSpec,
  LoadSpec,
  Quota,
  Stage,
  Threshold,
} from '../../api/types';

export type Executor = 'constant-vus' | 'ramping-vus' | 'constant-arrival-rate';

export const EXECUTORS: { id: Executor; label: string; hint: string }[] = [
  {
    id: 'constant-vus',
    label: 'Constant VUs',
    hint: 'A fixed number of virtual users for a duration.',
  },
  {
    id: 'ramping-vus',
    label: 'Ramping VUs (stages)',
    hint: 'VUs ramp linearly to each stage target.',
  },
  {
    id: 'constant-arrival-rate',
    label: 'Constant arrival rate',
    hint: 'Starts a fixed number of iterations per time unit, adding VUs as needed.',
  },
];

/** Everything the load form edits. Converted to the API's LoadProfileSpec on start. */
export interface LoadDraft {
  name: string;
  kind: LoadKind;
  executor: Executor;
  vus: number;
  durationSec: number;
  startVus: number;
  stages: Stage[];
  rate: number;
  timeUnitSec: number;
  preAllocatedVus: number;
  maxVus: number;
  thinkMinMs: number;
  thinkMaxMs: number;
  gracefulStopSec: number;
  thresholds: Threshold[];
}

export const DEFAULT_THRESHOLDS: Threshold[] = [
  { metric: 'http_req_duration', stat: 'p(95)', op: '<', value: 500, abortOnFail: false },
  { metric: 'http_req_failed', stat: 'rate', op: '<', value: 0.01, abortOnFail: false },
];

const base: Omit<LoadDraft, 'name' | 'kind' | 'executor' | 'stages'> = {
  vus: 5,
  durationSec: 30,
  startVus: 0,
  rate: 10,
  timeUnitSec: 1,
  preAllocatedVus: 5,
  maxVus: 20,
  thinkMinMs: 0,
  thinkMaxMs: 0,
  gracefulStopSec: 30,
  thresholds: DEFAULT_THRESHOLDS,
};

export interface Preset {
  kind: LoadKind;
  label: string;
  description: string;
  draft: LoadDraft;
}

/**
 * Presets sized to fit the default workspace quota (100 VUs, 10 minutes), so
 * they start without changes. Every field stays editable.
 */
export const PRESETS: Preset[] = [
  {
    kind: 'load',
    label: 'Load',
    description: 'Ramp to the expected load, hold it, ramp down.',
    draft: {
      ...base,
      name: 'Load test',
      kind: 'load',
      executor: 'ramping-vus',
      stages: [
        { durationSec: 30, target: 10 },
        { durationSec: 60, target: 10 },
        { durationSec: 15, target: 0 },
      ],
    },
  },
  {
    kind: 'stress',
    label: 'Stress',
    description: 'Step up beyond normal load to find the breaking point.',
    draft: {
      ...base,
      name: 'Stress test',
      kind: 'stress',
      executor: 'ramping-vus',
      stages: [
        { durationSec: 30, target: 20 },
        { durationSec: 60, target: 20 },
        { durationSec: 30, target: 50 },
        { durationSec: 60, target: 50 },
        { durationSec: 30, target: 100 },
        { durationSec: 60, target: 100 },
        { durationSec: 30, target: 0 },
      ],
    },
  },
  {
    kind: 'spike',
    label: 'Spike',
    description: 'A sudden burst of users, then back to baseline.',
    draft: {
      ...base,
      name: 'Spike test',
      kind: 'spike',
      executor: 'ramping-vus',
      startVus: 2,
      stages: [
        { durationSec: 20, target: 2 },
        { durationSec: 10, target: 100 },
        { durationSec: 30, target: 100 },
        { durationSec: 10, target: 2 },
        { durationSec: 30, target: 2 },
      ],
    },
  },
  {
    kind: 'soak',
    label: 'Soak',
    description:
      'Moderate load held for a long time to reveal leaks. Raise the duration (quota permitting).',
    draft: {
      ...base,
      name: 'Soak test',
      kind: 'soak',
      executor: 'constant-vus',
      vus: 10,
      durationSec: 600,
      thinkMinMs: 500,
      thinkMaxMs: 1500,
      stages: [{ durationSec: 600, target: 10 }],
    },
  },
  {
    kind: 'custom',
    label: 'Custom',
    description: 'Start from a short constant load and shape it yourself.',
    draft: {
      ...base,
      name: 'Custom test',
      kind: 'custom',
      executor: 'constant-vus',
      stages: [{ durationSec: 30, target: 5 }],
    },
  },
];

export function presetDraft(kind: LoadKind): LoadDraft {
  const p = PRESETS.find((x) => x.kind === kind) ?? PRESETS[PRESETS.length - 1];
  if (!p) throw new Error('no presets');
  return structuredClone(p.draft);
}

/** The API spec: only the fields of the chosen executor (the server drops the rest anyway). */
export function toProfileSpec(d: LoadDraft): LoadProfileSpec {
  const thinkTime = { minMs: d.thinkMinMs, maxMs: Math.max(d.thinkMinMs, d.thinkMaxMs) };
  let spec: LoadSpec;
  switch (d.executor) {
    case 'constant-vus':
      spec = { executor: d.executor, vus: d.vus, durationSec: d.durationSec, thinkTime };
      break;
    case 'ramping-vus':
      spec = { executor: d.executor, startVus: d.startVus, stages: d.stages, thinkTime };
      break;
    case 'constant-arrival-rate':
      spec = {
        executor: d.executor,
        rate: d.rate,
        timeUnitSec: d.timeUnitSec,
        durationSec: d.durationSec,
        preAllocatedVus: d.preAllocatedVus,
        maxVus: d.maxVus,
        thinkTime,
      };
      break;
  }
  spec.gracefulStopSec = d.gracefulStopSec;
  return { name: d.name.trim() || 'Load test', kind: d.kind, spec, thresholds: d.thresholds };
}

/** Loads a saved profile into the form (unsupported executors fall back to the custom preset). */
export function draftFromProfile(p: LoadProfile): LoadDraft {
  const d = presetDraft(p.kind);
  const s = p.spec;
  const known = EXECUTORS.some((e) => e.id === s.executor);
  return {
    ...d,
    name: p.name,
    kind: p.kind,
    executor: known ? (s.executor as Executor) : d.executor,
    vus: s.vus ?? d.vus,
    durationSec: s.durationSec ?? d.durationSec,
    startVus: s.startVus ?? d.startVus,
    stages: s.stages && s.stages.length > 0 ? s.stages : d.stages,
    rate: s.rate ?? d.rate,
    timeUnitSec: s.timeUnitSec ?? d.timeUnitSec,
    preAllocatedVus: s.preAllocatedVus ?? d.preAllocatedVus,
    maxVus: s.maxVus ?? d.maxVus,
    thinkMinMs: s.thinkTime.minMs,
    thinkMaxMs: s.thinkTime.maxMs,
    gracefulStopSec: s.gracefulStopSec ?? d.gracefulStopSec,
    thresholds: p.thresholds,
  };
}

/** Peak concurrent VUs (what the VU quota is checked against). */
export function peakVus(d: LoadDraft): number {
  switch (d.executor) {
    case 'ramping-vus':
      return Math.max(d.startVus, ...d.stages.map((s) => s.target));
    case 'constant-arrival-rate':
      return d.maxVus;
    default:
      return d.vus;
  }
}

export function totalDurationSec(d: LoadDraft): number {
  return d.executor === 'ramping-vus'
    ? d.stages.reduce((n, s) => n + s.durationSec, 0)
    : d.durationSec;
}

/** VU (or rate) curve as [t, value] points for the preview chart. */
export function profileCurve(d: LoadDraft): [number, number][] {
  if (d.executor !== 'ramping-vus') {
    const v = d.executor === 'constant-arrival-rate' ? d.rate : d.vus;
    return [
      [0, v],
      [d.durationSec, v],
    ];
  }
  const pts: [number, number][] = [[0, d.startVus]];
  let t = 0;
  for (const s of d.stages) {
    t += s.durationSec;
    pts.push([t, s.target]);
  }
  return pts;
}

// --- thresholds -------------------------------------------------------------

type MetricType = 'trend' | 'rate' | 'counter' | 'gauge';

/** Metrics thresholds may use (subset of domain/loadprofile.go thresholdMetrics). */
export const THRESHOLD_METRICS: { metric: string; type: MetricType; label: string }[] = [
  { metric: 'http_req_duration', type: 'trend', label: 'Request duration (ms)' },
  { metric: 'http_req_waiting', type: 'trend', label: 'Time to first byte (ms)' },
  { metric: 'http_req_failed', type: 'rate', label: 'Failed request rate (0–1)' },
  { metric: 'checks', type: 'rate', label: 'Check pass rate (0–1)' },
  { metric: 'http_reqs', type: 'counter', label: 'Requests' },
  { metric: 'iterations', type: 'counter', label: 'Iterations' },
  { metric: 'iteration_duration', type: 'trend', label: 'Iteration duration (ms)' },
  { metric: 'ws_connecting', type: 'trend', label: 'WebSocket connect time (ms)' },
  { metric: 'ws_expect_latency_ms', type: 'trend', label: 'WebSocket expect latency (ms)' },
  { metric: 'script_errors', type: 'counter', label: 'Script errors' },
];

export function statsFor(metric: string): string[] {
  const type = THRESHOLD_METRICS.find((m) => m.metric === metric)?.type ?? 'trend';
  switch (type) {
    case 'rate':
      return ['rate'];
    case 'counter':
      return ['count', 'rate'];
    case 'gauge':
      return ['value'];
    default:
      return ['p(95)', 'p(99)', 'p(90)', 'avg', 'med', 'min', 'max'];
  }
}

export function newThreshold(): Threshold {
  return { metric: 'http_req_duration', stat: 'p(95)', op: '<', value: 500, abortOnFail: false };
}

/** k6 expression for display, e.g. "p(95)<500". */
export function thresholdExpression(t: Threshold): string {
  return `${t.stat}${t.op}${String(t.value)}`;
}

// --- validation (mirrors the server; the server re-validates) ---------------

const MAX_TOTAL_SEC = 7 * 24 * 3600;

function between(errors: string[], label: string, n: number, lo: number, hi: number) {
  if (!Number.isInteger(n) || n < lo || n > hi) {
    errors.push(`${label} must be a whole number between ${String(lo)} and ${String(hi)}.`);
  }
}

/** Problems that would make the API reject the run, plus quota excesses (named). */
export function validateLoad(d: LoadDraft, quota?: Quota): string[] {
  const errors: string[] = [];
  switch (d.executor) {
    case 'constant-vus':
      between(errors, 'VUs', d.vus, 1, 100_000);
      between(errors, 'Duration', d.durationSec, 1, MAX_TOTAL_SEC);
      break;
    case 'ramping-vus':
      between(errors, 'Start VUs', d.startVus, 0, 100_000);
      if (d.stages.length === 0 || d.stages.length > 50) errors.push('Use 1 to 50 stages.');
      d.stages.forEach((s, i) => {
        between(errors, `Stage ${String(i + 1)} duration`, s.durationSec, 1, MAX_TOTAL_SEC);
        between(errors, `Stage ${String(i + 1)} target`, s.target, 0, 100_000);
      });
      break;
    case 'constant-arrival-rate':
      between(errors, 'Rate', d.rate, 1, 1_000_000);
      between(errors, 'Time unit', d.timeUnitSec, 1, 3600);
      between(errors, 'Duration', d.durationSec, 1, MAX_TOTAL_SEC);
      between(errors, 'Pre-allocated VUs', d.preAllocatedVus, 1, 100_000);
      between(errors, 'Max VUs', d.maxVus, 1, 100_000);
      if (d.maxVus < d.preAllocatedVus)
        errors.push('Max VUs must be at least the pre-allocated VUs.');
      break;
  }
  between(errors, 'Think time min', d.thinkMinMs, 0, 600_000);
  between(errors, 'Think time max', d.thinkMaxMs, 0, 600_000);
  between(errors, 'Graceful stop', d.gracefulStopSec, 0, 3600);
  d.thresholds.forEach((t, i) => {
    if (!Number.isFinite(t.value) || t.value < 0) {
      errors.push(`Threshold ${String(i + 1)} needs a value of 0 or more.`);
    }
  });
  if (quota) {
    const peak = peakVus(d);
    const total = totalDurationSec(d);
    if (peak > quota.maxVus) {
      errors.push(
        `Peak VUs ${String(peak)} exceed the workspace quota maxVus (${String(quota.maxVus)}).`,
      );
    }
    if (total > quota.maxDurationSec) {
      errors.push(
        `Duration ${String(total)} s exceeds the workspace quota maxDurationSec (${String(quota.maxDurationSec)} s).`,
      );
    }
  }
  return errors;
}
