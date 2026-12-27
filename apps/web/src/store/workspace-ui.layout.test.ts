import { beforeEach, describe, expect, it } from 'vitest';
import { CHAT_DEFAULT, RESPONSE_DEFAULT, RESULTS_DEFAULT, SIDEBAR_DEFAULT } from '../lib/layout';
import { useWorkspaceUI } from './workspace-ui';

describe('layout sizes in the workspace store', () => {
  beforeEach(() => {
    useWorkspaceUI.setState({
      layout: {
        sidebarWidth: SIDEBAR_DEFAULT,
        responseHeight: RESPONSE_DEFAULT,
        resultsHeight: RESULTS_DEFAULT,
        chatWidth: CHAT_DEFAULT,
      },
    });
  });

  it('nudges a size and keeps it within the bounds', () => {
    useWorkspaceUI.getState().nudgeLayout('sidebarWidth', 40, 200, 560);
    expect(useWorkspaceUI.getState().layout.sidebarWidth).toBe(SIDEBAR_DEFAULT + 40);

    useWorkspaceUI.getState().nudgeLayout('sidebarWidth', 10_000, 200, 560);
    expect(useWorkspaceUI.getState().layout.sidebarWidth).toBe(560);

    useWorkspaceUI.getState().nudgeLayout('responseHeight', -10_000, 96, 900);
    expect(useWorkspaceUI.getState().layout.responseHeight).toBe(96);
  });

  it('completes sizes stored before a panel existed', async () => {
    localStorage.setItem(
      'aat.workspace-ui',
      JSON.stringify({
        state: { layout: { sidebarWidth: 300, responseHeight: 200 }, environmentByWorkspace: {} },
        version: 0,
      }),
    );
    await useWorkspaceUI.persist.rehydrate();
    expect(useWorkspaceUI.getState().layout).toEqual({
      sidebarWidth: 300,
      responseHeight: 200,
      resultsHeight: RESULTS_DEFAULT,
      chatWidth: CHAT_DEFAULT,
    });
  });
});
