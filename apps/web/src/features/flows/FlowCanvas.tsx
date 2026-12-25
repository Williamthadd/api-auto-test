import {
  Background,
  Controls,
  Handle,
  MarkerType,
  Position,
  ReactFlow,
  ReactFlowProvider,
  useReactFlow,
  useViewportStore,
  type Edge,
  type Node,
  type NodeProps,
  type OnConnectEnd,
  type OnEdgesChange,
  type OnNodesChange,
} from '@xyflow/react';
import '@xyflow/react/dist/style.css';
import { useEffect, useMemo, useRef, useState, type DragEvent } from 'react';
import type { FlowGraph, FlowNode, RequestSummary, RunStep } from '../../api/types';
import { formatMs } from '../../lib/format';
import { readTreeDrag, TREE_DRAG_TYPE, type TreeDragItem } from '../../lib/treeDrag';
import { methodClass } from '../requests/methods';
import {
  BOX,
  GRID,
  connectProblem,
  edgeLabel,
  removeItems,
  stepNumbers,
  type Point,
} from './flowGraph';
import { STEP_STATUS, stepSummary } from './stepStatus';

/** Selected boxes and lines, by id. */
export interface Selection {
  nodes: readonly string[];
  edges: readonly string[];
}

export interface FlowCanvasProps {
  graph: FlowGraph;
  requests: ReadonlyMap<number, RequestSummary>;
  /** Folder name per folder id, shown on boxes to tell requests with similar names apart. */
  folders: ReadonlyMap<number, string>;
  /** The run being shown, by box id. */
  steps: ReadonlyMap<string, RunStep>;
  selection: Selection;
  readOnly: boolean;
  /** Changes when the view should move to show every box. */
  fitSignal: number;
  onSelection: (change: (s: Selection) => Selection) => void;
  onEdit: (change: <G extends FlowGraph>(g: G) => G) => void;
  /** Asked to connect two boxes; the caller refuses what is not possible and says why. */
  onConnect: (source: string, target: string) => void;
  /** A request or folder of the sidebar was dropped at a place on the canvas. */
  onDropItem: (item: TreeDragItem, at: Point) => void;
}

interface BoxData extends Record<string, unknown> {
  node: FlowNode;
  number: number | undefined;
  request: RequestSummary | undefined;
  folder: string | undefined;
  step: RunStep | undefined;
}
type BoxNode = Node<BoxData, 'request'>;

const FIT = { maxZoom: 1, padding: 0.2 } as const;

function settingsText(n: FlowNode): string {
  return [
    ...(n.delayMs > 0 ? [`waits ${formatMs(n.delayMs)}`] : []),
    ...(n.retries > 0 ? [`${String(n.retries)} ${n.retries === 1 ? 'retry' : 'retries'}`] : []),
    ...(n.onFailure === 'continue' ? ['goes on if it fails'] : []),
  ].join(' · ');
}

const handleClass =
  // The invisible ring around the dot makes it easier to grab.
  "size-3.5 border-2 border-white bg-indigo-500 after:absolute after:-inset-2.5 after:content-[''] dark:border-zinc-900";

function RequestBox({ data, selected, isConnectable }: NodeProps<BoxNode>) {
  const { node, number, request, folder, step } = data;
  const look = step && !node.disabled ? STEP_STATUS[step.status] : null;
  const line = look && step ? stepSummary(step) : settingsText(node) || (folder ?? '');
  return (
    <div
      style={{ width: BOX.width, minHeight: BOX.height }}
      className={`flex flex-col justify-center gap-1 rounded-lg border-2 bg-white px-3 py-2 text-left text-sm text-zinc-900 shadow-sm dark:bg-zinc-900 dark:text-zinc-100 ${
        look ? look.box : request ? 'border-zinc-300 dark:border-zinc-600' : 'border-amber-500'
      } ${node.disabled ? 'border-dashed opacity-50' : ''} ${
        selected ? 'ring-2 ring-indigo-500 ring-offset-2 dark:ring-offset-zinc-950' : ''
      }`}
    >
      <Handle
        type="target"
        position={Position.Left}
        isConnectable={isConnectable}
        className={handleClass}
      />
      <div className="flex min-w-0 items-center gap-2">
        <span
          className="flex size-5 shrink-0 items-center justify-center rounded-full bg-zinc-200 text-[11px] font-semibold tabular-nums dark:bg-zinc-700"
          title={node.disabled ? 'Off: left out of runs' : 'Position in the run'}
        >
          {node.disabled ? '–' : (number ?? '?')}
        </span>
        {request && (
          <span className={`shrink-0 text-[11px] font-bold ${methodClass(request.method)}`}>
            {request.protocol === 'graphql' ? 'GQL' : request.method}
          </span>
        )}
        <span className="truncate font-medium" title={request?.name}>
          {request ? request.name : 'Deleted request'}
        </span>
      </div>
      <p className={`truncate text-xs ${look ? look.text : 'text-zinc-500'}`} title={step?.error}>
        {node.disabled ? 'Off' : line || ' '}
      </p>
      <Handle
        type="source"
        position={Position.Right}
        isConnectable={isConnectable}
        className={handleClass}
      />
    </div>
  );
}

