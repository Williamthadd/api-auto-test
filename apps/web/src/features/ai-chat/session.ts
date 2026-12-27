import type { QueryClient } from '@tanstack/react-query';
import { create } from 'zustand';
import { createJSONStorage, persist } from 'zustand/middleware';
import { createAiChat, fetchAiChat, runAiChat, type AiChatInput } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type {
  AiChatEntry,
  AiChatEvent,
  AiChatWithEntries,
  AiOpenItem,
  Flow,
  StoredRequest,
} from '../../api/types';
import { useWorkspaceUI, type AiModelChoice } from '../../store/workspace-ui';
import { closeFileSession } from '../file-body/session';
import { flowSpecOf, isFlowDirty } from '../flows/flowGraph';
import { isDirty, specOf } from '../requests/requestSpec';

// The state of the AI chat. It lives outside the panel, so that the AI goes on when the
// panel is closed or another page is opened. The chats themselves are server data and live
// in the query cache. What is shown while the AI writes is replaced by the stored entry.

/** An answer that is being written. */
export interface Live {
  text: string;
  notes: string[];
  /** The tool that is running. */
  tool: string;
}

interface AiChatState {
  /** By chat id. Absent: the AI does not work in it, as far as this window knows. */
  live: Record<number, Live>;
  /** By chat id: why the last answer could not be received. */
  problems: Record<number, unknown>;
  /** The chat that is shown, by workspace. Absent: a new one. */
  shown: Record<number, number>;
  /** What the person has typed but not sent, by workspace. */
  typed: Record<number, string>;
  /** The person has read that the chat uses their ChatGPT plan. */
  planNoted: boolean;
}

export const useAiChat = create<AiChatState>()(
  persist((): AiChatState => ({ live: {}, problems: {}, shown: {}, typed: {}, planNoted: false }), {
    name: 'aat.ai-chat',
    storage: createJSONStorage(() => localStorage),
    // After a reload the same chat is there again: the AI may wait for an answer in it.
    partialize: ({ shown, planNoted }) => ({ shown, planNoted }),
  }),
);

const STOP_CHECKS = 10;
const STOP_CHECK_MS = 200;

/** The running answers, by chat id. */
const running = new Map<number, AbortController>();

/** The requests that were deleted here. Their page may still be closing, and must not load them. */
const deleted = new Set<unknown>();

function without<T>(all: Record<number, T>, id: number): Record<number, T> {
  return Object.fromEntries(Object.entries(all).filter(([key]) => Number(key) !== id));
}

export function showChat(workspaceId: number, chatId: number | null) {
  useAiChat.setState((s) => ({
    shown: chatId === null ? without(s.shown, workspaceId) : { ...s.shown, [workspaceId]: chatId },
  }));
}

export function setTyped(workspaceId: number, text: string) {
  useAiChat.setState((s) => ({ typed: { ...s.typed, [workspaceId]: text } }));
}

/** Whether a result of a tool can have changed something that is saved. */
export function isRead(e: AiChatEntry): boolean {
  return /^(list|get)_/.test(e.tool);
}

/**
 * Loads what the AI may have changed. Edits that are equal to the version before the
 * change are no edits: without them, the page shows the new version.
 */
function refreshSaved(qc: QueryClient, ws: number) {
  const ui = useWorkspaceUI.getState();
  for (const [id, draft] of Object.entries(ui.drafts)) {
    const saved = qc.getQueryData<StoredRequest>(qk.request(ws, Number(id)));
    if (saved && !isDirty(draft, specOf(saved))) ui.clearDraft(Number(id));
  }
  for (const [id, draft] of Object.entries(ui.flowDrafts)) {
    const saved = qc.getQueryData<Flow>(qk.flow(ws, Number(id)));
    if (saved && !isFlowDirty(draft, flowSpecOf(saved))) ui.clearFlowDraft(Number(id));
  }
  void qc.invalidateQueries({
    queryKey: qk.anyRequest(ws),
    predicate: ({ queryKey }) => !deleted.has(queryKey.at(-1)),
  });
  for (const queryKey of [qk.tree(ws), qk.flows(ws), qk.anyFlow(ws)]) {
    void qc.invalidateQueries({ queryKey });
  }
}

/** Forgets requests that were just deleted, like the collections list does. */
function forget(ws: number, ids: readonly number[]) {
  const ui = useWorkspaceUI.getState();
  ui.closeTabs(ws, ids);
  for (const id of ids) {
    deleted.add(id);
    ui.clearDraft(id);
    closeFileSession(id);
  }
}

