import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Route, Routes } from 'react-router';
import { describe, expect, it } from 'vitest';
import type { AuthProfile } from '../../api/types';
import { renderApp, routeFetch } from '../../test/utils';
import { AuthProfilesDialog } from './AuthProfilesDialog';

const existing: AuthProfile = {
  id: 3,
  name: 'Testbed basic',
  type: 'basic',
  config: { username: 'testuser' },
  secrets: { password: { hasValue: true } },
  createdAt: '',
  updatedAt: '',
};

const oauth: AuthProfile = {
  id: 5,
  name: 'Testbed OAuth',
  type: 'oauth2_client_credentials',
  config: { tokenUrl: '{{baseUrl}}/oauth/token', clientId: 'testbed-client', clientAuth: 'body' },
  secrets: { clientSecret: { hasValue: true } },
  createdAt: '',
  updatedAt: '',
};

const testResult = {
  runId: 'R1',
  status: 'passed',
  durationMs: 40,
  request: {
    method: 'POST',
    url: 'http://127.0.0.1:8090/oauth/token',
    headers: { 'Content-Type': ['application/x-www-form-urlencoded'] },
    body: 'grant_type=client_credentials&client_id=testbed-client&client_secret=***',
    bodyTruncated: false,
  },
  response: {
    status: 200,
    proto: 'HTTP/1.1',
    headers: {},
    body: '{"access_token":"***","expires_in":3600}',
    bodyBytes: 40,
    bodyTruncated: false,
    timings: { duration: 3 },
  },
  checks: [],
  auth: [{ step: 'oauth2 client_credentials', ok: true, status: 200, expiresInSec: 3600 }],
  logs: [],
  warnings: [],
};

function setup(opts: { slowRefetch?: boolean } = {}) {
  let items: AuthProfile[] = [existing, oauth];
  let listCalls = 0;
  const api = routeFetch({
    'GET /me': () => ({ user: { id: 1 }, workspaces: [{ id: 1, name: 'W', role: 'owner' }] }),
    'GET /workspaces/1/auth-profiles': async () => {
      listCalls++;
      const snapshot = { items };
      // After the first load, make refetches slow so the form must not depend on them.
      if (opts.slowRefetch && listCalls > 1) await new Promise((r) => setTimeout(r, 300));
      return snapshot;
    },
    'POST /workspaces/1/auth-profiles': (body) => {
      const b = body as Omit<AuthProfile, 'id' | 'secrets'> & {
        secrets: Record<string, string | null>;
      };
      const created: AuthProfile = {
        id: 8,
        name: b.name,
        type: b.type,
        config: b.config,
        secrets: Object.fromEntries(
          Object.entries(b.secrets).map(([k]) => [k, { hasValue: true }]),
        ),
        createdAt: '',
        updatedAt: '',
      };
      items = [...items, created];
      return created;
    },
    'POST /workspaces/1/auth-profiles/5/test': () => testResult,
    'PUT /workspaces/1/auth-profiles/3': (body) => ({
      ...existing,
      ...(body as object),
      secrets: existing.secrets,
    }),
  });
  renderApp(
    <Routes>
      <Route
        path="/w/:workspaceId"
        element={<AuthProfilesDialog workspaceId={1} onClose={() => undefined} />}
      />
    </Routes>,
    '/w/1',
  );
  return api;
}

