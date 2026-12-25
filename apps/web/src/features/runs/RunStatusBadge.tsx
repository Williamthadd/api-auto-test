import type { RunKind, RunStatus } from '../../api/types';
import { Badge, type Tone } from '../../components/ui';

const tone: Record<RunStatus, Tone> = {
  queued: 'neutral',
  running: 'info',
  passed: 'ok',
  failed: 'error',
  aborted: 'warn',
  error: 'error',
};

const label: Record<RunStatus, string> = {
  queued: 'Queued',
  running: 'Running',
  passed: 'Passed',
  failed: 'Thresholds failed',
  aborted: 'Aborted',
  error: 'Error',
};

export function RunStatusBadge({ status, kind }: { status: RunStatus; kind?: RunKind }) {
  // Only load tests have thresholds; a flow fails when one of its steps does.
  const text = status === 'failed' && kind === 'flow' ? 'Failed' : label[status];
  return <Badge tone={tone[status]}>{text}</Badge>;
}
