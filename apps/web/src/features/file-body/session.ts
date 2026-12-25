import { create } from 'zustand';
import { ApiError } from '../../api/client';
import { sendRequest } from '../../api/endpoints';
import type { FileScript, RequestSpec } from '../../api/types';
import { composeUrl } from '../../lib/url';
import { cleanSpec } from '../requests/requestSpec';
import { FileError, type Table } from './cells';
import { outcomeOf, outcomeOfError, type Outcome } from './outcome';
import { openFile, type OpenedFile } from './readFile';
import {
  runScript,
  type ScriptError,
  type ScriptItem,
  type ScriptPhase,
  type ScriptResult,
} from './sandbox/runScript';

// The state of the "From file" view, by request. It lives outside the component, so
// that sending goes on when the user looks at another request. It is never stored: the
// file and what was made from it are gone after a reload.

/** What a run of the script made, and what became of each request. */
export interface Generated extends Omit<ScriptResult, 'error'> {
  /** What it was made from: when these differ from the view, it is out of date. */
  table: Table;
  script: FileScript;
  error?: ScriptError;
  outcomes: Record<number, Outcome | 'sending'>;
}

export interface FileSession {
  file: OpenedFile | null;
  /** Name of the file that is being read. */
  reading: string | null;
  sheet: string;
  /** undefined: the first row with data. */
  headerRow: number | undefined;
  table: Table | null;
  fileError: string | null;
  phase: ScriptPhase | null;
  generated: Generated | null;
  sending: { done: number; total: number; stopping: boolean } | null;
  /** Bodies that the server accepted, by target. Generating again must not send them twice. */
  accepted: Record<string, ReadonlySet<string>>;
}

const EMPTY: FileSession = {
  file: null,
  reading: null,
  sheet: '',
  headerRow: undefined,
  table: null,
  fileError: null,
  phase: null,
  generated: null,
  sending: null,
  accepted: {},
};

interface FileBodyState {
  sessions: Record<number, FileSession>;
}

export const useFileBody = create<FileBodyState>()(() => ({ sessions: {} }));

export function useFileSession(requestId: number): FileSession {
  return useFileBody((s) => s.sessions[requestId] ?? EMPTY);
}

const get = (id: number) => useFileBody.getState().sessions[id] ?? EMPTY;

function patch(id: number, change: Partial<FileSession>) {
  useFileBody.setState((s) => ({
    sessions: { ...s.sessions, [id]: { ...(s.sessions[id] ?? EMPTY), ...change } },
  }));
}

/** Running scripts, by request id. */
const scripts = new Map<number, AbortController>();

function messageOf(e: unknown): string {
  if (e instanceof FileError) return e.message;
  if (e instanceof DOMException) {
    return 'The file could not be read. It may have been changed or moved: choose it again.';
  }
  return `The file could not be read: ${e instanceof Error ? e.message : String(e)}`;
}

function readTable(id: number, file: OpenedFile, sheet: string, headerRow: number | undefined) {
  cancelScript(id);
  try {
    patch(id, { sheet, headerRow, table: file.read(sheet, headerRow), fileError: null });
  } catch (e) {
    patch(id, { sheet, headerRow, table: null, fileError: messageOf(e) });
  }
}

export async function chooseFile(id: number, picked: File): Promise<void> {
  patch(id, { reading: picked.name, fileError: null });
  // Lets the page show that it is reading: a large file blocks it for a moment.
  await new Promise((resolve) => setTimeout(resolve, 0));
  try {
    const file = await openFile(picked);
    if (get(id).reading !== picked.name) return; // closed, or another file was chosen
    patch(id, { file });
    readTable(id, file, file.activeSheet, undefined);
  } catch (e) {
    if (get(id).reading === picked.name) patch(id, { fileError: messageOf(e) });
  } finally {
    if (get(id).reading === picked.name) patch(id, { reading: null });
  }
}

export function chooseSheet(id: number, sheet: string): void {
  const { file } = get(id);
  if (file) readTable(id, file, sheet, undefined);
}

export function chooseHeaderRow(id: number, headerRow: number | undefined): void {
  const { file, sheet } = get(id);
  if (file) readTable(id, file, sheet, headerRow);
}

