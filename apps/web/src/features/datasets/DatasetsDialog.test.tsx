import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Route, Routes } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import { renderApp, routeFetch } from '../../test/utils';
import { DatasetsDialog } from './DatasetsDialog';

const dataset = {
  id: 4,
  name: 'accounts',
  format: 'csv',
  rowCount: 3,
  columns: ['username', 'password'],
  sizeBytes: 60,
  sha256: 'x',
  createdAt: '',
};

function setup() {
  const api = routeFetch({
    'GET /me': () => ({ user: { id: 1 }, workspaces: [{ id: 1, name: 'W', role: 'owner' }] }),
    'GET /workspaces/1/datasets': () => ({ items: [dataset] }),
    'GET /workspaces/1/datasets/4/preview': () => ({
      columns: ['username', 'password'],
      rows: [{ username: 'alice', password: 'alice-pw-1' }],
      totalRows: 3,
    }),
    'DELETE /workspaces/1/datasets/4': () => new Response(null, { status: 204 }),
  });
  renderApp(
    <Routes>
      <Route
        path="/w/:workspaceId"
        element={<DatasetsDialog workspaceId={1} onClose={() => undefined} />}
      />
    </Routes>,
    '/w/1',
  );
  return api;
}

describe('DatasetsDialog', () => {
  it('lists datasets with their rows and columns', async () => {
    setup();
    expect(await screen.findByRole('table', { name: 'Datasets' })).toHaveTextContent('accounts');
    expect(screen.getByText('username, password')).toBeInTheDocument();
  });

  it('previews the first rows', async () => {
    setup();
    await userEvent.click(await screen.findByRole('button', { name: 'Preview accounts' }));
    const preview = await screen.findByRole('table', { name: 'Dataset preview' });
    expect(preview).toHaveTextContent('alice');
    expect(screen.getByText(/First 1 of 3 rows/)).toBeInTheDocument();
  });

  it('asks before deleting', async () => {
    const api = setup();
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false);
    await userEvent.click(await screen.findByRole('button', { name: 'Delete accounts' }));
    expect(confirm).toHaveBeenCalled();
    expect(api.calls.some((c) => c.method === 'DELETE')).toBe(false);
    confirm.mockRestore();
  });
});
