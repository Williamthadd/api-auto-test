import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useId, useState } from 'react';
import { useNavigate } from 'react-router';
import { createLoadProfile, startRun } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { Threshold } from '../../api/types';
import { Alert, Button, Checkbox, ErrorAlert, Field, Input, Select } from '../../components/ui';
import { formatDuration } from '../../lib/format';
import {
  useCanEdit,
  useLoadProfiles,
  useQuota,
  useSelectedEnvironment,
  useWorkspaceId,
} from '../workspace/hooks';
import { DatasetPicker, type DatasetChoice } from './DatasetPicker';
import {
  EXECUTORS,
  PRESETS,
  THRESHOLD_METRICS,
  draftFromProfile,
  newThreshold,
  peakVus,
  presetDraft,
  profileCurve,
  statsFor,
  toProfileSpec,
  totalDurationSec,
  validateLoad,
  type Executor,
  type LoadDraft,
} from './loadModel';

function NumberField({
  label,
  value,
  onChange,
  min = 0,
  hint,
  disabled,
}: {
  label: string;
  value: number;
  onChange: (n: number) => void;
  min?: number;
  hint?: string;
  disabled?: boolean;
}) {
  return (
    <Field label={label} hint={hint}>
      {(id) => (
        <Input
          id={id}
          type="number"
          min={min}
          step={1}
          value={Number.isFinite(value) ? value : ''}
          disabled={disabled}
          onChange={(e) => {
            onChange(e.target.value === '' ? NaN : Number(e.target.value));
          }}
        />
      )}
    </Field>
  );
}

/** Small SVG preview of the VU (or arrival-rate) curve. */
function CurvePreview({ draft }: { draft: LoadDraft }) {
  const pts = profileCurve(draft);
  const maxT = Math.max(1, ...pts.map(([t]) => t));
  const maxV = Math.max(1, ...pts.map(([, v]) => v));
  const w = 320;
  const h = 80;
  const path = pts
    .map(
      ([t, v], i) =>
        `${i === 0 ? 'M' : 'L'}${((t / maxT) * w).toFixed(1)},${(h - (v / maxV) * (h - 6)).toFixed(1)}`,
    )
    .join(' ');
  const unit = draft.executor === 'constant-arrival-rate' ? 'iterations / time unit' : 'VUs';
  return (
    <figure className="flex flex-col gap-1">
      <svg
        viewBox={`0 0 ${String(w)} ${String(h)}`}
        className="h-20 w-full max-w-sm text-indigo-500"
        role="img"
        aria-label={`Load shape: up to ${String(maxV)} ${unit} over ${formatDuration(maxT)}`}
      >
        <path
          d={`${path} L${String(w)},${String(h)} L0,${String(h)} Z`}
          className="fill-indigo-500/15"
        />
        <path d={path} fill="none" stroke="currentColor" strokeWidth="2" />
      </svg>
      <figcaption className="text-xs text-zinc-500">
        Peak {peakVus(draft)} VUs · {formatDuration(totalDurationSec(draft))}
      </figcaption>
    </figure>
  );
}

