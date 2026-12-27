import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { FlowSpec } from '../../api/types';
import { useWorkspaceUI } from '../../store/workspace-ui';
import { TREE_DRAG_TYPE } from '../../lib/treeDrag';
import { box, draft, editable, node, open, sent } from '../../test/flowPage';
import { must } from '../../test/must';
import { stubLayout } from '../../test/reactFlow';

beforeEach(() => {
  localStorage.clear();
  stubLayout();
  useWorkspaceUI.setState({ drafts: {}, flowDrafts: {}, lastSend: {}, environmentByWorkspace: {} });
});

function drop(item: { kind: string; id: number }) {
  const data: Record<string, string> = { [TREE_DRAG_TYPE]: JSON.stringify(item) };
  const dataTransfer = {
    types: Object.keys(data),
    getData: (type: string) => data[type] ?? '',
    dropEffect: 'none',
  };
  const canvas = screen.getByLabelText('Automation canvas');
  fireEvent.dragOver(canvas, { dataTransfer });
  fireEvent.drop(canvas, { dataTransfer, clientX: 700, clientY: 300 });
}

describe('FlowPage canvas', () => {
  it('shows the saved requests as numbered boxes and connected lines', async () => {
    open();
    expect(await box('Step 1, GET List cases')).toBeInTheDocument();
    expect(await box('Step 2, GET Case detail')).toBeInTheDocument();
    expect(await box('Line from List cases to Case detail')).toBeInTheDocument();
    expect(screen.queryByText('Unsaved changes')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
  });

  it('adds a request dropped from the sidebar and saves it', async () => {
    const calls = open();
    await box(/^Step .*List cases/);
    await editable();
    drop({ kind: 'request', id: 3 });
    expect(await box(/POST Reassign/)).toBeInTheDocument();
    expect(screen.getByText('Unsaved changes')).toBeInTheDocument();

    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => {
      expect(screen.queryByText('Unsaved changes')).not.toBeInTheDocument();
    });
    const put = must(calls.find((c) => c.method === 'PUT')).body as FlowSpec;
    // Exactly the fields the API accepts.
    expect(Object.keys(put).sort()).toEqual(['edges', 'name', 'nodes']);
    expect(put.nodes.map((n) => n.requestId)).toEqual([1, 2, 3]);
    expect(await box(/POST Reassign/)).toBeInTheDocument();
  });

  it('adds every request of a dropped folder in a chain, without WebSocket ones', async () => {
    open({ nodes: [], edges: [] });
    await screen.findByText('Drag requests from the sidebar here');
    await screen.findByLabelText('Automation canvas');
    await editable();
    drop({ kind: 'folder', id: 1 });
    expect(await box(/Step 3, POST Reassign/)).toBeInTheDocument();
    expect(draft().nodes.map((n) => n.requestId)).toEqual([1, 2, 3]);
    expect(draft().edges).toHaveLength(2);
  });

  it('refuses a WebSocket request and says why', async () => {
    open();
    await box(/^Step .*List cases/);
    await editable();
    drop({ kind: 'request', id: 4 });
    expect(await screen.findByText(/WebSocket requests cannot be steps/)).toBeInTheDocument();
    expect(useWorkspaceUI.getState().flowDrafts[7]).toBeUndefined();
  });

  it('adds several requests without a mouse, connected in the chosen order', async () => {
    open({ nodes: [], edges: [] });
    await userEvent.click(await screen.findByRole('button', { name: '+ Add request' }));
    const dialog = screen.getByRole('dialog', { name: 'Add requests' });
    expect(within(dialog).getByRole('button', { name: /Live feed/ })).toBeDisabled();
    await userEvent.type(within(dialog).getByLabelText('Search requests'), 'case');
    await userEvent.click(within(dialog).getByRole('button', { name: /Case detail/ }));
    await userEvent.click(within(dialog).getByRole('button', { name: /List cases/ }));
    await userEvent.click(within(dialog).getByRole('button', { name: 'Add 2 requests' }));
    expect(await box('Step 1, GET Case detail')).toBeInTheDocument();
    expect(await box('Step 2, GET List cases')).toBeInTheDocument();
    expect(draft().edges).toHaveLength(1);
  });

  it('shows a deleted request as such, and lets it be replaced', async () => {
    open({ nodes: [node('a', 99, 0)], edges: [] });
    fireEvent.click(await box(/Deleted request/));
    expect(await screen.findByText(/This request was deleted/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Use another request' }));
    await userEvent.click(screen.getByRole('button', { name: /Case detail/ }));
    expect(await box('Step 1, GET Case detail')).toBeInTheDocument();
    expect(must(draft().nodes[0])).toMatchObject({ id: 'a', requestId: 2 });
  });

  it('is read-only for viewers', async () => {
    open({}, 'viewer');
    fireEvent.click(await box(/^Step .*Case detail/));
    expect(await screen.findByLabelText('If this step fails')).toBeDisabled();
    expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Remove step' })).not.toBeInTheDocument();
    drop({ kind: 'request', id: 3 });
    expect(useWorkspaceUI.getState().flowDrafts[7]).toBeUndefined();
  });
});

describe('FlowPage steps', () => {
  it('changes how a step runs', async () => {
    open();
    fireEvent.click(await box(/^Step .*Case detail/));
    await userEvent.selectOptions(await screen.findByLabelText('If this step fails'), 'continue');
    const retries = screen.getByLabelText('Retries');
    await userEvent.clear(retries);
    await userEvent.type(retries, '3');
    expect(must(draft().nodes[1])).toMatchObject({ onFailure: 'continue', retries: 3 });

    // Out of range: corrected when leaving the field.
    await userEvent.clear(retries);
    await userEvent.type(retries, '99');
    await userEvent.tab();
    expect(retries).toHaveValue(10);

    await userEvent.click(screen.getByLabelText('Include this step in runs'));
    expect(await box('Off, GET Case detail')).toBeInTheDocument();
  });

  it('connects boxes from the step settings and refuses loops', async () => {
    open({ edges: [], nodes: [node('a', 1, 0), node('b', 2, 320), node('c', 3, 640)] });
    fireEvent.click(await box(/^Step .*Case detail/));
    await userEvent.selectOptions(await screen.findByLabelText('Add a line from'), '1. List cases');
    // The new line opens, because that is where values are passed.
    expect(await screen.findByRole('region', { name: 'Line settings' })).toBeInTheDocument();
    expect(draft().edges).toMatchObject([{ source: 'a', target: 'b' }]);

    fireEvent.click(await box(/^Step .*List cases/));
    const from = await screen.findByLabelText('Add a line from');
    // b already runs after a, so a cannot run after b.
    expect(within(from).queryByRole('option', { name: /Case detail/ })).not.toBeInTheDocument();
    expect(within(from).getByRole('option', { name: /Reassign/ })).toBeInTheDocument();
  });

  it('removes a step with its lines', async () => {
    open();
    fireEvent.click(await box(/^Step .*List cases/));
    await userEvent.click(await screen.findByRole('button', { name: 'Remove step' }));
    expect(draft()).toMatchObject({ nodes: [{ id: 'b' }], edges: [] });
    await userEvent.click(screen.getByRole('button', { name: 'Discard' }));
    expect(await box(/^Step .*List cases/)).toBeInTheDocument();
  });
});

describe('FlowPage values', () => {
  const openLine = async () => {
    fireEvent.click(await box(/Line from List cases/));
    await userEvent.click(await screen.findByRole('button', { name: '+ Add value' }));
  };

  it('passes a value clicked in a real response', async () => {
    const calls = open({}, 'owner', {
      'POST /workspaces/1/requests/1/send': () =>
        sent({ data: [{ caseId: 'C-1', 'last seen': 1 }, { caseId: 'C-2' }] }),
    });
    await openLine();
    await userEvent.click(screen.getByRole('button', { name: 'Choose…' }));
    const dialog = screen.getByRole('dialog', { name: 'Choose a value from “List cases”' });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Send now' }));
    await userEvent.click(
      await within(dialog).findByRole('button', { name: 'Use $.data[0].caseId: "C-1"' }),
    );
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    // The name follows the value, and can be changed.
    expect(must(draft().edges[0]).mappings).toEqual([
      { from: 'body', path: '$.data[0].caseId', to: 'query', name: 'caseId' },
    ]);
    // The request itself is not saved or changed.
    expect(calls.filter((c) => c.method !== 'GET').map((c) => c.path)).toEqual([
      '/workspaces/1/requests/1/send',
    ]);
  });

  it('offers the names that the next request already has', async () => {
    open();
    await openLine();
    const name = screen.getByLabelText('Value 1: name to set');
    const offered = () =>
      [...must(document.getElementById(must(name.getAttribute('list')))).children].map(
        (o) => (o as HTMLOptionElement).value,
      );
    await waitFor(() => {
      expect(offered()).toEqual(['expand']);
    });
    await userEvent.selectOptions(screen.getByLabelText('Value 1: set'), 'Variable');
    expect(offered()).toEqual(['baseUrl', 'caseId']);
    await userEvent.selectOptions(screen.getByLabelText('Value 1: set'), 'Body field');
    expect(await screen.findByText(/has no JSON or form body/)).toBeInTheDocument();
  });

  it('takes headers, cookies and the status code', async () => {
    useWorkspaceUI.setState({ lastSend: { 1: sent({}) } });
    open();
    await openLine();
    const from = screen.getByLabelText('Value 1: take from');
    await userEvent.selectOptions(from, 'Response header');
    await userEvent.click(screen.getByRole('button', { name: 'Choose…' }));
    await userEvent.click(await screen.findByRole('button', { name: /X-Trace/ }));
    expect(must(draft().edges[0]).mappings[0]).toMatchObject({ from: 'header', path: 'X-Trace' });

    await userEvent.selectOptions(from, 'Response cookie');
    await userEvent.click(screen.getByRole('button', { name: 'Choose…' }));
    await userEvent.click(await screen.findByRole('button', { name: 'sid' }));
    expect(must(draft().edges[0]).mappings[0]).toMatchObject({ from: 'cookie', path: 'sid' });

    await userEvent.selectOptions(from, 'Status code');
    expect(screen.queryByRole('button', { name: 'Choose…' })).not.toBeInTheDocument();
    expect(must(draft().edges[0]).mappings[0]).toMatchObject({ from: 'status', path: '' });
  });

  it('asks to check a value that an AI chose without seeing a response', async () => {
    const guess = { from: 'body', to: 'query', unverified: true } as const;
    const mappings = [
      { ...guess, path: '$.id', name: 'id' },
      { ...guess, path: '$.token', name: 'token' },
    ];
    open({ edges: [{ id: 'ab', source: 'a', target: 'b', mappings }] });
    const notice = (await screen.findByText(/An AI chose these values/)).parentElement;
    expect(must(notice)).toHaveTextContent('$.id → id');
    await userEvent.click(
      must(
        within(must(notice)).getAllByRole('button', { name: '1. List cases → 2. Case detail' })[0],
      ),
    );
    // Another name says nothing about the path; the person's word or a path of theirs does.
    await userEvent.type(await screen.findByLabelText('Value 1: name to set'), 's');
    expect(must(draft().edges[0]).mappings[0]).toMatchObject({ name: 'ids', unverified: true });
    await userEvent.click(must(screen.getAllByRole('button', { name: 'It is right' })[0]));
    await userEvent.type(screen.getByLabelText('Value 2: path in the response'), 's');
    expect(must(draft().edges[0]).mappings[0]?.unverified).toBe(false);
    expect(must(draft().edges[0]).mappings[1]).not.toHaveProperty('unverified');
    expect(screen.queryByText(/An AI chose these values/)).not.toBeInTheDocument();
    expect(screen.queryByText(/Not checked yet/)).not.toBeInTheDocument();
  });

  it('does not save an incomplete value, and says which line it is on', async () => {
    const calls = open();
    await openLine();
    fireEvent.click(await box(/^Step .*List cases/));
    await userEvent.click(screen.getByRole('button', { name: 'Save' }));
    const line = await screen.findByRole('button', { name: '1. List cases → 2. Case detail' });
    expect(calls.some((c) => c.method === 'PUT')).toBe(false);
    await userEvent.click(line);
    expect(await screen.findByRole('region', { name: 'Line settings' })).toBeInTheDocument();
  });

  it('asks before sending a request that may change data', async () => {
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false);
    const calls = open({
      nodes: [node('a', 3, 0), node('b', 2, 320)],
      edges: [{ id: 'ab', source: 'a', target: 'b', mappings: [] }],
    });
    fireEvent.click(await box(/Line from Reassign/));
    await userEvent.click(await screen.findByRole('button', { name: '+ Add value' }));
    await userEvent.click(screen.getByRole('button', { name: 'Choose…' }));
    await userEvent.click(await screen.findByRole('button', { name: 'Send now' }));
    expect(confirm).toHaveBeenCalledWith(expect.stringMatching(/POST “Reassign”.*change data/));
    expect(calls.some((c) => c.path.endsWith('/send'))).toBe(false);
  });
});
