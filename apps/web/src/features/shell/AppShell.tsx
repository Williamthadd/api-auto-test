import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import { Link, NavLink, Outlet, useMatch, useNavigate } from 'react-router';
import { createWorkspace } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import { ContextMenu } from '../../components/ContextMenu';
import type { MenuItem } from '../../components/Menu';
import { ThemeSwitcher } from '../../components/ThemeSwitcher';
import {
  Alert,
  Button,
  ErrorAlert,
  Field,
  Input,
  Modal,
  Select,
  Spinner,
} from '../../components/ui';
import { useWorkspaceUI } from '../../store/workspace-ui';
import { ResizeHandle } from '../../components/ResizeHandle';
import { CHAT_MAX, CHAT_MIN, SIDEBAR_MAX, SIDEBAR_MIN } from '../../lib/layout';
import { AiChatPanel } from '../ai-chat/AiChatPanel';
import { useAiChat } from '../ai-chat/session';
import { CollectionsTree } from '../collections/CollectionsTree';
import { EnvironmentsDialog } from '../environments/EnvironmentsDialog';
import { closeFileSession, isSending, useFileBody } from '../file-body/session';
import { methodClass } from '../requests/methods';
import { isDirty, specOf } from '../requests/requestSpec';
import {
  useEnvironments,
  useMe,
  useSelectedEnvironment,
  useTree,
  useWorkspaceId,
} from '../workspace/hooks';
import type { StoredRequest } from '../../api/types';

const navClass = ({ isActive }: { isActive: boolean }) =>
  `rounded-md px-2.5 py-1 ${isActive ? 'bg-zinc-200 font-medium dark:bg-zinc-800' : 'text-zinc-600 hover:bg-zinc-100 dark:text-zinc-400 dark:hover:bg-zinc-800'}`;

