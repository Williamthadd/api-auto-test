import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { abortRun } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { Run, RunStep } from '../../api/types';
import { ResizeHandle } from '../../components/ResizeHandle';
import { Button, ErrorAlert, Spinner, TabList } from '../../components/ui';
import { formatDateTime } from '../../lib/format';
import { RESULTS_MIN, responseMax } from '../../lib/layout';
import { useWorkspaceUI } from '../../store/workspace-ui';
import { RunStatusBadge } from '../runs/RunStatusBadge';
import { isActive } from '../runs/runState';
import { useCanEdit } from '../workspace/hooks';
import { FlowHistory } from './FlowHistory';
import { FlowRunResults } from './FlowRunResults';
import { runProgress, runTime } from './runText';

/** Stops an active run. */
export function StopButton({ workspaceId: ws, run }: { workspaceId: number; run: Run }) {
  const qc = useQueryClient();
  const abort = useMutation({
    mutationFn: () => abortRun(ws, run.id),
    onSuccess: (r) => {
      qc.setQueryData(qk.run(ws, r.id), r);
    },
  });
  return (
    <>
      {abort.error && <ErrorAlert error={abort.error} />}
      <Button
        variant="danger"
        size="sm"
        disabled={abort.isPending || run.abortRequested}
        onClick={() => {
          abort.mutate();
        }}
      >
        {run.abortRequested ? 'Stopping…' : 'Stop'}
      </Button>
    </>
  );
}

/** The bar under the canvas: the shown run in one line, and on demand its steps or past runs. */
export function FlowRunPanel({
  workspaceId: ws,
  flowId,
  run,
  steps,
  error,
  open,
  selected,
  onOpen,
  onSelect,
  onShowRun,
}: {
  workspaceId: number;
  flowId: number;
  run: Run | null;
  steps: readonly RunStep[];
  error: unknown;
  open: boolean;
  /** Box id of the selected step. */
  selected: string | null;
  onOpen: (open: boolean) => void;
  onSelect: (nodeId: string) => void;
  onShowRun: (runId: string) => void;
}) {
  const canEdit = useCanEdit();
  const height = useWorkspaceUI((s) => s.layout.resultsHeight);
  const nudgeLayout = useWorkspaceUI((s) => s.nudgeLayout);
  const [tab, setTab] = useState<'steps' | 'history'>('steps');
  const time = run ? runTime(run) : null;

  return (
    <section
      aria-label="Results"
      className="flex shrink-0 flex-col border-t border-zinc-200 bg-white dark:border-zinc-800 dark:bg-zinc-900"
    >
      {open && (
        <ResizeHandle
          axis="y"
          label="Resize results"
          onMove={(d) => {
            nudgeLayout('resultsHeight', -d, RESULTS_MIN, responseMax(window.innerHeight));
          }}
        />
      )}
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 px-3 py-1.5 text-sm">
        {run ? (
          <div role="status" className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <RunStatusBadge status={run.status} kind="flow" />
            <span>{runProgress(run, steps)}</span>
            {time !== null && <span className="tabular-nums">total {time}</span>}
            <span className="text-zinc-500">{formatDateTime(run.startedAt ?? run.queuedAt)}</span>
          </div>
        ) : (
          <span className="text-zinc-500">
            {error ? 'This run could not be loaded.' : <Spinner label="Loading results" />}
          </span>
        )}
        {run && canEdit && isActive(run.status) && <StopButton workspaceId={ws} run={run} />}
        <div className="ml-auto flex items-center gap-2">
          {open && (
            <TabList
              label="Results"
              tabs={[
                { id: 'steps', label: 'Steps' },
                { id: 'history', label: 'History' },
              ]}
              value={tab}
              onChange={setTab}
            />
          )}
          <Button
            size="sm"
            variant="ghost"
            aria-expanded={open}
            onClick={() => {
              onOpen(!open);
            }}
          >
            {open ? 'Hide results' : 'Show results'}
          </Button>
        </div>
      </div>
      {open && (
        <div
          role="tabpanel"
          id={`panel-Results-${tab}`}
          style={{ height }}
          className="flex max-h-[60vh] min-h-0 flex-col border-t border-zinc-200 dark:border-zinc-800"
        >
          {tab === 'history' ? (
            <FlowHistory
              workspaceId={ws}
              flowId={flowId}
              shown={run?.id ?? null}
              onShow={(id) => {
                onShowRun(id);
                setTab('steps');
              }}
            />
          ) : run ? (
            <FlowRunResults
              workspaceId={ws}
              run={run}
              steps={steps}
              selected={selected}
              onSelect={onSelect}
            />
          ) : error ? (
            <ErrorAlert error={error} className="m-4" />
          ) : null}
        </div>
      )}
    </section>
  );
}
