import { ApiError, apiFetch, apiStream } from './client';
import {
  parseAuthProfile,
  parseAuthProfiles,
  parseCollection,
  parseDataset,
  parseDatasetPreview,
  parseDatasets,
  parseDebugResult,
  parseEnvironment,
  parseEnvironments,
  parseFlow,
  parseFlows,
  parseLoadProfile,
  parseLoadProfiles,
  parseLogs,
  parseAiChatEvent,
  parseAiChats,
  parseAiChatWithEntries,
  parseAiModels,
  parseAiProviders,
  parseLoggedOut,
  parseLoginUrl,
  parseMcpActivityPage,
  parseMcpActivityWithDetail,
  parseMe,
  parseMetrics,
  parseQuota,
  parseRequest,
  parseRun,
  parseRunPage,
  parseRunStepDetail,
  parseRunSteps,
  parseScriptValidation,
  parseTree,
  parseWorkspace,
} from './parse';
import type {
  AuthProfile,
  AuthProfileInput,
  Collection,
  CollectionSpec,
  CollectionTree,
  Dataset,
  DatasetPreview,
  DatasetUse,
  DebugResult,
  DryRunInput,
  Environment,
  EnvironmentInput,
  Flow,
  FlowSpec,
  LoadProfile,
  AiChat,
  AiChatEvent,
  AiChatWithEntries,
  AiModel,
  AiOpenItem,
  AiProvider,
  McpActivityPage,
  McpActivityWithDetail,
  LoadProfileSpec,
  Me,
  MetricSample,
  Quota,
  RequestSpec,
  Run,
  RunLog,
  RunPage,
  RunStep,
  RunStepDetail,
  ScriptValidation,
  SendInput,
  StoredRequest,
  Workspace,
} from './types';

type Method = 'POST' | 'PUT' | 'DELETE';

/** Sends a JSON body with the given method. The body is omitted for DELETE. */
function call(path: string, method: Method, body?: unknown): Promise<unknown> {
  if (body === undefined) return apiFetch(path, { method });
  return apiFetch(path, {
    method,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
}

/** Base path for resources in one workspace. */
function ws(workspaceId: number): string {
  return `/workspaces/${String(workspaceId)}`;
}

function query(params: Record<string, string | number | undefined>): string {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== '') q.set(k, String(v));
  }
  const s = q.toString();
  return s ? `?${s}` : '';
}

// --- account and workspaces ----------------------------------------------

export async function fetchMe(): Promise<Me> {
  return parseMe(await apiFetch('/me'));
}

export async function createWorkspace(name: string): Promise<Workspace> {
  return parseWorkspace(await call('/workspaces', 'POST', { name }));
}

export async function fetchQuota(workspaceId: number): Promise<Quota> {
  return parseQuota(await apiFetch(`${ws(workspaceId)}/quota`));
}

// --- collections and requests --------------------------------------------

export async function fetchTree(workspaceId: number): Promise<CollectionTree> {
  return parseTree(await apiFetch(`${ws(workspaceId)}/collections`));
}

export async function createCollection(
  workspaceId: number,
  parentId: number | null,
  spec: CollectionSpec,
): Promise<Collection> {
  return parseCollection(
    await call(`${ws(workspaceId)}/collections`, 'POST', { parentId, ...spec }),
  );
}

export async function updateCollection(
  workspaceId: number,
  id: number,
  spec: CollectionSpec,
): Promise<Collection> {
  return parseCollection(await call(`${ws(workspaceId)}/collections/${String(id)}`, 'PUT', spec));
}

export async function deleteCollection(workspaceId: number, id: number): Promise<void> {
  await call(`${ws(workspaceId)}/collections/${String(id)}`, 'DELETE');
}

export async function moveCollection(
  workspaceId: number,
  id: number,
  parentId: number | null,
  position: number,
): Promise<void> {
  await call(`${ws(workspaceId)}/collections/${String(id)}/move`, 'POST', { parentId, position });
}

export async function duplicateCollection(workspaceId: number, id: number): Promise<Collection> {
  return parseCollection(
    await call(`${ws(workspaceId)}/collections/${String(id)}/duplicate`, 'POST'),
  );
}

export async function fetchRequest(workspaceId: number, id: number): Promise<StoredRequest> {
  return parseRequest(await apiFetch(`${ws(workspaceId)}/requests/${String(id)}`));
}

