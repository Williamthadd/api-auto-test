import type {
  Flow,
  FlowEdge,
  FlowFrom,
  FlowGraph,
  FlowMapping,
  FlowNode,
  FlowSpec,
  FlowTo,
} from '../../api/types';
import { deepEqual } from '../../lib/deepEqual';
import { validJSONPath } from './jsonPath';

// Limits and rules mirror apps/api/internal/domain/flow.go; the server checks them again.
export const MAX_NODES = 50;
export const MAX_EDGES = 200;
export const MAX_MAPPINGS = 50;
export const MAX_RETRIES = 10;
export const MAX_DELAY_MS = 300_000;

/** Size of a box and the canvas grid, in canvas units. */
export const BOX = { width: 240, height: 76 } as const;
export const GRID = 20;
const STEP_X = 320;
const STEP_Y = 140;
const PER_ROW = 4;

/** Two boxes less than this far apart vertically count as side by side. */
const ORDER_BAND = 80;

export interface Point {
  x: number;
  y: number;
}

/** The editable part of a stored flow: exactly the fields a PUT accepts. */
export function flowSpecOf(f: Flow): FlowSpec {
  return { name: f.name, nodes: f.nodes, edges: f.edges };
}

export function isFlowDirty(draft: FlowSpec | undefined, saved: FlowSpec): boolean {
  return draft !== undefined && !deepEqual(draft, saved);
}

function newId(prefix: string, taken: ReadonlySet<string>): string {
  for (;;) {
    const id = `${prefix}_${Math.random().toString(36).slice(2, 10)}`;
    if (!taken.has(id)) return id;
  }
}

/**
 * The order the boxes run in, as node ids, or null when the lines form a loop. The same rule
 * as FlowGraph.Order in Go: a box runs after every box with a line into it; among boxes that
 * could run next, the upper one goes first, then the left one.
 */
export function runOrder(graph: FlowGraph): string[] | null {
  const index = new Map(graph.nodes.map((n, i) => [n.id, i]));
  const waiting = graph.nodes.map(() => 0);
  const next = graph.nodes.map((): number[] => []);
  for (const e of graph.edges) {
    const s = index.get(e.source);
    const t = index.get(e.target);
    if (s === undefined || t === undefined) continue;
    next[s]?.push(t);
    waiting[t] = (waiting[t] ?? 0) + 1;
  }
  const before = (a: number, b: number): number => {
    const na = graph.nodes[a];
    const nb = graph.nodes[b];
    if (!na || !nb) return 0;
    return (
      Math.floor(na.y / ORDER_BAND) - Math.floor(nb.y / ORDER_BAND) ||
      na.x - nb.x ||
      na.y - nb.y ||
      a - b
    );
  };
  const ready = waiting.flatMap((n, i) => (n === 0 ? [i] : []));
  const out: string[] = [];
  while (ready.length > 0) {
    ready.sort(before);
    const first = ready.shift();
    if (first === undefined) break;
    const node = graph.nodes[first];
    if (node) out.push(node.id);
    for (const t of next[first] ?? []) {
      const left = (waiting[t] ?? 0) - 1;
      waiting[t] = left;
      if (left === 0) ready.push(t);
    }
  }
  return out.length === graph.nodes.length ? out : null;
}

/** The number shown on each box: its position in a run. Disabled boxes have none. */
export function stepNumbers(graph: FlowGraph): Map<string, number> {
  const disabled = new Set(graph.nodes.filter((n) => n.disabled).map((n) => n.id));
  const order = (runOrder(graph) ?? []).filter((id) => !disabled.has(id));
  return new Map(order.map((id, i) => [id, i + 1]));
}

/** Whether a run can get from box a to box b along the lines. */
function reaches(graph: FlowGraph, a: string, b: string): boolean {
  const seen = new Set<string>();
  const stack = [a];
  for (let id = stack.pop(); id !== undefined; id = stack.pop()) {
    if (id === b) return true;
    if (seen.has(id)) continue;
    seen.add(id);
    for (const e of graph.edges) if (e.source === id) stack.push(e.target);
  }
  return false;
}

