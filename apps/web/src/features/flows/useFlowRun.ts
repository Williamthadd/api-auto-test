import { useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useMemo } from 'react';
import { fetchRun, fetchRunSteps } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { Run, RunStep } from '../../api/types';
import { isActive, mergeSteps } from '../runs/runState';
import { useRunStream } from '../runs/useRunStream';

const noSteps: RunStep[] = [];

/** A flow run and its steps. While it is active, FlowRunStream keeps both current. */
export function useFlowRun(ws: number, runId: string | null) {
  const id = runId ?? '';
  const enabled = runId !== null;
  const run = useQuery({ queryKey: qk.run(ws, id), queryFn: () => fetchRun(ws, id), enabled });
  const stepsQuery = useQuery({
    queryKey: qk.runSteps(ws, id),
    queryFn: () => fetchRunSteps(ws, id),
    enabled,
  });
  const steps = (enabled ? stepsQuery.data : undefined) ?? noSteps;
  const byNode = useMemo(() => new Map(steps.map((s) => [s.nodeId, s])), [steps]);
  return {
    run: (enabled ? run.data : undefined) ?? null,
    steps,
    byNode,
    error: enabled ? (run.error ?? stepsQuery.error) : null,
  };
}

/** The run ended: everything that shows it, or the flow's last run, is out of date. */
function finished(qc: QueryClient, ws: number, run: Run) {
  qc.setQueryData(qk.run(ws, run.id), run);
  void qc.invalidateQueries({ queryKey: qk.run(ws, run.id) });
  void qc.invalidateQueries({ queryKey: qk.runs(ws) });
  void qc.invalidateQueries({ queryKey: qk.flows(ws) });
  if (run.flowId !== null) void qc.invalidateQueries({ queryKey: qk.flow(ws, run.flowId) });
}

/**
 * Follows an active run and writes what happens into the query cache, so the canvas and the
 * results show the same state. Render it while the run is active, keyed by the run. When the
 * live stream cannot be reached it asks every 2 s instead.
 */
export function FlowRunStream({ workspaceId: ws, runId }: { workspaceId: number; runId: string }) {
  const qc = useQueryClient();
  const onFinished = useCallback(
    (run: Run) => {
      finished(qc, ws, run);
    },
    [qc, ws],
  );
  const { run, steps, connection } = useRunStream(ws, runId, true, onFinished);

  useEffect(() => {
    if (run) qc.setQueryData(qk.run(ws, runId), run);
  }, [qc, ws, runId, run]);
  useEffect(() => {
    if (steps.length === 0) return;
    // Merged, because the first events may arrive before the list of all steps has.
    qc.setQueryData<RunStep[]>(qk.runSteps(ws, runId), (old) => mergeSteps(old ?? [], steps));
  }, [qc, ws, runId, steps]);

  useQuery({
    queryKey: [...qk.run(ws, runId), 'poll'],
    queryFn: async () => {
      const [r, s] = await Promise.all([fetchRun(ws, runId), fetchRunSteps(ws, runId)]);
      qc.setQueryData(qk.runSteps(ws, runId), s);
      if (isActive(r.status)) qc.setQueryData(qk.run(ws, runId), r);
      else finished(qc, ws, r);
      return r.status;
    },
    enabled: connection === 'closed',
    refetchInterval: 2000,
  });
  return null;
}
