import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useMemo, useState, type DragEvent } from 'react';
import { NavLink, useMatch, useNavigate } from 'react-router';
import {
  createCollection,
  createRequest,
  deleteCollection,
  deleteRequest,
  duplicateCollection,
  duplicateRequest,
  fetchRequest,
  moveCollection,
  moveRequest,
  updateCollection,
} from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { Collection, RequestSpec, RequestSummary } from '../../api/types';
import { Menu } from '../../components/Menu';
import { Button, ErrorAlert, Field, Input, Modal, Select, Spinner } from '../../components/ui';
import {
  buildTree,
  folderDropTarget,
  folderPath,
  requestDropTarget,
  stepPosition,
  type FolderNode,
  type TreeIndex,
} from '../../lib/tree';
import { useWorkspaceUI } from '../../store/workspace-ui';
import { methodClass } from '../requests/methods';
import { CurlExportDialog } from '../requests/CurlExportDialog';
import { curlAuthNote } from '../requests/curlAuthNote';
import { cleanSpec, newRequestSpec, specOf } from '../requests/requestSpec';
import { useAuthProfiles, useCanEdit, useTree } from '../workspace/hooks';
import { ImportDialog } from './ImportDialog';

const DRAG_TYPE = 'application/x-aat-tree-item';

interface DragItem {
  kind: 'folder' | 'request';
  id: number;
}

type Dialog =
  | { type: 'new-folder'; parentId: number | null }
  | { type: 'new-request'; collectionId: number }
  | { type: 'rename'; collection: Collection }
  | { type: 'auth'; collection: Collection }
  | { type: 'import'; collectionId?: number }
  | { type: 'replace'; request: RequestSummary }
  | { type: 'export'; spec: RequestSpec; authNote: string | undefined }
  | null;

function readDrag(e: DragEvent): DragItem | null {
  try {
    const v = JSON.parse(e.dataTransfer.getData(DRAG_TYPE)) as unknown;
    if (typeof v === 'object' && v !== null && 'kind' in v && 'id' in v) return v as DragItem;
  } catch {
    // not ours
  }
  return null;
}

