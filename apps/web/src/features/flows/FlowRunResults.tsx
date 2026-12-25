import { useQuery } from '@tanstack/react-query';
import { fetchRunStep } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { Run, RunStep, StepInput, StepStatus } from '../../api/types';
import { Alert, ErrorAlert, Spinner } from '../../components/ui';
import { methodClass } from '../requests/methods';
import { ExchangeView } from '../requests/ResponseViewer';
import { isActive } from '../runs/runState';
import { FROM_LABELS, TO_LABELS } from './flowGraph';
import { STEP_STATUS, stepTime } from './stepStatus';

/** The steps of a run with their times, and what the selected one sent and received. */
export function FlowRunResults({
  workspaceId: ws,
  run,
  steps,
  selected,
  onSelect,
}: {
  workspaceId: number;
  run: Run;
  steps: readonly RunStep[];
  /** Box id of the selected step. */
  selected: string | null;
  onSelect: (nodeId: string) => void;
}) {
  // Without a choice, show what needs attention: the first failure, else the first step.
  const step =
    steps.find((s) => s.nodeId === selected) ??
    steps.find((s) => s.status === 'failed') ??
    steps.find((s) => s.status === 'passed');
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      {/* "failed" means that a step failed, and the step shows the same message. */}
      {run.error && run.status !== 'failed' && <Alert className="m-3 mb-0">{run.error}</Alert>}
      <div className="flex min-h-0 flex-1 max-md:flex-col">
        <ol
          aria-label="Steps"
          className="w-88 shrink-0 overflow-y-auto border-r border-zinc-200 p-2 max-md:w-full max-md:border-r-0 dark:border-zinc-800"
        >
          {steps.map((s) => {
            const look = STEP_STATUS[s.status];
            const done = s.status === 'passed' || s.status === 'failed';
            const notes = [s.error ?? '', s.attempts > 1 ? `${String(s.attempts)} attempts` : ''];
            const note = notes.filter((n) => n !== '').join(' · ');
            return (
              <li key={s.nodeId}>
                <button
                  type="button"
                  aria-current={s.nodeId === step?.nodeId ? 'true' : undefined}
                  onClick={() => {
                    onSelect(s.nodeId);
                  }}
                  className={`flex w-full flex-col gap-0.5 rounded-md px-2 py-1.5 text-left text-sm focus-visible:ring-2 focus-visible:ring-indigo-500 focus-visible:outline-none ${s.nodeId === step?.nodeId ? 'bg-zinc-200 dark:bg-zinc-800' : 'hover:bg-zinc-100 dark:hover:bg-zinc-800/60'}`}
                >
                  <span className="flex w-full items-center gap-2">
                    <span className="w-4 shrink-0 text-right text-xs text-zinc-500 tabular-nums">
                      {s.seq + 1}
                    </span>
                    <span className={`w-4 shrink-0 text-center font-bold ${look.text}`}>
                      <span aria-hidden="true">{look.icon}</span>
                      <span className="sr-only">{look.label}</span>
                    </span>
                    <span className={`shrink-0 text-[11px] font-bold ${methodClass(s.method)}`}>
                      {s.method}
                    </span>
                    <span className="min-w-0 flex-1 truncate">{s.name}</span>
                    {done && s.httpStatus !== null && (
                      <span className="shrink-0 tabular-nums">
                        {s.httpStatus > 0 ? s.httpStatus : 'no response'}
                      </span>
                    )}
                    <span className="w-16 shrink-0 text-right text-zinc-500 tabular-nums">
                      {stepTime(s)}
                    </span>
                  </span>
                  {note !== '' && (
                    <span className={`pl-10 text-xs break-words ${look.text}`}>{note}</span>
                  )}
                </button>
              </li>
            );
          })}
        </ol>
        <div className="min-w-0 flex-1 overflow-y-auto">
          {step && <StepDetail key={step.nodeId} workspaceId={ws} runId={run.id} step={step} />}
          {!step && steps.length > 0 && (
            <p className="p-4 text-sm text-zinc-500">
              {isActive(run.status)
                ? 'Results appear here as soon as the first step is done.'
                : 'No step ran.'}
            </p>
          )}
        </div>
      </div>
    </div>
  );
}

const NOT_DONE: Partial<Record<StepStatus, string>> = {
  pending: 'This step has not started yet.',
  running: 'This step is running…',
  skipped: 'This step did not run, because the run stopped before it.',
};

function StepDetail({
  workspaceId: ws,
  runId,
  step,
}: {
  workspaceId: number;
  runId: string;
  step: RunStep;
}) {
  const done = step.status === 'passed' || step.status === 'failed';
  const q = useQuery({
    queryKey: qk.runStep(ws, runId, step.nodeId),
    queryFn: () => fetchRunStep(ws, runId, step.nodeId),
    enabled: done,
  });
  if (!done) return <p className="p-4 text-sm text-zinc-500">{NOT_DONE[step.status]}</p>;
  if (q.error) return <ErrorAlert error={q.error} className="m-4" />;
  // Fetched while the step was still running: the final version is on its way.
  if (q.data?.status !== step.status) {
    return (
      <div className="p-4">
        <Spinner />
      </div>
    );
  }
  return (
    <>
      {q.data.inputs.length > 0 && <Inputs inputs={q.data.inputs} />}
      <ExchangeView
        exchange={q.data}
        // Interrupted, by Stop or a time limit: nobody knows whether it still went out.
        noRequest={
          step.httpStatus === null
            ? undefined
            : 'The run ended before this step could report what it sent.'
        }
      />
    </>
  );
}

function Inputs({ inputs }: { inputs: readonly StepInput[] }) {
  return (
    <section aria-label="Received values" className="flex flex-col gap-1 px-4 pt-4 text-sm">
      <h3 className="text-xs font-semibold tracking-wide text-zinc-500 uppercase">
        Values from earlier steps
      </h3>
      <ul className="flex flex-col gap-0.5">
        {inputs.map((v, i) => (
          <li key={i} className="flex flex-wrap items-baseline gap-x-2">
            <span className="text-zinc-500">{TO_LABELS[v.to]}</span>
            <code className="font-medium">{v.name}</code>
            <span aria-hidden="true">=</span>
            <code className="break-all">{v.value}</code>
            <span className="text-xs text-zinc-500">
              from step {v.fromStep + 1}, {v.path || FROM_LABELS[v.from].toLowerCase()}
            </span>
          </li>
        ))}
      </ul>
    </section>
  );
}
