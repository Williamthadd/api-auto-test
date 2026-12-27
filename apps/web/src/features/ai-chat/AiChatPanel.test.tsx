import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Route, Routes } from 'react-router';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { AiConfirm } from '../../api/types';
import { must } from '../../test/must';
import { jsonResponse, renderApp, routeFetch } from '../../test/utils';
import { useWorkspaceUI } from '../../store/workspace-ui';
import { newRequestSpec } from '../requests/requestSpec';
import { AppShell } from '../shell/AppShell';
import { useAiChat } from './session';

const claude = (connected = true) => ({
  id: 'claude',
  name: 'Claude',
  methods: ['key'],
  connection: connected
    ? { provider: 'claude', method: 'key', account: '', connectedAt: '2026-12-27T08:00:00Z' }
    : null,
});

/** A response that the test writes line by line, as the server does. */
function stream() {
  let ctrl: ReadableStreamDefaultController<Uint8Array> | undefined;
  const body = new ReadableStream<Uint8Array>({
    start: (c) => {
      ctrl = c;
    },
  });
  const enc = new TextEncoder();
  return {
    response: new Response(body, { headers: { 'Content-Type': 'application/x-ndjson' } }),
    push: (...lines: unknown[]) =>
      act(async () => {
        for (const l of lines) ctrl?.enqueue(enc.encode(`${JSON.stringify(l)}\n`));
        await new Promise((r) => setTimeout(r, 0));
      }),
    end: () =>
      act(async () => {
        ctrl?.enqueue(enc.encode('{"done":true}\n'));
        ctrl?.close();
        await new Promise((r) => setTimeout(r, 0));
      }),
    breakOff: () =>
      act(async () => {
        ctrl?.close();
        await new Promise((r) => setTimeout(r, 0));
      }),
  };
}

const at = '2026-12-27T08:00:00Z';
const user = (seq: number, text: string, more = {}) => ({
  entry: { seq, kind: 'user', text, createdAt: at, ...more },
});
const assistant = (seq: number, text: string, more = {}) => ({
  entry: { seq, kind: 'assistant', text, createdAt: at, ...more },
});
const result = (seq: number, tool: string, status: string, text: string, activityId = 0) => ({
  entry: { seq, kind: 'result', tool, status, text, activityId, createdAt: at },
});

type Entry = ReturnType<typeof user>;

/** The app with a server that keeps chat 5. */
function setup({
  connected = true,
  role = 'owner',
  path = '/w/1',
  entries = [] as Entry[],
  confirm = null as AiConfirm | null,
  routes = {},
} = {}) {
  const server = {
    provider: claude(connected),
    chats: [] as unknown[],
    chat: {
      id: 5,
      title: 'Add users',
      provider: 'claude',
      model: 'claude-opus-5-6',
      busy: false,
      confirm,
      createdAt: at,
      updatedAt: at,
      entries: entries.map((e) => e.entry) as unknown[],
    },
    requests: [
      { id: 7, collectionId: 2, sortOrder: 0, name: 'List', protocol: 'rest', method: 'GET' },
    ],
  };
  const api = routeFetch({
    'GET /me': () => ({
      user: { id: 1, name: 'Dev', email: 'dev@localhost' },
      workspaces: [{ id: 1, name: 'Main', role, createdAt: '', updatedAt: '' }],
    }),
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
      requests: server.requests,
    }),
    'GET /workspaces/1/environments': () => ({ items: [] }),
    'GET /workspaces/1/flows': () => ({ items: [] }),
    'GET /ai/providers': () => ({ items: [server.provider] }),
    'GET /ai/connections/claude/models': () => ({
      items: [
        { id: 'claude-opus-5-6', name: 'Claude Opus 5.6' },
        { id: 'claude-haiku-5-5', name: 'Claude Haiku 5.5' },
      ],
    }),
    'GET /workspaces/1/ai-chats': () => ({ items: server.chats }),
    'GET /workspaces/1/ai-chats/5': () => server.chat,
    'POST /workspaces/1/ai-chats': () => {
      server.chats = [server.chat];
      return jsonResponse(server.chat, 201);
    },
    ...routes,
  });
  renderApp(
    <Routes>
      <Route path="/w/:workspaceId" element={<AppShell />}>
        <Route index element={<p>home page</p>} />
        <Route path="r/:requestId" element={<p>request page</p>} />
      </Route>
    </Routes>,
    path,
  );
  return { ...api, server };
}

