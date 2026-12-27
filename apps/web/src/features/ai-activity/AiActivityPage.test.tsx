import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Route, Routes } from 'react-router';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { McpActivity } from '../../api/types';
import { must } from '../../test/must';
import { renderApp, routeFetch } from '../../test/utils';
import { AiActivityPage } from './AiActivityPage';

function activity(id: number, over: Partial<McpActivity> = {}): McpActivity {
  return {
    id,
    userId: 1,
    tool: 'create_requests',
    action: 'create',
    status: 'done',
    summary: `Added "Request ${String(id)}" to "Orders"`,
    client: 'claude-code/2.1.0',
    durationMs: 12,
    createdAt: '2026-12-26T10:00:00Z',
    ...over,
  };
}

/** Serves the log; `details` is keyed by activity id and may lack fields, as the API leaves out empty ones. */
function setup(
  list: () => McpActivity[],
  details: Record<number, unknown> = {},
  total = () => list().length,
) {
  const asked: string[] = [];
  const api = routeFetch({
    'GET /workspaces/1/mcp-activities': (_, url) => {
      asked.push(url.search);
      return { items: list(), total: total(), page: 1, pageSize: 50 };
    },
    'GET /workspaces/1/collections': () => ({
      collections: [],
      requests: [{ id: 7, collectionId: 1, name: 'List', method: 'GET', protocol: 'rest' }],
    }),
    'GET /workspaces/1/flows': () => ({ items: [{ id: 5, name: 'Checkout' }] }),
    ...Object.fromEntries(
      Object.entries(details).map(([id, detail]) => [
        `GET /workspaces/1/mcp-activities/${id}`,
        () => ({ ...list().find((a) => a.id === Number(id)), detail }),
      ]),
    ),
  });
  renderApp(
    <Routes>
      <Route path="/w/:workspaceId/ai-activity" element={<AiActivityPage />} />
      <Route path="/w/:workspaceId/r/:requestId" element={<p>request page</p>} />
      <Route path="/w/:workspaceId/flows/:flowId" element={<p>automation test page</p>} />
    </Routes>,
    '/w/1/ai-activity',
  );
  return { ...api, asked };
}

const row = async (name: RegExp) => screen.findByRole('button', { name });

afterEach(() => {
  vi.useRealTimers();
});

