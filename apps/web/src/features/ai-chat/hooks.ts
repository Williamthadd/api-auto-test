import { useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { useMatch } from 'react-router';
import { ApiError } from '../../api/client';
import { fetchAiModels, fetchAiProviders, fetchFlows } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { AiModel, AiOpenItem, AiProvider } from '../../api/types';
import { useWorkspaceUI, type AiModelChoice } from '../../store/workspace-ui';
import { useTree } from '../workspace/hooks';

const LOGIN_CHECK_MS = 1500;

export function useAiProviders() {
  return useQuery({
    queryKey: qk.aiProviders,
    queryFn: fetchAiProviders,
    staleTime: 60_000,
    // The person logs in in another window, and only the server hears of it.
    refetchInterval: ({ state }) =>
      state.data?.some((p) => p.login?.waiting) ? LOGIN_CHECK_MS : false,
  });
}

/** What is open beside the chat: "this request" in a message means it. */
export function useOpenItem(ws: number): (AiOpenItem & { name: string; edited: boolean }) | null {
  const request = useMatch('/w/:workspaceId/r/:id/*')?.params.id;
  const flow = useMatch('/w/:workspaceId/flows/:id')?.params.id;
  const type = request ? 'request' : 'flow';
  const id = Number(request ?? flow);
  const valid = Number.isInteger(id) && id > 0;
  const tree = useTree(ws).data;
  const flows = useQuery({
    queryKey: qk.flows(ws),
    queryFn: () => fetchFlows(ws),
    enabled: valid && type === 'flow',
  }).data;
  const edited = useWorkspaceUI(
    (s) => (type === 'request' ? s.drafts[id] : s.flowDrafts[id]) !== undefined,
  );
  if (!valid) return null;
  const name = (type === 'request' ? tree?.requests : flows)?.find((x) => x.id === id)?.name;
  return name === undefined ? null : { type, id, name, edited };
}

export interface ModelGroup {
  provider: AiProvider;
  models: AiModel[];
  loading: boolean;
  error: unknown;
}

/** The models of all connected providers, and the one for the next chat. */
export function useModels(providers: readonly AiProvider[]): {
  groups: ModelGroup[];
  choice: AiModelChoice | null;
} {
  const qc = useQueryClient();
  const connected = providers.filter((p) => p.connection !== null);
  const results = useQueries({
    queries: connected.map((p) => ({
      queryKey: qk.aiModels(p.id, p.connection?.connectedAt ?? ''),
      queryFn: async () => {
        try {
          return await fetchAiModels(p.id);
        } catch (e) {
          // A login that has ended is no connection any more.
          if (e instanceof ApiError && e.code === 'ai_key_rejected') {
            void qc.invalidateQueries({ queryKey: qk.aiProviders });
          }
          throw e;
        }
      },
      staleTime: 10 * 60_000,
      retry: false,
    })),
  });
  const groups = connected.map((provider, i) => ({
    provider,
    models: results[i]?.data ?? [],
    loading: results[i]?.isPending ?? false,
    error: results[i]?.error ?? null,
  }));
  const stored = useWorkspaceUI((s) => s.chatModel);
  const known = groups.some(
    (g) => g.provider.id === stored?.provider && g.models.some((m) => m.id === stored.model),
  );
  if (known) return { groups, choice: stored };
  if (groups.some((g) => g.loading && g.provider.id === stored?.provider)) {
    return { groups, choice: null };
  }
  for (const g of groups) {
    const model = g.models[0];
    if (model) return { groups, choice: { provider: g.provider.id, model: model.id } };
  }
  return { groups, choice: null };
}
