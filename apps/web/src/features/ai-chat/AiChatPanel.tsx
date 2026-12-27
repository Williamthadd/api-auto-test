import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from 'react';
import { useNavigate } from 'react-router';
import { ApiError } from '../../api/client';
import { deleteAiChat, fetchAiChat, fetchAiChats } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { AiChatWithEntries, AiProvider } from '../../api/types';
import {
  Button,
  ErrorAlert,
  ExternalLink,
  Modal,
  Select,
  Spinner,
  Textarea,
} from '../../components/ui';
import { useWorkspaceUI } from '../../store/workspace-ui';
import { useCanEdit } from '../workspace/hooks';
import { AssistantEntry, ConfirmDelete, LiveEntry, ResultEntry, UserEntry } from './Entries';
import { useAiProviders, useModels, useOpenItem } from './hooks';
import { Providers } from './Providers';
import { decide, send, setTyped, showChat, stop, useAiChat } from './session';

const BUSY_REFRESH_MS = 2000;
const chatGPTUsage = 'https://chatgpt.com/settings/usage';

const examples = [
  'Add a GET request for https://example.com/users to a new collection “Users”',
  'Create an automation test that logs in and then loads the user’s profile',
  'Rename this request and add a page parameter',
];

/** The AI chat on the right side of the window. */
export function AiChatPanel({
  workspaceId: ws,
  onClose,
}: {
  workspaceId: number;
  onClose: () => void;
}) {
  const providers = useAiProviders();
  const [settings, setSettings] = useState(false);
  const connected = providers.data?.some((p) => p.connection !== null) ?? false;
  const showSettings = settings || !connected;

  return (
    <>
      <PanelHeader
        workspaceId={ws}
        settings={connected ? settings : null}
        onSettings={setSettings}
        onClose={onClose}
      />
      {providers.isPending && (
        <div className="p-3">
          <Spinner />
        </div>
      )}
      {providers.error && <ErrorAlert error={providers.error} className="m-3" />}
      {providers.data &&
        (showSettings ? (
          <div className="min-h-0 flex-1 overflow-y-auto">
            <Providers providers={providers.data} />
          </div>
        ) : (
          <Chat key={ws} workspaceId={ws} providers={providers.data} />
        ))}
      {providers.data?.some((p) => p.id === 'chatgpt' && p.connection) && <ChatGPTNotice />}
    </>
  );
}

/** Shown once, after the first login with ChatGPT. */
function ChatGPTNotice() {
  const noted = useAiChat((s) => s.planNoted);
  if (noted) return null;
  const close = () => {
    useAiChat.setState({ planNoted: true });
  };
  return (
    <Modal
      title="You're using your ChatGPT plan"
      onClose={close}
      footer={
        <Button variant="primary" onClick={close}>
          Got it
        </Button>
      }
    >
      <p className="text-sm">
        What the AI does in this chat uses your ChatGPT plan or credits. You can see how much, and
        set a limit, in the ChatGPT settings:{' '}
        <ExternalLink href={chatGPTUsage}>Manage usage</ExternalLink>
      </p>
    </Modal>
  );
}

function PanelHeader({
  workspaceId: ws,
  settings,
  onSettings,
  onClose,
}: {
  workspaceId: number;
  /** Whether the providers are shown; null: they have to be, as none is connected. */
  settings: boolean | null;
  onSettings: (show: boolean) => void;
  onClose: () => void;
}) {
  const qc = useQueryClient();
  const chats = useQuery({ queryKey: qk.aiChats(ws), queryFn: () => fetchAiChats(ws) }).data ?? [];
  const shown = useAiChat((s) => s.shown[ws]);
  const working = useAiChat((s) => shown !== undefined && s.live[shown] !== undefined);
  const remove = useMutation({
    mutationFn: (id: number) => deleteAiChat(ws, id),
    onSuccess: (_, id) => {
      showChat(ws, null);
      qc.removeQueries({ queryKey: qk.aiChat(ws, id) });
      return qc.invalidateQueries({ queryKey: qk.aiChats(ws) });
    },
  });
  const title = chats.find((c) => c.id === shown)?.title ?? '';

  return (
    <header className="flex flex-col gap-2 border-b border-zinc-200 px-3 py-2 dark:border-zinc-800">
      <div className="flex items-center gap-1">
        <h2 className="mr-auto text-sm font-semibold">AI chat</h2>
        {settings !== null && (
          <Button
            variant="ghost"
            size="sm"
            aria-pressed={settings}
            onClick={() => {
              onSettings(!settings);
            }}
          >
            {settings ? 'Back to the chat' : 'Providers'}
          </Button>
        )}
        <Button variant="ghost" size="sm" aria-label="Close AI chat" onClick={onClose}>
          ✕
        </Button>
      </div>
      {settings === false && (chats.length > 0 || shown !== undefined) && (
        <div className="flex items-center gap-1">
          <Select
            aria-label="Chat"
            className="min-w-0 flex-1"
            value={shown ?? ''}
            onChange={(e) => {
              showChat(ws, e.target.value === '' ? null : Number(e.target.value));
            }}
          >
            <option value="">New chat</option>
            {chats.map((c) => (
              <option key={c.id} value={c.id}>
                {c.title}
              </option>
            ))}
            {shown !== undefined && title === '' && <option value={shown}>…</option>}
          </Select>
          {shown !== undefined && (
            <>
              <Button
                variant="ghost"
                size="sm"
                title="New chat"
                aria-label="New chat"
                onClick={() => {
                  showChat(ws, null);
                }}
              >
                ＋
              </Button>
              <Button
                variant="ghost"
                size="sm"
                title="Delete chat"
                aria-label="Delete chat"
                disabled={working || remove.isPending}
                onClick={() => {
                  if (
                    window.confirm(
                      `Delete the chat “${title}”? What the AI changed in your requests stays as it is.`,
                    )
                  ) {
                    remove.mutate(shown);
                  }
                }}
              >
                🗑
              </Button>
            </>
          )}
        </div>
      )}
      {remove.error && <ErrorAlert error={remove.error} />}
    </header>
  );
}