describe('AiActivityPage', () => {
  it('lists what the AI did, with the result of each call', async () => {
    setup(() => [
      activity(10, { status: 'interrupted', summary: 'Started to add requests', durationMs: null }),
      activity(9, { status: 'started', summary: 'Started to delete requests', durationMs: null }),
      activity(8, { status: 'failed', summary: 'Tried to list the requests' }),
      activity(7, { status: 'refused', action: 'unknown', tool: 'send_request', summary: 'Tried' }),
      activity(6, { status: 'unchanged', summary: 'Added nothing' }),
      activity(5, { action: 'delete', summary: 'Deleted "Old"' }),
      activity(4, { action: 'update', summary: 'Changed the request "List": headers' }),
      activity(3, { action: 'read', summary: 'Listed 3 requests', client: '' }),
      activity(2),
    ]);
    const rows = within(await screen.findByRole('list', { name: 'AI activity' })).getAllByRole(
      'listitem',
    );
    expect(rows.map((r) => within(r).getByRole('button').textContent)).toEqual([
      expect.stringContaining('Interrupted'),
      expect.stringContaining('Running'),
      expect.stringContaining('Failed'),
      expect.stringContaining('Refused'),
      expect.stringContaining('No change'),
      expect.stringContaining('Deleted'),
      expect.stringContaining('Changed'),
      expect.stringContaining('Read'),
      expect.stringContaining('Added'),
    ]);
    expect(must(rows[8])).toHaveTextContent('claude-code/2.1.0 · create_requests · 12 ms');
    expect(must(rows[7])).toHaveTextContent('Unknown AI tool');
    expect(must(rows[0])).not.toHaveTextContent('ms');
  });

  it('shows the values before and after a change', async () => {
    setup(() => [activity(1, { action: 'update', summary: 'Changed the request "List"' })], {
      1: {
        items: [
          {
            type: 'request',
            id: 7,
            name: 'List',
            method: 'GET',
            url: 'https://example.test/orders',
            outcome: 'updated',
            changes: [
              { field: 'body', before: '{"a":1}', after: '{"a":2}' },
              { field: 'params', after: 'page: 1' },
              {
                field: 'headers',
                before: 'Authorization: [[hidden]]',
                after: 'Authorization: [[hidden]]',
                hidden: true,
              },
            ],
          },
        ],
        warnings: ['"List" holds a credential as plain text.'],
      },
    });
    const button = await row(/Changed the request/);
    expect(button).toHaveAttribute('aria-expanded', 'false');
    await userEvent.click(button);
    const item = await screen.findByRole('region', { name: 'List' });
    const cells = (field: string) =>
      within(must(within(item).getByRole('rowheader', { name: field }).closest('tr')))
        .getAllByRole('cell')
        .map((c) => c.textContent);
    expect(cells('body')).toEqual(['{"a":1}', '{"a":2}']);
    expect(cells('params')).toEqual(['empty', 'page: 1']);
    expect(cells('headers')).toEqual([expect.stringContaining('part that is not shown')]);
    expect(screen.getByText('"List" holds a credential as plain text.')).toBeInTheDocument();

    await userEvent.click(await within(item).findByRole('link', { name: 'Open request' }));
    expect(screen.getByText('request page')).toBeInTheDocument();
  });

  it('links to automation tests that still exist', async () => {
    const item = (id: number, name: string) => ({ type: 'flow', id, name, outcome: 'created' });
    setup(() => [activity(1, { tool: 'create_automation_test', summary: 'Created tests' })], {
      1: { items: [item(5, 'Checkout'), item(6, 'Gone')] },
    });
    await userEvent.click(await row(/Created tests/));
    const made = await screen.findByRole('region', { name: 'Checkout' });
    expect(made).toHaveTextContent('Automation test Checkout');
    const link = await within(made).findByRole('link', { name: 'Open automation test' });
    const gone = screen.getByRole('region', { name: 'Gone' });
    expect(within(gone).queryByRole('link')).not.toBeInTheDocument();
    await userEvent.click(link);
    expect(screen.getByText('automation test page')).toBeInTheDocument();
  });

  it('shows what was deleted and why a call was refused', async () => {
    setup(
      () => [
        activity(3, { action: 'delete', summary: 'Deleted "Old"' }),
        activity(2, { action: 'delete', status: 'refused', summary: 'Tried to delete "Other"' }),
        activity(1, { status: 'unchanged', summary: 'Added nothing' }),
      ],
      {
        3: {
          items: [
            {
              type: 'request',
              id: 99,
              name: 'Old',
              method: 'POST',
              outcome: 'deleted',
              changes: [{ field: 'body', before: '{"x":1}' }],
            },
          ],
        },
        2: { error: 'request 5 is named "List"' },
        1: {
          items: [
            { type: 'request', id: 7, name: 'Copy', outcome: 'skipped', reason: 'It exists.' },
          ],
          shortened: true,
        },
      },
    );
    await userEvent.click(await row(/Deleted "Old"/));
    const old = await screen.findByRole('region', { name: 'Old' });
    expect(within(old).getByText('Value that was deleted')).toBeInTheDocument();
    expect(within(old).getByText('{"x":1}')).toBeInTheDocument();
    expect(within(old).queryByRole('link')).not.toBeInTheDocument();

    await userEvent.click(await row(/Tried to delete/));
    expect(await screen.findByText('request 5 is named "List"')).toBeInTheDocument();
    expect(screen.getByText('Nothing was changed.')).toBeInTheDocument();

    await userEvent.click(await row(/Added nothing/));
    const copy = await screen.findByRole('region', { name: 'Copy' });
    expect(within(copy).getByText('It exists.')).toBeInTheDocument();
    expect(
      await within(copy).findByRole('link', { name: 'Open the existing request' }),
    ).toBeInTheDocument();
    expect(screen.getByText(/too large to keep all of it/)).toBeInTheDocument();
  });

  it('filters and pages', async () => {
    const { asked } = setup(
      () => [activity(1)],
      {},
      () => 120,
    );
    await row(/Request 1/);
    expect(screen.getByText('1–50 of 120')).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Next ›' }));
    await waitFor(() => {
      expect(asked.at(-1)).toContain('page=2');
    });
    await userEvent.selectOptions(screen.getByLabelText('Show'), 'Changes only');
    await waitFor(() => {
      expect(asked.at(-1)).toContain('filter=changes');
    });
    expect(asked.at(-1)).toContain('page=1');
  });

  it('says how to connect an AI when there is nothing yet, but not for an empty filter', async () => {
    setup(() => []);
    expect(await screen.findByText('No AI activity yet')).toBeInTheDocument();
    expect(screen.getByText(/claude mcp add/)).toHaveTextContent(
      `bichon-test ${window.location.origin}/api/mcp`,
    );
    await userEvent.selectOptions(screen.getByLabelText('Show'), 'Refused or failed');
    expect(await screen.findByText('Nothing here')).toBeInTheDocument();
  });

  it('updates by itself and refreshes the collections when the AI did something', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    let log = [activity(1)];
    const { calls } = setup(() => log, {
      1: { items: [{ type: 'request', id: 7, name: 'List', outcome: 'created' }] },
    });
    // The details look at the collections to link to requests that still exist.
    await user.click(await row(/Request 1/));
    await screen.findByRole('link', { name: 'Open request' });
    const trees = () => calls.filter((c) => c.path.endsWith('/collections')).length;

    const quiet = trees();
    await act(() => vi.advanceTimersByTimeAsync(5000));
    expect(trees()).toBe(quiet);

    log = [activity(2, { status: 'started', summary: 'Started to add requests' }), activity(1)];
    await act(() => vi.advanceTimersByTimeAsync(5000));
    expect(await row(/Started to add requests/)).toBeInTheDocument();
    const started = trees();
    // Only when the call has ended are its changes there.
    log = [activity(2), activity(1)];
    await act(() => vi.advanceTimersByTimeAsync(5000));
    expect(await row(/Request 2/)).toBeInTheDocument();
    await waitFor(() => {
      expect(trees()).toBeGreaterThan(started);
    });
  });
});
