import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { CurlExportDialog } from './CurlExportDialog';
import { newRequestSpec } from './requestSpec';

const spec = {
  ...newRequestSpec('Create'),
  method: 'POST',
  url: '{{baseUrl}}/items',
  headers: [{ key: 'Content-Type', value: 'application/json', enabled: true }],
  bodyType: 'json' as const,
  body: '{"a":1}',
};

/** Replaces the browser clipboard for one test (jsdom has none). */
function stubClipboard(writeText: (text: string) => Promise<void>) {
  Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
}

afterEach(() => {
  Reflect.deleteProperty(navigator, 'clipboard');
});

describe('CurlExportDialog', () => {
  it('shows the command and copies it', async () => {
    const writeText = vi.fn(() => Promise.resolve());
    stubClipboard(writeText);
    render(<CurlExportDialog spec={spec} authNote="Auth note here" onClose={() => undefined} />);

    const box = screen.getByLabelText('cURL command');
    expect(box).toHaveValue(
      "curl '{{baseUrl}}/items' \\\n  -H 'Content-Type: application/json' \\\n  --data-raw '{\"a\":1}' \\\n  -L \\\n  --max-redirs 10",
    );
    expect(screen.getByText('Auth note here')).toBeInTheDocument();
    expect(screen.getByText(/variables\}\} are kept as written/)).toBeInTheDocument();

    await userEvent.click(screen.getByRole('button', { name: 'Copy' }));
    expect(writeText).toHaveBeenCalledWith((box as HTMLTextAreaElement).value);
    expect(await screen.findByText('Copied to the clipboard.')).toBeInTheDocument();
  });

  it('says how to copy by hand when the browser refuses', async () => {
    stubClipboard(() => Promise.reject(new Error('denied')));
    render(<CurlExportDialog spec={spec} onClose={() => undefined} />);
    await userEvent.click(screen.getByRole('button', { name: 'Copy' }));
    expect(await screen.findByText(/did not allow copying/)).toBeInTheDocument();
  });

  it('explains that WebSocket requests cannot be copied', () => {
    render(
      <CurlExportDialog
        spec={{ ...newRequestSpec('WS'), protocol: 'websocket', url: 'wss://x.test' }}
        onClose={() => undefined}
      />,
    );
    expect(screen.getByRole('alert')).toHaveTextContent(/WebSocket/);
    expect(screen.queryByRole('button', { name: 'Copy' })).not.toBeInTheDocument();
  });
});