/** Sidebar: folders and requests, with create/rename/duplicate/move/delete and drag-and-drop. */
export function CollectionsTree({ workspaceId }: { workspaceId: number }) {
  const tree = useTree(workspaceId);
  const qc = useQueryClient();
  const navigate = useNavigate();
  const canEdit = useCanEdit();
  const profiles = useAuthProfiles(workspaceId).data ?? [];
  const closeTab = useWorkspaceUI((s) => s.closeTab);
  const clearDraft = useWorkspaceUI((s) => s.clearDraft);
  const active = useMatch('/w/:workspaceId/r/:requestId/*');
  const activeRequestId = active?.params.requestId ? Number(active.params.requestId) : null;

  const index = useMemo(() => (tree.data ? buildTree(tree.data) : null), [tree.data]);
  const [collapsed, setCollapsed] = useState<Set<number>>(new Set());
  const [dialog, setDialog] = useState<Dialog>(null);
  const [dropHint, setDropHint] = useState<string | null>(null);

  const refresh = () => qc.invalidateQueries({ queryKey: qk.tree(workspaceId) });
  const op = useMutation({
    mutationFn: (fn: () => Promise<unknown>) => fn(),
    onSettled: () => refresh(),
  });
  const run = (fn: () => Promise<unknown>) => {
    op.mutate(fn);
  };

  const removeRequest = (r: RequestSummary) => {
    if (!window.confirm(`Delete request “${r.name}”?`)) return;
    run(async () => {
      await deleteRequest(workspaceId, r.id);
      closeTab(workspaceId, r.id);
      clearDraft(r.id);
      if (activeRequestId === r.id) void navigate(`/w/${String(workspaceId)}`);
    });
  };

  /** Opens "Copy as cURL" for a request: its unsaved edits if any, else what is stored. */
  const openExport = async (r: RequestSummary) => {
    const stored = await qc.query({
      queryKey: qk.request(workspaceId, r.id),
      queryFn: () => fetchRequest(workspaceId, r.id),
    });
    const spec = useWorkspaceUI.getState().drafts[r.id] ?? specOf(stored);
    const folders = index ? folderPath(index, r.collectionId) : [];
    setDialog({
      type: 'export',
      spec: cleanSpec(spec),
      authNote: curlAuthNote(spec, profiles, folders),
    });
  };

  const removeFolder = (c: Collection) => {
    if (!window.confirm(`Delete folder “${c.name}” with everything in it?`)) return;
    run(() => deleteCollection(workspaceId, c.id));
  };

  const onDrop = (
    e: DragEvent,
    target:
      { kind: 'folder'; id: number; mode: 'into' | 'before' } | { kind: 'request'; id: number },
  ) => {
    e.preventDefault();
    e.stopPropagation();
    setDropHint(null);
    const item = readDrag(e);
    if (!item || !index) return;
    if (item.kind === 'folder') {
      if (target.kind !== 'folder') return;
      const t = folderDropTarget(index, item.id, target);
      if (t) run(() => moveCollection(workspaceId, item.id, t.parentId, t.position));
      return;
    }
    const t = requestDropTarget(
      index,
      item.id,
      target.kind === 'folder' ? { kind: 'folder', id: target.id } : target,
    );
    const parentId = t?.parentId ?? null;
    if (t === null || parentId === null) return;
    const { position } = t;
    run(() => moveRequest(workspaceId, item.id, parentId, position));
  };

  if (tree.isPending)
    return (
      <div className="p-3">
        <Spinner />
      </div>
    );
  if (tree.error) return <ErrorAlert error={tree.error} className="m-2" />;
  if (!index) return null;

  const dragProps = (item: DragItem) =>
    canEdit
      ? {
          draggable: true,
          onDragStart: (e: DragEvent) => {
            e.dataTransfer.setData(DRAG_TYPE, JSON.stringify(item));
            e.dataTransfer.effectAllowed = 'move';
          },
        }
      : {};

  const renderRequest = (r: RequestSummary) => (
    <li key={`r${String(r.id)}`}>
      <div
        {...dragProps({ kind: 'request', id: r.id })}
        onDragOver={(e) => {
          if (canEdit && e.dataTransfer.types.includes(DRAG_TYPE)) {
            e.preventDefault();
            setDropHint(`r${String(r.id)}`);
          }
        }}
        onDragLeave={() => {
          setDropHint(null);
        }}
        onDrop={(e) => {
          onDrop(e, { kind: 'request', id: r.id });
        }}
        className={`group flex items-center gap-1 rounded-md pr-1 ${dropHint === `r${String(r.id)}` ? 'border-t-2 border-indigo-500' : ''}`}
      >
        <NavLink
          to={`/w/${String(workspaceId)}/r/${String(r.id)}`}
          className={({ isActive }) =>
            `flex min-w-0 flex-1 items-center gap-2 rounded-md px-2 py-1 text-sm ${isActive || activeRequestId === r.id ? 'bg-zinc-200 dark:bg-zinc-800' : 'hover:bg-zinc-100 dark:hover:bg-zinc-800/60'}`
          }
        >
          <span className={`w-12 shrink-0 text-[11px] font-bold ${methodClass(r.method)}`}>
            {r.protocol === 'rest' ? r.method : r.protocol === 'graphql' ? 'GQL' : 'WS'}
          </span>
          <span className="truncate">{r.name}</span>
        </NavLink>
        {canEdit && (
          <Menu
            label={`Actions for request ${r.name}`}
            items={[
              ...(r.protocol === 'websocket'
                ? []
                : [
                    {
                      label: 'Copy as cURL',
                      onSelect: () => {
                        run(() => openExport(r));
                      },
                    },
                    {
                      label: 'Replace with cURL…',
                      onSelect: () => {
                        setDialog({ type: 'replace', request: r });
                      },
                    },
                  ]),
              {
                label: 'Duplicate',
                onSelect: () => {
                  run(async () => {
                    const copy = await duplicateRequest(workspaceId, r.id);
                    void navigate(`/w/${String(workspaceId)}/r/${String(copy.id)}`);
                  });
                },
              },
              ...stepItems(index.requestIdsByFolder.get(r.collectionId) ?? [], r.id, (pos) => {
                run(() => moveRequest(workspaceId, r.id, r.collectionId, pos));
              }),
              {
                label: 'Delete',
                danger: true,
                onSelect: () => {
                  removeRequest(r);
                },
              },
            ]}
          />
        )}
      </div>
    </li>
  );

  const renderFolder = (node: FolderNode, depth: number) => {
    const c = node.collection;
    const open = !collapsed.has(c.id);
    const toggle = () => {
      const next = new Set(collapsed);
      if (open) next.add(c.id);
      else next.delete(c.id);
      setCollapsed(next);
    };
    const siblings = index.childFolderIds.get(c.parentId) ?? [];
    return (
      <li key={`c${String(c.id)}`}>
        <div
          {...dragProps({ kind: 'folder', id: c.id })}
          onDragOver={(e) => {
            if (canEdit && e.dataTransfer.types.includes(DRAG_TYPE)) {
              e.preventDefault();
              setDropHint(`c${String(c.id)}`);
            }
          }}
          onDragLeave={() => {
            setDropHint(null);
          }}
          onDrop={(e) => {
            onDrop(e, { kind: 'folder', id: c.id, mode: 'into' });
          }}
          className={`group flex items-center gap-1 rounded-md pr-1 ${dropHint === `c${String(c.id)}` ? 'bg-indigo-100 ring-1 ring-indigo-400 dark:bg-indigo-950' : ''}`}
        >
          <button
            type="button"
            aria-expanded={open}
            onClick={toggle}
            className="flex min-w-0 flex-1 items-center gap-1.5 rounded-md px-1.5 py-1 text-left text-sm font-medium hover:bg-zinc-100 dark:hover:bg-zinc-800/60"
          >
            <span
              aria-hidden="true"
              className={`inline-block w-3 text-zinc-400 transition-transform ${open ? 'rotate-90' : ''}`}
            >
              ▸
            </span>
            <span aria-hidden="true">📁</span>
            <span className="truncate">{c.name}</span>
            {c.authProfileId !== null && (
              <span
                className="ml-auto text-[10px] text-zinc-500"
                title="This folder sets auth for its requests"
              >
                🔒
              </span>
            )}
          </button>
          {canEdit && (
            <Menu
              label={`Actions for folder ${c.name}`}
              items={[
                {
                  label: 'New request',
                  onSelect: () => {
                    setDialog({ type: 'new-request', collectionId: c.id });
                  },
                },
                {
                  label: 'Import cURL…',
                  onSelect: () => {
                    setDialog({ type: 'import', collectionId: c.id });
                  },
                },
                {
                  label: 'New folder',
                  onSelect: () => {
                    setDialog({ type: 'new-folder', parentId: c.id });
                  },
                },
                {
                  label: 'Rename',
                  onSelect: () => {
                    setDialog({ type: 'rename', collection: c });
                  },
                },
                {
                  label: 'Folder auth…',
                  onSelect: () => {
                    setDialog({ type: 'auth', collection: c });
                  },
                },
                {
                  label: 'Duplicate',
                  onSelect: () => {
                    run(() => duplicateCollection(workspaceId, c.id));
                  },
                },
                ...stepItems(siblings, c.id, (pos) => {
                  run(() => moveCollection(workspaceId, c.id, c.parentId, pos));
                }),
                ...(c.parentId !== null
                  ? [
                      {
                        label: 'Move to top level',
                        onSelect: () => {
                          run(() =>
                            moveCollection(
                              workspaceId,
                              c.id,
                              null,
                              (index.childFolderIds.get(null) ?? []).length,
                            ),
                          );
                        },
                      },
                    ]
                  : []),
                {
                  label: 'Delete',
                  danger: true,
                  onSelect: () => {
                    removeFolder(c);
                  },
                },
              ]}
            />
          )}
        </div>
        {open && (node.folders.length > 0 || node.requests.length > 0) && (
          <ul className="ml-3 border-l border-zinc-200 pl-1.5 dark:border-zinc-800">
            {node.folders.map((f) => renderFolder(f, depth + 1))}
            {node.requests.map(renderRequest)}
          </ul>
        )}
        {open && node.folders.length === 0 && node.requests.length === 0 && (
          <p className="ml-7 py-1 text-xs text-zinc-500">Empty folder</p>
        )}
      </li>
    );
  };

  return (
    <div className="flex min-h-0 flex-col">
      <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1.5 px-3 py-2">
        <h2 className="text-xs font-semibold tracking-wide text-zinc-500 uppercase">Collections</h2>
        {canEdit && (
          <div className="flex min-w-0 flex-wrap justify-end gap-1">
            <Button
              size="sm"
              variant="ghost"
              onClick={() => {
                setDialog({ type: 'import' });
              }}
            >
              Import
            </Button>
            <Button
              size="sm"
              onClick={() => {
                setDialog({ type: 'new-folder', parentId: null });
              }}
            >
              New folder
            </Button>
          </div>
        )}
      </div>
      {op.error && <ErrorAlert error={op.error} className="mx-2 mb-2" />}
      {index.roots.length === 0 ? (
        <p className="px-3 py-4 text-sm text-zinc-500">
          No collections yet. Create a folder, then add requests to it.
        </p>
      ) : (
        <ul aria-label="Collections" className="min-h-0 flex-1 overflow-y-auto px-1.5 pb-4">
          {index.roots.map((n) => renderFolder(n, 0))}
        </ul>
      )}
      <TreeDialogs
        dialog={dialog}
        workspaceId={workspaceId}
        index={index}
        onClose={() => {
          setDialog(null);
        }}
      />
    </div>
  );
}

