import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Route, Routes } from 'react-router';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { DebugResult, Flow, FlowNode, FlowSpec } from '../../api/types';
import { useWorkspaceUI } from '../../store/workspace-ui';
import { TREE_DRAG_TYPE } from '../../lib/treeDrag';
import { must } from '../../test/must';
import { stubLayout } from '../../test/reactFlow';
import { renderApp, routeFetch } from '../../test/utils';
import { newRequestSpec } from '../requests/requestSpec';
import { FlowPage } from './FlowPage';

const node = (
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

const flow: Flow = {
  id: 7,
  name: 'Smoke',
  nodes: [node('a', 1, 0), node('b', 2, 320)],
  edges: [{ id: 'ab', source: 'a', target: 'b', mappings: [] }],
  lastRun: null,
  createdAt: '',
  updatedAt: '',
};

const summary = (id: number, name: string, method = 'GET', protocol = 'rest') => ({
  id,
  collectionId: 1,
  sortOrder: id,
  name,
  method,
  protocol,
});

const sent = (body: unknown): DebugResult => ({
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

beforeEach(() => {
  localStorage.clear();
  stubLayout();
  useWorkspaceUI.setState({ drafts: {}, flowDrafts: {}, lastSend: {}, environmentByWorkspace: {} });
});

function open(
  over: Partial<Flow> = {},
  role = 'owner',
  extra: Parameters<typeof routeFetch>[0] = {},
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
    '/w/1/flows/7',
  );
  return calls;
}

const box = (name: RegExp | string) => screen.findByRole('group', { name, hidden: true });
/** The role is known only once /me has loaded (in the app, the shell waits for it). */
const editable = () => screen.findByRole('button', { name: '+ Add request' });
const draft = () => must(useWorkspaceUI.getState().flowDrafts[7], 'a draft');

function drop(item: { kind: string; id: number }) {
  const data: Record<string, string> = { [TREE_DRAG_TYPE]: JSON.stringify(item) };
  const dataTransfer = {
    types: Object.keys(data),
    getData: (type: string) => data[type] ?? '',
    dropEffect: 'none',
  };
  const canvas = screen.getByLabelText('Automation canvas');
  fireEvent.dragOver(canvas, { dataTransfer });
  fireEvent.drop(canvas, { dataTransfer, clientX: 700, clientY: 300 });
}

describe('FlowPage canvas', () => {
  it('shows the saved requests as numbered boxes and connected lines', async () => {
    open();
    expect(await box('Step 1, GET List cases')).toBeInTheDocument();
    expect(await box('Step 2, GET Case detail')).toBeInTheDocument();
    expect(await box('Line from List cases to Case detail')).toBeInTheDocument();
    expect(screen.queryByText('Unsaved changes')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
  });

  it('adds a request dropped from the sidebar and saves it', async () => {
    const calls = open();
    await box(/^Step .*List cases/);
    await editable();
    drop({ kind: 'request', id: 3 });
    expect(await box(/POST Reassign/)).toBeInTheDocument();
    expect(screen.getByText('Unsaved changes')).toBeInTheDocument();

    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => {
      expect(screen.queryByText('Unsaved changes')).not.toBeInTheDocument();
    });
    const put = must(calls.find((c) => c.method === 'PUT')).body as FlowSpec;
    // Exactly the fields the API accepts.
    expect(Object.keys(put).sort()).toEqual(['edges', 'name', 'nodes']);
    expect(put.nodes.map((n) => n.requestId)).toEqual([1, 2, 3]);
    expect(await box(/POST Reassign/)).toBeInTheDocument();
  });

  it('adds every request of a dropped folder in a chain, without WebSocket ones', async () => {
    open({ nodes: [], edges: [] });
    await screen.findByText('Drag requests from the sidebar here');
    await screen.findByLabelText('Automation canvas');
    await editable();
    drop({ kind: 'folder', id: 1 });
    expect(await box(/Step 3, POST Reassign/)).toBeInTheDocument();
    expect(draft().nodes.map((n) => n.requestId)).toEqual([1, 2, 3]);
    expect(draft().edges).toHaveLength(2);
  });

  it('refuses a WebSocket request and says why', async () => {
    open();
    await box(/^Step .*List cases/);
    await editable();
    drop({ kind: 'request', id: 4 });
    expect(await screen.findByText(/WebSocket requests cannot be steps/)).toBeInTheDocument();
    expect(useWorkspaceUI.getState().flowDrafts[7]).toBeUndefined();
  });

  it('adds several requests without a mouse, connected in the chosen order', async () => {
    open({ nodes: [], edges: [] });
    await userEvent.click(await screen.findByRole('button', { name: '+ Add request' }));
    const dialog = screen.getByRole('dialog', { name: 'Add requests' });
    expect(within(dialog).getByRole('button', { name: /Live feed/ })).toBeDisabled();
    await userEvent.type(within(dialog).getByLabelText('Search requests'), 'case');
    await userEvent.click(within(dialog).getByRole('button', { name: /Case detail/ }));
    await userEvent.click(within(dialog).getByRole('button', { name: /List cases/ }));
    await userEvent.click(within(dialog).getByRole('button', { name: 'Add 2 requests' }));
    expect(await box('Step 1, GET Case detail')).toBeInTheDocument();
    expect(await box('Step 2, GET List cases')).toBeInTheDocument();
    expect(draft().edges).toHaveLength(1);
  });

  it('shows a deleted request as such, and lets it be replaced', async () => {
    open({ nodes: [node('a', 99, 0)], edges: [] });
    fireEvent.click(await box(/Deleted request/));
    expect(await screen.findByText(/This request was deleted/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Use another request' }));
    await userEvent.click(screen.getByRole('button', { name: /Case detail/ }));
    expect(await box('Step 1, GET Case detail')).toBeInTheDocument();
    expect(must(draft().nodes[0])).toMatchObject({ id: 'a', requestId: 2 });
  });

  it('is read-only for viewers', async () => {
    open({}, 'viewer');
    fireEvent.click(await box(/^Step .*Case detail/));
    expect(await screen.findByLabelText('If this step fails')).toBeDisabled();
    expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Remove step' })).not.toBeInTheDocument();
    drop({ kind: 'request', id: 3 });
    expect(useWorkspaceUI.getState().flowDrafts[7]).toBeUndefined();
  });
});

describe('FlowPage steps', () => {
  it('changes how a step runs', async () => {
    open();
    fireEvent.click(await box(/^Step .*Case detail/));
    await userEvent.selectOptions(await screen.findByLabelText('If this step fails'), 'continue');
    const retries = screen.getByLabelText('Retries');
    await userEvent.clear(retries);
    await userEvent.type(retries, '3');
    expect(must(draft().nodes[1])).toMatchObject({ onFailure: 'continue', retries: 3 });

    // Out of range: corrected when leaving the field.
    await userEvent.clear(retries);
    await userEvent.type(retries, '99');
    await userEvent.tab();
    expect(retries).toHaveValue(10);

    await userEvent.click(screen.getByLabelText('Include this step in runs'));
    expect(await box('Off, GET Case detail')).toBeInTheDocument();
  });

  it('connects boxes from the step settings and refuses loops', async () => {
    open({ edges: [], nodes: [node('a', 1, 0), node('b', 2, 320), node('c', 3, 640)] });
    fireEvent.click(await box(/^Step .*Case detail/));
    await userEvent.selectOptions(await screen.findByLabelText('Add a line from'), '1. List cases');
    // The new line opens, because that is where values are passed.
    expect(await screen.findByRole('region', { name: 'Line settings' })).toBeInTheDocument();
    expect(draft().edges).toMatchObject([{ source: 'a', target: 'b' }]);

    fireEvent.click(await box(/^Step .*List cases/));
    const from = await screen.findByLabelText('Add a line from');
    // b already runs after a, so a cannot run after b.
    expect(within(from).queryByRole('option', { name: /Case detail/ })).not.toBeInTheDocument();
    expect(within(from).getByRole('option', { name: /Reassign/ })).toBeInTheDocument();
  });

  it('removes a step with its lines', async () => {
    open();
    fireEvent.click(await box(/^Step .*List cases/));
    await userEvent.click(await screen.findByRole('button', { name: 'Remove step' }));
    expect(draft()).toMatchObject({ nodes: [{ id: 'b' }], edges: [] });
    await userEvent.click(screen.getByRole('button', { name: 'Discard' }));
    expect(await box(/^Step .*List cases/)).toBeInTheDocument();
  });
});

describe('FlowPage values', () => {
  const openLine = async () => {
    fireEvent.click(await box(/Line from List cases/));
    await userEvent.click(await screen.findByRole('button', { name: '+ Add value' }));
  };

  it('passes a value clicked in a real response', async () => {
    const calls = open({}, 'owner', {
      'POST /workspaces/1/requests/1/send': () =>
        sent({ data: [{ caseId: 'C-1', 'last seen': 1 }, { caseId: 'C-2' }] }),
    });
    await openLine();
    await userEvent.click(screen.getByRole('button', { name: 'Choose…' }));
    const dialog = screen.getByRole('dialog', { name: 'Choose a value from “List cases”' });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Send now' }));
    await userEvent.click(
      await within(dialog).findByRole('button', { name: 'Use $.data[0].caseId: "C-1"' }),
    );
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    // The name follows the value, and can be changed.
    expect(must(draft().edges[0]).mappings).toEqual([
      { from: 'body', path: '$.data[0].caseId', to: 'query', name: 'caseId' },
    ]);
    // The request itself is not saved or changed.
    expect(calls.filter((c) => c.method !== 'GET').map((c) => c.path)).toEqual([
      '/workspaces/1/requests/1/send',
    ]);
  });

  it('offers the names that the next request already has', async () => {
    open();
    await openLine();
    const name = screen.getByLabelText('Value 1: name to set');
    const offered = () =>
      [...must(document.getElementById(must(name.getAttribute('list')))).children].map(
        (o) => (o as HTMLOptionElement).value,
      );
    await waitFor(() => {
      expect(offered()).toEqual(['expand']);
    });
    await userEvent.selectOptions(screen.getByLabelText('Value 1: set'), 'Variable');
    expect(offered()).toEqual(['baseUrl', 'caseId']);
    await userEvent.selectOptions(screen.getByLabelText('Value 1: set'), 'Body field');
    expect(await screen.findByText(/has no JSON or form body/)).toBeInTheDocument();
  });

  it('takes headers, cookies and the status code', async () => {
    useWorkspaceUI.setState({ lastSend: { 1: sent({}) } });
    open();
    await openLine();
    const from = screen.getByLabelText('Value 1: take from');
    await userEvent.selectOptions(from, 'Response header');
    await userEvent.click(screen.getByRole('button', { name: 'Choose…' }));
    await userEvent.click(await screen.findByRole('button', { name: /X-Trace/ }));
    expect(must(draft().edges[0]).mappings[0]).toMatchObject({ from: 'header', path: 'X-Trace' });

    await userEvent.selectOptions(from, 'Response cookie');
    await userEvent.click(screen.getByRole('button', { name: 'Choose…' }));
    await userEvent.click(await screen.findByRole('button', { name: 'sid' }));
    expect(must(draft().edges[0]).mappings[0]).toMatchObject({ from: 'cookie', path: 'sid' });

    await userEvent.selectOptions(from, 'Status code');
    expect(screen.queryByRole('button', { name: 'Choose…' })).not.toBeInTheDocument();
    expect(must(draft().edges[0]).mappings[0]).toMatchObject({ from: 'status', path: '' });
  });

  it('does not save an incomplete value, and says which line it is on', async () => {
    const calls = open();
    await openLine();
    fireEvent.click(await box(/^Step .*List cases/));
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    const line = await screen.findByRole('button', { name: '1. List cases → 2. Case detail' });
    expect(calls.some((c) => c.method === 'PUT')).toBe(false);
    await userEvent.click(line);
    expect(await screen.findByRole('region', { name: 'Line settings' })).toBeInTheDocument();
  });

  it('asks before sending a request that may change data', async () => {
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false);
    const calls = open({
      nodes: [node('a', 3, 0), node('b', 2, 320)],
      edges: [{ id: 'ab', source: 'a', target: 'b', mappings: [] }],
    });
    fireEvent.click(await box(/Line from Reassign/));
    await userEvent.click(await screen.findByRole('button', { name: '+ Add value' }));
    await userEvent.click(screen.getByRole('button', { name: 'Choose…' }));
    await userEvent.click(await screen.findByRole('button', { name: 'Send now' }));
    expect(confirm).toHaveBeenCalledWith(expect.stringMatching(/POST “Reassign”.*change data/));
    expect(calls.some((c) => c.path.endsWith('/send'))).toBe(false);
  });
});
