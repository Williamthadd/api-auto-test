import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Route, Routes } from 'react-router';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Collection } from '../../api/types';
import { useWorkspaceUI } from '../../store/workspace-ui';
import { renderApp, routeFetch } from '../../test/utils';
import { newRequestSpec } from '../requests/requestSpec';
import { ImportDialog } from './ImportDialog';

const folder = (id: number, name: string, parentId: number | null = null): Collection => ({
  id,
  parentId,
  sortOrder: 0,
  name,
  authProfileId: null,
  hooksScript: null,
  createdAt: '',
  updatedAt: '',
});

const created = (body: unknown) => ({
  ...newRequestSpec('x'),
  ...(body as object),
  id: 11,
  sortOrder: 0,
  createdAt: '',
  updatedAt: '',
});

const stored = {
  ...newRequestSpec('Existing'),
  id: 4,
  collectionId: 2,
  sortOrder: 0,
  method: 'GET',
  url: '{{baseUrl}}/old',
  checks: [{ type: 'status_in', statuses: [200] }],
  authMode: 'none' as const,
  createdAt: '',
  updatedAt: '',
};

beforeEach(() => {
  useWorkspaceUI.setState({ drafts: {} });
});

function setup(
  collections: Collection[],
  props: { collectionId?: number; replace?: { id: number; name: string } } = {},
) {
  const api = routeFetch({
    'GET /workspaces/1/collections': () => ({ collections, requests: [] }),
    'POST /workspaces/1/collections': () => folder(7, 'Imported'),
    'POST /workspaces/1/requests': created,
    'GET /workspaces/1/requests/4': () => stored,
    'PUT /workspaces/1/requests/4': (body) => ({ ...stored, ...(body as object) }),
  });
  const onClose = vi.fn();
  renderApp(
    <Routes>
      <Route
        path="/w/:workspaceId"
        element={<ImportDialog workspaceId={1} onClose={onClose} {...props} />}
      />
      <Route path="/w/:workspaceId/r/:requestId" element={<p>request page</p>} />
    </Routes>,
    '/w/1',
  );
  return { api, onClose };
}

const COMMAND = `curl 'https://api.test/v1/items' -H 'Content-Type: application/json' --data-raw '{"name":"a"}'`;

async function pasteCommand(text: string) {
  const user = userEvent.setup();
  await user.click(screen.getByLabelText('cURL command'));
  await user.paste(text);
  return user;
}

describe('ImportDialog', () => {
  it('previews a command and creates the request in the chosen folder', async () => {
    const { api, onClose } = setup([folder(2, 'API'), folder(5, 'Users', 2)]);
    const user = await pasteCommand(COMMAND);

    const preview = screen.getByRole('region', { name: 'Import preview' });
    expect(preview).toHaveTextContent('POST https://api.test/v1/items');
    expect(preview).toHaveTextContent('1 header · 0 cookies · JSON body');
    expect(screen.getByLabelText('Request name')).toHaveValue('POST /v1/items');

    const select = await screen.findByRole('option', { name: 'API / Users' });
    await user.selectOptions(screen.getByLabelText('Folder'), select);
    await user.clear(screen.getByLabelText('Request name'));
    await user.type(screen.getByLabelText('Request name'), 'Create item');
    await user.click(screen.getByRole('button', { name: 'Import' }));

    expect(await screen.findByText('request page')).toBeInTheDocument();
    expect(onClose).toHaveBeenCalled();
    const post = api.calls.find((c) => c.method === 'POST' && c.path.endsWith('/requests'));
    expect(post?.body).toMatchObject({
      collectionId: 5,
      name: 'Create item',
      protocol: 'rest',
      method: 'POST',
      url: 'https://api.test/v1/items',
      headers: [{ key: 'Content-Type', value: 'application/json', enabled: true }],
      bodyType: 'json',
      body: '{"name":"a"}',
      authMode: 'inherit',
    });
  });

  it('creates an "Imported" folder when the workspace has none', async () => {
    const { api } = setup([]);
    const user = await pasteCommand('curl https://api.test/ping');
    expect(screen.getByLabelText('Folder')).toHaveValue('new');
    await user.click(screen.getByRole('button', { name: 'Import' }));

    await waitFor(() => {
      expect(api.calls.some((c) => c.path.endsWith('/requests'))).toBe(true);
    });
    expect(
      api.calls.find((c) => c.path.endsWith('/collections') && c.method === 'POST')?.body,
    ).toMatchObject({ parentId: null, name: 'Imported' });
    expect(api.calls.find((c) => c.path.endsWith('/requests'))?.body).toMatchObject({
      collectionId: 7,
      name: 'GET /ping',
    });
  });

  it('explains what cannot be imported and shows warnings', async () => {
    setup([folder(2, 'API')]);
    const user = await pasteCommand('curl -X TRACE https://api.test');
    expect(screen.getByRole('alert')).toHaveTextContent('The method TRACE is not supported');
    expect(screen.getByRole('button', { name: 'Import' })).toBeDisabled();

    await user.clear(screen.getByLabelText('cURL command'));
    await user.paste('curl https://api.test -H "Authorization: Bearer t"');
    expect(screen.getByRole('status')).toHaveTextContent(
      /plain text in this request \(Authorization\)/,
    );
    expect(screen.getByRole('button', { name: 'Import' })).toBeEnabled();
  });

  it('starts in the folder it was opened from', async () => {
    setup([folder(2, 'API'), folder(5, 'Users', 2)], { collectionId: 5 });
    await pasteCommand('curl https://api.test/ping');
    await waitFor(() => {
      expect(screen.getByLabelText('Folder')).toHaveValue('5');
    });
  });

  it('replaces the setup of an existing request and keeps its name, checks and auth', async () => {
    useWorkspaceUI.setState({ drafts: { 4: { ...newRequestSpec('Existing'), url: 'x' } } });
    const { api } = setup([folder(2, 'API')], { replace: { id: 4, name: 'Existing' } });
    expect(
      screen.getByRole('dialog', { name: 'Replace “Existing” with cURL' }),
    ).toBeInTheDocument();
    expect(screen.getByText(/unsaved changes\. Replacing it discards them/)).toBeInTheDocument();
    const user = await pasteCommand(COMMAND);
    expect(screen.queryByLabelText('Folder')).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Replace' }));

    expect(await screen.findByText('request page')).toBeInTheDocument();
    expect(api.calls.find((c) => c.method === 'PUT')?.body).toMatchObject({
      name: 'Existing',
      method: 'POST',
      url: 'https://api.test/v1/items',
      bodyType: 'json',
      body: '{"name":"a"}',
      checks: [{ type: 'status_in', statuses: [200] }],
      authMode: 'none',
    });
    expect(api.calls.some((c) => c.method === 'POST' && c.path.endsWith('/requests'))).toBe(false);
    expect(useWorkspaceUI.getState().drafts).toEqual({});
  });
});
