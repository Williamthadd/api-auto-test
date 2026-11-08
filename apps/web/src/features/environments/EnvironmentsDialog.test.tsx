import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Route, Routes } from 'react-router';
import { beforeEach, describe, expect, it } from 'vitest';
import type { Environment } from '../../api/types';
import { renderApp, routeFetch } from '../../test/utils';
import { EnvironmentsDialog } from './EnvironmentsDialog';

const env: Environment = {
  id: 7,
  name: 'Local',
  createdAt: '',
  updatedAt: '',
  variables: [
    { key: 'baseUrl', value: 'http://127.0.0.1:8090', isSecret: false },
    { key: 'apiToken', isSecret: true, hasValue: true },
  ],
};

beforeEach(() => {
  localStorage.clear();
});

describe('EnvironmentsDialog', () => {
  function setup() {
    const api = routeFetch({
      'GET /me': () => ({ user: { id: 1 }, workspaces: [{ id: 1, name: 'W', role: 'owner' }] }),
      'GET /workspaces/1/environments': () => ({ items: [env] }),
      'PUT /workspaces/1/environments/7': (body) => ({ ...env, ...(body as object) }),
    });
    renderApp(
      <Routes>
        <Route
          path="/w/:workspaceId"
          element={<EnvironmentsDialog workspaceId={1} onClose={() => undefined} />}
        />
      </Routes>,
      '/w/1',
    );
    return api;
  }

  it('shows secrets masked and never exposes a value', async () => {
    setup();
    await userEvent.click(await screen.findByRole('button', { name: /Local/ }));
    const secret = await screen.findByLabelText('Variable 2 value');
    expect(secret).toHaveAttribute('type', 'password');
    expect(secret).toHaveValue('');
    expect(secret).toHaveAttribute('placeholder', expect.stringContaining('stored'));
    expect(screen.getByLabelText('Variable 1 value')).toHaveValue('http://127.0.0.1:8090');
  });

  it('saves without resending an untouched secret', async () => {
    const api = setup();
    await userEvent.click(await screen.findByRole('button', { name: /Local/ }));
    await userEvent.type(await screen.findByLabelText('Variable 1 value'), '/v2');
    await userEvent.click(screen.getByRole('button', { name: 'Save environment' }));

    await waitFor(() => {
      expect(api.calls.some((c) => c.method === 'PUT')).toBe(true);
    });
    const put = api.calls.find((c) => c.method === 'PUT');
    expect(put?.body).toEqual({
      name: 'Local',
      variables: [
        { key: 'baseUrl', isSecret: false, value: 'http://127.0.0.1:8090/v2' },
        { key: 'apiToken', isSecret: true, value: null },
      ],
    });
  });

  it('sends a replacement secret when one is typed', async () => {
    const api = setup();
    await userEvent.click(await screen.findByRole('button', { name: /Local/ }));
    await userEvent.type(await screen.findByLabelText('Variable 2 value'), 'rotated');
    await userEvent.click(screen.getByRole('button', { name: 'Save environment' }));
    await waitFor(() => {
      expect(api.calls.some((c) => c.method === 'PUT')).toBe(true);
    });
    const vars = (api.calls.find((c) => c.method === 'PUT')?.body as { variables: unknown[] })
      .variables;
    expect(vars[1]).toEqual({ key: 'apiToken', isSecret: true, value: 'rotated' });
  });

  it('blocks saving an invalid variable name with a message', async () => {
    const api = setup();
    await userEvent.click(await screen.findByRole('button', { name: /Local/ }));
    await userEvent.click(await screen.findByRole('button', { name: 'Add variable' }));
    await userEvent.type(screen.getByLabelText('Variable 3 name'), '1bad');
    await userEvent.type(screen.getByLabelText('Variable 3 value'), 'x');
    await userEvent.click(screen.getByRole('button', { name: 'Save environment' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Row 3');
    expect(api.calls.some((c) => c.method === 'PUT')).toBe(false);
  });
});
