import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Route, Routes } from 'react-router';
import { beforeEach, describe, expect, it } from 'vitest';
import type { DebugResult } from '../../api/types';
import { useWorkspaceUI } from '../../store/workspace-ui';
import { renderApp, routeFetch } from '../../test/utils';
import { RequestPage } from './RequestPage';
import { newRequestSpec } from './requestSpec';

const stored = {
  ...newRequestSpec('List items'),
  id: 4,
  collectionId: 2,
  sortOrder: 0,
  method: 'GET',
  url: '{{baseUrl}}/items',
  createdAt: '',
  updatedAt: '',
};

const sendResult: DebugResult = {
  runId: 'R1',
  status: 'passed',
  durationMs: 300,
  request: {
    method: 'GET',
    url: 'http://127.0.0.1:8090/items?x=1',
    headers: {},
    body: '',
    bodyTruncated: false,
  },
  response: {
    status: 200,
    proto: 'HTTP/1.1',
    headers: { 'Content-Type': ['application/json'] },
    body: '{"items":[]}',
    bodyBytes: 12,
    bodyTruncated: false,
    timings: { duration: 2 },
  },
  checks: [{ name: 'status is 2xx', passed: true }],
  auth: [],
  iterations: [],
  logs: [],
  warnings: [],
};

beforeEach(() => {
  localStorage.clear();
  useWorkspaceUI.setState({
    drafts: {},
    lastSend: {},
    openTabs: {},
    environmentByWorkspace: { '1': 9 },
  });
});

function setup(role = 'editor') {
  const api = routeFetch({
    'GET /me': () => ({ user: { id: 1 }, workspaces: [{ id: 1, name: 'W', role }] }),
    'GET /workspaces/1/requests/4': () => stored,
    'GET /workspaces/1/collections': () => ({
      collections: [
        { id: 2, parentId: null, sortOrder: 0, name: 'API', authProfileId: 3, hooksScript: null },
      ],
      requests: [],
    }),
    'GET /workspaces/1/environments': () => ({
      items: [
        {
          id: 9,
          name: 'Local',
          variables: [{ key: 'baseUrl', value: 'http://127.0.0.1:8090', isSecret: false }],
        },
      ],
    }),
    'GET /workspaces/1/auth-profiles': () => ({
      items: [
        {
          id: 3,
          name: 'Testbed bearer',
          type: 'bearer',
          config: {},
          secrets: { token: { hasValue: true } },
        },
      ],
    }),
    'POST /workspaces/1/requests/4/send': () => sendResult,
    'PUT /workspaces/1/requests/4': (body) => ({ ...stored, ...(body as object) }),
  });
  renderApp(
    <Routes>
      <Route path="/w/:workspaceId/r/:requestId" element={<RequestPage mode="edit" />} />
    </Routes>,
    '/w/1/r/4',
  );
  return api;
}

describe('RequestPage', () => {
  it('sends the unsaved editor state with the selected environment', async () => {
    const api = setup();
    const url = await screen.findByLabelText('URL');
    expect(url).toHaveValue('{{baseUrl}}/items');

    await userEvent.type(url, '?x=1');
    expect(screen.getByText('Unsaved changes')).toBeInTheDocument();

    await userEvent.click(screen.getByRole('button', { name: 'Send' }));
    expect(await screen.findByText('200')).toBeInTheDocument();

    const send = api.calls.find((c) => c.path.endsWith('/send'));
    expect(send?.body).toMatchObject({
      environmentId: 9,
      request: { url: '{{baseUrl}}/items?x=1', method: 'GET', name: 'List items' },
    });
    // Sending does not save.
    expect(api.calls.some((c) => c.method === 'PUT')).toBe(false);
  });

  it('sends with Ctrl+Enter', async () => {
    const api = setup();
    await screen.findByLabelText('URL');
    await userEvent.keyboard('{Control>}{Enter}{/Control}');
    await waitFor(() => {
      expect(api.calls.some((c) => c.path.endsWith('/send'))).toBe(true);
    });
  });

  it('saves with the full definition and clears the unsaved indicator', async () => {
    const api = setup();
    await userEvent.type(await screen.findByLabelText('URL'), '/x');
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => {
      expect(screen.queryByText('Unsaved changes')).not.toBeInTheDocument();
    });
    const put = api.calls.find((c) => c.method === 'PUT');
    expect(put?.body).toMatchObject({
      url: '{{baseUrl}}/items/x',
      protocol: 'rest',
      authMode: 'inherit',
    });
    expect(put?.body).not.toHaveProperty('id');
  });

  it('warns about variables the environment does not define', async () => {
    setup();
    const url = await screen.findByLabelText('URL');
    await userEvent.type(url, '/{{{{nope}}');
    expect(
      await screen.findByText(/Not defined in the selected environment: nope/),
    ).toBeInTheDocument();
  });

  it('shows which folder auth is inherited', async () => {
    setup();
    await screen.findByLabelText('URL');
    await userEvent.click(screen.getByRole('tab', { name: 'Auth' }));
    expect(await screen.findByText(/Inherited from folder/)).toHaveTextContent('API');
    expect(screen.getByText(/Inherited from folder/)).toHaveTextContent('Testbed bearer');
  });

  it('is read-only for viewers', async () => {
    setup('viewer');
    expect(await screen.findByText(/viewer role/)).toBeInTheDocument();
    expect(screen.getByLabelText('URL')).toHaveAttribute('readonly');
    expect(screen.getByRole('button', { name: 'Send' })).toBeDisabled();
    expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument();
  });
});