function stepItems(siblings: number[], id: number, move: (pos: number) => void) {
  const up = stepPosition(siblings, id, -1);
  const down = stepPosition(siblings, id, 1);
  return [
    {
      label: 'Move up',
      disabled: up === null,
      onSelect: () => {
        if (up !== null) move(up);
      },
    },
    {
      label: 'Move down',
      disabled: down === null,
      onSelect: () => {
        if (down !== null) move(down);
      },
    },
  ];
}

function TreeDialogs({
  dialog,
  workspaceId,
  index,
  onClose,
}: {
  dialog: Dialog;
  workspaceId: number;
  index: TreeIndex;
  onClose: () => void;
}) {
  if (!dialog) return null;
  switch (dialog.type) {
    case 'new-folder':
      return (
        <NameDialog
          title="New folder"
          initial=""
          workspaceId={workspaceId}
          onClose={onClose}
          submit={(name) =>
            createCollection(workspaceId, dialog.parentId, {
              name,
              authProfileId: null,
              hooksScript: null,
            })
          }
        />
      );
    case 'new-request':
      return (
        <NewRequestDialog
          workspaceId={workspaceId}
          collectionId={dialog.collectionId}
          onClose={onClose}
        />
      );
    case 'rename':
      return (
        <NameDialog
          title="Rename folder"
          initial={dialog.collection.name}
          workspaceId={workspaceId}
          onClose={onClose}
          submit={(name) =>
            updateCollection(workspaceId, dialog.collection.id, {
              name,
              authProfileId: dialog.collection.authProfileId,
              hooksScript: dialog.collection.hooksScript,
            })
          }
        />
      );
    case 'auth':
      return (
        <FolderAuthDialog
          workspaceId={workspaceId}
          collection={dialog.collection}
          index={index}
          onClose={onClose}
        />
      );
    case 'import':
      return (
        <ImportDialog
          workspaceId={workspaceId}
          collectionId={dialog.collectionId}
          onClose={onClose}
        />
      );
    case 'replace':
      return (
        <ImportDialog
          workspaceId={workspaceId}
          replace={{ id: dialog.request.id, name: dialog.request.name }}
          onClose={onClose}
        />
      );
    case 'export':
      return <CurlExportDialog spec={dialog.spec} authNote={dialog.authNote} onClose={onClose} />;
  }
}

