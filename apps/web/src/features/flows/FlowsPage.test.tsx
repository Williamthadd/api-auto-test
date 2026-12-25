import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Route, Routes, useLocation } from 'react-router';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Flow } from '../../api/types';
import { useWorkspaceUI } from '../../store/workspace-ui';
import { must } from '../../test/must';
import { renderApp, routeFetch } from '../../test/utils';
import { FlowsPage } from './FlowsPage';

const flow: Flow = {
  id: 7,
  name: 'Smoke',
  nodes: [],
  edges: [],
  lastRun: {
    id: 'R1',
    status: 'failed',
    queuedAt: '2026-12-25T08:00:00Z',
    startedAt: null,
    finishedAt: null,
  },
  createdAt: '2026-12-25T08:00:00Z',
  updatedAt: '2026-12-25T08:00:00Z',
};

function Where() {
  return <p>at {useLocation().pathname}</p>;
}

function open(role = 'owner', items: Flow[] = [flow]) {
  let list = items;
  const { calls } = routeFetch({
    'GET /me': () => ({ user: { id: 1 }, workspaces: [{ id: 1, name: 'Main', role }] }),
    'GET /workspaces/1/flows': () => ({ items: list }),
    'POST /workspaces/1/flows': (body) => ({ ...flow, ...(body as object), id: 8, lastRun: null }),
    'DELETE /workspaces/1/flows/7': () => {
      list = [];
      return new Response(null, { status: 204 });
    },
  });
  renderApp(
    <Routes>
      <Route path="/w/:workspaceId/flows" element={<FlowsPage />} />
      <Route path="*" element={<Where />} />
    </Routes>,
    '/w/1/flows',
  );
  return calls;
}

beforeEach(() => {
  useWorkspaceUI.setState({ flowDrafts: {} });
});

describe('FlowsPage', () => {
  it('lists the tests with their last run', async () => {
    open();
    const row = must((await screen.findByRole('link', { name: 'Smoke' })).closest('tr'));
    // A flow has no thresholds, unlike a load test.
    expect(within(row).getByText('Failed')).toBeInTheDocument();
  });

  it('creates a test and opens it', async () => {
    const calls = open('owner', []);
    expect(await screen.findByText('No automation tests yet')).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'New automation test' }));
    await userEvent.type(screen.getByLabelText('Name'), 'Login check{Enter}');
    expect(await screen.findByText('at /w/1/flows/8')).toBeInTheDocument();
    expect(must(calls.find((c) => c.method === 'POST')).body).toEqual({
      name: 'Login check',
      nodes: [],
      edges: [],
    });
  });

  it('duplicates with only the fields the API accepts', async () => {
    const calls = open();
    await userEvent.click(await screen.findByRole('button', { name: 'Actions for Smoke' }));
    await userEvent.click(screen.getByRole('menuitem', { name: 'Duplicate' }));
    expect(await screen.findByText('at /w/1/flows/8')).toBeInTheDocument();
    expect(must(calls.find((c) => c.method === 'POST')).body).toEqual({
      name: 'Smoke (copy)',
      nodes: [],
      edges: [],
    });
  });

  it('deletes after asking, together with unsaved changes', async () => {
    const confirm = vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValue(true);
    useWorkspaceUI.setState({ flowDrafts: { 7: { name: 'x', nodes: [], edges: [] } } });
    const calls = open();
    const remove = async () => {
      await userEvent.click(await screen.findByRole('button', { name: 'Actions for Smoke' }));
      await userEvent.click(screen.getByRole('menuitem', { name: 'Delete' }));
    };
    await remove();
    expect(calls.some((c) => c.method === 'DELETE')).toBe(false);
    await remove();
    await waitFor(() => {
      expect(screen.queryByRole('link', { name: 'Smoke' })).not.toBeInTheDocument();
    });
    expect(confirm).toHaveBeenCalledTimes(2);
    expect(useWorkspaceUI.getState().flowDrafts).toEqual({});
  });

  it('offers no changes to viewers', async () => {
    open('viewer');
    await screen.findByRole('link', { name: 'Smoke' });
    expect(screen.queryByRole('button', { name: 'New automation test' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Actions for/ })).not.toBeInTheDocument();
  });
});