export async function createRequest(
  workspaceId: number,
  collectionId: number,
  spec: RequestSpec,
): Promise<StoredRequest> {
  return parseRequest(await call(`${ws(workspaceId)}/requests`, 'POST', { collectionId, ...spec }));
}

export async function updateRequest(
  workspaceId: number,
  id: number,
  spec: RequestSpec,
): Promise<StoredRequest> {
  return parseRequest(await call(`${ws(workspaceId)}/requests/${String(id)}`, 'PUT', spec));
}

export async function deleteRequest(workspaceId: number, id: number): Promise<void> {
  await call(`${ws(workspaceId)}/requests/${String(id)}`, 'DELETE');
}

export async function moveRequest(
  workspaceId: number,
  id: number,
  collectionId: number,
  position: number,
): Promise<void> {
  await call(`${ws(workspaceId)}/requests/${String(id)}/move`, 'POST', {
    collectionId,
    position,
  });
}

export async function duplicateRequest(workspaceId: number, id: number): Promise<StoredRequest> {
  return parseRequest(await call(`${ws(workspaceId)}/requests/${String(id)}/duplicate`, 'POST'));
}

/** Debug Send. `request` carries unsaved editor state when it differs from the saved request. */
export async function sendRequest(
  workspaceId: number,
  id: number,
  input: SendInput,
): Promise<DebugResult> {
  return parseDebugResult(
    await call(`${ws(workspaceId)}/requests/${String(id)}/send`, 'POST', input),
  );
}

/** Checks hooks script text without running it: syntax (with line numbers) and the import policy. */
export async function validateScript(
  workspaceId: number,
  script: string,
): Promise<ScriptValidation> {
  return parseScriptValidation(
    await call(`${ws(workspaceId)}/script/validate`, 'POST', { script }),
  );
}

/** Resolves the request through the engine with its hooks for a few iterations; with send false nothing is sent. */
export async function dryRunScript(
  workspaceId: number,
  requestId: number,
  input: DryRunInput,
): Promise<DebugResult> {
  return parseDebugResult(
    await call(`${ws(workspaceId)}/requests/${String(requestId)}/script/dry-run`, 'POST', input),
  );
}

// --- datasets --------------------------------------------------------------

export async function fetchDatasets(workspaceId: number): Promise<Dataset[]> {
  return parseDatasets(await apiFetch(`${ws(workspaceId)}/datasets`));
}

export async function uploadDataset(
  workspaceId: number,
  file: File,
  name: string,
): Promise<Dataset> {
  const form = new FormData();
  form.set('name', name);
  form.set('file', file);
  // No Content-Type header: the browser adds the multipart boundary.
  return parseDataset(
    await apiFetch(`${ws(workspaceId)}/datasets`, { method: 'POST', body: form }),
  );
}

export async function previewDataset(
  workspaceId: number,
  id: number,
  limit = 20,
): Promise<DatasetPreview> {
  return parseDatasetPreview(
    await apiFetch(`${ws(workspaceId)}/datasets/${String(id)}/preview${query({ limit })}`),
  );
}

export async function deleteDataset(workspaceId: number, id: number): Promise<void> {
  await call(`${ws(workspaceId)}/datasets/${String(id)}`, 'DELETE');
}

// --- environments ----------------------------------------------------------

export async function fetchEnvironments(workspaceId: number): Promise<Environment[]> {
  return parseEnvironments(await apiFetch(`${ws(workspaceId)}/environments`));
}

export async function createEnvironment(
  workspaceId: number,
  input: EnvironmentInput,
): Promise<Environment> {
  return parseEnvironment(await call(`${ws(workspaceId)}/environments`, 'POST', input));
}

export async function updateEnvironment(
  workspaceId: number,
  id: number,
  input: EnvironmentInput,
): Promise<Environment> {
  return parseEnvironment(
    await call(`${ws(workspaceId)}/environments/${String(id)}`, 'PUT', input),
  );
}

export async function deleteEnvironment(workspaceId: number, id: number): Promise<void> {
  await call(`${ws(workspaceId)}/environments/${String(id)}`, 'DELETE');
}

// --- auth profiles ---------------------------------------------------------

export async function fetchAuthProfiles(workspaceId: number): Promise<AuthProfile[]> {
  return parseAuthProfiles(await apiFetch(`${ws(workspaceId)}/auth-profiles`));
}

export async function createAuthProfile(
  workspaceId: number,
  input: AuthProfileInput,
): Promise<AuthProfile> {
  return parseAuthProfile(await call(`${ws(workspaceId)}/auth-profiles`, 'POST', input));
}

