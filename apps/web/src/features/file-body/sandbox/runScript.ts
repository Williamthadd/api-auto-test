import type { FileScriptLanguage } from '../../../api/types';
import { isRecord } from '../../../api/parse';
import type { Table } from '../cells';
import type { Job } from './runner';
import runner from './runner.js?raw';

// Runs a user's script in the browser, sealed off from the app. The script may come from
// a colleague, so it must not be able to act as the person who runs it:
//
//   app → <iframe sandbox="allow-scripts"> (no origin: no cookies, storage or access to
//   the app) with a policy that forbids every connection → worker → the script
//
// The worker keeps the page responsive, and removing the frame stops it at any point.

export const MAX_ITEMS = 1000;
export const MAX_OUTPUT = 64 * 1024;
export const RUN_LIMIT_MS = 60_000;
const START_LIMIT_MS = 60_000;

export interface ScriptItem {
  label: string;
  /** JSON text, sent as it is. */
  body: string;
}

export interface ScriptError {
  message: string;
  line?: number;
  column?: number;
  hint?: string;
  /** The traceback. */
  details?: string;
}

export interface ScriptResult {
  items: ScriptItem[];
  skipped: { label: string; reason: string }[];
  output: string;
  warnings: string[];
  error?: ScriptError;
}

export interface ScriptInput {
  language: FileScriptLanguage;
  source: string;
  fileName: string;
  sheet: string;
  table: Pick<Table, 'columns' | 'rows'>;
}

export type ScriptPhase = 'starting' | 'running';

// The worker is a classic one that imports the runner: a frame without an origin cannot
// start a module worker from a blob.
const WORKER = `onmessage = async (e) => {
  const url = URL.createObjectURL(new Blob([e.data.runner], { type: 'text/javascript' }));
  (await import(url)).start(e.data, (m) => postMessage(m));
};`;

const POLICY =
  "default-src 'none'; script-src 'unsafe-inline' 'unsafe-eval' blob:; worker-src blob:";

const FRAME = `<!doctype html><meta http-equiv="Content-Security-Policy" content="${POLICY}"><script>
addEventListener('message', (e) => {
  if (e.source !== parent) return;
  const source = new Blob([${JSON.stringify(WORKER)}], { type: 'text/javascript' });
  const worker = new Worker(URL.createObjectURL(source));
  worker.onmessage = (m) => parent.postMessage(m.data, '*');
  worker.onerror = (x) => parent.postMessage({ type: 'failed', message: x.message }, '*');
  worker.postMessage(e.data);
}, { once: true });
</script>`;

/** Runs `transform` on the rows. Problems in the script are part of the result, not thrown. */
export async function runScript(
  input: ScriptInput,
  { signal, onPhase }: { signal: AbortSignal; onPhase?: (phase: ScriptPhase) => void },
): Promise<ScriptResult> {
  onPhase?.('starting');
  let python: unknown;
  if (input.language === 'python') {
    try {
      const { loadPython } = await import('./python');
      python = await loadPython();
    } catch (e) {
      throw new Error(
        `Python could not be loaded (${e instanceof Error ? e.message : String(e)}). Reload the page and try again.`,
        { cause: e },
      );
    }
  }
  signal.throwIfAborted();
  const job: Job = {
    fileName: input.fileName,
    sheet: input.sheet,
    columns: input.table.columns,
    rows: input.table.rows,
    maxItems: MAX_ITEMS,
    maxOutput: MAX_OUTPUT,
  };
  const message = { runner, language: input.language, source: input.source, job, python };
  const result = await inSandbox(message, signal, () => onPhase?.('running'));
  return checkResult(result);
}

function inSandbox(message: unknown, signal: AbortSignal, onStarted: () => void): Promise<unknown> {
  return new Promise((resolve, reject) => {
    const frame = document.createElement('iframe');
    frame.setAttribute('sandbox', 'allow-scripts');
    frame.hidden = true;
    frame.title = 'Script sandbox';
    frame.srcdoc = FRAME;

    let timer = 0;
    const limit = (ms: number, text: string) => {
      window.clearTimeout(timer);
      timer = window.setTimeout(() => {
        finish(() => {
          reject(new Error(text));
        });
      }, ms);
    };
    const finish = (settle: () => void) => {
      window.clearTimeout(timer);
      window.removeEventListener('message', onMessage);
      signal.removeEventListener('abort', onAbort);
      frame.remove(); // also ends its worker, whatever the script is doing
      settle();
    };
    const onAbort = () => {
      finish(() => {
        reject(signal.reason as Error);
      });
    };
    const onMessage = (e: MessageEvent<unknown>) => {
      if (e.source !== frame.contentWindow || !isRecord(e.data)) return;
      const { type, result, message: text } = e.data;
      if (type === 'started') {
        limit(
          RUN_LIMIT_MS,
          `The script ran for more than ${String(RUN_LIMIT_MS / 1000)} seconds and was stopped. Look for a loop that never ends, or use a smaller file.`,
        );
        onStarted();
      } else if (type === 'done') {
        finish(() => {
          resolve(result);
        });
      } else if (type === 'failed') {
        finish(() => {
          reject(new Error(`The script could not run: ${String(text)}`));
        });
      }
    };

    signal.addEventListener('abort', onAbort);
    window.addEventListener('message', onMessage);
    frame.addEventListener('load', () => {
      // "*" because a frame without an origin has no address to name. Only this frame gets it.
      frame.contentWindow?.postMessage(message, '*');
    });
    limit(START_LIMIT_MS, 'The script did not start in time. Try again.');
    document.body.append(frame);
  });
}

/** The result comes from a place where the user's code runs, so nothing about it is assumed. */
export function checkResult(value: unknown): ScriptResult {
  const bad = () => new Error('The script gave a result that cannot be read.');
  const r = value;
  if (!isRecord(r) || !Array.isArray(r.items) || r.items.length > MAX_ITEMS) throw bad();
  const items = r.items.map((item: unknown): ScriptItem => {
    if (!isRecord(item) || typeof item.body !== 'string') throw bad();
    try {
      JSON.parse(item.body);
    } catch {
      throw bad();
    }
    return { label: String(item.label), body: item.body };
  });
  const skipped = (Array.isArray(r.skipped) ? r.skipped : []).filter(isRecord).map((s) => ({
    label: String(s.label),
    reason: String(s.reason),
  }));
  const out: ScriptResult = {
    items,
    skipped,
    output: typeof r.output === 'string' ? r.output : '',
    warnings: (Array.isArray(r.warnings) ? r.warnings : []).map(String),
  };
  if (isRecord(r.error)) {
    const { message, line, column, hint, details } = r.error;
    out.error = {
      message: String(message),
      ...(typeof line === 'number' && { line }),
      ...(typeof column === 'number' && { column }),
      ...(typeof hint === 'string' && { hint }),
      ...(typeof details === 'string' && { details }),
    };
  }
  return out;
}