/** Layout for /w/:workspaceId/*: top bar, collections sidebar, request tabs and the page. */
export function AppShell() {
  const ws = useWorkspaceId();
  const me = useMe();
  const [envOpen, setEnvOpen] = useState(false);
  const [sidebarOpen, setSidebarOpen] = useState(true);
  const sidebarWidth = useWorkspaceUI((s) => s.layout.sidebarWidth);
  const chatWidth = useWorkspaceUI((s) => s.layout.chatWidth);
  const nudgeLayout = useWorkspaceUI((s) => s.nudgeLayout);
  const chatOpen = useWorkspaceUI((s) => s.chatOpen);
  const setChatOpen = useWorkspaceUI((s) => s.setChatOpen);
  const aiWorks = useAiChat((s) => Object.keys(s.live).length > 0);
  useUnsavedChangesGuard();

  if (me.isPending) {
    return (
      <div className="p-6">
        <Spinner />
      </div>
    );
  }
  if (me.error) return <ErrorAlert error={me.error} className="m-6" />;
  const workspace = me.data.workspaces.find((w) => w.id === ws);
  if (!workspace) {
    return (
      <div className="mx-auto max-w-lg p-10">
        <Alert>
          Workspace not found, or you are not a member.{' '}
          <Link to="/" className="underline">
            Go to your workspaces
          </Link>
          .
        </Alert>
      </div>
    );
  }

  return (
    <div className="flex h-dvh flex-col">
      <header className="flex flex-wrap items-center gap-3 border-b border-zinc-200 bg-white px-3 py-2 dark:border-zinc-800 dark:bg-zinc-900">
        <Button
          variant="ghost"
          size="sm"
          aria-label={sidebarOpen ? 'Hide sidebar' : 'Show sidebar'}
          aria-expanded={sidebarOpen}
          onClick={() => {
            setSidebarOpen(!sidebarOpen);
          }}
        >
          ☰
        </Button>
        <Link to={`/w/${String(ws)}`} className="flex items-center gap-2">
          <img
            src="/aat-logo.jpeg"
            alt="Bichon Test logo"
            className="size-14 rounded object-cover"
          />
          <span className="hidden font-semibold tracking-tight sm:inline">Bichon Test</span>
        </Link>
        <WorkspaceSwitcher current={ws} />
        <EnvironmentSelect
          workspaceId={ws}
          onManage={() => {
            setEnvOpen(true);
          }}
        />
        <nav aria-label="Main" className="flex gap-1 text-sm">
          <NavLink to={`/w/${String(ws)}/runs`} className={navClass}>
            Runs
          </NavLink>
          <NavLink to={`/w/${String(ws)}/flows`} className={navClass}>
            Automation
          </NavLink>
          <NavLink to={`/w/${String(ws)}/ai-activity`} className={navClass}>
            AI activity
          </NavLink>
        </nav>
        <div className="ml-auto flex items-center gap-3">
          <span className="hidden text-sm text-zinc-500 md:inline" title={me.data.user.email}>
            {me.data.user.name || me.data.user.email} · {workspace.role}
          </span>
          <ThemeSwitcher />
          <Button
            size="sm"
            aria-expanded={chatOpen}
            onClick={() => {
              setChatOpen(!chatOpen);
            }}
          >
            ✦ AI chat
            {aiWorks && !chatOpen && (
              <span
                role="status"
                aria-label="The AI is working"
                className="size-1.5 animate-pulse rounded-full bg-indigo-500"
              />
            )}
          </Button>
        </div>
      </header>
      <div className="relative flex min-h-0 flex-1">
        {sidebarOpen && (
          <>
            <aside
              style={{ width: sidebarWidth }}
              className="flex shrink-0 flex-col border-r border-zinc-200 bg-zinc-50 max-md:absolute max-md:inset-y-0 max-md:left-0 max-md:z-30 max-md:shadow-xl dark:border-zinc-800 dark:bg-zinc-950"
            >
              <CollectionsTree workspaceId={ws} />
            </aside>
            <ResizeHandle
              axis="x"
              label="Resize collections sidebar"
              className="max-md:hidden"
              onMove={(d) => {
                nudgeLayout('sidebarWidth', d, SIDEBAR_MIN, SIDEBAR_MAX);
              }}
            />
          </>
        )}
        <main className="flex min-w-0 flex-1 flex-col">
          <RequestTabs workspaceId={ws} />
          <div className="min-h-0 flex-1 overflow-y-auto">
            <Outlet />
          </div>
        </main>
        {chatOpen && (
          <>
            <ResizeHandle
              axis="x"
              label="Resize AI chat"
              className="max-md:hidden"
              onMove={(d) => {
                nudgeLayout('chatWidth', -d, CHAT_MIN, CHAT_MAX);
              }}
            />
            <aside
              aria-label="AI chat"
              style={{ width: chatWidth }}
              className="flex max-w-full shrink-0 flex-col border-l border-zinc-200 bg-zinc-50 max-md:absolute max-md:inset-y-0 max-md:right-0 max-md:z-30 max-md:shadow-xl dark:border-zinc-800 dark:bg-zinc-950"
            >
              <AiChatPanel
                workspaceId={ws}
                onClose={() => {
                  setChatOpen(false);
                }}
              />
            </aside>
          </>
        )}
      </div>
      {envOpen && (
        <EnvironmentsDialog
          workspaceId={ws}
          onClose={() => {
            setEnvOpen(false);
          }}
        />
      )}
    </div>
  );
}

function WorkspaceSwitcher({ current }: { current: number }) {
  const me = useMe();
  const navigate = useNavigate();
  const [creating, setCreating] = useState(false);
  return (
    <>
      <Select
        aria-label="Workspace"
        className="w-44"
        value={current}
        onChange={(e) => {
          if (e.target.value === 'new') setCreating(true);
          else void navigate(`/w/${e.target.value}`);
        }}
      >
        {me.data?.workspaces.map((w) => (
          <option key={w.id} value={w.id}>
            {w.name}
          </option>
        ))}
        <option value="new">+ New workspace…</option>
      </Select>
      {creating && (
        <CreateWorkspaceDialog
          onClose={() => {
            setCreating(false);
          }}
        />
      )}
    </>
  );
}

