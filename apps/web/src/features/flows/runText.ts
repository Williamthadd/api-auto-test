import type { Run, RunStep } from '../../api/types';
import { formatMs } from '../../lib/format';
import { isActive } from '../runs/runState';

/** "2 of 3 steps passed", or how far an active run is. */
export function runProgress(run: Run, steps: readonly RunStep[]): string {
  const total = steps.length;
  if (run.status === 'queued') return 'Waiting to start';
  if (isActive(run.status)) {
    const current = steps.findIndex((s) => s.status === 'running');
    const done = steps.filter((s) => s.status !== 'pending' && s.status !== 'running').length;
    return `Step ${String(Math.min(current >= 0 ? current + 1 : done + 1, total))} of ${String(total)}`;
  }
  const passed = steps.filter((s) => s.status === 'passed').length;
  return `${String(passed)} of ${String(total)} ${total === 1 ? 'step' : 'steps'} passed`;
}

/** How long a finished run took from start to end, including waits and k6's start-up. */
export function runTime(run: Pick<Run, 'startedAt' | 'finishedAt'>): string | null {
  if (!run.startedAt || !run.finishedAt) return null;
  return formatMs(new Date(run.finishedAt).getTime() - new Date(run.startedAt).getTime());
}
