import { screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { renderApp, routeFetch } from '../../test/utils';
import { ScriptEditorPanel } from './ScriptEditorPanel';

function setup(script: string, onChange = vi.fn()) {
  const api = routeFetch({
    'POST /workspaces/1/script/validate': (body) => {
      const s = (body as { script: string }).script;
      if (s.includes('https://')) {
        return {
          valid: false,
          issues: [
            {
              line: 2,
              column: 15,
              message: 'remote import "https://evil.test/a.js" is not allowed',
            },
          ],
        };
      }
      return { valid: true, issues: [] };
    },
  });
  renderApp(
    <ScriptEditorPanel
      workspaceId={1}
      value={script}
      onChange={onChange}
      readOnly={false}
      label="Hooks script"
    />,
    '/',
  );
  return { api, onChange };
}

describe('ScriptEditorPanel', () => {
  it('shows an empty state and offers the template for a request without a script', () => {
    setup('');
    expect(screen.getByText(/No script. Hooks are optional./)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Insert template' })).toBeInTheDocument();
  });

  it('reports a clean script', async () => {
    setup('export function setup() {}\n');
    expect(await screen.findByText('No problems found')).toBeInTheDocument();
  });

  it('lists problems with their line and column', async () => {
    setup("import x from 'https://evil.test/a.js';\n");
    const list = await screen.findByRole('list', { name: 'Script problems' });
    expect(list).toHaveTextContent('line 2:15');
    expect(list).toHaveTextContent('remote import');
    expect(screen.getByText('1 problem')).toBeInTheDocument();
  });

  it('does not check an empty script', async () => {
    const { api } = setup('');
    await waitFor(() => {
      expect(api.calls.some((c) => c.path.endsWith('/script/validate'))).toBe(false);
    });
  });
});
