import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Route, Routes } from 'react-router';
import { beforeEach, describe, expect, it } from 'vitest';
import { useWorkspaceUI } from '../../store/workspace-ui';
import { renderApp, routeFetch } from '../../test/utils';
import { AppShell } from './AppShell';
import { RootRedirect, WorkspaceHome } from './WorkspaceHome';

const ws = (id: number, name: string, role = 'owner') => ({
  id,
  name,
  role,
  createdAt: '',
  updatedAt: '',
});

beforeEach(() => {
  localStorage.clear();
  useWorkspaceUI.setState({ drafts: {}, lastSend: {}, openTabs: {}, environmentByWorkspace: {} });
});

function shell(workspaces = [ws(1, 'Main'), ws(2, 'Other')], path = '/w/1') {
  routeFetch({
    'GET /me': () => ({ user: { id: 1, name: 'Dev', email: 'dev@localhost' }, workspaces }),
    'GET /workspaces/1/collections': () => ({
      collections: [
        {
          id: 2,
          parentId: null,
          sortOrder: 0,
          name: 'API',
          authProfileId: null,
          hooksScript: null,
        },
      ],
      requests: [
        {
          id: 4,
          collectionId: 2,
          sortOrder: 0,
          name: 'List items',
          protocol: 'rest',
          method: 'GET',
        },
      ],
    }),
    'GET /workspaces/1/environments': () => ({ items: [{ id: 9, name: 'Local', variables: [] }] }),
    'GET /health': () => ({
      status: 'ok',
      env: 'development',
      version: { version: 'v', go: 'g' },
      time: '',
      checks: [],
    }),
  });
  renderApp(
    <Routes>
      <Route path="/" element={<RootRedirect />} />
      <Route path="/w/:workspaceId" element={<AppShell />}>
        <Route index element={<WorkspaceHome />} />
      </Route>
    </Routes>,
    path,
  );
}

describe('AppShell', () => {
  it('renders the top bar, collections tree and an empty tab strip without looping', async () => {
    shell();
    expect(await screen.findByLabelText('Workspace')).toHaveValue('1');
    expect(screen.getByLabelText('Environment')).toBeInTheDocument();
    expect(await screen.findByText('API')).toBeInTheDocument();
    expect(await screen.findByText('List items')).toBeInTheDocument();
    expect(screen.queryByRole('tablist', { name: 'Open requests' })).not.toBeInTheDocument();
  });

  it('shows open requests as tabs and closes them', async () => {
    useWorkspaceUI.setState({ openTabs: { '1': [4] } });
    shell();
    const tab = await screen.findByRole('tab', { name: /List items/ });
    expect(tab).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Close List items' }));
    expect(screen.queryByRole('tab', { name: /List items/ })).not.toBeInTheDocument();
  });

  it('lists the environments and offers to manage them', async () => {
    shell();
    expect(await screen.findByRole('option', { name: 'Local' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Manage environments' })).toBeInTheDocument();
  });

  it('says so when the workspace does not exist for the user', async () => {
    shell([ws(2, 'Other')], '/w/1');
    expect(await screen.findByText(/Workspace not found/)).toBeInTheDocument();
  });

  it('redirects / to the first workspace', async () => {
    shell([ws(1, 'Main')], '/');
    expect(await screen.findByLabelText('Workspace')).toHaveValue('1');
  });

  it('asks a user without workspaces to create one', async () => {
    routeFetch({ 'GET /me': () => ({ user: { id: 1 }, workspaces: [] }) });
    renderApp(<RootRedirect />, '/');
    expect(await screen.findByText('Create your first workspace')).toBeInTheDocument();
  });
});
