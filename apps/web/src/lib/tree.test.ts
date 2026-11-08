import { describe, expect, it } from 'vitest';
import type { Collection, CollectionTree, RequestSummary } from '../api/types';
import {
  buildTree,
  folderDropTarget,
  folderPath,
  inheritedAuthProfileId,
  requestDropTarget,
  stepPosition,
  subtreeIds,
} from './tree';

const ts = { createdAt: '', updatedAt: '' };
function col(
  id: number,
  parentId: number | null,
  sortOrder: number,
  authProfileId: number | null = null,
): Collection {
  return {
    id,
    parentId,
    sortOrder,
    name: `c${String(id)}`,
    authProfileId,
    hooksScript: null,
    ...ts,
  };
}
function req(id: number, collectionId: number, sortOrder: number): RequestSummary {
  return { id, collectionId, sortOrder, name: `r${String(id)}`, protocol: 'rest', method: 'GET' };
}

// 1 ─ 2 ─ 4          requests: r10(1) r11(1) r12(2) r13(4)
//   └ 3
// 5
const tree: CollectionTree = {
  collections: [col(3, 1, 1), col(1, null, 0, 7), col(2, 1, 0), col(4, 2, 0), col(5, null, 1)],
  requests: [req(11, 1, 1), req(10, 1, 0), req(12, 2, 0), req(13, 4, 0)],
};

describe('buildTree', () => {
  const idx = buildTree(tree);

  it('nests folders and orders siblings by sortOrder', () => {
    expect(idx.roots.map((n) => n.collection.id)).toEqual([1, 5]);
    expect(idx.folders.get(1)?.folders.map((n) => n.collection.id)).toEqual([2, 3]);
    expect(idx.folders.get(1)?.requests.map((r) => r.id)).toEqual([10, 11]);
    expect(idx.childFolderIds.get(null)).toEqual([1, 5]);
    expect(idx.requestIdsByFolder.get(1)).toEqual([10, 11]);
  });

  it('shows folders with a missing parent at the root instead of hiding them', () => {
    const orphan = buildTree({ collections: [col(9, 404, 0)], requests: [] });
    expect(orphan.roots.map((n) => n.collection.id)).toEqual([9]);
  });

  it('computes subtrees, paths and inherited auth', () => {
    expect([...subtreeIds(idx, 1)].sort()).toEqual([1, 2, 3, 4]);
    expect(folderPath(idx, 4).map((c) => c.id)).toEqual([1, 2, 4]);
    expect(inheritedAuthProfileId(idx, 4)).toBe(7);
    expect(inheritedAuthProfileId(idx, 5)).toBeNull();
  });
});

describe('folderDropTarget', () => {
  const idx = buildTree(tree);

  it.each([
    [
      'into another folder appends at the end',
      3,
      { id: 5, mode: 'into' as const },
      { parentId: 5, position: 0 },
    ],
    [
      'into a folder that has children',
      5,
      { id: 1, mode: 'into' as const },
      { parentId: 1, position: 2 },
    ],
    [
      'before a sibling goes to its index',
      5,
      { id: 1, mode: 'before' as const },
      { parentId: null, position: 0 },
    ],
    [
      'before a nested folder uses that parent',
      5,
      { id: 3, mode: 'before' as const },
      { parentId: 1, position: 1 },
    ],
    [
      'moving within one parent ignores itself',
      3,
      { id: 2, mode: 'before' as const },
      { parentId: 1, position: 0 },
    ],
  ])('%s', (_name, moving, target, want) => {
    expect(folderDropTarget(idx, moving, { kind: 'folder', ...target })).toEqual(want);
  });

  it.each([
    ['into itself', 1, 1],
    ['into a descendant', 1, 4],
  ])('rejects %s', (_name, moving, target) => {
    expect(folderDropTarget(idx, moving, { kind: 'folder', id: target, mode: 'into' })).toBeNull();
  });
});

describe('requestDropTarget', () => {
  const idx = buildTree(tree);

  it('appends when dropped on a folder', () => {
    expect(requestDropTarget(idx, 13, { kind: 'folder', id: 1 })).toEqual({
      parentId: 1,
      position: 2,
    });
    expect(requestDropTarget(idx, 10, { kind: 'folder', id: 1 })).toEqual({
      parentId: 1,
      position: 1,
    });
  });

  it('takes the place of the request it is dropped on', () => {
    expect(requestDropTarget(idx, 13, { kind: 'request', id: 11 })).toEqual({
      parentId: 1,
      position: 1,
    });
    expect(requestDropTarget(idx, 11, { kind: 'request', id: 10 })).toEqual({
      parentId: 1,
      position: 0,
    });
  });

  it('rejects an unknown target', () => {
    expect(requestDropTarget(idx, 10, { kind: 'request', id: 999 })).toBeNull();
  });
});

describe('stepPosition', () => {
  it.each([
    [[1, 2, 3], 2, -1, 0],
    [[1, 2, 3], 2, 1, 2],
    [[1, 2, 3], 1, -1, null],
    [[1, 2, 3], 3, 1, null],
    [[1, 2, 3], 9, 1, null],
  ] as const)('%j id %i step %i -> %s', (siblings, id, delta, want) => {
    expect(stepPosition([...siblings], id, delta)).toBe(want);
  });
});
