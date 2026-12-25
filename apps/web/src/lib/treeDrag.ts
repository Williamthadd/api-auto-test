import type { DragEvent } from 'react';

/** Drag payload of the collections sidebar: dropped on folders, and on the automation canvas. */
export const TREE_DRAG_TYPE = 'application/x-aat-tree-item';

export interface TreeDragItem {
  kind: 'folder' | 'request';
  id: number;
}

/** The dragged sidebar item, or null when something else is being dragged. */
export function readTreeDrag(e: Pick<DragEvent, 'dataTransfer'>): TreeDragItem | null {
  try {
    const v = JSON.parse(e.dataTransfer.getData(TREE_DRAG_TYPE)) as unknown;
    if (typeof v === 'object' && v !== null && 'kind' in v && 'id' in v) return v as TreeDragItem;
  } catch {
    // not ours
  }
  return null;
}
