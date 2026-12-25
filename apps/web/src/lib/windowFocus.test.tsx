import { fireEvent, screen, waitFor } from '@testing-library/react';
import { Route, Routes } from 'react-router';
import { beforeEach, expect, it } from 'vitest';
import { RequestPage } from '../features/requests/RequestPage';
import { newRequestSpec } from '../features/requests/requestSpec';
import { useWorkspaceUI } from '../store/workspace-ui';
import { jsonResponse, renderApp, routeFetch } from '../test/utils';
import { watchWindowFocus } from './windowFocus';

beforeEach(() => {
  useWorkspaceUI.setState({ drafts: {}, lastSend: {}, openTabs: {}, environmentByWorkspace: {} });
});

it('shows what changed on the server when the window gets the focus back', async () => {
  watchWindowFocus();
  let answer = () => jsonResponse({}, 500);
  const stored = (name: string) => () =>
    jsonResponse({
      ...newRequestSpec(name),
      id: 4,
      collectionId: 2,
      sortOrder: 0,
      createdAt: '',
      updatedAt: '',
    });
  const failure = (status: number, code: string) => () =>
    jsonResponse({ error: { code, message: code } }, status);
  const api = routeFetch({
    'GET /me': () => ({
      user: { id: 1, name: 'Dev', email: 'dev@localhost' },
      workspaces: [{ id: 1, name: 'Main', role: 'owner', createdAt: '', updatedAt: '' }],
    }),
    'GET /workspaces/1/collections': () => ({ collections: [], requests: [] }),
    'GET /workspaces/1/environments': () => ({ items: [] }),
    'GET /workspaces/1/auth-profiles': () => ({ items: [] }),
    'GET /workspaces/1/requests/4': () => answer(),
  });
  const loads = (path: string) => api.calls.filter((c) => c.path === path).length;

  answer = stored('List orders');
  renderApp(
    <Routes>
      <Route path="/w/:workspaceId/r/:requestId" element={<RequestPage mode="edit" />} />
    </Routes>,
    '/w/1/r/4',
  );
  const name = await screen.findByLabelText('Request name');
  expect(name).toHaveValue('List orders');

  answer = stored('Changed by an AI');
  const before = loads('/workspaces/1/collections');
  fireEvent.focus(window);
  await waitFor(() => {
    expect(screen.getByLabelText('Request name')).toHaveValue('Changed by an AI');
  });
  expect(loads('/workspaces/1/collections')).toBe(before + 1);

  // The server is down for a moment: the request stays.
  answer = failure(500, 'internal_error');
  const loaded = loads('/workspaces/1/requests/4');
  fireEvent.focus(window);
  await waitFor(() => {
    expect(loads('/workspaces/1/requests/4')).toBe(loaded + 1);
  });
  expect(screen.getByLabelText('Request name')).toHaveValue('Changed by an AI');

  answer = failure(404, 'request not found');
  fireEvent.focus(window);
  expect(await screen.findByText(/request not found/)).toBeInTheDocument();
  expect(screen.queryByLabelText('Request name')).not.toBeInTheDocument();
});