const nodeTypes = { request: RequestBox };

/** The box under the pointer when a line is dropped: anywhere on a box counts, not only its dot. */
function boxAt(event: MouseEvent | TouchEvent): string | null {
  const point = 'changedTouches' in event ? event.changedTouches[0] : event;
  if (!point) return null;
  const el = document.elementFromPoint(point.clientX, point.clientY);
  return el?.closest('.react-flow__node')?.getAttribute('data-id') ?? null;
}

const snap = (n: number) => Math.round(n / GRID) * GRID;

function toggle(ids: readonly string[], id: string, on: boolean): readonly string[] {
  if (ids.includes(id) === on) return ids;
  return on ? [...ids, id] : ids.filter((x) => x !== id);
}

/**
 * The drawing area. The graph itself belongs to the caller; this component only keeps what the
 * browser measured (box sizes), which React Flow needs back with every render.
 */
function Canvas({
  graph,
  requests,
  folders,
  steps,
  selection,
  readOnly,
  fitSignal,
  onSelection,
  onEdit,
  onConnect,
  onDropItem,
}: FlowCanvasProps) {
  const flow = useReactFlow<BoxNode>();
  const [sizes, setSizes] = useState<Record<string, { width: number; height: number }>>({});

  // On an empty canvas React Flow would hold this back until the first box is dropped, and then
  // move that box away from where it was dropped.
  const [fitAtStart] = useState(graph.nodes.length > 0);

  useEffect(() => {
    if (fitSignal > 0) void flow.fitView({ ...FIT, duration: 200 });
  }, [fitSignal, flow]);

  // The results open below the canvas and make it shorter. If every box was in view, keep it so:
  // that is when the boxes change colour. A part the user zoomed in on is left alone.
  const height = useViewportStore((s) => s.height);
  const lastHeight = useRef(height);
  useEffect(() => {
    const before = lastHeight.current;
    lastHeight.current = height;
    if (height >= before) return;
    const { y, zoom } = flow.getViewport();
    const box = flow.getNodesBounds(flow.getNodes());
    const top = box.y * zoom + y;
    const bottom = top + box.height * zoom;
    if (top >= 0 && bottom <= before && bottom > height) void flow.fitView(FIT);
  }, [height, flow]);

  const nodes = useMemo((): BoxNode[] => {
    const numbers = stepNumbers(graph);
    return graph.nodes.map((n) => {
      const request = requests.get(n.requestId);
      const step = steps.get(n.id);
      const number = numbers.get(n.id);
      return {
        id: n.id,
        type: 'request',
        position: { x: n.x, y: n.y },
        measured: sizes[n.id],
        selected: selection.nodes.includes(n.id),
        ariaLabel: [
          n.disabled ? 'Off' : `Step ${String(number ?? '?')}`,
          request ? `${request.method} ${request.name}` : 'Deleted request',
          ...(step && !n.disabled ? [STEP_STATUS[step.status].label] : []),
        ].join(', '),
        data: {
          node: n,
          number,
          request,
          folder: request && folders.get(request.collectionId),
          step,
        },
      };
    });
  }, [graph, requests, folders, steps, sizes, selection.nodes]);

  const edges = useMemo((): Edge[] => {
    const name = (id: string) =>
      requests.get(graph.nodes.find((n) => n.id === id)?.requestId ?? 0)?.name ?? 'Deleted request';
    return graph.edges.map((e) => {
      const label = edgeLabel(e);
      const selected = selection.edges.includes(e.id);
      return {
        id: e.id,
        source: e.source,
        target: e.target,
        selected,
        label: label || undefined,
        labelBgPadding: [6, 3],
        labelBgBorderRadius: 4,
        interactionWidth: 30,
        animated: steps.get(e.target)?.status === 'running',
        style: { strokeWidth: 2, ...(selected ? { stroke: 'var(--color-indigo-500)' } : {}) },
        markerEnd: { type: MarkerType.ArrowClosed, width: 16, height: 16 },
        ariaLabel: `Line from ${name(e.source)} to ${name(e.target)}${label ? `, passes ${label}` : ''}`,
      };
    });
  }, [graph, requests, steps, selection.edges]);

  const onNodesChange: OnNodesChange<BoxNode> = (changes) => {
    const moved = new Map<string, Point>();
    const removed: string[] = [];
    for (const c of changes) {
      if (c.type === 'dimensions' && c.dimensions) {
        const { id, dimensions } = c;
        setSizes((s) => ({ ...s, [id]: dimensions }));
      } else if (c.type === 'position' && c.position) {
        moved.set(c.id, c.position);
      } else if (c.type === 'select') {
        const { id, selected } = c;
        onSelection((s) => ({ ...s, nodes: toggle(s.nodes, id, selected) }));
      } else if (c.type === 'remove') {
        removed.push(c.id);
      }
    }
    if (readOnly) return;
    if (moved.size > 0) {
      onEdit((g) => ({
        ...g,
        nodes: g.nodes.map((n) => {
          const p = moved.get(n.id);
          return p ? { ...n, x: Math.round(p.x), y: Math.round(p.y) } : n;
        }),
      }));
    }
    if (removed.length > 0) {
      onEdit((g) => removeItems(g, removed, []));
      onSelection((s) => ({ ...s, nodes: s.nodes.filter((id) => !removed.includes(id)) }));
    }
  };

  const onEdgesChange: OnEdgesChange = (changes) => {
    const removed: string[] = [];
    for (const c of changes) {
      if (c.type === 'select') {
        const { id, selected } = c;
        onSelection((s) => ({ ...s, edges: toggle(s.edges, id, selected) }));
      } else if (c.type === 'remove') {
        removed.push(c.id);
      }
    }
    if (removed.length > 0 && !readOnly) {
      onEdit((g) => removeItems(g, [], removed));
      onSelection((s) => ({ ...s, edges: s.edges.filter((id) => !removed.includes(id)) }));
    }
  };

  const onConnectEnd: OnConnectEnd = (event, state) => {
    // A valid line was already reported through onConnect.
    if (state.isValid === true || !state.fromNode) return;
    const from = state.fromNode.id;
    const to = state.toNode?.id ?? boxAt(event);
    if (to === null || to === from) return;
    if (state.fromHandle.type === 'target') onConnect(to, from);
    else onConnect(from, to);
  };

  const onDragOver = (e: DragEvent) => {
    if (readOnly || !e.dataTransfer.types.includes(TREE_DRAG_TYPE)) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = 'move';
  };
  const onDrop = (e: DragEvent) => {
    const item = readOnly ? null : readTreeDrag(e);
    if (!item) return;
    e.preventDefault();
    const p = flow.screenToFlowPosition({ x: e.clientX, y: e.clientY });
    onDropItem(item, { x: snap(p.x - BOX.width / 2), y: snap(p.y - BOX.height / 2) });
  };

  return (
    <ReactFlow
      nodes={nodes}
      edges={edges}
      nodeTypes={nodeTypes}
      onNodesChange={onNodesChange}
      onEdgesChange={onEdgesChange}
      onConnect={(c) => {
        onConnect(c.source, c.target);
      }}
      onConnectEnd={onConnectEnd}
      isValidConnection={(c) => connectProblem(graph, c.source, c.target) === null}
      onDragOver={onDragOver}
      onDrop={onDrop}
      nodesDraggable={!readOnly}
      nodesConnectable={!readOnly}
      edgesReconnectable={false}
      deleteKeyCode={readOnly ? null : ['Backspace', 'Delete']}
      snapToGrid
      snapGrid={[GRID, GRID]}
      minZoom={0.2}
      panOnScroll
      fitView={fitAtStart}
      fitViewOptions={FIT}
      defaultMarkerColor={null}
      aria-label="Automation canvas"
    >
      <Background gap={GRID} />
      <Controls showInteractive={false} />
    </ReactFlow>
  );
}

/** The automation canvas with its own React Flow store. Loaded on demand (default export). */
export default function FlowCanvas(props: FlowCanvasProps) {
  return (
    <ReactFlowProvider>
      <Canvas {...props} />
    </ReactFlowProvider>
  );
}