function NameDialog({
  title,
  initial,
  workspaceId,
  submit,
  onClose,
}: {
  title: string;
  initial: string;
  workspaceId: number;
  submit: (name: string) => Promise<unknown>;
  onClose: () => void;
}) {
  const qc = useQueryClient();
  const [name, setName] = useState(initial);
  const m = useMutation({
    mutationFn: () => submit(name.trim()),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: qk.tree(workspaceId) });
      onClose();
    },
  });
  return (
    <Modal title={title} onClose={onClose}>
      <form
        className="flex flex-col gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          if (name.trim()) m.mutate();
        }}
      >
        <Field label="Name">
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
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" variant="primary" disabled={!name.trim() || m.isPending}>
            Save
          </Button>
        </div>
      </form>
    </Modal>
  );
}

function NewRequestDialog({
  workspaceId,
  collectionId,
  onClose,
}: {
  workspaceId: number;
  collectionId: number;
  onClose: () => void;
}) {
  const navigate = useNavigate();
  return (
    <NameDialog
      title="New request"
      initial="New request"
      workspaceId={workspaceId}
      onClose={onClose}
      submit={async (name) => {
        const r = await createRequest(workspaceId, collectionId, newRequestSpec(name));
        void navigate(`/w/${String(workspaceId)}/r/${String(r.id)}`);
      }}
    />
  );
}