export async function updateAuthProfile(
  workspaceId: number,
  id: number,
  input: AuthProfileInput,
): Promise<AuthProfile> {
  return parseAuthProfile(
    await call(`${ws(workspaceId)}/auth-profiles/${String(id)}`, 'PUT', input),
  );
}

/** Makes the worker acquire the profile's credential once; the result has every secret masked. */
export async function testAuthProfile(
  workspaceId: number,
  id: number,
  environmentId: number | null,
): Promise<DebugResult> {
  return parseDebugResult(
    await call(`${ws(workspaceId)}/auth-profiles/${String(id)}/test`, 'POST', { environmentId }),
  );
}

export async function deleteAuthProfile(workspaceId: number, id: number): Promise<void> {
  await call(`${ws(workspaceId)}/auth-profiles/${String(id)}`, 'DELETE');
}

// --- load profiles ---------------------------------------------------------

export async function fetchLoadProfiles(workspaceId: number): Promise<LoadProfile[]> {
  return parseLoadProfiles(await apiFetch(`${ws(workspaceId)}/load-profiles`));
}

export async function createLoadProfile(
  workspaceId: number,
  input: LoadProfileSpec,
): Promise<LoadProfile> {
  return parseLoadProfile(await call(`${ws(workspaceId)}/load-profiles`, 'POST', input));
}

// --- automation flows --------------------------------------------------------

export async function fetchFlows(workspaceId: number): Promise<Flow[]> {
  return parseFlows(await apiFetch(`${ws(workspaceId)}/flows`));
}

export async function fetchFlow(workspaceId: number, id: number): Promise<Flow> {
  return parseFlow(await apiFetch(`${ws(workspaceId)}/flows/${String(id)}`));
}

export async function createFlow(workspaceId: number, spec: FlowSpec): Promise<Flow> {
  return parseFlow(await call(`${ws(workspaceId)}/flows`, 'POST', spec));
}

export async function updateFlow(workspaceId: number, id: number, spec: FlowSpec): Promise<Flow> {
  return parseFlow(await call(`${ws(workspaceId)}/flows/${String(id)}`, 'PUT', spec));
}

export async function deleteFlow(workspaceId: number, id: number): Promise<void> {
  await call(`${ws(workspaceId)}/flows/${String(id)}`, 'DELETE');
}

export async function startFlow(
  workspaceId: number,
  id: number,
  environmentId: number | null,
): Promise<Run> {
  return parseRun(
    await call(`${ws(workspaceId)}/flows/${String(id)}/run`, 'POST', { environmentId }),
  );
}

export async function fetchRunSteps(workspaceId: number, runId: string): Promise<RunStep[]> {
  return parseRunSteps(await apiFetch(`${ws(workspaceId)}/runs/${runId}/steps`));
}

export async function fetchRunStep(
  workspaceId: number,
  runId: string,
  nodeId: string,
): Promise<RunStepDetail> {
  return parseRunStepDetail(await apiFetch(`${ws(workspaceId)}/runs/${runId}/steps/${nodeId}`));
}

// --- runs ------------------------------------------------------------------

export interface RunListFilter {
  kind?: string;
  status?: string;
  requestId?: number;
  flowId?: number;
  before?: number;
  /** 1-based page number: the response then carries the total. */
  page?: number;
  limit?: number;
}

export async function fetchRuns(workspaceId: number, f: RunListFilter = {}): Promise<RunPage> {
  return parseRunPage(
    await apiFetch(
      `${ws(workspaceId)}/runs${query({
        kind: f.kind,
        status: f.status,
        requestId: f.requestId,
        flowId: f.flowId,
        before: f.before,
        page: f.page,
        limit: f.limit ?? 50,
      })}`,
    ),
  );
}

export interface McpActivityFilter {
  /** Everything if it is empty. */
  filter: '' | 'changes' | 'reads' | 'problems';
  page: number;
  limit: number;
}

export async function fetchMcpActivities(
  workspaceId: number,
  f: McpActivityFilter,
): Promise<McpActivityPage> {
  return parseMcpActivityPage(
    await apiFetch(
      `${ws(workspaceId)}/mcp-activities${query({ filter: f.filter, page: f.page, limit: f.limit })}`,
    ),
  );
}

export async function fetchMcpActivity(
  workspaceId: number,
  id: number,
): Promise<McpActivityWithDetail> {
  return parseMcpActivityWithDetail(
    await apiFetch(`${ws(workspaceId)}/mcp-activities/${String(id)}`),
  );
}