/** Why a line from source to target is not possible, or null when it is. */
export function connectProblem(graph: FlowGraph, source: string, target: string): string | null {
  if (source === target) return 'A box cannot be connected to itself.';
  if (graph.edges.some((e) => e.source === source && e.target === target))
    return 'These two boxes are already connected.';
  if (reaches(graph, target, source))
    return 'This line would form a loop, so there would be no order to run the boxes in.';
  if (graph.edges.length >= MAX_EDGES)
    return `An automation test can have at most ${String(MAX_EDGES)} lines.`;
  return null;
}

/** Adds a line without values. Check connectProblem first. */
export function connect<G extends FlowGraph>(
  graph: G,
  source: string,
  target: string,
): { graph: G; edgeId: string } {
  const edgeId = newId('e', new Set(graph.edges.map((e) => e.id)));
  const edge: FlowEdge = { id: edgeId, source, target, mappings: [] };
  return { graph: { ...graph, edges: [...graph.edges, edge] }, edgeId };
}

/**
 * Adds a box per request, left to right in rows starting at `at`. With `chain`, each one is
 * connected to the one before it.
 */
export function addRequests<G extends FlowGraph>(
  graph: G,
  requestIds: readonly number[],
  at: Point,
  chain: boolean,
): { graph: G; nodeIds: string[] } {
  const taken = new Set(graph.nodes.map((n) => n.id));
  const added = requestIds.map((requestId, i): FlowNode => {
    const id = newId('n', taken);
    taken.add(id);
    return {
      id,
      requestId,
      x: at.x + (i % PER_ROW) * STEP_X,
      y: at.y + Math.floor(i / PER_ROW) * STEP_Y,
      disabled: false,
      onFailure: 'stop',
      delayMs: 0,
      retries: 0,
      retryDelayMs: 1000,
    };
  });
  let out: G = { ...graph, nodes: [...graph.nodes, ...added] };
  const nodeIds = added.map((n) => n.id);
  if (chain) {
    nodeIds.forEach((id, i) => {
      const previous = nodeIds[i - 1];
      if (previous !== undefined) out = connect(out, previous, id).graph;
    });
  }
  return { graph: out, nodeIds };
}

/** Where to put a new box: to the right of the last step, moved down until the place is free. */
export function nextPosition(graph: FlowGraph): Point {
  const lastId = runOrder(graph)?.at(-1);
  const last = graph.nodes.find((n) => n.id === lastId) ?? graph.nodes.at(-1);
  if (!last) return { x: 0, y: 0 };
  const at = { x: last.x + STEP_X, y: last.y };
  const taken = (p: Point) =>
    graph.nodes.some((n) => Math.abs(n.x - p.x) < BOX.width && Math.abs(n.y - p.y) < BOX.height);
  while (taken(at)) at.y += STEP_Y;
  return at;
}

/** Removes boxes (with their lines) and lines. */
export function removeItems<G extends FlowGraph>(
  graph: G,
  nodeIds: readonly string[],
  edgeIds: readonly string[],
): G {
  const nodes = new Set(nodeIds);
  const edges = new Set(edgeIds);
  return {
    ...graph,
    nodes: graph.nodes.filter((n) => !nodes.has(n.id)),
    edges: graph.edges.filter(
      (e) => !edges.has(e.id) && !nodes.has(e.source) && !nodes.has(e.target),
    ),
  };
}

export function updateNode<G extends FlowGraph>(graph: G, id: string, patch: Partial<FlowNode>): G {
  return { ...graph, nodes: graph.nodes.map((n) => (n.id === id ? { ...n, ...patch } : n)) };
}

export function setMappings<G extends FlowGraph>(
  graph: G,
  edgeId: string,
  mappings: FlowMapping[],
): G {
  return { ...graph, edges: graph.edges.map((e) => (e.id === edgeId ? { ...e, mappings } : e)) };
}

