// TypeScript mirror of the JSON contract in docs/api.md and the Go types in
// apps/api/internal/domain. Keep the two in sync: the Go JSON tags are the source.

export type Role = 'owner' | 'editor' | 'viewer';

export interface Timestamps {
  createdAt: string;
  updatedAt: string;
}

export interface User {
  id: number;
  email: string;
  name: string;
  isAdmin: boolean;
  createdAt: string;
}

export interface Workspace extends Timestamps {
  id: number;
  name: string;
  role: Role;
}

export interface Me {
  user: User;
  workspaces: Workspace[];
}

export interface Quota {
  maxVus: number;
  maxDurationSec: number;
  maxConcurrentRuns: number;
  maxRunsPerDay: number;
  maxFlowRunsPerDay: number;
}

// --- collections and requests ---------------------------------------------

export type Protocol = 'rest' | 'graphql' | 'websocket';
export type BodyType = 'none' | 'json' | 'raw' | 'form_urlencoded' | 'multipart' | 'binary';
export type AuthMode = 'inherit' | 'none' | 'profile';

export interface KV {
  key: string;
  value: string;
  enabled: boolean;
}

export interface FormField {
  key: string;
  type: 'text' | 'file';
  value?: string;
  enabled: boolean;
  fileName?: string;
  contentType?: string;
  contentBase64?: string;
}

export interface Check {
  type: string;
  name?: string;
  statuses?: number[];
  min?: number;
  max?: number;
  maxMs?: number;
  contains?: string;
  path?: string;
  equals?: unknown;
}

export interface RequestSettings {
  timeoutMs: number;
  followRedirects: boolean;
  maxRedirects: number;
  graphqlMethod: string;
}

/** The editable definition of a request (PUT replaces all of it). */
export interface GraphQLSpec {
  query: string;
  /** JSON text; may contain {{templates}}. */
  variables: string;
  operationName: string;
}

export interface RequestSpec {
  name: string;
  protocol: Protocol;
  method: string;
  url: string;
  queryParams: KV[];
  headers: KV[];
  cookies: KV[];
  bodyType: BodyType;
  body: string | null;
  form: FormField[];
  graphql: GraphQLSpec | null;
  /** WebSocket steps are edited in phase 7; they round-trip untouched. */
  ws: WSSpec | null;
  checks: Check[];
  settings: RequestSettings;
  insecureSkipTlsVerify: boolean;
  authMode: AuthMode;
  authProfileId: number | null;
  hooksScript: string | null;
  /** Turns the rows of a file into request bodies. It runs in the browser only. */
  fileScript: FileScript | null;
}

export type FileScriptLanguage = 'python' | 'javascript';

export interface FileScript {
  language: FileScriptLanguage;
  source: string;
}

export interface WSMatch {
  type: 'contains' | 'regex' | 'jsonpath_equals';
  value?: string;
  path?: string;
  equals?: unknown;
}

export interface WSStep {
  type: 'send' | 'expect' | 'wait' | 'ping' | 'close';
  payloadType?: string;
  payload?: string;
  match?: WSMatch;
  timeoutMs?: number;
  durationMs?: number;
}

export interface WSHold {
  seconds: number;
  everyMs: number;
  payloadType: string;
  payload: string;
}

export interface WSSpec {
  subprotocols: string[];
  sessionMode: 'steps' | 'hold';
  steps: WSStep[];
  hold?: WSHold | null;
}

export interface StoredRequest extends RequestSpec, Timestamps {
  id: number;
  collectionId: number;
  sortOrder: number;
}

export interface RequestSummary {
  id: number;
  collectionId: number;
  name: string;
  protocol: Protocol;
  method: string;
  sortOrder: number;
}

export interface CollectionSpec {
  name: string;
  authProfileId: number | null;
  hooksScript: string | null;
}

export interface Collection extends CollectionSpec, Timestamps {
  id: number;
  parentId: number | null;
  sortOrder: number;
}

export interface CollectionTree {
  collections: Collection[];
  requests: RequestSummary[];
}

// --- environments and auth profiles ---------------------------------------

export interface Variable {
  key: string;
  /** Absent for secrets: values are write-only. */
  value?: string;
  isSecret: boolean;
  hasValue?: boolean;
}

export interface Environment extends Timestamps {
  id: number;
  name: string;
  variables: Variable[];
}

export interface VariableInput {
  key: string;
  /** null on a secret keeps the stored value. */
  value: string | null;
  isSecret: boolean;
}

