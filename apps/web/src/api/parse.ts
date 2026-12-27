import { ApiError } from './client';
import type {
  AiChat,
  AiChatEntry,
  AiChatEvent,
  AiChatWithEntries,
  AiConfirm,
  AiConfirmItem,
  AiModel,
  AiProvider,
  AuthProfile,
  Collection,
  CollectionTree,
  Dataset,
  DatasetPreview,
  DebugResult,
  Environment,
  Flow,
  LoadProfile,
  McpActivity,
  McpActivityPage,
  McpActivityWithDetail,
  McpChange,
  McpItem,
  Me,
  MetricSample,
  Quota,
  Run,
  RunEvent,
  RunLog,
  RunPage,
  RunStep,
  RunStepDetail,
  ScriptValidation,
  StoredRequest,
  Workspace,
} from './types';

// Responses are unknown until checked. These guards verify the top-level
// shape the UI depends on (ids, discriminators and list fields). Deeper fields
// come from the same-origin API whose types are kept in sync with the Go code.

export function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null && !Array.isArray(v);
}

function bad(what: string): ApiError {
  return new ApiError(`Unexpected ${what} response from the API.`, 200, 'bad_response');
}

function record(v: unknown, what: string): Record<string, unknown> {
  if (!isRecord(v)) throw bad(what);
  return v;
}

function array(v: unknown, what: string): unknown[] {
  if (!Array.isArray(v)) throw bad(what);
  return v;
}

function number(v: unknown, what: string): number {
  if (typeof v !== 'number') throw bad(what);
  return v;
}

function string(v: unknown, what: string): string {
  if (typeof v !== 'string') throw bad(what);
  return v;
}

/** Go encodes empty slices as null; the UI always works with arrays. */
function list(v: unknown): unknown[] {
  return Array.isArray(v) ? v : [];
}

export function parseMe(v: unknown): Me {
  const o = record(v, 'me');
  array(o.workspaces, 'me');
  record(o.user, 'me');
  return v as Me;
}

export function parseWorkspace(v: unknown): Workspace {
  const o = record(v, 'workspace');
  number(o.id, 'workspace');
  string(o.name, 'workspace');
  return v as Workspace;
}

export function parseTree(v: unknown): CollectionTree {
  const o = record(v, 'collection tree');
  return { collections: list(o.collections), requests: list(o.requests) } as CollectionTree;
}

export function parseCollection(v: unknown): Collection {
  const o = record(v, 'collection');
  number(o.id, 'collection');
  string(o.name, 'collection');
  return v as Collection;
}

export function parseRequest(v: unknown): StoredRequest {
  const o = record(v, 'request');
  number(o.id, 'request');
  string(o.protocol, 'request');
  return {
    ...o,
    queryParams: list(o.queryParams),
    headers: list(o.headers),
    cookies: list(o.cookies),
    form: list(o.form),
    checks: list(o.checks),
  } as unknown as StoredRequest;
}

export function parseEnvironment(v: unknown): Environment {
  const o = record(v, 'environment');
  number(o.id, 'environment');
  return { ...o, variables: list(o.variables) } as unknown as Environment;
}

export function parseEnvironments(v: unknown): Environment[] {
  return array(record(v, 'environments').items, 'environments').map(parseEnvironment);
}

export function parseAuthProfile(v: unknown): AuthProfile {
  const o = record(v, 'auth profile');
  number(o.id, 'auth profile');
  string(o.type, 'auth profile');
  return {
    ...o,
    config: isRecord(o.config) ? o.config : {},
    secrets: isRecord(o.secrets) ? o.secrets : {},
  } as unknown as AuthProfile;
}

export function parseAuthProfiles(v: unknown): AuthProfile[] {
  return array(record(v, 'auth profiles').items, 'auth profiles').map(parseAuthProfile);
}

export function parseLoadProfile(v: unknown): LoadProfile {
  const o = record(v, 'load profile');
  number(o.id, 'load profile');
  string(o.name, 'load profile');
  return { ...o, thresholds: list(o.thresholds) } as unknown as LoadProfile;
}

export function parseLoadProfiles(v: unknown): LoadProfile[] {
  return array(record(v, 'load profiles').items, 'load profiles').map(parseLoadProfile);
}

export function parseDataset(v: unknown): Dataset {
  const o = record(v, 'dataset');
  number(o.id, 'dataset');
  string(o.name, 'dataset');
  return { ...o, columns: list(o.columns) } as unknown as Dataset;
}

export function parseDatasets(v: unknown): Dataset[] {
  return array(record(v, 'datasets').items, 'datasets').map(parseDataset);
}

export function parseDatasetPreview(v: unknown): DatasetPreview {
  const o = record(v, 'dataset preview');
  return { ...o, columns: list(o.columns), rows: list(o.rows) } as unknown as DatasetPreview;
}