export function CreateWorkspaceDialog({ onClose }: { onClose?: () => void }) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [name, setName] = useState('');
  const m = useMutation({
    mutationFn: () => createWorkspace(name.trim()),
    onSuccess: async (w) => {
      await qc.invalidateQueries({ queryKey: qk.me });
      onClose?.();
      void navigate(`/w/${String(w.id)}`);
    },
  });
  const form = (
    <form
      className="flex flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault();
        if (name.trim()) m.mutate();
      }}
    >
      <Field label="Workspace name">
        {(id) => (
          <Input
            id={id}
            value={name}
            onChange={(e) => {
              setName(e.target.value);
            }}
          />
        )}
      </Field>
      {m.error && <ErrorAlert error={m.error} />}
      <div className="flex justify-end gap-2">
        {onClose && <Button onClick={onClose}>Cancel</Button>}
        <Button type="submit" variant="primary" disabled={!name.trim() || m.isPending}>
          Create workspace
        </Button>
      </div>
    </form>
  );
  if (!onClose) return form;
  return (
    <Modal title="New workspace" onClose={onClose}>
      {form}
    </Modal>
  );
}

function EnvironmentSelect({
  workspaceId,
  onManage,
}: {
  workspaceId: number;
  onManage: () => void;
}) {
  const envs = useEnvironments(workspaceId).data ?? [];
  const { environmentId, setEnvironmentId } = useSelectedEnvironment(workspaceId);
  return (
    <div className="flex items-center gap-1">
      <Select
        aria-label="Environment"
        className="w-44"
        value={environmentId ?? ''}
        onChange={(e) => {
          setEnvironmentId(e.target.value ? Number(e.target.value) : null);
        }}
      >
        <option value="">No environment</option>
        {envs.map((e) => (
          <option key={e.id} value={e.id}>
            {e.name}
          </option>
        ))}
      </Select>
      <Button
        variant="ghost"
        size="sm"
        onClick={onManage}
        aria-label="Manage environments"
        title="Manage environments"
      >
        ⚙
      </Button>
    </div>
  );
}

const noTabs: number[] = [];