export interface EnvironmentInput {
  name: string;
  variables: VariableInput[];
}

export type AuthType =
  | 'none'
  | 'bearer'
  | 'basic'
  | 'digest'
  | 'api_key'
  | 'oauth2_client_credentials'
  | 'oauth2_password'
  | 'login_flow'
  | 'cookie_session';

export interface AuthProfile extends Timestamps {
  id: number;
  name: string;
  type: AuthType;
  config: Record<string, unknown>;
  secrets: Record<string, { hasValue: boolean }>;
}

export interface AuthProfileInput {
  name: string;
  type: AuthType;
  config: Record<string, unknown>;
  /** A string sets the value, null deletes it, an absent key keeps it. */
  secrets: Record<string, string | null>;
}

// --- load profiles and runs -----------------------------------------------

export type LoadKind = 'load' | 'stress' | 'spike' | 'soak' | 'custom';

export interface Stage {
  durationSec: number;
  target: number;
}

export interface ThinkTime {
  minMs: number;
  maxMs: number;
}

export interface LoadSpec {
  executor: string;
  vus?: number;
  durationSec?: number;
  startVus?: number;
  stages?: Stage[];
  rate?: number;
  startRate?: number;
  timeUnitSec?: number;
  preAllocatedVus?: number;
  maxVus?: number;
  iterations?: number;
  maxDurationSec?: number;
  thinkTime: ThinkTime;
  gracefulStopSec?: number;
}

export interface Threshold {
  metric: string;
  stat: string;
  op: '<' | '<=' | '>' | '>=';
  value: number;
  abortOnFail: boolean;
}

export interface LoadProfileSpec {
  name: string;
  kind: LoadKind;
  spec: LoadSpec;
  thresholds: Threshold[];
}

export interface LoadProfile extends LoadProfileSpec, Timestamps {
  id: number;
}

export type RunKind = 'load' | 'debug' | 'flow';
export type RunStatus = 'queued' | 'running' | 'passed' | 'failed' | 'aborted' | 'error';

export interface DurationStats {
  avg: number;
  p50: number;
  p90: number;
  p95: number;
  p99: number;
  max: number;
}

export interface ThresholdResult {
  metric: string;
  expression: string;
  ok: boolean;
}

export interface CheckSummary {
  name: string;
  passes: number;
  fails: number;
}

export interface RunSummary {
  totalRequests: number;
  failedRequests: number;
  errorRate: number;
  avgRps: number;
  maxVus: number;
  durationMs: DurationStats;
  dataSentBytes: number;
  dataReceivedBytes: number;
  /** Errors thrown by the request's hooks script (the script_errors metric). */
  scriptErrors: number;
  thresholds: ThresholdResult[];
  checks: CheckSummary[];
  statusCodes: Record<string, number>;
}

export interface Run {
  id: string;
  kind: RunKind;
  status: RunStatus;
  requestId: number | null;
  /** The automation flow of a flow run; null for other runs and once the flow is deleted. */
  flowId: number | null;
  environmentId: number | null;
  loadProfileId: number | null;
  targetHost: string;
  exitCode: number | null;
  error?: string;
  createdBy: number;
  queuedAt: string;
  startedAt: string | null;
  finishedAt: string | null;
  abortRequested: boolean;
  logLinesDropped: number;
  requestName: string;
  load?: {
    loadProfileId: number | null;
    name: string;
    kind: LoadKind;
    spec: LoadSpec;
    thresholds: Threshold[];
  };
  summary?: RunSummary;
  /** Flow runs only: how many steps ended how. */
  steps?: FlowRunCounts;
}

export interface RunPage {
  items: Run[];
  nextBefore: number | null;
  /** With a page number: how many runs match the filter, and the page shown. */
  total: number | null;
  page: number | null;
  pageSize: number | null;
}

export type McpAction = 'read' | 'create' | 'update' | 'delete' | 'unknown';
export type McpStatus = 'started' | 'done' | 'unchanged' | 'refused' | 'failed' | 'interrupted';

/** One field of a request before and after a call of an AI tool. */
export interface McpChange {
  field: string;
  before: string;
  after: string;
  /** The part that differs is not shown: a credential, or the end of a long text. */
  hidden: boolean;
}

export interface McpItem {
  type: string;
  /** 0 when it was not stored. */
  id: number;
  name: string;
  method: string;
  url: string;
  outcome: string;
  reason: string;
  changes: McpChange[];
}

