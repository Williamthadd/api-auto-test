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

function setup(opts: { slowRefetch?: boolean } = {}) {
  let items: AuthProfile[] = [existing];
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
});