function ThresholdsEditor({
  thresholds,
  onChange,
}: {
  thresholds: Threshold[];
  onChange: (t: Threshold[]) => void;
}) {
  const set = (i: number, patch: Partial<Threshold>) => {
    onChange(thresholds.map((t, j) => (j === i ? { ...t, ...patch } : t)));
  };
  return (
    <div className="flex flex-col gap-2">
      {thresholds.length === 0 && (
        <p className="text-sm text-zinc-500">No thresholds: the run passes whenever k6 finishes.</p>
      )}
      {thresholds.map((t, i) => {
        const n = String(i + 1);
        const stats = statsFor(t.metric);
        return (
          <div key={i} className="flex flex-wrap items-center gap-2">
            <Select
              aria-label={`Threshold ${n} metric`}
              className="w-64"
              value={t.metric}
              onChange={(e) => {
                const metric = e.target.value;
                set(i, { metric, stat: statsFor(metric)[0] ?? 'avg' });
              }}
            >
              {THRESHOLD_METRICS.map((m) => (
                <option key={m.metric} value={m.metric}>
                  {m.label}
                </option>
              ))}
            </Select>
            <Select
              aria-label={`Threshold ${n} statistic`}
              className="w-24"
              value={t.stat}
              onChange={(e) => {
                set(i, { stat: e.target.value });
              }}
            >
              {stats.map((s) => (
                <option key={s} value={s}>
                  {s}
                </option>
              ))}
            </Select>
            <Select
              aria-label={`Threshold ${n} operator`}
              className="w-16"
              value={t.op}
              onChange={(e) => {
                set(i, { op: e.target.value as Threshold['op'] });
              }}
            >
              {(['<', '<=', '>', '>='] as const).map((o) => (
                <option key={o} value={o}>
                  {o}
                </option>
              ))}
            </Select>
            <Input
              aria-label={`Threshold ${n} value`}
              type="number"
              step="any"
              min={0}
              className="w-28"
              value={Number.isFinite(t.value) ? t.value : ''}
              onChange={(e) => {
                set(i, { value: e.target.value === '' ? NaN : Number(e.target.value) });
              }}
            />
            <Checkbox
              label="Abort when crossed"
              checked={t.abortOnFail}
              onChange={(e) => {
                set(i, { abortOnFail: e.target.checked });
              }}
            />
            <Button
              variant="ghost"
              size="sm"
              aria-label={`Remove threshold ${n}`}
              onClick={() => {
                onChange(thresholds.filter((_, j) => j !== i));
              }}
            >
              ✕
            </Button>
          </div>
        );
      })}
      <div>
        <Button
          size="sm"
          onClick={() => {
            onChange([...thresholds, newThreshold()]);
          }}
        >
          Add threshold
        </Button>
      </div>
    </div>
  );
}

