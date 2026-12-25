import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Route, Routes } from 'react-router';
import { beforeEach, describe, expect, it } from 'vitest';
import type { Run, RunStep, RunStepDetail, StepStatus } from '../../api/types';
import { useWorkspaceUI } from '../../store/workspace-ui';
import { box, editable, flow, node, open, sent, summary } from '../../test/flowPage';
import { must } from '../../test/must';
import { stubLayout } from '../../test/reactFlow';
import { connectedSocket, FakeSocket, stubSocket } from '../../test/socket';
import { jsonResponse, renderApp, routeFetch } from '../../test/utils';
import { newRequestSpec } from '../requests/requestSpec';
import { RunPage } from '../runs/RunPage';

const RUN = '01M6WDQNRD0E05Q09886M7KB15';
const OLD = '01M6WDQNRD0E05Q09886M7KB00';

const run = (over: Partial<Run> = {}): Run => ({
  id: RUN,
  kind: 'flow',
  status: 'queued',
  requestId: null,
  flowId: 7,
  environmentId: null,
  loadProfileId: null,
  targetHost: 'x.test',
  exitCode: null,
  createdBy: 1,
  queuedAt: '2026-12-24T10:00:00.000Z',
  startedAt: null,
  finishedAt: null,
  abortRequested: false,
  logLinesDropped: 0,
  requestName: 'Smoke',
  ...over,
});
const running = run({ status: 'running', startedAt: '2026-12-24T10:00:00.100Z' });
const ended = (status: Run['status'], over: Partial<Run> = {}) =>
  run({ ...running, status, finishedAt: '2026-12-24T10:00:01.350Z', ...over });

const step = (seq: number, status: StepStatus, over: Partial<RunStep> = {}): RunStep => ({
  seq,
  nodeId: ['a', 'b'][seq] ?? '',
  name: ['List cases', 'Case detail'][seq] ?? '',
  method: 'GET',
  status,
  httpStatus: status === 'passed' ? 200 : null,
  attempts: status === 'pending' || status === 'skipped' ? 0 : 1,
  durationMs: status === 'passed' ? 120 : 0,
  ...over,
});
const detail = (s: RunStep, body: unknown, over: Partial<RunStepDetail> = {}): RunStepDetail => ({
  ...s,
  request: null,
  response: sent(body).response,
  checks: [],
  auth: [],
  inputs: [],
  warnings: [],
  ...over,
});

/** What the API knows about runs. Tests change it as the run goes on. */
function serve(initial: { run: Run; steps: RunStep[] }) {
  const state = {
    ...initial,
    details: {} as Record<string, RunStepDetail>,
    routes: {} as Parameters<typeof routeFetch>[0],
  };
  const path = `/workspaces/1/runs/${initial.run.id}`;
  state.routes = {
    'POST /workspaces/1/flows/7/run': () => jsonResponse(state.run, 202),
    [`GET ${path}`]: () => state.run,
    [`GET ${path}/steps`]: () => ({ items: state.steps }),
    [`GET ${path}/steps/a`]: () => state.details.a,
    [`GET ${path}/steps/b`]: () => state.details.b,
  };
  return state;
}
const waiting = () => serve({ run: run(), steps: [step(0, 'pending'), step(1, 'pending')] });

const runButton = async () => {
  await editable();
  return screen.getByRole('button', { name: 'Run' });
};
const writes = (calls: { method: string; path: string }[]) =>
  calls.filter((c) => c.method !== 'GET').map((c) => `${c.method} ${c.path}`);
const START = 'POST /workspaces/1/flows/7/run';
const SAVE = 'PUT /workspaces/1/flows/7';

/** The test with a step that writes: Reassign (POST), then Case detail. */
const writingFlow = {
  nodes: [node('a', 3, 0), node('b', 2, 320)],
  edges: [{ id: 'ab', source: 'a', target: 'b', mappings: [] }],
};

beforeEach(() => {
  localStorage.clear();
  stubLayout();
  stubSocket();
  useWorkspaceUI.setState({ drafts: {}, flowDrafts: {}, lastSend: {}, environmentByWorkspace: {} });
});

