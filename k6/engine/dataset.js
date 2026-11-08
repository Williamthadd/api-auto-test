// Dataset row selection (PROMPT.md §3.5). Portable.
//
//   sequential   row = iteration index in the test (shared by all VUs), wrapping
//   random       any row
//   per-vu       row = VU id mod N (a VU keeps its row: per-user sessions)
//   unique-once  each row is used by exactly one iteration; when the rows run
//                out, onExhausted decides: "wrap" starts over, "stop" sends nothing more

export const STRATEGIES = ['sequential', 'random', 'per-vu', 'unique-once'];

/**
 * Picks the row for an iteration.
 * sel = { strategy, onExhausted, size }, at = { vu (1-based), iteration (0-based, whole test), random() }
 * Returns { index, exhausted }; index is -1 when exhausted and the policy is "stop".
 */
export function pickIndex(sel, at) {
  const n = sel.size;
  if (!Number.isInteger(n) || n <= 0) return { index: -1, exhausted: true };
  switch (sel.strategy) {
    case 'random':
      return { index: Math.min(n - 1, Math.floor((at.random ? at.random() : Math.random()) * n)), exhausted: false };
    case 'per-vu':
      return { index: (Math.max(1, at.vu) - 1) % n, exhausted: false };
    case 'unique-once':
      if (at.iteration < n) return { index: at.iteration, exhausted: false };
      return sel.onExhausted === 'wrap' ? { index: at.iteration % n, exhausted: true } : { index: -1, exhausted: true };
    case 'sequential':
    default:
      return { index: at.iteration % n, exhausted: false };
  }
}

const SECRET_COLUMN = /passw|secret|token|api[_-]?key|credential|auth|session/i;

/** Dataset columns whose values are sensitive (masked in output, like secrets). */
export function secretColumns(columns) {
  return (columns || []).filter((c) => SECRET_COLUMN.test(c));
}