function Chat({ workspaceId: ws, providers }: { workspaceId: number; providers: AiProvider[] }) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const shown = useAiChat((s) => s.shown[ws]) ?? null;
  const live = useAiChat((s) => (shown === null ? undefined : s.live[shown]));
  const problem = useAiChat((s) => (shown === null ? undefined : s.problems[shown]));
  const q = useQuery({
    queryKey: qk.aiChat(ws, shown ?? 0),
    queryFn: () => fetchAiChat(ws, shown ?? 0),
    enabled: shown !== null && live === undefined,
    // Another window works in this chat, or the app is still finishing a call.
    refetchInterval: ({ state }) => (state.data?.busy ? BUSY_REFRESH_MS : false),
  });
  const chat = shown === null ? undefined : q.data;
  const gone = q.error instanceof ApiError && q.error.status === 404;
  useEffect(() => {
    if (gone) showChat(ws, null);
  }, [gone, ws]);

  // The request that is open when the delete is done, not when it was asked for.
  const open = useOpenItem(ws);
  const openId = useRef<number | null>(null);
  useEffect(() => {
    openId.current = open?.type === 'request' ? open.id : null;
  }, [open]);

  const busy = live !== undefined || (chat?.busy ?? false);
  const onDecide = (approve: boolean) => {
    if (!chat) return;
    void decide(qc, ws, chat, approve, (ids) => {
      if (openId.current !== null && ids.includes(openId.current)) {
        void navigate(`/w/${String(ws)}`);
      }
    });
  };

  return (
    <>
      <Conversation
        // The place in one chat means nothing in another.
        key={shown ?? 'new'}
        changes={`${String(chat?.entries.length)} ${String(live?.text.length)} ${String(chat?.confirm?.callId)}`}
      >
        {shown === null && <NewChat workspaceId={ws} />}
        {shown !== null && q.isPending && <Spinner />}
        {q.error && !gone && <ErrorAlert error={q.error} />}
        {chat && <EntryList chat={chat} />}
        {live && <LiveEntry live={live} />}
        {!live && chat?.busy && <Spinner label="The AI is still working in this chat" />}
        {chat?.confirm && !busy && (
          <ConfirmDelete confirm={chat.confirm} disabled={busy} onDecide={onDecide} />
        )}
        {problem !== undefined && !live && <ErrorAlert error={problem} />}
      </Conversation>
      <Composer
        workspaceId={ws}
        providers={providers}
        chat={chat ?? null}
        chatId={shown}
        open={open}
        busy={busy}
        working={live !== undefined}
      />
    </>
  );
}

