import type { Collection, CollectionTree, RequestSummary } from '../api/types';

/** A node of the sidebar tree: a folder with its child folders and requests. */
export interface FolderNode {
  kind: 'folder';
  collection: Collection;
  folders: FolderNode[];
  requests: RequestSummary[];
}

export interface TreeIndex {
  roots: FolderNode[];
  folders: Map<number, FolderNode>;
  requests: Map<number, RequestSummary>;
  /** Child folder ids per parent (null = root), ordered by sortOrder then id. */
  childFolderIds: Map<number | null, number[]>;
  /** Request ids per folder, ordered by sortOrder then id. */
  requestIdsByFolder: Map<number, number[]>;
}

function bySortThenId<T extends { sortOrder: number; id: number }>(a: T, b: T): number {
  return a.sortOrder - b.sortOrder || a.id - b.id;
}

/** Builds the nested folder tree and the lookup tables used for moves. */
export function buildTree(t: CollectionTree): TreeIndex {
  const folders = new Map<number, FolderNode>();
  for (const c of [...t.collections].sort(bySortThenId)) {
    folders.set(c.id, { kind: 'folder', collection: c, folders: [], requests: [] });
  }

  const childFolderIds = new Map<number | null, number[]>();
  const roots: FolderNode[] = [];
  for (const c of [...t.collections].sort(bySortThenId)) {
    const node = folders.get(c.id);
    if (!node) continue;
    // A folder whose parent is missing is treated as a root rather than hidden.
    const parent = c.parentId !== null ? folders.get(c.parentId) : undefined;
    const parentKey = parent ? c.parentId : null;
    if (parent) parent.folders.push(node);
    else roots.push(node);
    childFolderIds.set(parentKey, [...(childFolderIds.get(parentKey) ?? []), c.id]);
  }

  const requests = new Map<number, RequestSummary>();
  const requestIdsByFolder = new Map<number, number[]>();
  for (const r of [...t.requests].sort(bySortThenId)) {
    requests.set(r.id, r);
    const folder = folders.get(r.collectionId);
    if (folder) folder.requests.push(r);
    requestIdsByFolder.set(r.collectionId, [
      ...(requestIdsByFolder.get(r.collectionId) ?? []),
      r.id,
    ]);
  }

  return { roots, folders, requests, childFolderIds, requestIdsByFolder };
}

/** Ids of a folder and everything below it. */
export function subtreeIds(index: TreeIndex, folderId: number): Set<number> {
  const out = new Set<number>();
  const visit = (id: number) => {
    if (out.has(id)) return;
    out.add(id);
    for (const child of index.childFolderIds.get(id) ?? []) visit(child);
  };
  visit(folderId);
  return out;
}

/** Folder path from the root to the folder (inclusive), for breadcrumbs and "inherited from". */
export function folderPath(index: TreeIndex, folderId: number): Collection[] {
  const path: Collection[] = [];
  const seen = new Set<number>();
  let cur = index.folders.get(folderId);
  while (cur && !seen.has(cur.collection.id)) {
    seen.add(cur.collection.id);
    path.unshift(cur.collection);
    const parentId = cur.collection.parentId;
    cur = parentId === null ? undefined : index.folders.get(parentId);
  }
  return path;
}

/**
 * The auth profile a folder inherits: the nearest folder (self included) that
 * sets one. Returns null when none is set.
 */
export function inheritedAuthProfileId(index: TreeIndex, folderId: number): number | null {
  for (const c of folderPath(index, folderId).reverse()) {
    if (c.authProfileId !== null) return c.authProfileId;
  }
  return null;
}

/** Target of a move: where the moved item goes and its 0-based position there. */
export interface MoveTarget {
  parentId: number | null;
  position: number;
}

/**
 * Where a folder lands when dropped onto `target`.
 * - onto a folder: appended at the end of that folder
 * - onto another folder row (`before`): placed just before it, in its parent
 * Returns null when the move is not allowed (into itself or a descendant).
 */
export function folderDropTarget(
  index: TreeIndex,
  movingId: number,
  target: { kind: 'folder'; id: number; mode: 'into' | 'before' },
): MoveTarget | null {
  if (target.mode === 'into') {
    if (subtreeIds(index, movingId).has(target.id)) return null;
    const siblings = (index.childFolderIds.get(target.id) ?? []).filter((id) => id !== movingId);
    return { parentId: target.id, position: siblings.length };
  }
  const targetFolder = index.folders.get(target.id);
  if (!targetFolder) return null;
  const parentId = targetFolder.collection.parentId;
  if (parentId !== null && subtreeIds(index, movingId).has(parentId)) return null;
  const siblings = (index.childFolderIds.get(parentId) ?? []).filter((id) => id !== movingId);
  return { parentId, position: Math.max(0, siblings.indexOf(target.id)) };
}

/** Where a request lands when dropped onto a folder (end) or before a request (its place). */
export function requestDropTarget(
  index: TreeIndex,
  movingId: number,
  target: { kind: 'folder'; id: number } | { kind: 'request'; id: number },
): MoveTarget | null {
  if (target.kind === 'folder') {
    const ids = (index.requestIdsByFolder.get(target.id) ?? []).filter((id) => id !== movingId);
    return { parentId: target.id, position: ids.length };
  }
  const request = index.requests.get(target.id);
  if (!request) return null;
  const ids = (index.requestIdsByFolder.get(request.collectionId) ?? []).filter(
    (id) => id !== movingId,
  );
  return { parentId: request.collectionId, position: Math.max(0, ids.indexOf(target.id)) };
}

/**
 * Position for "move up" / "move down" among siblings, or null at the edge.
 * `siblings` is the ordered id list of the parent folder (including the item).
 */
export function stepPosition(siblings: number[], id: number, delta: -1 | 1): number | null {
  const i = siblings.indexOf(id);
  const j = i + delta;
  if (i < 0 || j < 0 || j >= siblings.length) return null;
  return j;
}
