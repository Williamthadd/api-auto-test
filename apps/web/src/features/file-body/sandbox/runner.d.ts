import type { Cell } from '../cells';

/** What a script works on. Everything here is data. */
export interface Job {
  fileName: string;
  /** Empty for a CSV file. */
  sheet: string;
  columns: string[];
  rows: { row: number; cells: Cell[] }[];
  maxItems: number;
  /** Limit for what the script prints, in characters. */
  maxOutput: number;
}

/** What a run of a script gives. `body` is JSON text. */
export interface RunnerResult {
  items: { label: string; body: string }[];
  skipped: { label: string; reason: string }[];
  output: string;
  warnings?: string[];
  error?: { message: string; line?: number; column?: number; hint?: string; details?: string };
}

export function runJavaScript(
  job: Job,
  source: string,
  moduleUrl: (text: string) => string,
): Promise<RunnerResult>;

export function runPython(
  python: unknown,
  harness: string,
  job: Job,
  source: string,
): Promise<RunnerResult>;
