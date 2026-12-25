import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Route, Routes } from 'react-router';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { FileScript, StoredRequest } from '../../api/types';
import { useWorkspaceUI } from '../../store/workspace-ui';
import { debugResult } from '../../test/fileBody';
import { must } from '../../test/must';
import { jsonResponse, renderApp, routeFetch } from '../../test/utils';
import { RequestPage } from '../requests/RequestPage';
import { newRequestSpec } from '../requests/requestSpec';
import { runScript, type ScriptInput, type ScriptResult } from './sandbox/runScript';
import { closeFileSession, useFileBody } from './session';

// The sandbox needs a real browser; runner.test.ts covers what runs in it.
vi.mock('./sandbox/runScript', () => ({ runScript: vi.fn() }));
// Monaco does not run in jsdom.
vi.mock('../../components/MonacoEditor', () => Promise.reject(new Error('not in tests')));

const script: FileScript = { language: 'python', source: 'def transform(rows, ctx): ...' };

const item = (label: string, body: unknown) => ({ label, body: JSON.stringify(body) });
const made = (over: Partial<ScriptResult> = {}): ScriptResult => ({
  items: [item('Ana', { n: 1 }), item('Budi', { n: 2 }), item('Citra', { note: '{{apiKey}}' })],
  skipped: [{ label: 'row 5', reason: 'no email' }],
  output: '',
  warnings: [],
  ...over,
});

beforeEach(() => {
  localStorage.clear();
  closeFileSession(4);
  useWorkspaceUI.setState({
    drafts: {},
    lastSend: {},
    openTabs: {},
    environmentByWorkspace: { '1': 9 },
  });
  vi.mocked(runScript).mockReset().mockResolvedValue(made());
});

interface SendBody {
  environmentId: number;
  literalBody: boolean;
  request: { body: string; bodyType: string; method: string; fileScript: unknown };
}

function setup({
  over = {},
  role = 'editor',
  send = () => debugResult(200),
}: {
  over?: Partial<StoredRequest>;
  role?: string;
  send?: (body: SendBody) => unknown;
} = {}) {
  const stored = {
    ...newRequestSpec('Import shifts'),
    id: 4,
    collectionId: 2,
    sortOrder: 0,
    method: 'POST',
    url: '{{baseUrl}}/shifts',
    fileScript: script,
    createdAt: '',
    updatedAt: '',
    ...over,
  };
  const api = routeFetch({
    'GET /me': () => ({ user: { id: 1 }, workspaces: [{ id: 1, name: 'W', role }] }),
    'GET /workspaces/1/requests/4': () => stored,
    'GET /workspaces/1/collections': () => ({ collections: [], requests: [] }),
    'GET /workspaces/1/environments': () => ({
      items: [
        {
          id: 9,
          name: 'Local',
          variables: [{ key: 'baseUrl', value: 'http://127.0.0.1:8090', isSecret: false }],
        },
      ],
    }),
    'GET /workspaces/1/auth-profiles': () => ({ items: [] }),
    'POST /workspaces/1/requests/4/send': (body) => send(body as SendBody),
    'PUT /workspaces/1/requests/4': (body) => ({ ...stored, ...(body as object) }),
  });
  renderApp(
    <Routes>
      <Route path="/w/:workspaceId/r/:requestId" element={<RequestPage mode="edit" />} />
      <Route path="/w/:workspaceId/r/:requestId/file" element={<RequestPage mode="file" />} />
    </Routes>,
    '/w/1/r/4/file',
  );
  const sent = () =>
    api.calls.filter((c) => c.path.endsWith('/send')).map((c) => c.body as SendBody);
  return { ...api, sent, stored };
}

const CSV = 'email,n\nana@example.test,1\nbudi@example.test,2\n';
const button = (name: string | RegExp) => screen.getByRole('button', { name });

async function upload(content = CSV, name = 'shifts.csv') {
  await userEvent.upload(
    await screen.findByLabelText('Spreadsheet file'),
    new File([content], name),
    {
      applyAccept: false,
    },
  );
}

async function uploadAndGenerate() {
  await upload();
  await screen.findByRole('table', { name: 'Rows of the file' });
  await userEvent.click(button('Generate requests'));
  await screen.findByRole('list', { name: 'Generated requests' });
}

const list = () => within(screen.getByRole('list', { name: 'Generated requests' }));
const badges = () =>
  list()
    .getAllByRole('button')
    .map((b) => must(b.lastElementChild).textContent);

