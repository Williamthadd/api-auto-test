import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { lazy, Suspense, useEffect, useMemo, useRef, useState } from 'react';
import { Link, useParams } from 'react-router';
import { fetchFlow, updateFlow } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { Flow, FlowGraph, FlowSpec, RunStep } from '../../api/types';
import { Alert, Button, ErrorAlert, Spinner } from '../../components/ui';
import { buildTree, type TreeIndex } from '../../lib/tree';
import type { TreeDragItem } from '../../lib/treeDrag';
import { useWorkspaceUI } from '../../store/workspace-ui';
import { useCanEdit, useTree, useWorkspaceId } from '../workspace/hooks';
import { EdgeInspector, type StepRef } from './EdgeInspector';
import type { Selection } from './FlowCanvas';
import {
  MAX_NODES,
  addRequests,
  connect,
  connectProblem,
  flowProblems,
  flowSpecOf,
  isFlowDirty,
  nextPosition,
  removeItems,
  setMappings,
  stepNumbers,
  updateNode,
  type Point,
} from './flowGraph';
import { NodeInspector } from './NodeInspector';
import { RequestPicker } from './RequestPicker';
import { canBeStep, requestsInFolder } from './requests';

// React Flow is only needed here, so it is not part of the first download.
const FlowCanvas = lazy(() => import('./FlowCanvas'));

const nothing: Selection = { nodes: [], edges: [] };
const noSteps: ReadonlyMap<string, RunStep> = new Map();

/** Route element for /w/:workspaceId/flows/:flowId. */
export function FlowPage() {
  const ws = useWorkspaceId();
  const { flowId: raw } = useParams();
  const flowId = raw && /^\d+$/.test(raw) ? Number(raw) : NaN;
  const flow = useQuery({
    queryKey: qk.flow(ws, flowId),
    queryFn: () => fetchFlow(ws, flowId),
    enabled: Number.isFinite(flowId),
  });
  const tree = useTree(ws);
  const index = useMemo(() => (tree.data ? buildTree(tree.data) : null), [tree.data]);

  if (!Number.isFinite(flowId)) return <Alert className="m-6">Unknown automation test.</Alert>;
  const error = flow.error ?? tree.error;
  if (error) return <ErrorAlert error={error} className="m-6" />;
  if (!flow.data || !index) {
    return (
      <div className="p-6">
        <Spinner />
      </div>
    );
  }
  return <FlowEditor key={flowId} workspaceId={ws} stored={flow.data} index={index} />;
}

