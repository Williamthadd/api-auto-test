import { API_BASE } from './client';

/**
 * WebSocket URL of a run's live stream. The dev server proxies `/api` with
 * WebSocket upgrades enabled, so the page's own origin is used.
 */
export function runStreamUrl(
  workspaceId: number,
  runId: string,
  loc: Pick<Location, 'protocol' | 'host'> = window.location,
): string {
  const scheme = loc.protocol === 'https:' ? 'wss:' : 'ws:';
  return `${scheme}//${loc.host}${API_BASE}/workspaces/${String(workspaceId)}/runs/${runId}/stream`;
}

/** WebSocket close code used by the server when a run has finished. */
export const NORMAL_CLOSURE = 1000;