// --- values passed along a line ---------------------------------------------

export const FROM_LABELS: Record<FlowFrom, string> = {
  body: 'Response body',
  header: 'Response header',
  cookie: 'Response cookie',
  status: 'Status code',
};

export const TO_LABELS: Record<FlowTo, string> = {
  query: 'Query param',
  header: 'Request header',
  body: 'Body field',
  variable: 'Variable',
};

const HEADER_NAME = /^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/;
const VARIABLE_NAME = /^[A-Za-z_][A-Za-z0-9_-]{0,63}$/;

/** What a mapping sets, so that "id" and "$.id", or "X-Id" and "x-id", count as the same. */
function destination(m: FlowMapping): string {
  const name = m.name.trim();
  if (m.to === 'header') return `header:${name.toLowerCase()}`;
  if (m.to === 'body') return `body:${name.startsWith('$') ? name : `$.${name}`}`;
  return `${m.to}:${name}`;
}

/** What is wrong with one mapping on its own, or null. */
function mappingProblem(m: FlowMapping): string | null {
  const path = m.path.trim();
  const name = m.name.trim();
  if (m.from === 'body') {
    if (path === '') return 'Choose which value of the response to take.';
    if (!validJSONPath(path)) return 'The value must be a path such as $.data[0].id.';
  }
  if (m.from === 'header' && !HEADER_NAME.test(path)) return 'Enter the name of a response header.';
  if (m.from === 'cookie' && (path === '' || /[=; ]/.test(path)))
    return 'Enter the name of a cookie.';
  if (name === '') {
    const what = { query: 'param', header: 'header', body: 'body field', variable: 'variable' };
    return `Enter the ${what[m.to]} that receives the value.`;
  }
  if (m.to === 'header' && !HEADER_NAME.test(name)) return 'This is not a valid header name.';
  if (m.to === 'body' && (name === '$' || (name.startsWith('$') && !validJSONPath(name))))
    return 'The body field must be a name such as userId or a path such as $.items[0].id.';
  if (m.to === 'variable' && !VARIABLE_NAME.test(name))
    return 'A variable starts with a letter or _ and has only letters, digits, - and _.';
  return null;
}

/** Problems of a line's mappings, one entry per mapping (null = fine). */
export function mappingProblems(graph: FlowGraph, edge: FlowEdge): (string | null)[] {
  const used = new Map<string, number>();
  for (const e of graph.edges) {
    if (e.target !== edge.target) continue;
    for (const m of e.mappings) {
      if (m.name.trim() !== '') used.set(destination(m), (used.get(destination(m)) ?? 0) + 1);
    }
  }
  return edge.mappings.map(
    (m) =>
      mappingProblem(m) ??
      ((used.get(destination(m)) ?? 0) > 1
        ? `This box receives a value for ${TO_LABELS[m.to].toLowerCase()} “${m.name.trim()}” more than once.`
        : null),
  );
}

export interface FlowProblem {
  edgeId: string;
  message: string;
}

/** Everything that keeps the flow from being saved. */
export function flowProblems(graph: FlowGraph): FlowProblem[] {
  return graph.edges.flatMap((e) =>
    mappingProblems(graph, e).flatMap((message) =>
      message === null ? [] : [{ edgeId: e.id, message }],
    ),
  );
}

/** Lines with values that an AI chose and nobody has checked. */
export function uncheckedValues(graph: FlowGraph): FlowProblem[] {
  return graph.edges.flatMap((e) =>
    e.mappings
      .filter((m) => m.unverified === true)
      .map((m) => ({ edgeId: e.id, message: `${m.path} → ${m.name}` })),
  );
}

/** Text on a line: the names it fills in. */
export function edgeLabel(edge: FlowEdge): string {
  const names = edge.mappings.map((m) => m.name.trim()).filter((n) => n !== '');
  const shown = names.slice(0, 2).join(', ');
  return names.length > 2 ? `${shown} +${String(names.length - 2)}` : shown;
}