function FlowEditor({
  workspaceId: ws,
  stored,
  index,
}: {
  workspaceId: number;
  stored: Flow;
  index: TreeIndex;
}) {
  const qc = useQueryClient();
  const readOnly = !useCanEdit();
  const saved = useMemo(() => flowSpecOf(stored), [stored]);
  const draft = useWorkspaceUI((s) => s.flowDrafts[stored.id]);
  const setFlowDraft = useWorkspaceUI((s) => s.setFlowDraft);
  const clearFlowDraft = useWorkspaceUI((s) => s.clearFlowDraft);
  const spec = draft ?? saved;
  const dirty = isFlowDirty(draft, saved);

  const [selection, setSelection] = useState<Selection>(nothing);
  const [fitSignal, setFitSignal] = useState(0);
  // Adding boxes, or giving another request to the box with this id.
  const [picker, setPicker] = useState<'add' | { nodeId: string } | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [checked, setChecked] = useState(false);

  /** The definition as it is now: several changes can arrive before the next render. */
  const current = (): FlowSpec => useWorkspaceUI.getState().flowDrafts[stored.id] ?? saved;
  const edit = (change: <G extends FlowGraph>(g: G) => G) => {
    setFlowDraft(stored.id, change(current()));
  };

  const folders = useMemo(
    () => new Map([...index.folders].map(([id, f]) => [id, f.collection.name])),
    [index],
  );
  const numbers = useMemo(() => stepNumbers(spec), [spec]);
  const problems = useMemo(() => flowProblems(spec), [spec]);

  const stepRef = (nodeId: string): StepRef | null => {
    const node = spec.nodes.find((n) => n.id === nodeId);
    if (!node) return null;
    const request = index.requests.get(node.requestId);
    const number = numbers.get(nodeId);
    const name = request?.name ?? 'Deleted request';
    return {
      node,
      request,
      title: number === undefined ? `${name} (off)` : `${String(number)}. ${name}`,
    };
  };

  const save = useMutation({
    mutationFn: (sent: FlowSpec) => updateFlow(ws, stored.id, sent),
    onSuccess: (f, sent) => {
      qc.setQueryData(qk.flow(ws, f.id), f);
      // Keep what was changed while the save was on its way.
      if (current() === sent) clearFlowDraft(f.id);
      void qc.invalidateQueries({ queryKey: qk.flows(ws) });
    },
  });
  const doSave = () => {
    if (readOnly || !dirty || save.isPending) return;
    setChecked(true);
    if (problems.length === 0) save.mutate(spec);
  };

  // Ctrl/⌘+S saves. The ref always holds the latest handler so the listener is registered once.
  const actions = useRef({ save: doSave });
  useEffect(() => {
    actions.current = { save: doSave };
  });
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!(e.ctrlKey || e.metaKey) || e.key.toLowerCase() !== 's') return;
      e.preventDefault();
      actions.current.save();
    };
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('keydown', onKey);
    };
  }, []);

  const tryConnect = (source: string, target: string) => {
    const before = current();
    const problem = connectProblem(before, source, target);
    setNotice(problem);
    if (problem !== null) return;
    const { graph, edgeId } = connect(before, source, target);
    setFlowDraft(stored.id, graph);
    // Show the new line's settings: that is where values are passed.
    setSelection({ nodes: [], edges: [edgeId] });
  };

  const add = (requestIds: readonly number[], at: Point, chain: boolean) => {
    const before = current();
    if (before.nodes.length + requestIds.length > MAX_NODES) {
      setNotice(`An automation test can have at most ${String(MAX_NODES)} steps.`);
      return;
    }
    setNotice(null);
    setFlowDraft(stored.id, addRequests(before, requestIds, at, chain).graph);
    if (requestIds.length > 1) setFitSignal((n) => n + 1);
  };

  const onDropItem = (item: TreeDragItem, at: Point) => {
    if (item.kind === 'folder') {
      const requests = requestsInFolder(index, item.id);
      if (requests.length === 0) {
        setNotice('This folder has no requests that can be steps.');
        return;
      }
      add(
        requests.map((r) => r.id),
        at,
        true,
      );
      return;
    }
    const request = index.requests.get(item.id);
    if (!request) return;
    if (!canBeStep(request)) {
      setNotice('WebSocket requests cannot be steps of an automation test yet.');
      return;
    }
    add([request.id], at, false);
  };

  const node =
    selection.edges.length === 0 && selection.nodes.length === 1 ? selection.nodes[0] : undefined;
  const nodeRef = node === undefined ? null : stepRef(node);
  const edgeId =
    selection.nodes.length === 0 && selection.edges.length === 1 ? selection.edges[0] : undefined;
  const edge = spec.edges.find((e) => e.id === edgeId);
  const source = edge ? stepRef(edge.source) : null;
  const target = edge ? stepRef(edge.target) : null;
  const lastRunId = stored.lastRun?.id ?? null;

  return (
    <div className="flex h-full min-h-0 flex-col">
      <header className="flex flex-wrap items-center gap-2 border-b border-zinc-200 px-4 py-2 dark:border-zinc-800">
        <Link
          to={`/w/${String(ws)}/flows`}
          className="text-sm text-zinc-500 underline-offset-2 hover:underline"
        >
          Automation
        </Link>
        <span aria-hidden="true" className="text-zinc-400">
          /
        </span>
        <input
          aria-label="Name of the automation test"
          value={spec.name}
          readOnly={readOnly}
          onChange={(e) => {
            setFlowDraft(stored.id, { ...current(), name: e.target.value });
          }}
          className="min-w-40 flex-1 rounded border border-transparent bg-transparent px-1.5 py-1 font-semibold hover:border-zinc-300 focus:border-indigo-500 focus:outline-none dark:hover:border-zinc-700"
        />
        {dirty && (
          <span className="flex items-center gap-1 text-xs text-amber-700 dark:text-amber-400">
            <span aria-hidden="true" className="size-2 rounded-full bg-amber-500" />
            Unsaved changes
          </span>
        )}
        {!readOnly && (
          <>
            <Button
              onClick={() => {
                setPicker('add');
              }}
            >
              + Add request
            </Button>
            <Button onClick={doSave} disabled={!dirty || save.isPending}>
              {save.isPending ? 'Saving…' : 'Save'}
            </Button>
            {dirty && (
              <Button
                variant="ghost"
                onClick={() => {
                  clearFlowDraft(stored.id);
                  setSelection(nothing);
                  setChecked(false);
                  save.reset();
                }}
              >
                Discard
              </Button>
            )}
          </>
        )}
      </header>

      {save.error && <ErrorAlert error={save.error} className="mx-4 mt-2" />}
      {notice !== null && (
        <Alert tone="warn" className="mx-4 mt-2 flex items-start justify-between gap-3">
          {notice}
          <button
            type="button"
            aria-label="Dismiss"
            onClick={() => {
              setNotice(null);
            }}
          >
            ✕
          </button>
        </Alert>
      )}
      {checked && problems.length > 0 && (
        <Alert tone="warn" className="mx-4 mt-2">
          <p>Complete these values before saving:</p>
          <ul className="mt-1 list-disc pl-5">
            {problems.map((p, i) => {
              const line = spec.edges.find((e) => e.id === p.edgeId);
              return (
                <li key={i}>
                  <button
                    type="button"
                    className="text-left underline underline-offset-2"
                    onClick={() => {
                      setSelection({ nodes: [], edges: [p.edgeId] });
                    }}
                  >
                    {line
                      ? `${stepRef(line.source)?.title ?? ''} → ${stepRef(line.target)?.title ?? ''}`
                      : 'Line'}
                  </button>
                  : {p.message}
                </li>
              );
            })}
          </ul>
        </Alert>
      )}

      <div className="flex min-h-0 flex-1">
        <div className="relative min-w-0 flex-1">
          <Suspense
            fallback={
              <div className="p-6">
                <Spinner label="Loading canvas" />
              </div>
            }
          >
            <FlowCanvas
              graph={spec}
              requests={index.requests}
              folders={folders}
              steps={noSteps}
              selection={selection}
              readOnly={readOnly}
              fitSignal={fitSignal}
              onSelection={setSelection}
              onEdit={edit}
              onConnect={tryConnect}
              onDropItem={onDropItem}
            />
          </Suspense>
          {spec.nodes.length === 0 && (
            <div className="pointer-events-none absolute inset-0 flex items-center justify-center p-6 text-center">
              <div className="max-w-sm text-sm text-zinc-600 dark:text-zinc-400">
                <p className="font-medium text-zinc-800 dark:text-zinc-200">
                  {readOnly ? 'This test has no steps yet.' : 'Drag requests from the sidebar here'}
                </p>
                {!readOnly && (
                  <p className="mt-1">
                    Then draw a line from the dot on the right of one box to the next box, and click
                    the line to pass values. Dragging a folder adds all of its requests.
                  </p>
                )}
              </div>
            </div>
          )}
        </div>
        {(nodeRef !== null || (edge && source && target)) && (
          <aside className="w-88 shrink-0 overflow-y-auto border-l border-zinc-200 bg-white max-md:absolute max-md:inset-y-0 max-md:right-0 max-md:z-20 dark:border-zinc-800 dark:bg-zinc-900">
            {nodeRef !== null && (
              <NodeInspector
                key={nodeRef.node.id}
                workspaceId={ws}
                step={nodeRef}
                incoming={spec.edges
                  .filter((e) => e.target === nodeRef.node.id)
                  .map((e) => ({ edge: e, from: stepRef(e.source)?.title ?? '' }))}
                candidates={spec.nodes
                  .filter((n) => connectProblem(spec, n.id, nodeRef.node.id) === null)
                  .map((n) => ({ id: n.id, title: stepRef(n.id)?.title ?? '' }))}
                readOnly={readOnly}
                onChange={(patch) => {
                  edit((g) => updateNode(g, nodeRef.node.id, patch));
                }}
                onConnectFrom={(id) => {
                  tryConnect(id, nodeRef.node.id);
                }}
                onSelectEdge={(id) => {
                  setSelection({ nodes: [], edges: [id] });
                }}
                onChangeRequest={() => {
                  setPicker({ nodeId: nodeRef.node.id });
                }}
                onRemove={() => {
                  edit((g) => removeItems(g, [nodeRef.node.id], []));
                  setSelection(nothing);
                }}
              />
            )}
            {edge && source && target && (
              <EdgeInspector
                key={edge.id}
                workspaceId={ws}
                graph={spec}
                edge={edge}
                source={source}
                target={target}
                runId={lastRunId}
                readOnly={readOnly}
                onChange={(mappings) => {
                  edit((g) => setMappings(g, edge.id, mappings));
                }}
                onRemove={() => {
                  edit((g) => removeItems(g, [], [edge.id]));
                  setSelection(nothing);
                }}
              />
            )}
          </aside>
        )}
      </div>

      {picker !== null && (
        <RequestPicker
          index={index}
          single={picker !== 'add'}
          onPick={(ids, chain) => {
            const [first] = ids;
            if (picker === 'add') add(ids, nextPosition(current()), chain);
            else if (first !== undefined)
              edit((g) => updateNode(g, picker.nodeId, { requestId: first }));
            setPicker(null);
          }}
          onClose={() => {
            setPicker(null);
          }}
        />
      )}
    </div>
  );
}
