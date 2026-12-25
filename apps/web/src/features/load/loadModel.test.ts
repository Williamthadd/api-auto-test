import { describe, expect, it } from 'vitest';
import {
  DEFAULT_THRESHOLDS,
  PRESETS,
  THRESHOLD_METRICS,
  peakVus,
  presetDraft,
  profileCurve,
  statsFor,
  toProfileSpec,
  totalDurationSec,
  validateLoad,
} from './loadModel';
import { must } from '../../test/must';

const defaultQuota = {
  maxVus: 100,
  maxDurationSec: 600,
  maxConcurrentRuns: 5,
  maxRunsPerDay: 50,
  maxFlowRunsPerDay: 500,
};

describe('presets', () => {
  it.each(PRESETS.map((p) => [p.kind] as const))('%s fits the default workspace quota', (kind) => {
    const d = presetDraft(kind);
    if (kind === 'soak') {
      // The soak preset is sized to the default 10-minute limit.
      expect(totalDurationSec(d)).toBeLessThanOrEqual(defaultQuota.maxDurationSec);
    }
    expect(validateLoad(d, defaultQuota)).toEqual([]);
    expect(d.thresholds).toEqual(DEFAULT_THRESHOLDS);
  });

  it('are independent copies', () => {
    const a = presetDraft('load');
    must(a.stages[0]).target = 999;
    expect(must(presetDraft('load').stages[0]).target).toBe(10);
  });

  it('describe a stress test that ramps through steps', () => {
    const d = presetDraft('stress');
    expect(peakVus(d)).toBe(100);
    expect(profileCurve(d).at(-1)).toEqual([totalDurationSec(d), 0]);
  });
});

describe('toProfileSpec', () => {
  it('sends only the fields of the chosen executor', () => {
    const d = presetDraft('custom');
    d.executor = 'constant-vus';
    const { spec } = toProfileSpec(d);
    expect(spec).toMatchObject({ executor: 'constant-vus', vus: 5, durationSec: 30 });
    expect(spec).not.toHaveProperty('stages');
    expect(spec).not.toHaveProperty('rate');
  });

  it('builds a ramping spec from the stages', () => {
    const { spec } = toProfileSpec(presetDraft('load'));
    expect(spec.executor).toBe('ramping-vus');
    expect(spec.stages).toHaveLength(3);
    expect(spec).not.toHaveProperty('vus');
  });

  it('never lets think time max drop below min', () => {
    const d = presetDraft('load');
    d.thinkMinMs = 500;
    d.thinkMaxMs = 100;
    expect(toProfileSpec(d).spec.thinkTime).toEqual({ minMs: 500, maxMs: 500 });
  });

  it('falls back to a name when empty', () => {
    const d = presetDraft('load');
    d.name = '  ';
    expect(toProfileSpec(d).name).toBe('Load test');
  });
});

describe('validateLoad', () => {
  it.each([
    [
      'zero VUs',
      (d: ReturnType<typeof presetDraft>) => {
        d.executor = 'constant-vus';
        d.vus = 0;
      },
      'VUs must be',
    ],
    [
      'negative stage target',
      (d: ReturnType<typeof presetDraft>) => {
        must(d.stages[0]).target = -1;
      },
      'Stage 1 target',
    ],
    [
      'no stages',
      (d: ReturnType<typeof presetDraft>) => {
        d.stages = [];
      },
      'Use 1 to 50 stages',
    ],
    [
      'NaN duration',
      (d: ReturnType<typeof presetDraft>) => {
        d.executor = 'constant-vus';
        d.durationSec = NaN;
      },
      'Duration must be',
    ],
    [
      'negative threshold',
      (d: ReturnType<typeof presetDraft>) => {
        d.thresholds = [{ ...must(DEFAULT_THRESHOLDS[0]), value: -1 }];
      },
      'Threshold 1',
    ],
    [
      'max VUs below pre-allocated',
      (d: ReturnType<typeof presetDraft>) => {
        d.executor = 'constant-arrival-rate';
        d.preAllocatedVus = 10;
        d.maxVus = 5;
      },
      'Max VUs must be at least',
    ],
  ])('rejects %s', (_name, mutate, want) => {
    const d = presetDraft('load');
    mutate(d);
    expect(validateLoad(d).join('\n')).toContain(want);
  });

  it('names the quota that would be exceeded', () => {
    const d = presetDraft('stress');
    const errs = validateLoad(d, { ...defaultQuota, maxVus: 50, maxDurationSec: 60 }).join('\n');
    expect(errs).toContain('quota maxVus (50)');
    expect(errs).toContain('quota maxDurationSec (60 s)');
  });
});

describe('thresholds', () => {
  it('offers only statistics valid for the metric type', () => {
    expect(statsFor('http_req_failed')).toEqual(['rate']);
    expect(statsFor('http_reqs')).toEqual(['count', 'rate']);
    expect(statsFor('http_req_duration')).toContain('p(95)');
  });

  it('lists only metrics the server accepts', () => {
    // Mirror of thresholdMetrics in apps/api/internal/domain/loadprofile.go (subset).
    const server = new Set([
      'http_req_duration',
      'http_req_waiting',
      'http_req_failed',
      'checks',
      'http_reqs',
      'iterations',
      'iteration_duration',
      'ws_connecting',
      'ws_expect_latency_ms',
      'script_errors',
    ]);
    for (const m of THRESHOLD_METRICS) expect(server.has(m.metric)).toBe(true);
  });
});
