export type Tone = 'ok' | 'warn' | 'error' | 'pending';

const toneClass: Record<Tone, string> = {
  ok: 'bg-emerald-500',
  warn: 'bg-amber-500',
  error: 'bg-red-500',
  pending: 'bg-zinc-400 animate-pulse',
};

/** A small colored dot. Purely decorative: always pair it with a text label. */
export function StatusDot({ tone }: { tone: Tone }) {
  return (
    <span aria-hidden="true" className={`inline-block size-2.5 rounded-full ${toneClass[tone]}`} />
  );
}
