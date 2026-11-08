import type { Tone } from '../../components/ui';

const methodColor: Record<string, string> = {
  GET: 'text-emerald-600 dark:text-emerald-400',
  POST: 'text-amber-600 dark:text-amber-400',
  PUT: 'text-sky-600 dark:text-sky-400',
  PATCH: 'text-violet-600 dark:text-violet-400',
  DELETE: 'text-red-600 dark:text-red-400',
};

/** Text color class for an HTTP method label. */
export function methodClass(method: string): string {
  return methodColor[method] ?? 'text-zinc-600 dark:text-zinc-400';
}

/** Badge tone for an HTTP status code. */
export function statusTone(status: number): Tone {
  if (status >= 200 && status < 300) return 'ok';
  if (status >= 300 && status < 400) return 'info';
  if (status >= 400 && status < 500) return 'warn';
  if (status >= 500) return 'error';
  return 'neutral';
}
