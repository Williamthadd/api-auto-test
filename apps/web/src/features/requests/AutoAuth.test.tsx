import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Route, Routes } from 'react-router';
import { beforeEach, describe, expect, it } from 'vitest';
import type { AuthProfile, RequestSpec } from '../../api/types';
import { useWorkspaceUI } from '../../store/workspace-ui';
import { renderApp, routeFetch } from '../../test/utils';
import { RequestPage } from './RequestPage';
import { newRequestSpec } from './requestSpec';

const profile = (id: number, name: string, type: AuthProfile['type']): AuthProfile => ({
  id,
  name,
  type,
  config: {},
  secrets: {},
  createdAt: '',
  updatedAt: '',
});

const TOKEN_CURL = `curl 'https://sso.example.test/realms/demo/protocol/openid-connect/token' \\
  --data-urlencode 'client_id=web-client' \\
  --data-urlencode 'grant_type=password' \\
  --data-urlencode 'username=tester@example.test' \\
  --data-urlencode 'password=not-a-real-password'`;

beforeEach(() => {
  localStorage.clear();
  useWorkspaceUI.setState({ drafts: {}, lastSend: {}, openTabs: {}, environmentByWorkspace: {} });
});

function setup(over: Partial<RequestSpec> = {}) {
  const stored = {
    ...newRequestSpec('Dealer list'),
    url: 'https://api.example.test/dealers',
    ...over,
    id: 4,
    collectionId: 2,
    sortOrder: 0,
    createdAt: '',
    updatedAt: '',
  };
  let profiles = [profile(3, 'Static bearer', 'bearer'), profile(7, 'CCMS dev', 'oauth2_password')];
  const api = routeFetch({
    'GET /me': () => ({ user: { id: 1 }, workspaces: [{ id: 1, name: 'W', role: 'editor' }] }),
    'GET /workspaces/1/requests/4': () => stored,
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
      requests: [],
    }),
    'GET /workspaces/1/environments': () => ({ items: [] }),
    'GET /workspaces/1/auth-profiles': () => ({ items: profiles }),
    'POST /workspaces/1/auth-profiles': (body) => {
      const b = body as {
        name: string;
        type: AuthProfile['type'];
        config: Record<string, unknown>;
      };
      const created = {
        ...profile(9, b.name, b.type),
        config: b.config,
        secrets: { password: { hasValue: true } },
      };
      profiles = [...profiles, created];
      return created;
    },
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

async function openTab(name: string) {
  const user = userEvent.setup();
  await user.click(await screen.findByRole('tab', { name: new RegExp(`^${name}`) }));
  return user;
}

describe('Auto-Auth on a request', () => {
  it('creates a client from the token cURL and uses it for the request', async () => {
    const api = setup();
    const user = await openTab('Auth');
    const section = await screen.findByRole('region', { name: 'Auto-Auth' });
    const select = within(section).getByLabelText('Auto-Auth client');
    // Only clients that log in by themselves are offered.
    await waitFor(() => {
      expect(
        within(select)
          .getAllByRole('option')
          .map((o) => o.textContent),
      ).toEqual(['Off', 'CCMS dev']);
    });

    await user.click(within(section).getByRole('button', { name: 'New client…' }));
    const dialog = screen.getByRole('dialog', { name: 'New Auto-Auth client' });
    await user.click(within(dialog).getByLabelText('Token request as cURL'));
    await user.paste(TOKEN_CURL);
    await user.click(within(dialog).getByRole('button', { name: 'Fill in from cURL' }));
    expect(within(dialog).getByLabelText('Client ID')).toHaveValue('web-client');
    expect(within(dialog).getByLabelText('Username')).toHaveValue('tester@example.test');
    expect(within(dialog).getByLabelText('Password')).toHaveValue('not-a-real-password');
    await user.click(within(dialog).getByRole('button', { name: 'Create client' }));

    await waitFor(() => {
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    });
    expect(api.calls.find((c) => c.method === 'POST')?.body).toEqual({
      name: 'web-client · tester@example.test',
      type: 'oauth2_password',
      config: {
        tokenUrl: 'https://sso.example.test/realms/demo/protocol/openid-connect/token',
        clientId: 'web-client',
        clientAuth: 'body',
        username: 'tester@example.test',
      },
      secrets: { password: 'not-a-real-password' },
    });
    expect(within(section).getByLabelText('Auto-Auth client')).toHaveValue('9');
    expect(section).toHaveTextContent('Authorization: Bearer ‹token›');

    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => {
      expect(api.calls.find((c) => c.method === 'PUT')?.body).toMatchObject({
        authMode: 'profile',
        authProfileId: 9,
      });
    });
  });

  it('turns Auto-Auth off, back to the folder auth', async () => {
    setup({ authMode: 'profile', authProfileId: 7 });
    const user = await openTab('Auth');
    const select = await screen.findByLabelText('Auto-Auth client');
    await waitFor(() => {
      expect(select).toHaveValue('7');
    });
    await user.selectOptions(select, '');
    expect(useWorkspaceUI.getState().drafts[4]).toMatchObject({
      authMode: 'inherit',
      authProfileId: null,
    });
  });

  it('shows the added header and removes a manual Bearer header on request', async () => {
    setup({
      authMode: 'profile',
      authProfileId: 7,
      headers: [
        { key: 'Authorization', value: 'Bearer pasted-by-hand', enabled: true },
        { key: 'Accept', value: 'application/json', enabled: true },
      ],
    });
    const user = await openTab('Headers');
    const note = await screen.findByText(/is added by Auto-Auth/);
    expect(note).toHaveTextContent(
      'Authorization: Bearer ‹token› is added by Auto-Auth “CCMS dev”',
    );
    expect(note).toHaveTextContent(/Auto-Auth replaces/);
    await user.click(screen.getByRole('button', { name: 'Remove the manual header' }));
    expect(useWorkspaceUI.getState().drafts[4]?.headers).toEqual([
      { key: 'Accept', value: 'application/json', enabled: true },
    ]);
    expect(screen.queryByText(/Auto-Auth replaces/)).not.toBeInTheDocument();
  });
});