const panel = () => screen.findByRole('complementary', { name: 'AI chat' });
const message = () => screen.findByLabelText('Message to the AI');
const to = (calls: { method: string; path: string }[], method: string, path: string) =>
  calls.filter((c) => c.method === method && c.path === path);

beforeEach(() => {
  localStorage.clear();
  useWorkspaceUI.setState({
    drafts: {},
    flowDrafts: {},
    openTabs: {},
    environmentByWorkspace: {},
    chatOpen: true,
    chatModel: null,
  });
  useAiChat.setState({ live: {}, problems: {}, shown: {}, typed: {} });
});

describe('AI chat', () => {
  it('opens and closes on the right, and can be resized', async () => {
    useWorkspaceUI.setState({ chatOpen: false });
    setup();
    const toggle = await screen.findByRole('button', { name: '✦ AI chat' });
    expect(toggle).toHaveAttribute('aria-expanded', 'false');
    await userEvent.click(toggle);
    const aside = await panel();
    const width = parseInt(aside.style.width);
    screen.getByRole('separator', { name: 'Resize AI chat' }).focus();
    await userEvent.keyboard('{ArrowLeft}');
    expect(parseInt(aside.style.width)).toBe(width + 16);
    await userEvent.click(within(aside).getByRole('button', { name: 'Close AI chat' }));
    expect(screen.queryByRole('complementary', { name: 'AI chat' })).not.toBeInTheDocument();
  });

  it('connects a provider with a key, and disconnects it after asking', async () => {
    const { server, calls } = setup({
      connected: false,
      routes: {
        'PUT /ai/connections/claude': (body: unknown) => {
          if ((body as { key: string }).key === 'wrong') {
            return jsonResponse(
              {
                error: {
                  code: 'validation_failed',
                  message: 'some fields are invalid',
                  fields: [{ field: 'key', message: 'was not accepted by the provider' }],
                },
              },
              400,
            );
          }
          server.provider = claude();
          return new Response(null, { status: 204 });
        },
        'DELETE /ai/connections/claude': () => {
          server.provider = claude(false);
          return new Response(null, { status: 204 });
        },
      },
    });
    const key = await screen.findByLabelText('Claude API key');
    expect(key).toHaveAttribute('type', 'password');
    await userEvent.type(key, 'wrong');
    await userEvent.click(screen.getByRole('button', { name: 'Connect' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('was not accepted');
    await userEvent.clear(key);
    await userEvent.type(key, ' sk-right ');
    await userEvent.click(screen.getByRole('button', { name: 'Connect' }));
    expect(await message()).toBeInTheDocument();
    expect(to(calls, 'PUT', '/ai/connections/claude')[1]).toMatchObject({
      body: { key: 'sk-right' },
    });

    await userEvent.click(screen.getByRole('button', { name: 'Providers' }));
    const ask = vi.spyOn(window, 'confirm').mockReturnValue(false);
    await userEvent.click(await screen.findByRole('button', { name: 'Disconnect' }));
    expect(to(calls, 'DELETE', '/ai/connections/claude')).toHaveLength(0);
    ask.mockReturnValue(true);
    await userEvent.click(screen.getByRole('button', { name: 'Disconnect' }));
    expect(await screen.findByLabelText('Claude API key')).toHaveValue('');
    ask.mockRestore();
  });

  it('starts a chat, shows the answer while it is written and what was changed', async () => {
    const answer = stream();
    const { calls, server } = setup({
      path: '/w/1/r/7',
      routes: {
        'POST /workspaces/1/ai-chats/5/messages': () => answer.response,
        'GET /workspaces/1/mcp-activities/31': () => ({
          id: 31,
          status: 'done',
          summary: 'Changed the request "List"',
          detail: {
            items: [
              {
                type: 'request',
                id: 7,
                name: 'List',
                method: 'GET',
                url: 'https://b.test/list',
                outcome: 'updated',
                changes: [
                  { field: 'url', before: 'https://a.test/list', after: 'https://b.test/list' },
                ],
              },
            ],
            warnings: ['The host changed.'],
          },
        }),
      },
    });
    const box = await message();
    await waitFor(() => {
      expect(screen.getByLabelText('Model')).toHaveValue('claude claude-opus-5-6');
    });
    expect(await screen.findByText('Open: List')).toBeInTheDocument();
    await userEvent.type(box, 'Use b.test{Enter}');
    await waitFor(() => {
      expect(to(calls, 'POST', '/workspaces/1/ai-chats/5/messages')).toHaveLength(1);
    });
    expect(to(calls, 'POST', '/workspaces/1/ai-chats')[0]).toMatchObject({
      body: { provider: 'claude', model: 'claude-opus-5-6', title: 'Use b.test' },
    });
    expect(to(calls, 'POST', '/workspaces/1/ai-chats/5/messages')[0]).toMatchObject({
      body: { text: 'Use b.test', open: { type: 'request', id: 7 } },
    });

    const log = screen.getByRole('log', { name: 'Conversation' });
    await answer.push(user(1, 'Use b.test'), { note: 'Reading it first' }, {}, { text: 'I will ' });
    expect(box).toHaveValue('');
    expect(log).toHaveTextContent('Use b.testReading it firstI will Writing…');
    await answer.push({ text: 'change it.' });
    expect(log).toHaveTextContent('I will change it.');
    expect(screen.getByRole('button', { name: '■ Stop' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Send' })).not.toBeInTheDocument();

    const trees = () => to(calls, 'GET', '/workspaces/1/collections').length;
    const before = trees();
    const entries = [
      user(1, 'Use b.test'),
      assistant(2, 'I will change it.', { notes: ['Reading it first'] }),
      result(3, 'get_request', 'done', 'Read the request "List"', 30),
      result(4, 'update_request', 'done', 'Changed the request "List"', 31),
      assistant(5, 'Done: **b.test**'),
    ];
    await answer.push(entries[1], { tool: 'get_request' });
    expect(log).toHaveTextContent('Reading a request…');
    await answer.push(entries[2]);
    expect(trees()).toBe(before);
    await answer.push({ tool: 'update_request' }, entries[3]);
    await waitFor(() => {
      expect(trees()).toBeGreaterThan(before);
    });
    const card = screen.getByRole('region', { name: 'Changed the request "List"' });
    expect(await within(card).findByText('https://a.test/list')).toBeVisible();
    expect(within(card).getByText('The host changed.')).toBeInTheDocument();
    expect(await within(card).findByRole('link', { name: 'Open request' })).toHaveAttribute(
      'href',
      '/w/1/r/7',
    );
    server.chat.entries = entries.map((e) => e.entry);
    await answer.push(entries[4]);
    await answer.end();
    expect(await screen.findByRole('button', { name: 'Send' })).toBeInTheDocument();
    expect(within(log).getAllByText('I will change it.')).toHaveLength(1);
    expect(screen.getByLabelText('Chat')).toHaveValue('5');
    expect(screen.queryByLabelText('Model')).not.toBeInTheDocument();
    expect(await screen.findByText('Claude Opus 5.6')).toBeInTheDocument();
  });

  it('deletes only after the button, and closes what is gone', async () => {
    const confirm = {
      callId: 'd1',
      items: [{ id: 7, name: 'List', method: 'GET', url: 'https://a.test/list' }],
    };
    let answer = stream();
    useAiChat.setState({ shown: { 1: 5 } });
    useWorkspaceUI.setState({
      openTabs: { '1': [7] },
      drafts: { 7: newRequestSpec('List') },
    });
    const { calls, server } = setup({
      path: '/w/1/r/7',
      entries: [user(1, 'Delete it'), assistant(2, '')],
      confirm,
      routes: { 'POST /workspaces/1/ai-chats/5/decision': () => answer.response },
    });
    const decisions = () =>
      to(calls, 'POST', '/workspaces/1/ai-chats/5/decision').map(
        (c) => (c as { body?: unknown }).body,
      );
    let card = await screen.findByRole('region', { name: 'Confirm deleting' });
    expect(card).toHaveTextContent('GETListhttps://a.test/list');
    expect(decisions()).toEqual([]);

    // Keep.
    await userEvent.click(within(card).getByRole('button', { name: 'Keep' }));
    expect(decisions()).toEqual([{ callId: 'd1', approve: false }]);
    expect(screen.queryByRole('region', { name: 'Confirm deleting' })).not.toBeInTheDocument();
    server.chat.confirm = null;
    await answer.push(result(3, 'delete_requests', 'refused', 'You said no'));
    await answer.push(assistant(4, 'I left it.'));
    server.chat.entries.push(
      result(3, 'delete_requests', 'refused', 'You said no').entry,
      assistant(4, 'I left it.').entry,
    );
    await answer.end();
    expect(screen.getByRole('region', { name: 'You said no' })).toHaveTextContent('Not done');
    expect(screen.getByText('request page')).toBeInTheDocument();
    expect(useWorkspaceUI.getState().openTabs['1']).toEqual([7]);

    // The AI asks again while it answers, and the person agrees.
    answer = stream();
    const answered = answer;
    server.chat.confirm = { ...confirm, callId: 'd2' };
    act(() => {
      useAiChat.setState({ shown: {} });
    });
    act(() => {
      useAiChat.setState({ shown: { 1: 5 } });
    });
    card = await screen.findByRole('region', { name: 'Confirm deleting' });
    await userEvent.click(within(card).getByRole('button', { name: 'Delete request' }));
    expect(decisions()[1]).toEqual({ callId: 'd2', approve: true });
    server.requests = [];
    server.chat.confirm = null;
    await answered.push(result(5, 'delete_requests', 'done', 'Deleted "List"', 0));
    expect(await screen.findByText('home page')).toBeInTheDocument();
    expect(useWorkspaceUI.getState()).toMatchObject({ openTabs: { '1': [] }, drafts: {} });
    await answered.end();
  });

  it('shows the same chat after a reload, so that a question is not missed', async () => {
    useAiChat.setState({ shown: { 1: 5 }, typed: { 1: 'secret plan' } });
    const stored = localStorage.getItem('aat.ai-chat') ?? '';
    expect(stored).not.toContain('secret plan');
    useAiChat.setState({ shown: {}, typed: {} });
    localStorage.setItem('aat.ai-chat', stored);
    await useAiChat.persist.rehydrate();
    setup({
      entries: [user(1, 'Delete it'), assistant(2, '')],
      confirm: {
        callId: 'd1',
        items: [{ id: 7, name: 'List', method: 'GET', url: 'https://a.test/list' }],
      },
    });
    expect(await screen.findByRole('region', { name: 'Confirm deleting' })).toBeInTheDocument();
  });

  it('stops the AI', async () => {
    const answer = stream();
    const { server } = setup({
      routes: { 'POST /workspaces/1/ai-chats/5/messages': () => answer.response },
    });
    const fetched = vi.mocked(fetch);
    await userEvent.type(await message(), 'Tell me');
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Send' })).toBeEnabled();
    });
    await userEvent.click(screen.getByRole('button', { name: 'Send' }));
    await answer.push(user(1, 'Tell me'), { text: 'Once upon' });
    const signal = fetched.mock.calls.find(([url]) => (url as string).endsWith('/messages'))?.[1]
      ?.signal;
    server.chat.entries = [
      user(1, 'Tell me').entry,
      assistant(2, 'Once upon', { stop: 'stopped' }).entry,
    ];
    await userEvent.click(screen.getByRole('button', { name: '■ Stop' }));
    expect(signal?.aborted).toBe(true);
    await answer.breakOff(); // a real fetch rejects by itself
    expect(await screen.findByText('Stopped.')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('keeps the message if it was not taken, and says so if the connection breaks off', async () => {
    const answer = stream();
    let first = true;
    setup({
      routes: {
        'POST /workspaces/1/ai-chats/5/messages': () => {
          if (!first) return answer.response;
          first = false;
          return jsonResponse({ error: { code: 'conflict', message: 'not connected' } }, 409);
        },
      },
    });
    const box = await message();
    await userEvent.type(box, 'Hello');
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Send' })).toBeEnabled();
    });
    await userEvent.keyboard('{Shift>}{Enter}{/Shift}{Backspace}{Enter}');
    expect(await screen.findAllByText('not connected')).not.toHaveLength(0);
    expect(box).toHaveValue('Hello');

    await userEvent.click(await screen.findByRole('button', { name: 'Send' }));
    await answer.push(user(1, 'Hello'), { text: 'Hi' });
    await answer.breakOff();
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'The connection to the app broke off.',
    );
  });

  it('shows why an answer ended, and offers other chats', async () => {
    useAiChat.setState({ shown: { 1: 5 } });
    const { server, calls } = setup({
      entries: [
        user(1, 'Use [[hidden]]', { masked: true }),
        assistant(2, '', { stop: 'error', problem: 'Claude says that there is no credit left.' }),
        user(3, 'Again'),
        assistant(4, '', { stop: 'steps' }),
        result(5, 'create_requests', 'interrupted', 'It is not known whether this was done.'),
      ],
      routes: { 'DELETE /workspaces/1/ai-chats/5': () => new Response(null, { status: 204 }) },
    });
    server.chats = [server.chat];
    expect(await screen.findByRole('alert')).toHaveTextContent('no credit left');
    expect(screen.getByText(/The AI did not get it/)).toBeInTheDocument();
    expect(screen.getByText(/Stopped after many steps/)).toBeInTheDocument();
    expect(screen.getByText('Interrupted')).toBeInTheDocument();

    const ask = vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValueOnce(true);
    await userEvent.click(screen.getByRole('button', { name: 'Delete chat' }));
    expect(to(calls, 'DELETE', '/workspaces/1/ai-chats/5')).toHaveLength(0);
    await userEvent.click(screen.getByRole('button', { name: 'Delete chat' }));
    const examples = await screen.findByRole('list', { name: 'Examples' });
    ask.mockRestore();
    const example = must(within(examples).getAllByRole('button')[0]);
    await userEvent.click(example);
    expect(await message()).toHaveValue(example.textContent);
  });

  it('warns about edits that are not saved in what the AI changed', async () => {
    useAiChat.setState({ shown: { 1: 5 } });
    useWorkspaceUI.setState({ drafts: { 7: newRequestSpec('My name') } });
    setup({
      path: '/w/1/r/7',
      entries: [user(1, 'Rename'), result(2, 'update_request', 'done', 'Changed it', 31)],
      routes: {
        'GET /workspaces/1/mcp-activities/31': () => ({
          id: 31,
          status: 'done',
          summary: 'Changed it',
          detail: { items: [{ type: 'request', id: 7, name: 'List', outcome: 'updated' }] },
        }),
      },
    });
    expect(await screen.findByText(/without your unsaved edits/)).toBeInTheDocument();
    expect(await screen.findByText(/You have unsaved edits in this request/)).toBeInTheDocument();
    const ask = vi.spyOn(window, 'confirm').mockReturnValue(true);
    await userEvent.click(screen.getByRole('button', { name: 'Discard my edits' }));
    ask.mockRestore();
    expect(useWorkspaceUI.getState().drafts).toEqual({});
    expect(screen.queryByText(/You have unsaved edits/)).not.toBeInTheDocument();
  });

  it('says that the AI cannot change anything for a viewer', async () => {
    setup({ role: 'viewer' });
    expect(await screen.findByText(/You can only look at this workspace/)).toBeInTheDocument();
  });
});