/** Tabs for the requests opened in this workspace, with unsaved-change dots. */
function RequestTabs({ workspaceId }: { workspaceId: number }) {
  const navigate = useNavigate();
  const qc = useQueryClient();
  // The fallback must be a stable reference: a fresh [] per call would make the
  // store selector return a new value every time and re-render forever.
  const tabs = useWorkspaceUI((s) => s.openTabs[String(workspaceId)]) ?? noTabs;
  const drafts = useWorkspaceUI((s) => s.drafts);
  const closeTabs = useWorkspaceUI((s) => s.closeTabs);
  const clearDraft = useWorkspaceUI((s) => s.clearDraft);
  const tree = useTree(workspaceId).data;
  const match = useMatch('/w/:workspaceId/r/:requestId/*');
  const activeId = match?.params.requestId ? Number(match.params.requestId) : null;
  // The tab whose context menu is open, and where.
  const [menu, setMenu] = useState<{ id: number; x: number; y: number } | null>(null);
  if (tabs.length === 0) return null;

  /** Closes tabs, asking once before discarding unsaved changes. */
  const closeMany = (ids: readonly number[]) => {
    if (ids.length === 0) return;
    const unsaved = ids.filter((id) => {
      const saved = qc.getQueryData<StoredRequest>(qk.request(workspaceId, id));
      return saved !== undefined && isDirty(drafts[id], specOf(saved));
    }).length;
    const question =
      ids.length === 1
        ? 'Discard unsaved changes?'
        : `Discard unsaved changes in ${String(unsaved)} ${unsaved === 1 ? 'request' : 'requests'}?`;
    if (unsaved > 0 && !window.confirm(question)) return;
    if (
      ids.some(isSending) &&
      !window.confirm('Requests from a file are still being sent. Stop sending and close?')
    ) {
      return;
    }
    for (const id of ids) {
      clearDraft(id);
      closeFileSession(id);
    }
    closeTabs(workspaceId, ids);
    if (activeId !== null && ids.includes(activeId)) {
      const rest = tabs.filter((t) => !ids.includes(t));
      const next = rest[rest.length - 1];
      void navigate(
        next !== undefined
          ? `/w/${String(workspaceId)}/r/${String(next)}`
          : `/w/${String(workspaceId)}`,
      );
    }
  };
  const close = (id: number) => {
    closeMany([id]);
  };

  const menuItems = (id: number): MenuItem[] => {
    const i = tabs.indexOf(id);
    return [
      {
        label: 'Close',
        onSelect: () => {
          close(id);
        },
      },
      {
        label: 'Close others',
        disabled: tabs.length <= 1,
        onSelect: () => {
          closeMany(tabs.filter((t) => t !== id));
        },
      },
      {
        label: 'Close tabs to the right',
        disabled: i === tabs.length - 1,
        onSelect: () => {
          closeMany(tabs.slice(i + 1));
        },
      },
      {
        label: 'Close all',
        onSelect: () => {
          closeMany(tabs);
        },
      },
    ];
  };

  return (
    <div
      role="tablist"
      aria-label="Open requests"
      className="flex gap-0.5 overflow-x-auto border-b border-zinc-200 bg-zinc-100 px-1 pt-1 dark:border-zinc-800 dark:bg-zinc-900"
    >
      {tabs.map((id) => {
        const summary = tree?.requests.find((r) => r.id === id);
        const saved = qc.getQueryData<StoredRequest>(qk.request(workspaceId, id));
        const draft = drafts[id];
        const dirty = saved ? isDirty(draft, specOf(saved)) : false;
        const name = draft?.name ?? summary?.name ?? `Request ${String(id)}`;
        const method = draft?.method ?? summary?.method ?? '';
        const selected = id === activeId;
        return (
          <div
            key={id}
            onContextMenu={(e) => {
              e.preventDefault();
              // The context-menu key reports no pointer position: open below the tab instead.
              const r = e.currentTarget.getBoundingClientRect();
              const byKey = e.clientX === 0 && e.clientY === 0;
              setMenu({ id, x: byKey ? r.left : e.clientX, y: byKey ? r.bottom : e.clientY });
            }}
            className={`group flex items-center gap-1 rounded-t-md border border-b-0 px-2 py-1 text-sm ${selected ? 'border-zinc-200 bg-zinc-50 dark:border-zinc-700 dark:bg-zinc-950' : 'border-transparent text-zinc-600 hover:bg-zinc-200 dark:text-zinc-400 dark:hover:bg-zinc-800'}`}
          >
            <button
              type="button"
              role="tab"
              aria-selected={selected}
              onClick={() => {
                void navigate(`/w/${String(workspaceId)}/r/${String(id)}`);
              }}
              className="flex max-w-56 items-center gap-1.5 truncate"
            >
              <span className={`text-[10px] font-bold ${methodClass(method)}`}>{method}</span>
              <span className="truncate">{name}</span>
              {dirty && (
                <span aria-label="unsaved changes" className="size-1.5 rounded-full bg-amber-500" />
              )}
            </button>
            <button
              type="button"
              aria-label={`Close ${name}`}
              onClick={() => {
                close(id);
              }}
              className="rounded px-1 text-zinc-400 hover:bg-zinc-300 hover:text-zinc-800 dark:hover:bg-zinc-700 dark:hover:text-zinc-100"
            >
              ✕
            </button>
          </div>
        );
      })}
      {menu && (
        <ContextMenu
          x={menu.x}
          y={menu.y}
          label="Tab actions"
          items={menuItems(menu.id)}
          onClose={() => {
            setMenu(null);
          }}
        />
      )}
    </div>
  );
}

/**
 * Warns before leaving the page while anything has unsaved edits (drafts live in memory),
 * while requests from a file are being sent (the page sends them one by one), or while the
 * AI works (it stops when the page is closed).
 */
function useUnsavedChangesGuard() {
  const hasDrafts = useWorkspaceUI(
    (s) => Object.keys(s.drafts).length > 0 || Object.keys(s.flowDrafts).length > 0,
  );
  const sending = useFileBody((s) => Object.values(s.sessions).some((f) => f.sending !== null));
  const aiWorks = useAiChat((s) => Object.keys(s.live).length > 0);
  const warn = hasDrafts || sending || aiWorks;
  useEffect(() => {
    if (!warn) return;
    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault();
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => {
      window.removeEventListener('beforeunload', onBeforeUnload);
    };
  }, [warn]);
}