/** Scrolls along with new text, unless the person has scrolled up to read. */
function Conversation({ changes, children }: { changes: string; children: React.ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  const follow = useRef(true);
  useLayoutEffect(() => {
    const el = box.current;
    if (el && follow.current) el.scrollTop = el.scrollHeight;
  }, [changes]);
  return (
    <div
      ref={box}
      onScroll={(e) => {
        const el = e.currentTarget;
        follow.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
      }}
      className="min-h-0 flex-1 overflow-y-auto"
    >
      <div role="log" aria-label="Conversation" className="flex flex-col gap-3 p-3">
        {children}
      </div>
    </div>
  );
}

function EntryList({ chat }: { chat: AiChatWithEntries }) {
  const lastMessage = chat.entries.findLastIndex((e) => e.kind === 'user');
  return chat.entries.map((e, i) => {
    switch (e.kind) {
      case 'user':
        return <UserEntry key={e.seq} entry={e} />;
      case 'assistant':
        return <AssistantEntry key={e.seq} entry={e} />;
      case 'result':
        return <ResultEntry key={e.seq} entry={e} recent={i > lastMessage} />;
    }
  });
}

function NewChat({ workspaceId: ws }: { workspaceId: number }) {
  const canEdit = useCanEdit();
  return (
    <div className="flex flex-col gap-3 text-sm text-zinc-600 dark:text-zinc-400">
      <p>
        Tell the AI which requests or automation tests to create, change or delete. It cannot send
        requests or run tests: only you can. It asks you before it deletes something.
      </p>
      {canEdit ? (
        <ul aria-label="Examples" className="flex flex-col gap-1.5">
          {examples.map((text) => (
            <li key={text}>
              <button
                type="button"
                className="w-full rounded-md border border-zinc-200 px-2.5 py-1.5 text-left hover:bg-zinc-100 focus-visible:ring-2 focus-visible:ring-indigo-500 focus-visible:outline-none dark:border-zinc-800 dark:hover:bg-zinc-800"
                onClick={() => {
                  setTyped(ws, text);
                }}
              >
                {text}
              </button>
            </li>
          ))}
        </ul>
      ) : (
        <p>You can only look at this workspace, so the AI cannot change anything in it either.</p>
      )}
    </div>
  );
}

function Composer({
  workspaceId: ws,
  providers,
  chat,
  chatId,
  open,
  busy,
  working,
}: {
  workspaceId: number;
  providers: AiProvider[];
  chat: AiChatWithEntries | null;
  chatId: number | null;
  open: ReturnType<typeof useOpenItem>;
  busy: boolean;
  /** This window receives the answer, so it can stop it. */
  working: boolean;
}) {
  const qc = useQueryClient();
  const typed = useAiChat((s) => s.typed[ws] ?? '');
  const { groups, choice } = useModels(providers);
  const setChatModel = useWorkspaceUI((s) => s.setChatModel);
  const connected = groups.some((g) => g.provider.id === chat?.provider);
  const sending = useMutation({
    mutationFn: () =>
      send(qc, ws, chatId, choice, typed.trim(), open && { type: open.type, id: open.id }),
  });
  const ready =
    typed.trim() !== '' &&
    !busy &&
    !sending.isPending &&
    (chatId === null ? choice !== null : chat !== null && connected);
  const submit = () => {
    if (ready) sending.mutate();
  };
  const failed = groups.find((g) => g.error !== null);
  const provider = providers.find((p) => p.id === chat?.provider);
  const usesPlan = (chatId === null ? choice?.provider : chat?.provider) === 'chatgpt';

  return (
    <form
      className="flex flex-col gap-2 border-t border-zinc-200 p-3 dark:border-zinc-800"
      onSubmit={(e) => {
        e.preventDefault();
        submit();
      }}
    >
      {sending.error && !busy && <ErrorAlert error={sending.error} />}
      {chatId === null && failed && <ErrorAlert error={failed.error} />}
      {chat && !connected && (
        <p className="text-xs text-zinc-500">
          {provider?.name ?? 'The provider of this chat'} is not connected any more. Connect it
          under “Providers”, or start a new chat.
        </p>
      )}
      <Textarea
        aria-label="Message to the AI"
        placeholder={
          chat?.confirm && !busy
            ? 'Confirm above, or write something else'
            : 'What should the AI do?'
        }
        rows={3}
        maxLength={32_000}
        className="resize-y font-sans!"
        value={typed}
        onChange={(e) => {
          setTyped(ws, e.target.value);
        }}
        onKeyDown={(e: KeyboardEvent) => {
          // Enter also ends the choice of a character (Chinese, Japanese, Korean).
          if (e.key !== 'Enter' || e.shiftKey || e.nativeEvent.isComposing) return;
          e.preventDefault();
          submit();
        }}
      />
      {open && (
        <p className="truncate text-xs text-zinc-500" title={open.name}>
          Open: {open.name}
          {open.edited && '. The AI sees it as saved, without your unsaved edits.'}
        </p>
      )}
      <div className="flex items-center gap-2">
        {chatId === null ? (
          <Select
            aria-label="Model"
            className="min-w-0 flex-1 text-xs!"
            value={choice ? `${choice.provider} ${choice.model}` : ''}
            onChange={(e) => {
              const [p = '', ...model] = e.target.value.split(' ');
              setChatModel({ provider: p, model: model.join(' ') });
            }}
          >
            {!choice && (
              <option value="">{groups.some((g) => g.loading) ? 'Loading…' : 'No model'}</option>
            )}
            {groups.map((g) => (
              <optgroup key={g.provider.id} label={g.provider.name}>
                {g.models.map((m) => (
                  <option key={m.id} value={`${g.provider.id} ${m.id}`}>
                    {m.name}
                  </option>
                ))}
              </optgroup>
            ))}
          </Select>
        ) : (
          <span
            className="min-w-0 flex-1 truncate text-xs text-zinc-500"
            title="Start a new chat to use another model"
          >
            {groups.flatMap((g) => g.models).find((m) => m.id === chat?.model)?.name ?? chat?.model}
          </span>
        )}
        {working && chatId !== null ? (
          <Button
            size="sm"
            onClick={() => {
              stop(chatId);
            }}
          >
            ■ Stop
          </Button>
        ) : (
          <Button type="submit" variant="primary" size="sm" disabled={!ready}>
            Send
          </Button>
        )}
      </div>
      {usesPlan && (
        <p className="flex justify-between gap-2 text-xs text-zinc-500">
          Using ChatGPT plan
          <ExternalLink href={chatGPTUsage}>Manage usage</ExternalLink>
        </p>
      )}
    </form>
  );
}
