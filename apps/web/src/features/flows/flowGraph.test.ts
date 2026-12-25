import { describe, expect, it } from 'vitest';
import type { FlowGraph, FlowMapping, FlowNode } from '../../api/types';
import { must } from '../../test/must';
import {
  addRequests,
  connect,
  connectProblem,
  edgeLabel,
  flowProblems,
  mappingProblems,
  nextPosition,
  removeItems,
  runOrder,
  setMappings,
  stepNumbers,
  updateNode,
} from './flowGraph';

const node = (id: string, x = 0, y = 0, over: Partial<FlowNode> = {}): FlowNode => ({
  id,
  requestId: 1,
  x,
  y,
  disabled: false,
  onFailure: 'stop',
  delayMs: 0,
  retries: 0,
  retryDelayMs: 1000,
  ...over,
});

const empty: FlowGraph = { nodes: [], edges: [] };

const line = (source: string, target: string, mappings: FlowMapping[] = []) => ({
  id: `${source}-${target}`,
  source,
  target,
  mappings,
});

const toQuery = (name: string, path = '$.id'): FlowMapping => ({
  from: 'body',
  path,
  to: 'query',
  name,
});

interface OrderCase {
  name: string;
  nodes: { id: string; x: number; y: number }[];
  edges: [string, string][];
  order: string[] | null;
}

describe('runOrder', () => {
  // The same cases are tested in Go: the numbers on the boxes must match what runs.
  // (A glob, so that building the web app does not need the API's files.)
  const files = import.meta.glob<OrderCase[]>(
    '../../../../api/internal/domain/testdata/flow_order.json',
    { eager: true, import: 'default' },
  );
  const cases = Object.values(files).flat();

  it('has the shared cases', () => {
    expect(cases.length).toBeGreaterThan(5);
  });

  it.each(cases)('$name', (c) => {
    const graph: FlowGraph = {
      nodes: c.nodes.map((n) => node(n.id, n.x, n.y)),
      edges: c.edges.map(([s, t]) => line(s, t)),
    };
    expect(runOrder(graph)).toEqual(c.order);
  });

  it('numbers only the boxes that run', () => {
    const graph: FlowGraph = {
      nodes: [node('a'), node('b', 320, 0, { disabled: true }), node('c', 640)],
      edges: [line('a', 'b'), line('b', 'c')],
    };
    expect([...stepNumbers(graph)]).toEqual([
      ['a', 1],
      ['c', 2],
    ]);
  });
});

describe('connecting boxes', () => {
  const graph: FlowGraph = {
    nodes: [node('a'), node('b', 320), node('c', 640)],
    edges: [line('a', 'b'), line('b', 'c')],
  };

  it('refuses loops, duplicates and self-connections, with the reason', () => {
    expect(connectProblem(graph, 'c', 'a')).toMatch(/loop/);
    expect(connectProblem(graph, 'a', 'b')).toMatch(/already connected/);
    expect(connectProblem(graph, 'a', 'a')).toMatch(/itself/);
    expect(connectProblem(graph, 'a', 'c')).toBeNull();
  });

  it('adds a line without values', () => {
    const { graph: out, edgeId } = connect(graph, 'a', 'c');
    expect(out.edges).toHaveLength(3);
    expect(out.edges.at(-1)).toEqual({ id: edgeId, source: 'a', target: 'c', mappings: [] });
    expect(edgeId).toMatch(/^[A-Za-z0-9_-]{1,64}$/);
  });

  it('removes a box with its lines', () => {
    const out = removeItems(graph, ['b'], []);
    expect(out.nodes.map((n) => n.id)).toEqual(['a', 'c']);
    expect(out.edges).toEqual([]);
  });
});