// --- AI chat -----------------------------------------------------------------

export async function fetchAiProviders(): Promise<AiProvider[]> {
  return parseAiProviders(await apiFetch('/ai/providers'));
}

/** Connects with an API key, which the server checks with the provider. */
export async function connectAiProvider(provider: string, key: string): Promise<void> {
  await call(`/ai/connections/${provider}`, 'PUT', { key });
}

/** Returns false if the provider could not be told that the person has logged out. */
export async function disconnectAiProvider(provider: string): Promise<boolean> {
  return parseLoggedOut(await call(`/ai/connections/${provider}`, 'DELETE'));
}

/** Returns the page of the provider where the person logs in. */
export async function startAiLogin(provider: string, otherAccount: boolean): Promise<string> {
  return parseLoginUrl(await call(`/ai/connections/${provider}/login`, 'POST', { otherAccount }));
}

export async function cancelAiLogin(provider: string): Promise<void> {
  await call(`/ai/connections/${provider}/login`, 'DELETE');
}

export async function fetchAiModels(provider: string): Promise<AiModel[]> {
  return parseAiModels(await apiFetch(`/ai/connections/${provider}/models`));
}

export async function fetchAiChats(workspaceId: number): Promise<AiChat[]> {
  return parseAiChats(await apiFetch(`${ws(workspaceId)}/ai-chats`));
}

export async function createAiChat(
  workspaceId: number,
  chat: { provider: string; model: string; title: string },
): Promise<AiChatWithEntries> {
  return parseAiChatWithEntries(await call(`${ws(workspaceId)}/ai-chats`, 'POST', chat));
}

export async function fetchAiChat(workspaceId: number, id: number): Promise<AiChatWithEntries> {
  return parseAiChatWithEntries(await apiFetch(`${ws(workspaceId)}/ai-chats/${String(id)}`));
}

export async function deleteAiChat(workspaceId: number, id: number): Promise<void> {
  await call(`${ws(workspaceId)}/ai-chats/${String(id)}`, 'DELETE');
}

/** What the person says: a message, or whether something may be deleted. */
export type AiChatInput =
  { text: string; open: AiOpenItem | null } | { callId: string; approve: boolean };

/** Lets the AI work, and passes on what it does. Aborting the signal stops it. */
export async function runAiChat(
  workspaceId: number,
  id: number,
  input: AiChatInput,
  signal: AbortSignal,
  onEvent: (e: AiChatEvent) => void,
): Promise<void> {
  const action = 'callId' in input ? 'decision' : 'messages';
  let ended = false as boolean;
  await apiStream(
    `${ws(workspaceId)}/ai-chats/${String(id)}/${action}`,
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(input),
      signal,
    },
    (line) => {
      const e = parseAiChatEvent(line);
      if (e.error !== '') throw new ApiError(e.error, 500, 'internal_error');
      ended ||= e.done;
      onEvent(e);
    },
  );
  if (!ended) throw new ApiError('The connection to the app broke off.', 0, 'network_error');
}

export async function fetchRun(workspaceId: number, runId: string): Promise<Run> {
  return parseRun(await apiFetch(`${ws(workspaceId)}/runs/${runId}`));
}

export async function startRun(
  workspaceId: number,
  input: {
    requestId: number;
    environmentId: number | null;
    load: LoadProfileSpec;
  } & DatasetUse,
): Promise<Run> {
  return parseRun(await call(`${ws(workspaceId)}/runs`, 'POST', input));
}

/** Deletes finished runs with their results (all or none). */
export async function deleteRuns(workspaceId: number, runIds: string[]): Promise<void> {
  await call(`${ws(workspaceId)}/runs/delete`, 'POST', { ids: runIds });
}

export async function abortRun(workspaceId: number, runId: string): Promise<Run> {
  return parseRun(await call(`${ws(workspaceId)}/runs/${runId}/abort`, 'POST'));
}

export async function fetchRunMetrics(workspaceId: number, runId: string): Promise<MetricSample[]> {
  return parseMetrics(await apiFetch(`${ws(workspaceId)}/runs/${runId}/metrics`));
}

export async function fetchRunLogs(
  workspaceId: number,
  runId: string,
  after = 0,
  limit = 500,
): Promise<RunLog[]> {
  return parseLogs(
    await apiFetch(`${ws(workspaceId)}/runs/${runId}/logs${query({ after, limit })}`),
  );
}
