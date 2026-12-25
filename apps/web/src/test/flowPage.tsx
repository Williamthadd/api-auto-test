import { screen } from '@testing-library/react';
import { Route, Routes } from 'react-router';
import type { DebugResult, Flow, FlowNode, FlowSpec } from '../api/types';
import { FlowPage } from '../features/flows/FlowPage';
import { newRequestSpec } from '../features/requests/requestSpec';
import { useWorkspaceUI } from '../store/workspace-ui';
import { must } from './must';
import { renderApp, routeFetch } from './utils';

// The page of one automation test with a small workspace around it.

export const node = (
  id: string,
  requestId: number,
  x: number,
  over: Partial<FlowNode> = {},
): FlowNode => ({
  id,
  requestId,
  x,
  y: 0,
  disabled: false,
  onFailure: 'stop',
  delayMs: 0,
  retries: 0,
  retryDelayMs: 1000,
  ...over,
});

export const flow: Flow = {
  id: 7,
  name: 'Smoke',
  nodes: [node('a', 1, 0), node('b', 2, 320)],
  edges: [{ id: 'ab', source: 'a', target: 'b', mappings: [] }],
  lastRun: null,
  createdAt: '',
  updatedAt: '',
};

export const summary = (id: number, name: string, method = 'GET', protocol = 'rest') => ({
  id,
  collectionId: 1,
  sortOrder: id,
  name,
  method,
  protocol,
});

export const sent = (body: unknown): DebugResult => ({
  runId: 'R1',
  status: 'passed',
  durationMs: 100,
  request: null,
  response: {
    status: 200,
    proto: 'HTTP/1.1',
    headers: { 'X-Trace': ['t1'], 'Set-Cookie': ['sid=1; Path=/'] },
    body: JSON.stringify(body),
    bodyBytes: 10,
    bodyTruncated: false,
    timings: {},
  },
  checks: [],
  auth: [],
  iterations: [],
  logs: [],
  warnings: [],
});

/** Opens the test "Smoke" (List cases, then Case detail). Returns the recorded API calls. */
export function open(
  over: Partial<Flow> = {},
  role = 'owner',
  extra: Parameters<typeof routeFetch>[0] = {},
  search = '',
) {
  let stored: Flow = { ...flow, ...over };
  const { calls } = routeFetch({
    'GET /me': () => ({ user: { id: 1 }, workspaces: [{ id: 1, name: 'Main', role }] }),
    'GET /workspaces/1/environments': () => ({ items: [] }),
    'GET /workspaces/1/collections': () => ({
      collections: [
        {
          id: 1,
          parentId: null,
          sortOrder: 0,
          name: 'Cases',
          authProfileId: null,
          hooksScript: null,
        },
      ],
      requests: [
        summary(1, 'List cases'),
        summary(2, 'Case detail'),
        summary(3, 'Reassign', 'POST'),
        summary(4, 'Live feed', 'GET', 'websocket'),
      ],
    }),
    'GET /workspaces/1/flows/7': () => stored,
    'PUT /workspaces/1/flows/7': (body) => {
      stored = { ...stored, ...(body as FlowSpec) };
      return stored;
    },
    'GET /workspaces/1/flows': () => ({ items: [stored] }),
    'GET /workspaces/1/requests/1': () => ({
      ...newRequestSpec('List cases'),
      id: 1,
      url: '{{baseUrl}}/cases',
    }),
    'GET /workspaces/1/requests/2': () => ({
      ...newRequestSpec('Case detail'),
      id: 2,
      url: '{{baseUrl}}/cases/{{caseId}}',
      queryParams: [{ key: 'expand', value: '1', enabled: true }],
    }),
    'GET /workspaces/1/requests/3': () => ({
      ...newRequestSpec('Reassign'),
      id: 3,
      method: 'POST',
    }),
    ...extra,
  });
  renderApp(
    <Routes>
      <Route path="/w/:workspaceId/flows/:flowId" element={<FlowPage />} />
    </Routes>,
    `/w/1/flows/7${search}`,
  );
  return calls;
}

export const box = (name: RegExp | string) => screen.findByRole('group', { name, hidden: true });
/** The role is known only once /me has loaded (in the app, the shell waits for it). */
export const editable = () => screen.findByRole('button', { name: '+ Add request' });
export const draft = () => must(useWorkspaceUI.getState().flowDrafts[7], 'a draft');