describe('running an automation test', () => {
  it('saves first, then shows every step on the boxes and in the results as it happens', async () => {
    const server = waiting();
    const calls = open({}, 'editor', server.routes);
    const start = await runButton();
    await userEvent.type(screen.getByLabelText('Name of the automation test'), ' 2');
    await userEvent.click(start);
    const { send, socket } = await connectedSocket();
    expect(socket.url).toMatch(new RegExp(`/workspaces/1/runs/${RUN}/stream$`));
    expect(writes(calls)).toEqual([SAVE, START]);
    const results = screen.getByRole('region', { name: 'Results' });
    expect(results).toHaveTextContent('Waiting to start');
    expect(screen.getByRole('button', { name: 'Running…' })).toBeDisabled();
    expect(await box('Step 1, GET List cases, Waiting')).toBeInTheDocument();

    send({ type: 'status', run: running }, { type: 'steps', steps: [step(0, 'running')] });
    expect(await box('Step 1, GET List cases, Running')).toBeInTheDocument();
    expect(results).toHaveTextContent('Step 1 of 2');

    server.details.a = detail(step(0, 'passed'), { first: 'answer' });
    send({ type: 'steps', steps: [step(0, 'passed'), step(1, 'running')] });
    expect(await box('Step 1, GET List cases, Passed')).toHaveTextContent('Passed · 200 · 120 ms');
    expect(await box('Step 2, GET Case detail, Running')).toBeInTheDocument();
    expect(results).toHaveTextContent('Step 2 of 2');
    // The first result can be read while the next step is still running.
    expect(await within(results).findByText(/"first": "answer"/)).toBeInTheDocument();

    server.run = ended('passed');
    server.steps = [step(0, 'passed'), step(1, 'passed')];
    send({ type: 'steps', steps: [step(1, 'passed')] }, { type: 'status', run: server.run });
    expect(await box('Step 2, GET Case detail, Passed')).toBeInTheDocument();
    expect(results).toHaveTextContent('2 of 2 steps passed');
    expect(results).toHaveTextContent('total 1,250 ms');
    expect(screen.getByRole('button', { name: 'Run' })).toBeEnabled();
    expect(screen.queryByRole('button', { name: 'Stop' })).not.toBeInTheDocument();
  });

  it('uses the selected environment, and does not save when nothing changed', async () => {
    useWorkspaceUI.setState({ environmentByWorkspace: { 1: 3 } });
    const calls = open({}, 'editor', {
      ...waiting().routes,
      'GET /workspaces/1/environments': () => ({
        items: [{ id: 3, name: 'Staging', variables: [] }],
      }),
    });
    await userEvent.click(await runButton());
    await connectedSocket();
    expect(calls.filter((c) => c.method !== 'GET')).toEqual([
      { method: 'POST', path: '/workspaces/1/flows/7/run', body: { environmentId: 3 } },
    ]);
  });

  it('asks before steps that may change data, and sends nothing when cancelled', async () => {
    useWorkspaceUI.setState({ environmentByWorkspace: { 1: 3 } });
    const server = waiting();
    const calls = open(writingFlow, 'editor', {
      ...server.routes,
      'GET /workspaces/1/environments': () => ({
        items: [{ id: 3, name: 'Production', variables: [] }],
      }),
    });
    const start = await runButton();
    await userEvent.click(start);
    const dialog = await screen.findByRole('dialog', { name: 'Run this test on “Production”?' });
    const listed = within(dialog).getByRole('list', { name: 'Steps that may change data' });
    expect(listed).toHaveTextContent('POST1. Reassign');
    expect(listed).not.toHaveTextContent('Case detail');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(writes(calls)).toEqual([]);

    await userEvent.click(start);
    await userEvent.click(await screen.findByLabelText(/Don’t ask again/));
    await userEvent.click(screen.getByRole('button', { name: 'Run test' }));
    const { send } = await connectedSocket();
    expect(writes(calls)).toEqual([START]);

    server.run = ended('passed');
    send({ type: 'status', run: server.run });
    await userEvent.click(await screen.findByRole('button', { name: 'Run' }));
    await waitFor(() => {
      expect(writes(calls)).toEqual([START, START]);
    });
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('asks again when the steps or the environment are not those agreed to', async () => {
    useWorkspaceUI.setState({ environmentByWorkspace: { 1: 3 } });
    const server = waiting();
    const calls = open(writingFlow, 'editor', {
      ...server.routes,
      'GET /workspaces/1/environments': () => ({
        items: [
          { id: 3, name: 'Staging', variables: [] },
          { id: 4, name: 'Production', variables: [] },
        ],
      }),
    });
    await userEvent.click(await runButton());
    await userEvent.click(await screen.findByLabelText(/Don’t ask again/));
    await userEvent.click(screen.getByRole('button', { name: 'Run test' }));
    const { send } = await connectedSocket();
    server.run = ended('passed');
    send({ type: 'status', run: server.run });

    useWorkspaceUI.setState({ environmentByWorkspace: { 1: 4 } });
    await userEvent.click(await screen.findByRole('button', { name: 'Run' }));
    expect(
      await screen.findByRole('dialog', { name: 'Run this test on “Production”?' }),
    ).toBeInTheDocument();
    expect(writes(calls)).toEqual([START]);
  });

  it('asks for GraphQL mutations, not for queries', async () => {
    const graphql = (id: number, query: string) => ({
      ...newRequestSpec('G'),
      id,
      protocol: 'graphql',
      method: 'POST',
      graphql: { query, variables: '', operationName: '' },
    });
    const calls = open({ nodes: [node('a', 5, 0), node('b', 6, 320)], edges: [] }, 'editor', {
      ...waiting().routes,
      'GET /workspaces/1/collections': () => ({
        collections: [{ id: 1, parentId: null, sortOrder: 0, name: 'Cases' }],
        requests: [
          summary(5, 'Read owner', 'POST', 'graphql'),
          summary(6, 'Change owner', 'POST', 'graphql'),
        ],
      }),
      'GET /workspaces/1/requests/5': () => graphql(5, 'query Q { owner }'),
      'GET /workspaces/1/requests/6': () => graphql(6, 'mutation M { setOwner }'),
    });
    await userEvent.click(await runButton());
    const listed = await screen.findByRole('list', { name: 'Steps that may change data' });
    expect(listed).toHaveTextContent('2. Change owner');
    expect(listed).not.toHaveTextContent('Read owner');
    expect(writes(calls)).toEqual([]);
  });

  it('does not run while a value is incomplete, and leaves out steps that are off', async () => {
    const calls = open(
      {
        nodes: [node('a', 1, 0), node('b', 2, 320), node('c', 3, 640, { disabled: true })],
        edges: [
          {
            id: 'ab',
            source: 'a',
            target: 'b',
            mappings: [{ from: 'body', path: '', to: 'query', name: 'x' }],
          },
        ],
      },
      'editor',
      waiting().routes,
    );
    await editable();
    fireEvent.keyDown(window, { key: 'Enter', ctrlKey: true });
    expect(await screen.findByText('Complete these values first:')).toBeInTheDocument();
    expect(writes(calls)).toEqual([]);
    // Without the broken line the test runs; the POST step is off, so there is no question.
    fireEvent.click(await box(/Line from List cases/));
    await userEvent.click(await screen.findByRole('button', { name: 'Remove line' }));
    fireEvent.keyDown(window, { key: 'Enter', metaKey: true });
    await connectedSocket();
    expect(writes(calls)).toEqual([SAVE, START]);
  });

  it('names the step an API error is about', async () => {
    open({}, 'editor', {
      ...waiting().routes,
      'POST /workspaces/1/flows/7/run': () =>
        jsonResponse(
          {
            error: {
              code: 'validation_failed',
              message: 'the flow cannot run',
              requestId: 'r',
              fields: [
                { field: 'nodes[1].url', message: 'variable caseId is not defined' },
                { field: 'edges[0].mappings[0]', message: 'has no body' },
              ],
            },
          },
          400,
        ),
    });
    await userEvent.click(await runButton());
    expect(
      await screen.findByText('2. Case detail: variable caseId is not defined'),
    ).toBeInTheDocument();
    expect(screen.getByText('1. List cases → 2. Case detail: has no body')).toBeInTheDocument();
    expect(FakeSocket.instances).toHaveLength(0);
    expect(screen.getByRole('button', { name: 'Run' })).toBeEnabled();
  });

  it('says when unsaved changes of a request are not part of the run', async () => {
    useWorkspaceUI.setState({
      drafts: { 2: { ...newRequestSpec('Case detail'), url: '{{baseUrl}}/other' } },
    });
    open({}, 'editor', waiting().routes);
    fireEvent.click(await box(/Line from List cases/)); // loads the request the line leads to
    await userEvent.click(await screen.findByRole('button', { name: '+ Add value' }));
    await userEvent.click(screen.getByRole('button', { name: 'Remove value 1' }));
    await userEvent.click(await runButton());
    expect(
      await screen.findByText(/Unsaved changes in “Case detail” are not part of this run/),
    ).toBeInTheDocument();
  });

  it('stops a run', async () => {
    const server = serve({ run: running, steps: [step(0, 'running'), step(1, 'pending')] });
    const calls = open({ lastRun: running }, 'editor', {
      ...server.routes,
      [`POST /workspaces/1/runs/${RUN}/abort`]: () => ({ ...running, abortRequested: true }),
    });
    await userEvent.click(await screen.findByRole('button', { name: 'Stop' }));
    expect(await screen.findByRole('button', { name: 'Stopping…' })).toBeDisabled();
    expect(writes(calls)).toEqual([`POST /workspaces/1/runs/${RUN}/abort`]);
  });

  it('keeps asking for results when the live connection is refused', async () => {
    const server = serve({ run: running, steps: [step(0, 'running'), step(1, 'pending')] });
    open({ lastRun: running }, 'editor', server.routes);
    const { socket } = await connectedSocket();
    server.run = ended('passed');
    server.steps = [step(0, 'passed'), step(1, 'passed')];
    socket.onclose?.({ code: 1000 });
    expect(await box('Step 2, GET Case detail, Passed')).toBeInTheDocument();
    expect(await screen.findByText('2 of 2 steps passed')).toBeInTheDocument();
  });
});

describe('results of an automation test', () => {
  const reason = '$.data[0].caseId is not in the response of "List cases" (HTTP 200)';
  const failed = () => {
    const server = serve({
      run: ended('failed', { error: `"Case detail": ${reason}` }),
      steps: [step(0, 'passed'), step(1, 'failed', { error: reason })],
    });
    server.details.a = detail(step(0, 'passed'), { data: [] });
    server.details.b = detail(must(server.steps[1]), null, { response: null, error: reason });
    return server;
  };

  it('opens the failed step with its reason, once in the list and once in its details', async () => {
    const server = failed();
    open({ lastRun: server.run }, 'viewer', server.routes);
    expect(await box('Step 2, GET Case detail, Failed')).toHaveTextContent('Failed, not sent');
    await userEvent.click(await screen.findByRole('button', { name: 'Show results' }));
    const results = screen.getByRole('region', { name: 'Results' });
    expect(results).toHaveTextContent('1 of 2 steps passed');
    expect(await within(results).findByText('No response')).toBeInTheDocument();
    expect(within(results).getAllByText(new RegExp('is not in the response'))).toHaveLength(2);
    // Viewers see results but cannot run.
    expect(screen.queryByRole('button', { name: 'Run' })).not.toBeInTheDocument();
    expect(FakeSocket.instances).toHaveLength(0);
  });

  it('never claims that an interrupted or unanswered request was not sent', async () => {
    const server = serve({
      run: ended('aborted'),
      steps: [
        step(0, 'failed', { httpStatus: 0, durationMs: 0, error: 'the request failed: timeout' }),
        step(1, 'failed', {
          httpStatus: 0,
          durationMs: 0,
          error: 'its request may have been sent',
        }),
      ],
    });
    for (const s of server.steps)
      server.details[s.nodeId] = detail(s, null, { response: null, error: s.error });
    open({}, 'editor', server.routes, `?run=${RUN}`);
    expect(await box('Step 1, GET List cases, Failed')).toHaveTextContent('Failed · no response');
    const results = await screen.findByRole('region', { name: 'Results' });
    await userEvent.click(await within(results).findByRole('button', { name: /^2/ }));
    await userEvent.click(await within(results).findByRole('tab', { name: 'Request' }));
    expect(within(results).getByText(/before this step could report/)).toBeInTheDocument();
    expect(results).not.toHaveTextContent(/not sent/);
  });

  it('shows the values a step received, and follows the selected box', async () => {
    const server = serve({
      run: ended('passed'),
      steps: [step(0, 'passed'), step(1, 'passed', { attempts: 3 })],
    });
    server.details.a = detail(step(0, 'passed'), { data: ['one'] });
    server.details.b = detail(
      must(server.steps[1]),
      { detail: 'two' },
      {
        inputs: [
          {
            from: 'body',
            path: '$.data[0]',
            to: 'variable',
            name: 'caseId',
            fromStep: 0,
            value: 'one',
          },
        ],
      },
    );
    open({}, 'editor', server.routes, `?run=${RUN}`);
    // A run in the address opens its results.
    const results = await screen.findByRole('region', { name: 'Results' });
    expect(await within(results).findByText(/"data"/)).toBeInTheDocument();
    fireEvent.click(await box(/^Step 2/));
    const values = await within(results).findByRole('region', { name: 'Received values' });
    expect(values).toHaveTextContent('VariablecaseId=onefrom step 1, $.data[0]');
    expect(within(results).getByText(/"detail": "two"/)).toBeInTheDocument();
    expect(within(results).getByText('3 attempts')).toBeInTheDocument();
    // Choosing a step in the list selects its box.
    await userEvent.click(within(results).getByRole('button', { name: /List cases/ }));
    expect(await screen.findByRole('region', { name: 'Step settings' })).toHaveTextContent(
      '1. List cases',
    );
  });

  it('says why a run ended when that was not a step', async () => {
    const server = serve({
      run: ended('error', { error: 'the flow did not finish within its time limit of 5m0s' }),
      steps: [step(0, 'passed'), step(1, 'skipped')],
    });
    server.details.a = detail(step(0, 'passed'), {});
    open({}, 'editor', server.routes, `?run=${RUN}`);
    expect(await screen.findByText(/did not finish within its time limit/)).toBeInTheDocument();
    await userEvent.click(await screen.findByRole('button', { name: /Case detail.*Skipped/ }));
    expect(await screen.findByText(/This step did not run/)).toBeInTheDocument();
  });

  it('goes back to a past run', async () => {
    const latest = failed();
    const old = serve({
      run: ended('passed', { id: OLD, steps: { total: 2, passed: 2, failed: 0, skipped: 0 } }),
      steps: [step(0, 'passed'), step(1, 'passed')],
    });
    old.details.a = detail(step(0, 'passed'), { from: 'the past' });
    const calls: string[] = [];
    open({ lastRun: latest.run }, 'editor', {
      ...old.routes,
      ...latest.routes,
      'GET /workspaces/1/runs': (_, url) => {
        calls.push(url.search);
        return { items: [latest.run, old.run], total: 2, page: 1, pageSize: 20, nextBefore: null };
      },
    });
    await userEvent.click(await screen.findByRole('button', { name: 'Show results' }));
    await userEvent.click(screen.getByRole('tab', { name: 'History' }));
    const table = await screen.findByRole('table', { name: 'Past runs' });
    expect(calls).toEqual(['?kind=flow&flowId=7&page=1&limit=20']);
    const row = must(within(table).getAllByRole('row')[2]);
    expect(row).toHaveTextContent('2 of 2');
    expect(row).toHaveTextContent('1,250 ms');
    await userEvent.click(within(row).getByRole('button'));
    expect(await screen.findByText(/"from": "the past"/)).toBeInTheDocument();
    expect(await box('Step 2, GET Case detail, Passed')).toBeInTheDocument();
  });

  it('has a page of its own under Runs, also after the test was deleted', async () => {
    const server = failed();
    server.run = { ...server.run, flowId: null, requestName: flow.name };
    routeFetch({
      'GET /me': () => ({ user: { id: 1 }, workspaces: [{ id: 1, name: 'W', role: 'viewer' }] }),
      ...server.routes,
    });
    renderApp(
      <Routes>
        <Route path="/w/:workspaceId/runs/:runId" element={<RunPage />} />
      </Routes>,
      `/w/1/runs/${RUN}`,
    );
    expect(await screen.findByRole('heading', { level: 2 })).toHaveTextContent('SmokeFailed');
    expect(screen.getByText('The automation test was deleted.')).toBeInTheDocument();
    await userEvent.click(await screen.findByRole('button', { name: /^1/ }));
    expect(await screen.findByText(/"data": \[\]/)).toBeInTheDocument();
  });
});