describe('FileBodyPanel', () => {
  it('reads the file, runs the script on its rows, and sends nothing by itself', async () => {
    const api = setup();
    expect(await screen.findByText('Choose a file first.')).toBeInTheDocument();
    expect(button('Generate requests')).toBeDisabled();

    await upload();
    const table = await screen.findByRole('table', { name: 'Rows of the file' });
    expect(
      within(table)
        .getAllByRole('row')
        .map((r) => r.textContent),
    ).toEqual(['_rowemailn', '2ana@example.test1', '3budi@example.test2']);

    await userEvent.click(button('Generate requests'));
    await screen.findByRole('list', { name: 'Generated requests' });
    const input = must(vi.mocked(runScript).mock.calls[0])[0] satisfies ScriptInput;
    expect(input).toMatchObject({ ...script, fileName: 'shifts.csv', sheet: '' });
    expect(input.table.rows).toHaveLength(2);
    expect(badges()).toEqual(['Not sent', 'Not sent', 'Not sent']);
    expect(screen.getByLabelText('JSON body')).toHaveTextContent('{ "n": 1 }');
    expect(screen.getByRole('list', { name: 'Skipped' })).toHaveTextContent('row 5 — no email');
    expect(api.sent()).toEqual([]);
  });

  it('asks first, then sends each body once and exactly as it is', async () => {
    const api = setup();
    await uploadAndGenerate();
    await userEvent.click(button('Send 3 requests'));
    const dialog = within(screen.getByRole('dialog'));
    // The real address, to notice the wrong server in time.
    expect(dialog.getByText('http://127.0.0.1:8090/shifts')).toBeInTheDocument();
    expect(dialog.getByText('Local')).toBeInTheDocument();
    expect(api.sent()).toEqual([]);

    await userEvent.click(dialog.getByRole('button', { name: 'Send 3 requests' }));
    await waitFor(() => {
      expect(badges()).toEqual(['200', '200', '200']);
    });
    expect(api.sent().map((s) => s.request.body)).toEqual([
      '{"n":1}',
      '{"n":2}',
      '{"note":"{{apiKey}}"}',
    ]);
    for (const s of api.sent()) {
      expect(s).toMatchObject({
        environmentId: 9,
        literalBody: true,
        request: { method: 'POST', bodyType: 'json', fileScript: null },
      });
    }
    // Nothing is left to send.
    expect(screen.queryByRole('button', { name: /^Send (the|3)/ })).not.toBeInTheDocument();
    expect(screen.getByText(/"received": true/)).toBeInTheDocument();
  });

  it('stops at the first failure, shows it, and continues with what is left', async () => {
    let broken = true;
    const api = setup({
      send: (b) =>
        broken && b.request.body === '{"n":2}'
          ? debugResult(422, { status: 'failed' })
          : debugResult(200),
    });
    await uploadAndGenerate();
    await userEvent.click(button('Send 3 requests'));
    await userEvent.click(
      within(screen.getByRole('dialog')).getByRole('button', { name: 'Send 3 requests' }),
    );
    await waitFor(() => {
      expect(badges()).toEqual(['200', '422', 'Not sent']);
    });
    expect(screen.getByRole('heading', { name: 'Budi' })).toBeInTheDocument();

    broken = false;
    await userEvent.click(button('Send the remaining 2'));
    await userEvent.click(
      within(screen.getByRole('dialog')).getByRole('button', { name: 'Send 2 requests' }),
    );
    await waitFor(() => {
      expect(badges()).toEqual(['200', '200', '200']);
    });
    // Ana was accepted the first time and is not sent again.
    expect(api.sent().map((s) => s.request.body)).toEqual([
      '{"n":1}',
      '{"n":2}',
      '{"n":2}',
      '{"note":"{{apiKey}}"}',
    ]);
  });

  it('can go on after a failure', async () => {
    const api = setup({
      send: (b) =>
        b.request.body === '{"n":1}' ? debugResult(500, { status: 'failed' }) : debugResult(200),
    });
    await uploadAndGenerate();
    await userEvent.click(screen.getByLabelText('Stop after the first failure'));
    await userEvent.click(button('Send 3 requests'));
    await userEvent.click(
      within(screen.getByRole('dialog')).getByRole('button', { name: 'Send 3 requests' }),
    );
    await waitFor(() => {
      expect(badges()).toEqual(['500', '200', '200']);
    });
    expect(api.sent()).toHaveLength(3);
  });

  it('does not offer to resend a request that may have arrived, except on its own', async () => {
    const api = setup({
      send: (b) =>
        b.request.body === '{"n":1}'
          ? debugResult(0, { status: 'failed' }, 1050)
          : debugResult(200),
    });
    await uploadAndGenerate();
    await userEvent.click(button('Send 3 requests'));
    await userEvent.click(
      within(screen.getByRole('dialog')).getByRole('button', { name: 'Send 3 requests' }),
    );
    await waitFor(() => {
      expect(badges()).toEqual(['No answer', 'Not sent', 'Not sent']);
    });
    expect(screen.getByText(/1 request got no answer and may have arrived/)).toBeInTheDocument();
    expect(button('Send the remaining 2')).toBeEnabled();

    await userEvent.click(button('Send again'));
    expect(screen.getByRole('dialog', { name: 'Send “Ana” again?' })).toBeInTheDocument();
    expect(api.sent()).toHaveLength(1);
  });

  it('stops everything when the API refuses for a reason that is not the body', async () => {
    const api = setup({
      send: () =>
        jsonResponse({ error: { code: 'forbidden', message: 'Runs are disabled.' } }, 403),
    });
    await uploadAndGenerate();
    await userEvent.click(screen.getByLabelText('Stop after the first failure'));
    await userEvent.click(button('Send 3 requests'));
    await userEvent.click(
      within(screen.getByRole('dialog')).getByRole('button', { name: 'Send 3 requests' }),
    );
    expect(await screen.findByText('Runs are disabled.')).toBeInTheDocument();
    expect(badges()).toEqual(['Could not send', 'Not sent', 'Not sent']);
    expect(api.sent()).toHaveLength(1);
  });

  it('stops after the request that is on its way', async () => {
    const answers: (() => void)[] = [];
    const api = setup({
      send: () =>
        new Promise((resolve) => {
          answers.push(() => {
            resolve(debugResult(200));
          });
        }),
    });
    await uploadAndGenerate();
    await userEvent.click(button('Send 3 requests'));
    await userEvent.click(
      within(screen.getByRole('dialog')).getByRole('button', { name: 'Send 3 requests' }),
    );
    await waitFor(() => {
      expect(answers).toHaveLength(1);
    });
    expect(screen.getByText('Sending 1 of 3…')).toBeInTheDocument();
    expect(screen.getByLabelText('Spreadsheet file')).toBeDisabled();
    await userEvent.click(button('Stop'));
    expect(button('Stopping after this request…')).toBeDisabled();
    act(() => {
      must(answers[0])();
    });
    await waitFor(() => {
      expect(badges()).toEqual(['200', 'Not sent', 'Not sent']);
    });
    expect(api.sent()).toHaveLength(1);
  });

  it('knows what was accepted when the requests are generated again', async () => {
    const api = setup();
    await uploadAndGenerate();
    await userEvent.click(button('Send only this'));
    await waitFor(() => {
      expect(badges()).toEqual(['200', 'Not sent', 'Not sent']);
    });
    await userEvent.click(button('Generate requests'));
    await waitFor(() => {
      expect(badges()).toEqual(['Sent before', 'Not sent', 'Not sent']);
    });
    expect(button('Send the remaining 2')).toBeEnabled();
    expect(api.sent()).toHaveLength(1);
  });

  it('will not send requests that no longer match the file or the script', async () => {
    setup();
    await uploadAndGenerate();
    await userEvent.type(screen.getByLabelText('File script'), '#');
    expect(
      await screen.findByText(/has changed since these requests were made/),
    ).toBeInTheDocument();
    expect(button('Send 3 requests')).toBeDisabled();
    expect(button('Send only this')).toBeDisabled();
    await userEvent.click(button('Generate requests'));
    await waitFor(() => {
      expect(button('Send 3 requests')).toBeEnabled();
    });
  });

  it('shows where a script failed', async () => {
    vi.mocked(runScript).mockResolvedValue(
      made({
        items: [],
        output: 'seen 2 rows\n',
        error: {
          message: "KeyError: 'Email'",
          line: 3,
          hint: 'the columns are email, n.',
          details: 'Traceback …',
        },
      }),
    );
    setup();
    await upload();
    await screen.findByRole('table');
    await userEvent.click(button('Generate requests'));
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent("Line 3: KeyError: 'Email'");
    expect(alert).toHaveTextContent('the columns are email, n.');
    expect(screen.getByText('seen 2 rows', { exact: false })).toBeInTheDocument();
    expect(screen.queryByRole('list', { name: 'Generated requests' })).not.toBeInTheDocument();
  });

  it('can cancel a script', async () => {
    vi.mocked(runScript).mockImplementation(
      (_, { signal, onPhase }) =>
        new Promise((_resolve, reject) => {
          onPhase?.('running');
          signal.addEventListener('abort', () => {
            reject(signal.reason as Error);
          });
        }),
    );
    setup();
    await upload();
    await screen.findByRole('table');
    await userEvent.click(button('Generate requests'));
    expect(await screen.findByText('Running the script…')).toBeInTheDocument();
    await userEvent.click(button('Cancel'));
    expect(screen.queryByText('Running the script…')).not.toBeInTheDocument();
    expect(button('Generate requests')).toBeEnabled();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('generates with Ctrl+Enter instead of sending the saved body', async () => {
    const api = setup();
    await upload();
    await screen.findByRole('table');
    await userEvent.keyboard('{Control>}{Enter}{/Control}');
    await screen.findByRole('list', { name: 'Generated requests' });
    expect(runScript).toHaveBeenCalledTimes(1);
    expect(api.sent()).toEqual([]);
  });

  it('saves the script with the request, and offers examples for the columns', async () => {
    const api = setup({ over: { fileScript: null } });
    await upload();
    await screen.findByRole('table');
    expect(screen.queryByText('Unsaved changes')).not.toBeInTheDocument();
    await userEvent.click(button('One request per row'));
    const source = screen.getByLabelText<HTMLTextAreaElement>('File script').value;
    expect(source).toContain('def transform(rows, ctx):');
    expect(source).toContain('"email": row["email"],');

    // Both languages keep what was written.
    await userEvent.selectOptions(screen.getByLabelText('Script language'), 'javascript');
    expect(screen.getByLabelText('File script')).toHaveValue('');
    await userEvent.selectOptions(screen.getByLabelText('Script language'), 'python');
    expect(screen.getByLabelText('File script')).toHaveValue(source);

    await userEvent.click(button('Save'));
    await waitFor(() => {
      expect(api.calls.find((c) => c.method === 'PUT')?.body).toMatchObject({
        fileScript: { language: 'python', source },
      });
    });
  });

  it('explains a file that cannot be used, and another header row', async () => {
    setup();
    await upload('x', 'old.xls');
    expect(await screen.findByText(/Only .xlsx and .csv files can be used/)).toBeInTheDocument();
    await upload('Report,\nemail,n\nana@example.test,1\n');
    const header = await screen.findByLabelText('Header row');
    expect(header).toHaveValue(1);
    await userEvent.clear(header);
    await userEvent.type(header, '2{Enter}');
    const table = await screen.findByRole('table');
    await waitFor(() => {
      expect(
        within(table)
          .getAllByRole('columnheader')
          .map((h) => h.textContent),
      ).toEqual(['_row', 'email', 'n']);
    });
  });

  it('sends with PATCH', async () => {
    const api = setup({ over: { method: 'PATCH' } });
    expect(await screen.findByRole('link', { name: 'From file' })).toBeInTheDocument();
    await uploadAndGenerate();
    await userEvent.click(button('Send only this'));
    await waitFor(() => {
      expect(api.sent()[0]?.request.method).toBe('PATCH');
    });
  });

  it('only sends with POST, PUT or PATCH', async () => {
    const api = setup({ over: { method: 'DELETE' } });
    await uploadAndGenerate();
    expect(button('Send 3 requests')).toBeDisabled();
    await userEvent.click(button('Use PUT'));
    expect(button('Send 3 requests')).toBeEnabled();
    await userEvent.click(button('Send only this'));
    await waitFor(() => {
      expect(api.sent()[0]?.request.method).toBe('PUT');
    });
  });

  it('lets a viewer generate but not send', async () => {
    setup({ role: 'viewer' });
    await uploadAndGenerate();
    expect(button('Send 3 requests')).toBeDisabled();
    expect(screen.getByLabelText('File script')).toHaveAttribute('readonly');
  });

  it('forgets the file when the request is closed', async () => {
    setup();
    await uploadAndGenerate();
    act(() => {
      closeFileSession(4);
    });
    expect(useFileBody.getState().sessions).toEqual({});
    expect(screen.getByText('Choose a file first.')).toBeInTheDocument();
  });
});

describe('the way to the file view', () => {
  it.each([
    ['POST', true],
    ['PUT', true],
    ['GET', false],
  ])('%s: link is shown = %s', async (method, shown) => {
    setup({ over: { method } });
    await userEvent.click(await screen.findByRole('link', { name: 'Request' }));
    await screen.findByLabelText('URL');
    const link = within(screen.getByRole('navigation', { name: 'Request view' })).queryByRole(
      'link',
      { name: 'From file' },
    );
    if (shown) expect(link).toHaveAttribute('href', '/w/1/r/4/file');
    else expect(link).not.toBeInTheDocument();
  });
});