/** Runs the script on the rows. Nothing is sent. Returns null when it did not run or was cancelled. */
export async function generate(id: number, script: FileScript): Promise<'made' | 'failed' | null> {
  const { file, table, sheet, phase, sending } = get(id);
  if (!file || !table || phase !== null || sending !== null) return null;
  const controller = new AbortController();
  scripts.set(id, controller);
  patch(id, { phase: 'starting' });
  const done = (result: ScriptResult) => {
    patch(id, { phase: null, generated: { ...result, table, script, outcomes: {} } });
    return result.error === undefined ? 'made' : 'failed';
  };
  try {
    return done(
      await runScript(
        { ...script, fileName: file.name, sheet, table },
        {
          signal: controller.signal,
          onPhase: (p) => {
            patch(id, { phase: p });
          },
        },
      ),
    );
  } catch (e) {
    if (controller.signal.aborted) return null; // cancelScript already updated the view
    const message = e instanceof Error ? e.message : String(e);
    return done({ items: [], skipped: [], output: '', warnings: [], error: { message } });
  } finally {
    if (scripts.get(id) === controller) scripts.delete(id);
  }
}

export function cancelScript(id: number): void {
  const controller = scripts.get(id);
  if (!controller) return;
  scripts.delete(id);
  patch(id, { phase: null });
  controller.abort(new Error('cancelled'));
}

/** Where bodies go. Bodies accepted by one target can still be sent to another. */
export function targetKey(spec: RequestSpec, environmentId: number | null): string {
  return JSON.stringify([environmentId, spec.method, composeUrl(spec.url, spec.queryParams)]);
}

/** The request with a body made from the file in place of its own. */
export function withBody(spec: RequestSpec, item: ScriptItem): RequestSpec {
  return { ...cleanSpec(spec), bodyType: 'json', body: item.body, form: [], fileScript: null };
}

export interface SendOptions {
  workspaceId: number;
  spec: RequestSpec;
  environmentId: number | null;
  /** Positions in `generated.items`. */
  indexes: readonly number[];
  stopOnFailure: boolean;
}

/** Sends one request after another, in order. Returns the first one that did not succeed. */
export async function sendItems(id: number, o: SendOptions): Promise<number | null> {
  const generated = get(id).generated;
  if (!generated || get(id).sending !== null || get(id).phase !== null) return null;
  const target = targetKey(o.spec, o.environmentId);
  const outcome = (index: number, value: Outcome | 'sending') => {
    const now = get(id).generated;
    if (now) patch(id, { generated: { ...now, outcomes: { ...now.outcomes, [index]: value } } });
  };
  patch(id, { sending: { done: 0, total: o.indexes.length, stopping: false } });
  let done = 0;
  let problem: number | null = null;
  for (const index of o.indexes) {
    const item = generated.items[index];
    const { sending } = get(id);
    if (!item || !sending || sending.stopping) break;
    outcome(index, 'sending');
    let result: Outcome;
    let apiBroken = false;
    try {
      result = outcomeOf(
        await sendRequest(o.workspaceId, id, {
          environmentId: o.environmentId,
          request: withBody(o.spec, item),
          literalBody: true, // {{…}} in a cell is data, not a variable
        }),
      );
    } catch (e) {
      result = outcomeOfError(e);
      // A 400 is about this body. Anything else would also happen to the next one.
      apiBroken = !(e instanceof ApiError && e.status === 400);
    }
    if (!get(id).sending) return null; // the request was closed
    outcome(index, result);
    if (result.state === 'ok') {
      const { accepted } = get(id);
      patch(id, {
        accepted: { ...accepted, [target]: new Set([...(accepted[target] ?? []), item.body]) },
      });
    } else {
      problem ??= index;
    }
    done += 1;
    const progress = get(id).sending;
    if (progress) patch(id, { sending: { ...progress, done } });
    if (apiBroken || (result.state !== 'ok' && o.stopOnFailure)) break;
  }
  patch(id, { sending: null });
  return problem;
}

/** Stops after the request that is on its way: that one cannot be taken back. */
export function stopSending(id: number): void {
  const { sending } = get(id);
  if (sending) patch(id, { sending: { ...sending, stopping: true } });
}

export function isSending(id: number): boolean {
  return get(id).sending !== null;
}

/** Forgets everything about a request, when its tab is closed. */
export function closeFileSession(id: number): void {
  cancelScript(id);
  useFileBody.setState((s) => ({
    sessions: Object.fromEntries(Object.entries(s.sessions).filter(([key]) => Number(key) !== id)),
  }));
}
