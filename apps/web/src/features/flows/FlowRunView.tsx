import { useState } from 'react';
import { Link } from 'react-router';
import { ErrorAlert, Spinner } from '../../components/ui';
import { formatDateTime } from '../../lib/format';
import { RunStatusBadge } from '../runs/RunStatusBadge';
import { isActive } from '../runs/runState';
import { useCanEdit } from '../workspace/hooks';
import { StopButton } from './FlowRunPanel';
import { FlowRunResults } from './FlowRunResults';
import { runProgress, runTime } from './runText';
import { FlowRunStream, useFlowRun } from './useFlowRun';

/** One run of an automation test on its own page. It outlives the test it came from. */
export function FlowRunView({ workspaceId: ws, runId }: { workspaceId: number; runId: string }) {
  const { run, steps, error } = useFlowRun(ws, runId);
  const [selected, setSelected] = useState<string | null>(null);
  const canEdit = useCanEdit();
  if (error) return <ErrorAlert error={error} className="m-6" />;
  if (!run) {
    return (
      <div className="p-6">
        <Spinner />
      </div>
    );
  }
  const active = isActive(run.status);
  const time = runTime(run);
  return (
    <div className="flex h-full min-h-0 flex-col">
      <header className="flex flex-wrap items-start justify-between gap-3 border-b border-zinc-200 p-4 dark:border-zinc-800">
        <div className="flex flex-col gap-1">
          <p className="text-xs text-zinc-500">
            <Link to={`/w/${String(ws)}/runs`} className="underline-offset-2 hover:underline">
              Runs
            </Link>{' '}
            / <span className="font-mono">{run.id}</span>
          </p>
          <h2 className="flex flex-wrap items-center gap-2 text-lg font-semibold">
            {run.requestName}
            <RunStatusBadge status={run.status} kind="flow" />
          </h2>
          <p className="text-sm text-zinc-500">
            {runProgress(run, steps)}
            {time !== null && ` · total ${time}`} · {formatDateTime(run.startedAt ?? run.queuedAt)}
          </p>
        </div>
        <div className="flex items-center gap-3 text-sm">
          {active && canEdit && <StopButton workspaceId={ws} run={run} />}
          {run.flowId !== null ? (
            <Link
              to={`/w/${String(ws)}/flows/${String(run.flowId)}?run=${run.id}`}
              className="underline underline-offset-2"
            >
              Open the automation test
            </Link>
          ) : (
            <span className="text-zinc-500">The automation test was deleted.</span>
          )}
        </div>
      </header>
      <FlowRunResults
        workspaceId={ws}
        run={run}
        steps={steps}
        selected={selected}
        onSelect={setSelected}
      />
      {active && <FlowRunStream workspaceId={ws} runId={runId} />}
    </div>
  );
}