/** One call of an AI tool to the MCP server. The server has masked all texts. */
export interface McpActivity {
  id: number;
  userId: number | null;
  tool: string;
  action: McpAction;
  status: McpStatus;
  summary: string;
  client: string;
  durationMs: number | null;
  createdAt: string;
}

export interface McpActivityWithDetail extends McpActivity {
  detail: { error: string; items: McpItem[]; warnings: string[]; shortened: boolean };
}

export interface McpActivityPage {
  items: McpActivity[];
  total: number;
}

/** How an AI provider can be connected: with an API key or by logging in. */
export type AiMethod = 'key' | 'login';

/** A company whose AI models the chat can use. */
export interface AiProvider {
  id: string;
  name: string;
  methods: AiMethod[];
  /** The user's own connection. The key or login itself never leaves the server. */
  connection: { method: AiMethod; account: string; connectedAt: string } | null;
  /** Who was logged in last, if the provider remembers it. */
  account: string;
  /** A login that was started and has not worked, or not yet. */
  login: { waiting: boolean; problem: string } | null;
}

export interface AiModel {
  id: string;
  name: string;
}

export interface AiConfirmItem {
  id: number;
  name: string;
  method: string;
  url: string;
}

/** What the AI wants to delete. Nothing happens before the person has confirmed it. */
export interface AiConfirm {
  callId: string;
  items: AiConfirmItem[];
}

export interface AiChat {
  id: number;
  title: string;
  provider: string;
  model: string;
  /** The AI is answering, here or in another window. */
  busy: boolean;
  confirm: AiConfirm | null;
  updatedAt: string;
}

/** A request or automation test that is open beside the chat. */
export interface AiOpenItem {
  type: 'request' | 'flow';
  id: number;
}

/** Why an answer ended early. */
export type AiStop = 'stopped' | 'length' | 'refused' | 'error' | 'steps';

export interface AiChatEntry {
  seq: number;
  kind: 'user' | 'assistant' | 'result';
  text: string;
  createdAt: string;
  /** Of the user. */
  open: AiOpenItem | null;
  /** A token in the message was replaced by a mark, and not passed on to the AI. */
  masked: boolean;
  /** Of the assistant: what it said about its progress. */
  notes: string[];
  stop: AiStop | null;
  /** With stop "error": what went wrong. */
  problem: string;
  /** Of a result: which tool was called, and how that went. */
  tool: string;
  status: McpStatus | null;
  /** The entry in the AI activity; 0 if there is none. */
  activityId: number;
}

export interface AiChatWithEntries extends AiChat {
  entries: AiChatEntry[];
}

/** Something that happens while the AI works. At most one field is set. */
export interface AiChatEvent {
  entry: AiChatEntry | null;
  /** More text of the next assistant entry. */
  text: string;
  note: string;
  /** A tool that starts to run. */
  tool: string;
  confirm: AiConfirm | null;
  done: boolean;
  /** With done: the app failed. */
  error: string;
}

export interface MetricSample {
  t: number;
  vus: number;
  requests: number;
  failed: number;
  rps: number;
  avgMs: number;
  p95Ms: number;
  errorRate: number;
  checksPassed: number;
  checksFailed: number;
  dataSent: number;
  dataReceived: number;
  statusCodes?: Record<string, number>;
}

export interface RunLog {
  seq: number;
  tOffsetMs: number;
  level: string;
  source: string;
  message: string;
}

export type RunEvent =
  | { type: 'status'; run: Run }
  | { type: 'metrics'; samples: MetricSample[] }
  | { type: 'log'; logs: RunLog[] }
  | { type: 'steps'; steps: RunStep[] };

// --- automation flows -----------------------------------------------------

export type FlowOnFailure = 'stop' | 'continue';

/** One box on the canvas: a saved request and how to run it. */
export interface FlowNode {
  id: string;
  requestId: number;
  x: number;
  y: number;
  /** Left out of runs. */
  disabled: boolean;
  onFailure: FlowOnFailure;
  delayMs: number;
  retries: number;
  retryDelayMs: number;
}

export type FlowFrom = 'body' | 'header' | 'cookie' | 'status';
export type FlowTo = 'query' | 'header' | 'body' | 'variable';

/** Passes one value from a line's source response into its target request. */
export interface FlowMapping {
  from: FlowFrom;
  /** JSONPath, header name or cookie name; empty for the status code. */
  path: string;
  to: FlowTo;
  name: string;
  /** An AI chose the path without having seen a response, and nobody has checked it. */
  unverified?: boolean;
}