describe('AuthProfilesDialog', () => {
  it('shows a stored secret as masked and empty', async () => {
    setup();
    await userEvent.click(await screen.findByRole('button', { name: /Testbed basic/ }));
    const pw = await screen.findByLabelText('Password value');
    expect(pw).toHaveAttribute('type', 'password');
    expect(pw).toHaveValue('');
    expect(pw).toHaveAttribute('placeholder', expect.stringContaining('stored'));
  });

  it('updates without resending the stored secret', async () => {
    const api = setup();
    await userEvent.click(await screen.findByRole('button', { name: /Testbed basic/ }));
    const user = await screen.findByLabelText(/Username/);
    await userEvent.clear(user);
    await userEvent.type(user, 'other');
    await userEvent.click(screen.getByRole('button', { name: 'Save profile' }));
    await waitFor(() => {
      expect(api.calls.some((c) => c.method === 'PUT')).toBe(true);
    });
    const body = api.calls.find((c) => c.method === 'PUT')?.body as {
      secrets: object;
      config: object;
    };
    expect(body.secrets).toEqual({});
    expect(body.config).toMatchObject({ username: 'other' });
  });

  it('keeps showing the new profile after creating it, even when the list refetch is slow', async () => {
    const api = setup({ slowRefetch: true });
    await userEvent.click(await screen.findByRole('button', { name: 'New profile' }));
    await userEvent.type(await screen.findByLabelText('Name'), 'Fresh bearer');
    await userEvent.type(screen.getByLabelText('Token value'), 'abc123');
    await userEvent.click(screen.getByRole('button', { name: 'Create profile' }));

    // The form shows the saved profile with its secret masked as stored: it did not go blank.
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Save profile' })).toBeInTheDocument();
    });
    expect(screen.getByLabelText('Name')).toHaveValue('Fresh bearer');
    const token = screen.getByLabelText('Token value');
    expect(token).toHaveValue('');
    expect(token).toHaveAttribute('placeholder', expect.stringContaining('stored'));
    const post = api.calls.find((c) => c.method === 'POST');
    expect(post?.body).toMatchObject({
      name: 'Fresh bearer',
      type: 'bearer',
      secrets: { token: 'abc123' },
    });
  });

  it('requires the secret when creating', async () => {
    const api = setup();
    await userEvent.click(await screen.findByRole('button', { name: 'New profile' }));
    await userEvent.type(await screen.findByLabelText('Name'), 'No secret');
    await userEvent.click(screen.getByRole('button', { name: 'Create profile' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Token is required.');
    expect(api.calls.some((c) => c.method === 'POST')).toBe(false);
  });

  describe('Test auth', () => {
    it('runs the saved profile and shows the masked exchange', async () => {
      const api = setup();
      await userEvent.click(await screen.findByRole('button', { name: /Testbed OAuth/ }));
      await userEvent.click(await screen.findByRole('button', { name: 'Test auth' }));

      expect(await screen.findByText(/"access_token": "\*\*\*"/)).toBeInTheDocument();
      expect(screen.getByRole('region', { name: 'Authentication' })).toHaveTextContent(
        'token valid for 3600 s',
      );
      const call = api.calls.find((c) => c.path.endsWith('/test'));
      expect(call?.method).toBe('POST');
      expect(call?.body).toEqual({ environmentId: null });
    });

    it('is unavailable while the form has unsaved changes', async () => {
      setup();
      await userEvent.click(await screen.findByRole('button', { name: /Testbed OAuth/ }));
      await userEvent.type(await screen.findByLabelText(/Client ID/), 'x');
      expect(screen.getByRole('button', { name: 'Test auth' })).toBeDisabled();
      expect(screen.getByText(/Save your changes first/)).toBeInTheDocument();
    });

    it('explains that static credentials have nothing to acquire', async () => {
      setup();
      await userEvent.click(await screen.findByRole('button', { name: /Testbed basic/ }));
      expect(await screen.findByText(/nothing to acquire/)).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Test auth' })).not.toBeInTheDocument();
    });

    it('shows a refusal such as a blocked token URL', async () => {
      const api = routeFetch({
        'GET /me': () => ({ user: { id: 1 }, workspaces: [{ id: 1, name: 'W', role: 'owner' }] }),
        'GET /workspaces/1/auth-profiles': () => ({ items: [oauth] }),
        'POST /workspaces/1/auth-profiles/5/test': () =>
          new Response(
            JSON.stringify({
              error: {
                code: 'target_blocked',
                message: 'auth profile "Testbed OAuth": 169.254.169.254 is link-local',
              },
            }),
            { status: 403, headers: { 'Content-Type': 'application/json' } },
          ),
      });
      renderApp(
        <Routes>
          <Route
            path="/w/:workspaceId"
            element={<AuthProfilesDialog workspaceId={1} onClose={() => undefined} />}
          />
        </Routes>,
        '/w/1',
      );
      await userEvent.click(await screen.findByRole('button', { name: /Testbed OAuth/ }));
      await userEvent.click(await screen.findByRole('button', { name: 'Test auth' }));
      expect(await screen.findByRole('alert')).toHaveTextContent('169.254.169.254');
      expect(api.calls.some((c) => c.path.endsWith('/test'))).toBe(true);
    });
  });
});
