import { create } from 'zustand';
import { createJSONStorage, persist } from 'zustand/middleware';
import type { DebugResult, FlowSpec, RequestSpec } from '../api/types';
import {
  CHAT_DEFAULT,
  clamp,
  RESPONSE_DEFAULT,
  RESULTS_DEFAULT,
  SIDEBAR_DEFAULT,
} from '../lib/layout';

/** Panel sizes in px, persisted per viewer. */
export interface LayoutSizes {
  sidebarWidth: number;
  responseHeight: number;
  /** Results of an automation test, below its canvas. */
  resultsHeight: number;
  /** The AI chat on the right. */
  chatWidth: number;
}

/** A model of a provider of the AI chat. */
export interface AiModelChoice {
  provider: string;
  model: string;
}

// Client state only. Server data lives in TanStack Query.
//
// Unsaved request edits (`drafts`) are kept in memory: they survive switching
// tabs and pages, but not a browser reload. The selected environment per
// workspace is persisted, as a per-viewer convenience.

interface WorkspaceUIState {
  /** Panel sizes (dragged by the user). */
  layout: LayoutSizes;
  /** Changes one size by `change` px, kept within [min, max]. */
  nudgeLayout: (key: keyof LayoutSizes, change: number, min: number, max: number) => void;

  /** Unsaved request definitions, by request id. Absent = no unsaved changes. */
  drafts: Record<number, RequestSpec>;
  setDraft: (requestId: number, spec: RequestSpec) => void;
  clearDraft: (requestId: number) => void;

  /** Unsaved automation tests, by flow id. Absent = no unsaved changes. */
  flowDrafts: Record<number, FlowSpec>;
  setFlowDraft: (flowId: number, spec: FlowSpec) => void;
  clearFlowDraft: (flowId: number) => void;

  /** Open request tabs per workspace, in display order. */
  openTabs: Record<string, number[]>;
  openTab: (workspaceId: number, requestId: number) => void;
  closeTab: (workspaceId: number, requestId: number) => void;
  /** Closes several tabs at once. */
  closeTabs: (workspaceId: number, requestIds: readonly number[]) => void;

  /** Result of the last debug Send, by request id (not persisted). */
  lastSend: Record<number, DebugResult>;
  setLastSend: (requestId: number, result: DebugResult) => void;

  /** Whether the AI chat is shown, and the model for the next chat. */
  chatOpen: boolean;
  setChatOpen: (open: boolean) => void;
  chatModel: AiModelChoice | null;
  setChatModel: (choice: AiModelChoice) => void;

  /** Selected environment per workspace (null = none). */
  environmentByWorkspace: Record<string, number | null>;
  setEnvironment: (workspaceId: number, environmentId: number | null) => void;
}

export const useWorkspaceUI = create<WorkspaceUIState>()(
  persist(
    (set) => ({
      drafts: {},
      setDraft: (requestId, spec) => {
        set((s) => ({ drafts: { ...s.drafts, [requestId]: spec } }));
      },
      clearDraft: (requestId) => {
        set((s) => ({
          drafts: Object.fromEntries(
            Object.entries(s.drafts).filter(([id]) => Number(id) !== requestId),
          ),
        }));
      },

      flowDrafts: {},
      setFlowDraft: (flowId, spec) => {
        set((s) => ({ flowDrafts: { ...s.flowDrafts, [flowId]: spec } }));
      },
      clearFlowDraft: (flowId) => {
        set((s) => ({
          flowDrafts: Object.fromEntries(
            Object.entries(s.flowDrafts).filter(([id]) => Number(id) !== flowId),
          ),
        }));
      },

      openTabs: {},
      openTab: (workspaceId, requestId) => {
        set((s) => {
          const key = String(workspaceId);
          const tabs = s.openTabs[key] ?? [];
          if (tabs.includes(requestId)) return s;
          return { openTabs: { ...s.openTabs, [key]: [...tabs, requestId] } };
        });
      },
      closeTab: (workspaceId, requestId) => {
        set((s) => {
          const key = String(workspaceId);
          const tabs = (s.openTabs[key] ?? []).filter((id) => id !== requestId);
          return { openTabs: { ...s.openTabs, [key]: tabs } };
        });
      },
      closeTabs: (workspaceId, requestIds) => {
        set((s) => {
          const key = String(workspaceId);
          const tabs = (s.openTabs[key] ?? []).filter((id) => !requestIds.includes(id));
          return { openTabs: { ...s.openTabs, [key]: tabs } };
        });
      },

      lastSend: {},
      setLastSend: (requestId, result) => {
        set((s) => ({ lastSend: { ...s.lastSend, [requestId]: result } }));
      },

      layout: {
        sidebarWidth: SIDEBAR_DEFAULT,
        responseHeight: RESPONSE_DEFAULT,
        resultsHeight: RESULTS_DEFAULT,
        chatWidth: CHAT_DEFAULT,
      },
      nudgeLayout: (key, change, min, max) => {
        set((s) => ({ layout: { ...s.layout, [key]: clamp(s.layout[key] + change, min, max) } }));
      },

      chatOpen: false,
      setChatOpen: (chatOpen) => {
        set({ chatOpen });
      },
      chatModel: null,
      setChatModel: (chatModel) => {
        set({ chatModel });
      },

      environmentByWorkspace: {},
      setEnvironment: (workspaceId, environmentId) => {
        set((s) => ({
          environmentByWorkspace: {
            ...s.environmentByWorkspace,
            [String(workspaceId)]: environmentId,
          },
        }));
      },
    }),
    {
      name: 'aat.workspace-ui',
      storage: createJSONStorage(() => localStorage),
      // Only choices of the viewer are persisted; the rest is in-memory.
      partialize: (s) => ({
        environmentByWorkspace: s.environmentByWorkspace,
        layout: s.layout,
        chatOpen: s.chatOpen,
        chatModel: s.chatModel,
      }),
      // Sizes stored by an earlier version may lack a panel that was added since.
      merge: (stored, initial) => {
        const s = (stored ?? {}) as Partial<WorkspaceUIState>;
        return { ...initial, ...s, layout: { ...initial.layout, ...s.layout } };
      },
    },
  ),
);