export function LoadTestPanel({
  requestId,
  requestName,
  dirty,
}: {
  requestId: number;
  requestName: string;
  dirty: boolean;
}) {
  const ws = useWorkspaceId();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const canEdit = useCanEdit();
  const quota = useQuota(ws).data;
  const savedProfiles = useLoadProfiles(ws).data ?? [];
  const { environmentId, environment } = useSelectedEnvironment(ws);
  const [draft, setDraft] = useState<LoadDraft>(() => presetDraft('load'));
  const [dataset, setDataset] = useState<DatasetChoice | null>(null);
  const [showErrors, setShowErrors] = useState(false);
  const presetGroup = useId();
  const errors = validateLoad(draft, quota);
  const patch = (p: Partial<LoadDraft>) => {
    setDraft({ ...draft, ...p });
  };

  const start = useMutation({
    mutationFn: () =>
      startRun(ws, {
        requestId,
        environmentId,
        load: toProfileSpec(draft),
        ...(dataset ? { datasetId: dataset.datasetId, datasetStrategy: dataset.strategy } : {}),
      }),
    onSuccess: (run) => {
      void qc.invalidateQueries({ queryKey: qk.runs(ws) });
      void navigate(`/w/${String(ws)}/runs/${run.id}`);
    },
  });
  const saveProfile = useMutation({
    mutationFn: () => createLoadProfile(ws, toProfileSpec(draft)),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: qk.loadProfiles(ws) });
    },
  });

  const blocked = dirty || !canEdit;

  return (
    <form
      className="flex max-w-5xl flex-col gap-6 p-4"
      onSubmit={(e) => {
        e.preventDefault();
        setShowErrors(true);
        if (errors.length === 0 && !blocked) start.mutate();
      }}
    >
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h2 className="text-lg font-semibold">Load test “{requestName}”</h2>
        <p className="text-sm text-zinc-500">
          Environment: <strong>{environment?.name ?? 'none'}</strong>
          {quota &&
            ` · Workspace limits: ${String(quota.maxVus)} VUs, ${formatDuration(quota.maxDurationSec)}, ${String(quota.maxConcurrentRuns)} concurrent, ${String(quota.maxRunsPerDay)} runs/day`}
        </p>
      </div>

      {dirty && (
        <Alert tone="warn">
          This request has unsaved changes. Save it first: a run uses the saved definition.
        </Alert>
      )}

      <fieldset>
        <legend className="mb-2 text-sm font-semibold">Profile</legend>
        <div className="grid gap-2 sm:grid-cols-3 lg:grid-cols-5">
          {PRESETS.map((p) => (
            <label
              key={p.kind}
              className="flex cursor-pointer flex-col gap-1 rounded-lg border border-zinc-200 p-3 text-sm has-checked:border-indigo-500 has-checked:bg-indigo-50 has-focus-visible:ring-2 has-focus-visible:ring-indigo-500 dark:border-zinc-700 dark:has-checked:bg-indigo-950/40"
            >
              <span className="flex items-center gap-2 font-medium">
                <input
                  type="radio"
                  name={`${presetGroup}-preset`}
                  value={p.kind}
                  checked={draft.kind === p.kind}
                  onChange={() => {
                    setDraft(presetDraft(p.kind));
                  }}
                  className="sr-only"
                />
                {p.label}
              </span>
              <span className="text-xs text-zinc-500">{p.description}</span>
            </label>
          ))}
        </div>
        {savedProfiles.length > 0 && (
          <div className="mt-3 max-w-sm">
            <Field label="Or start from a saved profile">
              {(id) => (
                <Select
                  id={id}
                  value=""
                  onChange={(e) => {
                    const p = savedProfiles.find((x) => x.id === Number(e.target.value));
                    if (p) setDraft(draftFromProfile(p));
                  }}
                >
                  <option value="">Choose…</option>
                  {savedProfiles.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name} ({p.kind})
                    </option>
                  ))}
                </Select>
              )}
            </Field>
          </div>
        )}
      </fieldset>

      <fieldset className="grid gap-4 lg:grid-cols-[1fr_auto]">
        <legend className="mb-2 text-sm font-semibold">Load shape</legend>
        <div className="flex flex-col gap-4">
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label="Name">
              {(id) => (
                <Input
                  id={id}
                  value={draft.name}
                  onChange={(e) => {
                    patch({ name: e.target.value });
                  }}
                />
              )}
            </Field>
            <Field label="Executor" hint={EXECUTORS.find((e) => e.id === draft.executor)?.hint}>
              {(id) => (
                <Select
                  id={id}
                  value={draft.executor}
                  onChange={(e) => {
                    patch({ executor: e.target.value as Executor });
                  }}
                >
                  {EXECUTORS.map((e) => (
                    <option key={e.id} value={e.id}>
                      {e.label}
                    </option>
                  ))}
                </Select>
              )}
            </Field>
          </div>

          {draft.executor === 'constant-vus' && (
            <div className="grid gap-3 sm:grid-cols-3">
              <NumberField
                label="VUs"
                min={1}
                value={draft.vus}
                onChange={(vus) => {
                  patch({ vus });
                }}
              />
              <NumberField
                label="Duration (s)"
                min={1}
                value={draft.durationSec}
                onChange={(durationSec) => {
                  patch({ durationSec });
                }}
              />
            </div>
          )}

          {draft.executor === 'constant-arrival-rate' && (
            <div className="grid gap-3 sm:grid-cols-3">
              <NumberField
                label="Iterations per time unit"
                min={1}
                value={draft.rate}
                onChange={(rate) => {
                  patch({ rate });
                }}
              />
              <NumberField
                label="Time unit (s)"
                min={1}
                value={draft.timeUnitSec}
                onChange={(timeUnitSec) => {
                  patch({ timeUnitSec });
                }}
              />
              <NumberField
                label="Duration (s)"
                min={1}
                value={draft.durationSec}
                onChange={(durationSec) => {
                  patch({ durationSec });
                }}
              />
              <NumberField
                label="Pre-allocated VUs"
                min={1}
                value={draft.preAllocatedVus}
                onChange={(preAllocatedVus) => {
                  patch({ preAllocatedVus });
                }}
              />
              <NumberField
                label="Max VUs"
                min={1}
                value={draft.maxVus}
                onChange={(maxVus) => {
                  patch({ maxVus });
                }}
              />
            </div>
          )}

          {draft.executor === 'ramping-vus' && (
            <div className="flex flex-col gap-2">
              <div className="w-40">
                <NumberField
                  label="Start VUs"
                  value={draft.startVus}
                  onChange={(startVus) => {
                    patch({ startVus });
                  }}
                />
              </div>
              <table className="w-full max-w-md text-sm" aria-label="Stages">
                <thead>
                  <tr className="text-left text-xs text-zinc-500">
                    <th className="py-1 font-normal">#</th>
                    <th className="py-1 font-normal">Duration (s)</th>
                    <th className="py-1 font-normal">Target VUs</th>
                    <th className="py-1 font-normal">
                      <span className="sr-only">Remove</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {draft.stages.map((s, i) => {
                    const n = String(i + 1);
                    const setStage = (p: Partial<typeof s>) => {
                      patch({ stages: draft.stages.map((x, j) => (j === i ? { ...x, ...p } : x)) });
                    };
                    return (
                      <tr key={i}>
                        <td className="pr-2 text-zinc-500">{n}</td>
                        <td className="py-0.5 pr-2">
                          <Input
                            aria-label={`Stage ${n} duration in seconds`}
                            type="number"
                            min={1}
                            value={Number.isFinite(s.durationSec) ? s.durationSec : ''}
                            onChange={(e) => {
                              setStage({
                                durationSec: e.target.value === '' ? NaN : Number(e.target.value),
                              });
                            }}
                          />
                        </td>
                        <td className="py-0.5 pr-2">
                          <Input
                            aria-label={`Stage ${n} target VUs`}
                            type="number"
                            min={0}
                            value={Number.isFinite(s.target) ? s.target : ''}
                            onChange={(e) => {
                              setStage({
                                target: e.target.value === '' ? NaN : Number(e.target.value),
                              });
                            }}
                          />
                        </td>
                        <td>
                          <Button
                            variant="ghost"
                            size="sm"
                            aria-label={`Remove stage ${n}`}
                            disabled={draft.stages.length === 1}
                            onClick={() => {
                              patch({ stages: draft.stages.filter((_, j) => j !== i) });
                            }}
                          >
                            ✕
                          </Button>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
              <div>
                <Button
                  size="sm"
                  onClick={() => {
                    const last = draft.stages[draft.stages.length - 1];
                    patch({
                      stages: [...draft.stages, { durationSec: 30, target: last?.target ?? 1 }],
                    });
                  }}
                >
                  Add stage
                </Button>
              </div>
            </div>
          )}

          <div className="grid gap-3 sm:grid-cols-3">
            <NumberField
              label="Think time min (ms)"
              value={draft.thinkMinMs}
              onChange={(thinkMinMs) => {
                patch({ thinkMinMs });
              }}
              hint="Pause after each iteration"
            />
            <NumberField
              label="Think time max (ms)"
              value={draft.thinkMaxMs}
              onChange={(thinkMaxMs) => {
                patch({ thinkMaxMs });
              }}
              hint="Random between min and max"
            />
            <NumberField
              label="Graceful stop (s)"
              value={draft.gracefulStopSec}
              onChange={(gracefulStopSec) => {
                patch({ gracefulStopSec });
              }}
              hint="Time for running iterations to finish"
            />
          </div>
        </div>
        <CurvePreview draft={draft} />
      </fieldset>

      <fieldset>
        <legend className="mb-2 text-sm font-semibold">Thresholds</legend>
        <ThresholdsEditor
          thresholds={draft.thresholds}
          onChange={(thresholds) => {
            patch({ thresholds });
          }}
        />
      </fieldset>

      <fieldset>
        <legend className="mb-2 text-sm font-semibold">Test data</legend>
        <DatasetPicker workspaceId={ws} value={dataset} onChange={setDataset} />
      </fieldset>

      {showErrors && errors.length > 0 && (
        <Alert>
          <ul className="list-disc pl-4">
            {errors.map((e) => (
              <li key={e}>{e}</li>
            ))}
          </ul>
        </Alert>
      )}
      {start.error && <ErrorAlert error={start.error} />}
      {saveProfile.error && <ErrorAlert error={saveProfile.error} />}
      {saveProfile.isSuccess && (
        <Alert tone="info">Saved as load profile “{saveProfile.data.name}”.</Alert>
      )}

      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" disabled={start.isPending || blocked}>
          {start.isPending ? 'Starting…' : 'Start load test'}
        </Button>
        {canEdit && (
          <Button
            disabled={saveProfile.isPending || errors.length > 0}
            onClick={() => {
              saveProfile.mutate();
            }}
          >
            Save as load profile
          </Button>
        )}
      </div>
    </form>
  );
}
