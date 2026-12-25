import type { RunStep, StepStatus } from '../../api/types';
import type { Tone } from '../../components/ui';
import { formatMs } from '../../lib/format';

/** How a step's state is shown: always with a word, never by colour alone. */
export const STEP_STATUS: Record<
  StepStatus,
  { label: string; icon: string; tone: Tone; box: string; text: string }
> = {
  pending: {
    label: 'Waiting',
    icon: '○',
    tone: 'neutral',
    box: 'border-zinc-300 dark:border-zinc-600',
    text: 'text-zinc-500',
  },
  running: {
    label: 'Running',
    icon: '●',
    tone: 'info',
    box: 'border-indigo-500 animate-pulse',
    text: 'text-indigo-700 dark:text-indigo-300',
  },
  passed: {
    label: 'Passed',
    icon: '✓',
    tone: 'ok',
    box: 'border-emerald-500',
    text: 'text-emerald-700 dark:text-emerald-400',
  },
  failed: {
    label: 'Failed',
    icon: '✕',
    tone: 'error',
    box: 'border-red-500',
    text: 'text-red-700 dark:text-red-400',
  },
  skipped: {
    label: 'Skipped',
    icon: '–',
    tone: 'neutral',
    box: 'border-zinc-300 border-dashed dark:border-zinc-600',
    text: 'text-zinc-500',
  },
};

/** One line about a step's result: "✓ 200 · 132 ms", "✕ HTTP 500 · 40 ms", "○ Waiting". */
export function stepSummary(s: RunStep): string {
  const { icon, label } = STEP_STATUS[s.status];
  if (s.status !== 'passed' && s.status !== 'failed') return `${icon} ${label}`;
  if (s.httpStatus === null) return `${icon} ${label}, not sent`;
  const parts = [
    s.httpStatus > 0 ? String(s.httpStatus) : 'no response',
    ...(s.durationMs > 0 || s.httpStatus > 0 ? [formatMs(s.durationMs)] : []),
    ...(s.attempts > 1 ? [`${String(s.attempts)} attempts`] : []),
  ];
  return `${icon} ${label} · ${parts.join(' · ')}`;
}

/** The time column of a step: how long its request took, or why there is no time. */
export function stepTime(s: RunStep): string {
  if (s.status !== 'passed' && s.status !== 'failed') return STEP_STATUS[s.status].label;
  if (s.httpStatus === null) return 'not sent';
  return s.durationMs > 0 || s.httpStatus > 0 ? formatMs(s.durationMs) : '–';
}
