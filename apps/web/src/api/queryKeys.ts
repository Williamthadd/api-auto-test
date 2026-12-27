import type { McpActivityFilter, RunListFilter } from './endpoints';

/** TanStack Query keys. Everything workspace-scoped starts with ['ws', id]. */
export const qk = {
  me: ['me'] as const,
  workspace: (ws: number) => ['ws', ws] as const,
  quota: (ws: number) => ['ws', ws, 'quota'] as const,
  tree: (ws: number) => ['ws', ws, 'tree'] as const,
  /** Every opened request, for changes that affect any of them (an AI's). */
  anyRequest: (ws: number) => ['ws', ws, 'request'] as const,
  request: (ws: number, id: number) => ['ws', ws, 'request', id] as const,
  environments: (ws: number) => ['ws', ws, 'environments'] as const,
  authProfiles: (ws: number) => ['ws', ws, 'auth-profiles'] as const,
  loadProfiles: (ws: number) => ['ws', ws, 'load-profiles'] as const,
  datasets: (ws: number) => ['ws', ws, 'datasets'] as const,
  datasetPreview: (ws: number, id: number) => ['ws', ws, 'dataset', id, 'preview'] as const,
  scriptCheck: (ws: number, script: string) => ['ws', ws, 'script-check', script] as const,
  runs: (ws: number, f?: RunListFilter) =>
    f ? (['ws', ws, 'runs', f] as const) : (['ws', ws, 'runs'] as const),
  run: (ws: number, id: string) => ['ws', ws, 'run', id] as const,
  runMetrics: (ws: number, id: string) => ['ws', ws, 'run', id, 'metrics'] as const,
  runSteps: (ws: number, id: string) => ['ws', ws, 'run', id, 'steps'] as const,
  runStep: (ws: number, id: string, nodeId: string) =>
    ['ws', ws, 'run', id, 'steps', nodeId] as const,
  flows: (ws: number) => ['ws', ws, 'flows'] as const,
  /** Every opened flow, for changes that affect any of them (deleted runs). */
  anyFlow: (ws: number) => ['ws', ws, 'flow'] as const,
  flow: (ws: number, id: number) => ['ws', ws, 'flow', id] as const,
  mcpActivities: (ws: number, f: McpActivityFilter) => ['ws', ws, 'mcp-activities', f] as const,
  /** With the status, because the details come when the call ends. */
  mcpActivity: (ws: number, id: number, status: string) =>
    ['ws', ws, 'mcp-activity', id, status] as const,
  /** The AI providers belong to the user, not to a workspace. */
  aiProviders: ['ai', 'providers'] as const,
  /** With the time of the connection, because another account can have other models. */
  aiModels: (provider: string, connectedAt: string) =>
    ['ai', 'models', provider, connectedAt] as const,
  aiChats: (ws: number) => ['ws', ws, 'ai-chats'] as const,
  aiChat: (ws: number, id: number) => ['ws', ws, 'ai-chat', id] as const,
  runLogs: (ws: number, id: string) => ['ws', ws, 'run', id, 'logs'] as const,
};