/** Lets the AI work on a message or decision, and keeps the cache up to date meanwhile. */
async function run(
  qc: QueryClient,
  ws: number,
  chatId: number,
  input: AiChatInput,
  onEvent: (e: AiChatEvent) => void = () => undefined,
): Promise<void> {
  if (running.has(chatId)) return;
  const abort = new AbortController();
  running.set(chatId, abort);
  const live = (change: (l: Live) => Live) => {
    useAiChat.setState((s) => {
      const now = s.live[chatId] ?? { text: '', notes: [], tool: '' };
      return { live: { ...s.live, [chatId]: change(now) } };
    });
  };
  live((l) => l);
  useAiChat.setState((s) => ({ problems: without(s.problems, chatId) }));
  const key = qk.aiChat(ws, chatId);
  // A loaded answer from before would overwrite what is streamed now.
  await qc.cancelQueries({ queryKey: key });
  const cached = (change: (c: AiChatWithEntries) => AiChatWithEntries) => {
    qc.setQueryData<AiChatWithEntries>(key, (c) => c && change(c));
  };
  cached((c) => ({ ...c, confirm: null }));
  try {
    await runAiChat(ws, chatId, input, abort.signal, (e) => {
      const { entry, confirm } = e;
      if (entry) {
        cached((c) =>
          c.entries.some((x) => x.seq === entry.seq) ? c : { ...c, entries: [...c.entries, entry] },
        );
        live(() => ({ text: '', notes: [], tool: '' }));
      }
      if (confirm) cached((c) => ({ ...c, confirm }));
      if (e.text !== '' || e.note !== '' || e.tool !== '') {
        live((l) => ({
          text: l.text + e.text,
          notes: e.note === '' ? l.notes : [...l.notes, e.note],
          tool: e.tool,
        }));
      }
      onEvent(e);
      if (entry?.kind === 'result' && !isRead(entry)) refreshSaved(qc, ws);
    });
  } catch (error) {
    if (!abort.signal.aborted) {
      useAiChat.setState((s) => ({ problems: { ...s.problems, [chatId]: error } }));
      throw error;
    }
  } finally {
    running.delete(chatId);
    void qc.invalidateQueries({ queryKey: qk.aiChats(ws) });
    void qc.invalidateQueries({ queryKey: qk.aiProviders }); // a login can have ended
    // Only then is what was shown meanwhile not needed any more.
    for (let i = 0; i < STOP_CHECKS; i++) {
      const stored = await qc
        .query({ queryKey: key, queryFn: () => fetchAiChat(ws, chatId), staleTime: 0 })
        .catch(() => null);
      if (!abort.signal.aborted || !stored?.busy) break;
      // The server is still saving what the AI had written.
      await new Promise((r) => setTimeout(r, STOP_CHECK_MS));
    }
    useAiChat.setState((s) => ({ live: without(s.live, chatId) }));
  }
}

/** Sends a message, in a new chat if chatId is null. It throws if the message was not taken. */
export async function send(
  qc: QueryClient,
  ws: number,
  chatId: number | null,
  choice: AiModelChoice | null,
  text: string,
  open: AiOpenItem | null,
): Promise<void> {
  let id = chatId;
  if (id === null) {
    if (!choice) return;
    const chat = await createAiChat(ws, { ...choice, title: text });
    qc.setQueryData(qk.aiChat(ws, chat.id), chat);
    showChat(ws, chat.id);
    void qc.invalidateQueries({ queryKey: qk.aiChats(ws) });
    id = chat.id;
  }
  let taken = false as boolean;
  try {
    await run(qc, ws, id, { text, open }, (e) => {
      if (e.entry?.kind !== 'user') return;
      taken = true;
      setTyped(ws, '');
    });
  } catch (error) {
    // After that, the problem is shown in the chat.
    if (!taken) throw error;
  }
}

/** Answers whether the AI may delete what it asked for. onDeleted gets the ids of deleted requests. */
export async function decide(
  qc: QueryClient,
  ws: number,
  chat: AiChatWithEntries,
  approve: boolean,
  onDeleted: (ids: readonly number[]) => void,
): Promise<void> {
  if (!chat.confirm) return;
  const ids = chat.confirm.items.map((i) => i.id);
  let first = true;
  try {
    await run(qc, ws, chat.id, { callId: chat.confirm.callId, approve }, ({ entry }) => {
      if (entry?.kind !== 'result' || !first) return;
      first = false; // the results after it belong to other calls
      if (approve && entry.status === 'done') {
        forget(ws, ids);
        onDeleted(ids);
      }
    });
  } catch {
    // The problem is shown in the chat.
  }
}

/** Stops the AI. A call that is running is finished by the server. */
export function stop(chatId: number) {
  running.get(chatId)?.abort();
}
