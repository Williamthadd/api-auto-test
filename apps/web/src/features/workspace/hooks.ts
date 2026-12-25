import { useQuery } from '@tanstack/react-query';
import { useParams } from 'react-router';
import {
  fetchAuthProfiles,
  fetchDatasets,
  fetchEnvironments,
  fetchLoadProfiles,
  fetchMe,
  fetchQuota,
  fetchTree,
} from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { Workspace } from '../../api/types';
import { useWorkspaceUI } from '../../store/workspace-ui';

/** The :workspaceId route parameter as a number (NaN when absent or malformed). */
export function useWorkspaceId(): number {
  const { workspaceId } = useParams();
  return workspaceId && /^\d+$/.test(workspaceId) ? Number(workspaceId) : NaN;
}

export function useMe() {
  return useQuery({ queryKey: qk.me, queryFn: fetchMe, staleTime: 60_000 });
}

/** The current workspace (from /me), or undefined while loading / when not a member. */
export function useCurrentWorkspace(): Workspace | undefined {
  const id = useWorkspaceId();
  return useMe().data?.workspaces.find((w) => w.id === id);
}

/** Viewers can look at everything but change nothing. */
export function useCanEdit(): boolean {
  const role = useCurrentWorkspace()?.role;
  return role === 'owner' || role === 'editor';
}

export function useTree(ws: number) {
  return useQuery({
    queryKey: qk.tree(ws),
    queryFn: () => fetchTree(ws),
    // An AI may have added requests through the MCP server in the meantime.
    refetchOnWindowFocus: 'always',
  });
}

export function useEnvironments(ws: number) {
  return useQuery({ queryKey: qk.environments(ws), queryFn: () => fetchEnvironments(ws) });
}

export function useAuthProfiles(ws: number) {
  return useQuery({ queryKey: qk.authProfiles(ws), queryFn: () => fetchAuthProfiles(ws) });
}

export function useDatasets(ws: number) {
  return useQuery({ queryKey: qk.datasets(ws), queryFn: () => fetchDatasets(ws) });
}

export function useLoadProfiles(ws: number) {
  return useQuery({ queryKey: qk.loadProfiles(ws), queryFn: () => fetchLoadProfiles(ws) });
}

export function useQuota(ws: number) {
  return useQuery({ queryKey: qk.quota(ws), queryFn: () => fetchQuota(ws) });
}

/**
 * The selected environment id for the workspace. A stored choice that no
 * longer exists (deleted environment) reads as "none".
 */
export function useSelectedEnvironment(ws: number) {
  const stored = useWorkspaceUI((s) => s.environmentByWorkspace[String(ws)] ?? null);
  const setEnvironment = useWorkspaceUI((s) => s.setEnvironment);
  const envs = useEnvironments(ws).data;
  const environment = envs?.find((e) => e.id === stored);
  return {
    environmentId: environment ? environment.id : null,
    environment,
    setEnvironmentId: (id: number | null) => {
      setEnvironment(ws, id);
    },
  };
}