export function parseScriptValidation(v: unknown): ScriptValidation {
  const o = record(v, 'script validation');
  return { valid: o.valid === true, issues: list(o.issues) as ScriptValidation['issues'] };
}

export function parseQuota(v: unknown): Quota {
  const o = record(v, 'quota');
  number(o.maxVus, 'quota');
  return {
    ...o,
    maxFlowRunsPerDay: typeof o.maxFlowRunsPerDay === 'number' ? o.maxFlowRunsPerDay : 0,
  } as unknown as Quota;
}

export function parseRun(v: unknown): Run {
  const o = record(v, 'run');
  string(o.id, 'run');
  string(o.status, 'run');
  const out: Record<string, unknown> = { ...o };
  if (isRecord(o.summary)) {
    out.summary = {
      ...o.summary,
      thresholds: list(o.summary.thresholds),
      checks: list(o.summary.checks),
      statusCodes: isRecord(o.summary.statusCodes) ? o.summary.statusCodes : {},
      scriptErrors: typeof o.summary.scriptErrors === 'number' ? o.summary.scriptErrors : 0,
    };
  }
  if (isRecord(o.load)) out.load = { ...o.load, thresholds: list(o.load.thresholds) };
  return out as unknown as Run;
}

export function parseRunPage(v: unknown): RunPage {
  const o = record(v, 'run list');
  const items = array(o.items, 'run list').map(parseRun);
  const num = (v: unknown) => (typeof v === 'number' ? v : null);
  return {
    items,
    nextBefore: num(o.nextBefore),
    total: num(o.total),
    page: num(o.page),
    pageSize: num(o.pageSize),
  };
}

export function parseMcpActivity(v: unknown): McpActivity {
  const o = record(v, 'AI activity');
  number(o.id, 'AI activity');
  string(o.status, 'AI activity');
  string(o.summary, 'AI activity');
  return o as unknown as McpActivity;
}

export function parseMcpActivityPage(v: unknown): McpActivityPage {
  const o = record(v, 'AI activity list');
  return {
    items: list(o.items).map(parseMcpActivity),
    total: number(o.total, 'AI activity list'),
  };
}

/** The API leaves out empty fields of the details. */
export function parseMcpActivityWithDetail(v: unknown): McpActivityWithDetail {
  const detail = record(record(v, 'AI activity').detail, 'AI activity');
  const text = (x: unknown) => (typeof x === 'string' ? x : '');
  const change = (x: unknown): McpChange => {
    const c = record(x, 'AI activity');
    const { field, before, after, hidden } = c;
    return {
      field: text(field),
      before: text(before),
      after: text(after),
      hidden: hidden === true,
    };
  };
  const item = (x: unknown): McpItem => {
    const i = record(x, 'AI activity');
    return {
      type: text(i.type),
      id: typeof i.id === 'number' ? i.id : 0,
      name: text(i.name),
      method: text(i.method),
      url: text(i.url),
      outcome: text(i.outcome),
      reason: text(i.reason),
      changes: list(i.changes).map(change),
    };
  };
  return {
    ...parseMcpActivity(v),
    detail: {
      error: text(detail.error),
      items: list(detail.items).map(item),
      warnings: list(detail.warnings).map(text),
      shortened: detail.shortened === true,
    },
  };
}

export function parseAiProviders(v: unknown): AiProvider[] {
  return list(record(v, 'AI providers').items).map((x) => {
    const o = record(x, 'AI providers');
    string(o.id, 'AI providers');
    string(o.name, 'AI providers');
    return {
      ...o,
      methods: list(o.methods),
      connection: isRecord(o.connection) ? o.connection : null,
      account: typeof o.account === 'string' ? o.account : '',
      login: isRecord(o.login)
        ? {
            waiting: o.login.waiting === true,
            problem: typeof o.login.problem === 'string' ? o.login.problem : '',
          }
        : null,
    } as unknown as AiProvider;
  });
}

export function parseLoggedOut(v: unknown): boolean {
  return record(v, 'AI provider').loggedOut === true;
}

