import type { RunStatus } from '../../api/types';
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

export function RunStatusBadge({ status }: { status: RunStatus }) {
  return <Badge tone={tone[status]}>{label[status]}</Badge>;
}