function FolderAuthDialog({
  workspaceId,
  collection,
  index,
  onClose,
}: {
  workspaceId: number;
  collection: Collection;
  index: TreeIndex;
  onClose: () => void;
}) {
  const qc = useQueryClient();
  const profiles = useAuthProfiles(workspaceId).data ?? [];
  const [profileId, setProfileId] = useState<number | null>(collection.authProfileId);
  const parent =
    collection.parentId === null ? null : index.folders.get(collection.parentId)?.collection;
  const m = useMutation({
    mutationFn: () =>
      updateCollection(workspaceId, collection.id, {
        name: collection.name,
        authProfileId: profileId,
        hooksScript: collection.hooksScript,
      }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: qk.tree(workspaceId) });
      onClose();
    },
  });
  return (
    <Modal title={`Auth for “${collection.name}”`} onClose={onClose}>
      <div className="flex flex-col gap-3">
        <p className="text-sm text-zinc-600 dark:text-zinc-400">
          Requests (and sub-folders) set to <em>Inherit</em> use this profile.
          {parent ? ` With none set, the folder inherits from “${parent.name}”.` : ''}
        </p>
        <Field label="Auth profile">
          {(id) => (
            <Select
              id={id}
              value={profileId ?? ''}
              onChange={(e) => {
                setProfileId(e.target.value ? Number(e.target.value) : null);
              }}
            >
              <option value="">{parent ? 'Inherit from parent folder' : 'None'}</option>
              {profiles.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name} ({p.type})
                </option>
              ))}
            </Select>
          )}
        </Field>
        {m.error && <ErrorAlert error={m.error} />}
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>Cancel</Button>
          <Button
            variant="primary"
            disabled={m.isPending}
            onClick={() => {
              m.mutate();
            }}
          >
            Save
          </Button>
        </div>
      </div>
    </Modal>
  );
}