export function parseLoginUrl(v: unknown): string {
  const url = string(record(v, 'AI login').url, 'AI login');
  if (!/^https?:\/\//.test(url)) throw new Error('Unexpected address of the login page');
  return url;
}

export function parseAiModels(v: unknown): AiModel[] {
  return list(record(v, 'AI models').items).map((x) => {
    const o = record(x, 'AI models');
    return { id: string(o.id, 'AI models'), name: string(o.name, 'AI models') };
  });
}

function parseAiConfirm(v: unknown): AiConfirm | null {
  if (!isRecord(v)) return null;
  const items = list(v.items).map((x): AiConfirmItem => {
    const o = record(x, 'AI chat');
    return {
      id: number(o.id, 'AI chat'),
      name: string(o.name, 'AI chat'),
      method: string(o.method, 'AI chat'),
      url: string(o.url, 'AI chat'),
    };
  });
  return { callId: string(v.callId, 'AI chat'), items };
}

function parseAiChat(v: unknown): AiChat {
  const o = record(v, 'AI chat');
  number(o.id, 'AI chat');
  string(o.title, 'AI chat');
  return { ...o, busy: o.busy === true, confirm: parseAiConfirm(o.confirm) } as unknown as AiChat;
}

export function parseAiChats(v: unknown): AiChat[] {
  return list(record(v, 'AI chats').items).map(parseAiChat);
}

/** The API leaves out what does not apply to an entry. */
function parseAiChatEntry(v: unknown): AiChatEntry {
  const o = record(v, 'AI chat');
  const text = (x: unknown) => (typeof x === 'string' ? x : '');
  number(o.seq, 'AI chat');
  string(o.kind, 'AI chat');
  return {
    ...o,
    text: text(o.text),
    open: isRecord(o.open) ? o.open : null,
    masked: o.masked === true,
    notes: list(o.notes).map(text),
    stop: typeof o.stop === 'string' ? o.stop : null,
    problem: text(o.problem),
    tool: text(o.tool),
    status: typeof o.status === 'string' ? o.status : null,
    activityId: typeof o.activityId === 'number' ? o.activityId : 0,
  } as unknown as AiChatEntry;
}

export function parseAiChatWithEntries(v: unknown): AiChatWithEntries {
  const entries = list(record(v, 'AI chat').entries).map(parseAiChatEntry);
  return { ...parseAiChat(v), entries };
}

export function parseAiChatEvent(v: unknown): AiChatEvent {
  const o = record(v, 'AI chat');
  const text = (x: unknown) => (typeof x === 'string' ? x : '');
  return {
    entry: isRecord(o.entry) ? parseAiChatEntry(o.entry) : null,
    text: text(o.text),
    note: text(o.note),
    tool: text(o.tool),
    confirm: parseAiConfirm(o.confirm),
    done: o.done === true,
    error: text(o.error),
  };
}

export function parseMetrics(v: unknown): MetricSample[] {
  return list(record(v, 'metrics').items) as MetricSample[];
}

export function parseLogs(v: unknown): RunLog[] {
  return list(record(v, 'logs').items) as RunLog[];
}

export function parseFlow(v: unknown): Flow {
  const o = record(v, 'automation test');
  number(o.id, 'automation test');
  string(o.name, 'automation test');
  return {
    ...o,
    nodes: list(o.nodes),
    edges: list(o.edges).map((e) => {
      const edge = record(e, 'automation test');
      return { ...edge, mappings: list(edge.mappings) };
    }),
    lastRun: isRecord(o.lastRun) ? o.lastRun : null,
  } as unknown as Flow;
}

export function parseFlows(v: unknown): Flow[] {
  return array(record(v, 'automation tests').items, 'automation tests').map(parseFlow);
}

function parseRunStep(v: unknown): RunStep {
  const o = record(v, 'step');
  number(o.seq, 'step');
  string(o.nodeId, 'step');
  string(o.status, 'step');
  return v as RunStep;
}

export function parseRunSteps(v: unknown): RunStep[] {
  return array(record(v, 'steps').items, 'steps').map(parseRunStep);
}

export function parseRunStepDetail(v: unknown): RunStepDetail {
  const o = record(v, 'step');
  return {
    ...parseRunStep(v),
    request: isRecord(o.request) ? o.request : null,
    response: isRecord(o.response) ? o.response : null,
    checks: list(o.checks),
    auth: list(o.auth),
    inputs: list(o.inputs),
    warnings: list(o.warnings),
  } as unknown as RunStepDetail;
}

export function parseDebugResult(v: unknown): DebugResult {
  const o = record(v, 'send');
  string(o.runId, 'send');
  string(o.status, 'send');
  return {
    ...o,
    request: isRecord(o.request) ? o.request : null,
    response: isRecord(o.response) ? o.response : null,
    checks: list(o.checks),
    auth: list(o.auth),
    iterations: list(o.iterations).map((it) => {
      const i = isRecord(it) ? it : {};
      return {
        ...i,
        request: isRecord(i.request) ? i.request : null,
        response: isRecord(i.response) ? i.response : null,
        checks: list(i.checks),
        auth: list(i.auth),
        warnings: list(i.warnings),
      };
    }),
    logs: list(o.logs),
    warnings: list(o.warnings),
  } as unknown as DebugResult;
}

/** Parses one RunEvent from the WebSocket stream. Unknown types return null. */
export function parseRunEvent(v: unknown): RunEvent | null {
  if (!isRecord(v)) return null;
  switch (v.type) {
    case 'status':
      return { type: 'status', run: parseRun(v.run) };
    case 'metrics':
      return { type: 'metrics', samples: list(v.samples) as MetricSample[] };
    case 'log':
      return { type: 'log', logs: list(v.logs) as RunLog[] };
    case 'steps':
      return { type: 'steps', steps: list(v.steps).map(parseRunStep) };
    default:
      return null;
  }
}