/** A line: target runs after source. */
export interface FlowEdge {
  id: string;
  source: string;
  target: string;
  mappings: FlowMapping[];
}

export interface FlowGraph {
  nodes: FlowNode[];
  edges: FlowEdge[];
}

export interface FlowSpec extends FlowGraph {
  name: string;
}

export interface FlowLastRun {
  id: string;
  status: RunStatus;
  queuedAt: string;
  startedAt: string | null;
  finishedAt: string | null;
}

export interface Flow extends FlowSpec, Timestamps {
  id: number;
  lastRun: FlowLastRun | null;
}

export interface FlowRunCounts {
  total: number;
  passed: number;
  failed: number;
  skipped: number;
}

export type StepStatus = 'pending' | 'running' | 'passed' | 'failed' | 'skipped';

export interface RunStep {
  seq: number;
  nodeId: string;
  name: string;
  method: string;
  status: StepStatus;
  /** Null when nothing was sent, 0 when no response was received. */
  httpStatus: number | null;
  attempts: number;
  durationMs: number;
  error?: string;
}

/** A value a step received from an earlier one. */
export interface StepInput extends FlowMapping {
  fromStep: number;
  value: string;
}

export interface RunStepDetail extends RunStep {
  request: DebugRequest | null;
  response: DebugResponse | null;
  checks: DebugCheck[];
  auth: DebugAuthStep[];
  inputs: StepInput[];
  warnings: string[];
}

// --- debug send -----------------------------------------------------------

export interface DebugRequest {
  method: string;
  url: string;
  headers: Record<string, string[]>;
  body: string;
  bodyTruncated: boolean;
}

export interface DebugResponse {
  /** "base64" for binary bodies such as images and documents; absent or "text" otherwise. */
  bodyEncoding?: 'text' | 'base64';
  /** For binary bodies: the type the bytes announce (declared, or sniffed when missing). */
  bodyMime?: string;
  status: number;
  proto: string;
  headers: Record<string, string[]>;
  body: string;
  bodyBytes: number;
  bodyTruncated: boolean;
  timings: Record<string, number>;
  error?: string;
  errorCode?: number;
}

export interface DebugCheck {
  name: string;
  passed: boolean;
}

/** One credential acquisition (token request, login, retry after a 401); never carries the credential. */
export interface DebugAuthStep {
  step: string;
  method?: string;
  url?: string;
  status?: number;
  durationMs?: number;
  ok: boolean;
  message?: string;
  expiresInSec?: number;
  ttlSeconds?: number;
}

/** What one iteration of a debug run did (a dry run may have several). */
export interface DebugIteration {
  iteration: number;
  request: DebugRequest | null;
  response: DebugResponse | null;
  checks: DebugCheck[];
  auth: DebugAuthStep[];
  warnings: string[];
  error?: string;
}

export interface DebugResult {
  runId: string;
  status: RunStatus;
  durationMs: number;
  request: DebugRequest | null;
  response: DebugResponse | null;
  checks: DebugCheck[];
  auth: DebugAuthStep[];
  /** One entry per iteration; the fields above describe the last one. */
  iterations: DebugIteration[];
  logs: string[];
  warnings: string[];
  error?: string;
}

export type DatasetStrategy = 'sequential' | 'random' | 'per-vu' | 'unique-once';

/** Dataset attachment of a run, Send or dry run. */
export interface DatasetUse {
  datasetId?: number;
  datasetStrategy?: DatasetStrategy;
  datasetOnExhausted?: 'stop' | 'wrap';
}

export interface SendInput extends DatasetUse {
  environmentId?: number | null;
  request?: RequestSpec;
  /** Sends the body exactly as given: {{…}} in it stays text. */
  literalBody?: boolean;
}

export interface Dataset {
  id: number;
  name: string;
  format: 'csv' | 'json';
  rowCount: number;
  columns: string[];
  sizeBytes: number;
  sha256: string;
  createdAt: string;
}

export interface DatasetPreview {
  columns: string[];
  rows: Record<string, unknown>[];
  totalRows: number;
}

export interface ScriptIssue {
  line: number;
  column: number;
  message: string;
}

export interface ScriptValidation {
  valid: boolean;
  issues: ScriptIssue[];
}

export interface DryRunInput extends DatasetUse {
  environmentId?: number | null;
  request?: RequestSpec;
  iterations: number;
  send: boolean;
}