describe('adding requests', () => {
  it('chains them in rows, and the run follows that order', () => {
    const ids = [11, 12, 13, 14, 15, 16];
    const { graph, nodeIds } = addRequests(empty, ids, { x: 40, y: 60 }, true);
    expect(graph.nodes.map((n) => n.requestId)).toEqual(ids);
    expect(graph.edges).toHaveLength(5);
    expect(runOrder(graph)).toEqual(nodeIds);
    expect(must(graph.nodes[0])).toMatchObject({ x: 40, y: 60, onFailure: 'stop', retries: 0 });
    // Fifth box: a new row, so a long chain stays readable.
    expect(must(graph.nodes[4])).toMatchObject({ x: 40, y: 200 });
  });

  it('allows the same request twice', () => {
    const first = addRequests(empty, [7], { x: 0, y: 0 }, false).graph;
    const second = addRequests(first, [7], nextPosition(first), false).graph;
    expect(new Set(second.nodes.map((n) => n.id)).size).toBe(2);
    expect(must(second.nodes[1])).toMatchObject({ x: 320, y: 0, requestId: 7 });
  });

  it('never places a new box on top of another', () => {
    const graph: FlowGraph = { nodes: [node('a'), node('b', 320, 10)], edges: [line('b', 'a')] };
    expect(nextPosition(graph)).toEqual({ x: 320, y: 140 });
  });
});

describe('values on a line', () => {
  const base: FlowGraph = {
    nodes: [node('a'), node('b', 320), node('c', 640)],
    edges: [line('a', 'c'), line('b', 'c')],
  };
  const problems = (mappings: FlowMapping[]) => {
    const g = setMappings(base, 'a-c', mappings);
    return mappingProblems(g, must(g.edges[0]));
  };

  it.each<[string, FlowMapping, RegExp | null]>([
    ['a complete mapping', toQuery('caseId'), null],
    ['no value chosen', toQuery('caseId', ''), /Choose which value/],
    ['a path without $', toQuery('caseId', 'data.id'), /\$\.data\[0\]\.id/],
    ['no destination', toQuery(' '), /Enter the param/],
    ['the status code', { from: 'status', path: '', to: 'variable', name: 'code' }, null],
    ['a bad variable name', { from: 'status', path: '', to: 'variable', name: '1st' }, /starts/],
    ['a bad header name', { from: 'status', path: '', to: 'header', name: 'X Id' }, /header name/],
    ['a header without a name', { from: 'header', path: '', to: 'query', name: 'x' }, /response h/],
    ['a cookie without a name', { from: 'cookie', path: '', to: 'query', name: 'x' }, /cookie/],
    ['a nested body field', { from: 'status', path: '', to: 'body', name: 'user.id' }, null],
    ['the whole body', { from: 'status', path: '', to: 'body', name: '$' }, /body field/],
  ])('%s', (_name, mapping, want) => {
    const [got] = problems([mapping]);
    if (want === null) expect(got).toBeNull();
    else expect(got).toMatch(want);
  });

  it('finds a destination that is set twice, also from another line', () => {
    const g = setMappings(
      setMappings(base, 'a-c', [{ from: 'status', path: '', to: 'header', name: 'X-Id' }]),
      'b-c',
      [{ from: 'status', path: '', to: 'header', name: 'x-id' }],
    );
    expect(flowProblems(g)).toEqual([
      { edgeId: 'a-c', message: expect.stringMatching(/more than once/) as string },
      { edgeId: 'b-c', message: expect.stringMatching(/more than once/) as string },
    ]);
  });

  it('treats id and $.id as the same body field', () => {
    const to = (name: string): FlowMapping => ({ from: 'status', path: '', to: 'body', name });
    expect(problems([to('id'), to('$.id')])).toEqual([
      expect.stringMatching(/more than once/),
      expect.stringMatching(/more than once/),
    ]);
  });

  it('labels a line with what it fills in', () => {
    expect(edgeLabel(line('a', 'b'))).toBe('');
    expect(edgeLabel(line('a', 'b', [toQuery('a'), toQuery('')]))).toBe('a');
    expect(
      edgeLabel(
        line(
          'a',
          'b',
          ['a', 'b', 'c', 'd'].map((n) => toQuery(n)),
        ),
      ),
    ).toBe('a, b +2');
  });
});

it('updateNode changes one box only', () => {
  const g = updateNode({ nodes: [node('a'), node('b')], edges: [] }, 'b', { delayMs: 500 });
  expect(g.nodes.map((n) => n.delayMs)).toEqual([0, 500]);
});
