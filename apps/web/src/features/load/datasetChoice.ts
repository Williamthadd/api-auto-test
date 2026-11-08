import type { DatasetStrategy, DatasetUse } from '../../api/types';

/** What the user picked: a dataset, how rows are chosen, and what to do when unique rows run out. */
export interface DatasetChoice {
  datasetId: number;
  strategy: DatasetStrategy;
  onExhausted: 'stop' | 'wrap';
}

export const STRATEGIES: { id: DatasetStrategy; label: string; hint: string }[] = [
  {
    id: 'sequential',
    label: 'Sequential',
    hint: 'Row = iteration number across the test, wrapping around.',
  },
  { id: 'random', label: 'Random', hint: 'Any row each iteration.' },
  {
    id: 'per-vu',
    label: 'Per VU',
    hint: 'Row = VU number: every virtual user keeps its own row (per-user sessions).',
  },
  { id: 'unique-once', label: 'Unique, once', hint: 'Each row is used by exactly one iteration.' },
];

/** Converts a choice into the fields of a run, Send or dry run. */
export function datasetUse(choice: DatasetChoice | null): DatasetUse {
  if (!choice) return {};
  return {
    datasetId: choice.datasetId,
    datasetStrategy: choice.strategy,
    ...(choice.strategy === 'unique-once' ? { datasetOnExhausted: choice.onExhausted } : {}),
  };
}
