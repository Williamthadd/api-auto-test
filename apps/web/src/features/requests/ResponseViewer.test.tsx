import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { DebugResult } from '../../api/types';
import { ApiError } from '../../api/client';
import { ResponseViewer } from './ResponseViewer';
import { must } from '../../test/must';

function result(over: Partial<DebugResult> = {}): DebugResult {
  return {
    runId: 'R1',
    status: 'passed',
    durationMs: 480,
    request: {
      method: 'GET',
      url: 'http://127.0.0.1:8090/auth/bearer',
      headers: { Authorization: ['Bearer ***'] },
      body: '',
      bodyTruncated: false,
    },
    response: {
      status: 200,
      proto: 'HTTP/1.1',
      headers: { 'Content-Type': ['application/json'] },
      body: '{"authenticated":true}',
      bodyBytes: 22,
      bodyTruncated: false,
      timings: { duration: 3.2, waiting: 2.1 },
    },
    checks: [{ name: 'status is 2xx', passed: true }],
    auth: [],
    iterations: [],
    logs: [],
    warnings: [],
    ...over,
  };
}

describe('ResponseViewer', () => {
  it('invites you to send when there is no result', () => {
    render(<ResponseViewer result={undefined} pending={false} error={null} />);
    expect(screen.getByText('No response yet')).toBeInTheDocument();
  });

  it('shows status, size, checks and a pretty-printed JSON body', () => {
    render(<ResponseViewer result={result()} pending={false} error={null} />);
    expect(screen.getByText('200')).toBeInTheDocument();
    expect(screen.getByText('22 B')).toBeInTheDocument();
    expect(screen.getByText('1/1 checks passed')).toBeInTheDocument();
    expect(screen.getByText(/"authenticated": true/)).toBeInTheDocument();
  });

  it('shows the masked outgoing request and never an unmasked credential', async () => {
    render(<ResponseViewer result={result()} pending={false} error={null} />);
    await userEvent.click(screen.getByRole('tab', { name: 'Request' }));
    expect(screen.getByText('Bearer ***')).toBeInTheDocument();
    expect(screen.queryByText(/testbed-token/)).not.toBeInTheDocument();
  });

  it('lists failed checks, warnings and connection errors', async () => {
    render(
      <ResponseViewer
        result={result({
          status: 'failed',
          checks: [{ name: 'status is 2xx', passed: false }],
          warnings: ['unresolved variable {{nope}}'],
          response: {
            ...must(result().response),
            status: 0,
            error: 'connection refused',
            errorCode: 1212,
          },
        })}
        pending={false}
        error={null}
      />,
    );
    expect(screen.getByText(/connection refused \(k6 error 1212\)/)).toBeInTheDocument();
    expect(screen.getByText('unresolved variable {{nope}}')).toBeInTheDocument();
    await userEvent.click(screen.getByRole('tab', { name: /Checks/ }));
    expect(screen.getByText('fail')).toBeInTheDocument();
  });

  it('flags a truncated body', () => {
    const base = result();
    render(
      <ResponseViewer
        result={result({
          response: {
            ...must(base.response),
            bodyTruncated: true,
            bodyBytes: 900_000,
            body: 'abc',
          },
        })}
        pending={false}
        error={null}
      />,
    );
    expect(screen.getByText(/Showing the first/)).toBeInTheDocument();
  });

  it('shows API errors such as a blocked target', () => {
    render(
      <ResponseViewer
        result={undefined}
        pending={false}
        error={
          new ApiError('target resolves to 169.254.169.254 (link-local)', 403, 'target_blocked')
        }
      />,
    );
    expect(screen.getByRole('alert')).toHaveTextContent('169.254.169.254');
  });

  it('shows progress while sending', () => {
    render(<ResponseViewer result={undefined} pending error={null} />);
    expect(screen.getByRole('status')).toHaveTextContent('Sending');
  });
});

describe('ResponseViewer authentication steps', () => {
  it('lists how the credential was obtained, without any credential', () => {
    render(
      <ResponseViewer
        result={result({
          auth: [
            {
              step: 'oauth2 client_credentials',
              method: 'POST',
              url: 'http://127.0.0.1:8090/oauth/token',
              status: 200,
              durationMs: 3.2,
              ok: true,
              expiresInSec: 3600,
            },
            { step: 'retry after 401', ok: true },
          ],
        })}
        pending={false}
        error={null}
      />,
    );
    const section = screen.getByRole('region', { name: 'Authentication' });
    expect(section).toHaveTextContent('oauth2 client_credentials');
    expect(section).toHaveTextContent('POST http://127.0.0.1:8090/oauth/token');
    expect(section).toHaveTextContent('→ 200');
    expect(section).toHaveTextContent('token valid for 3600 s');
    expect(section).toHaveTextContent('retry after 401');
  });

  it('shows why an acquisition failed', () => {
    render(
      <ResponseViewer
        result={result({
          auth: [{ step: 'login', ok: false, status: 401, message: 'login answered HTTP 401' }],
        })}
        pending={false}
        error={null}
      />,
    );
    const section = screen.getByRole('region', { name: 'Authentication' });
    expect(section).toHaveTextContent('failed');
    expect(section).toHaveTextContent('login answered HTTP 401');
  });

  it('shows no authentication section for static credentials', () => {
    render(<ResponseViewer result={result()} pending={false} error={null} />);
    expect(screen.queryByRole('region', { name: 'Authentication' })).not.toBeInTheDocument();
  });
});

describe('ResponseViewer binary responses', () => {
  it('shows an image response as an image', () => {
    const base = result();
    render(
      <ResponseViewer
        result={result({
          response: {
            ...must(base.response),
            headers: { 'Content-Type': ['image/png'] },
            body: 'iVBORw0KGgo=',
            bodyEncoding: 'base64',
          },
        })}
        pending={false}
        error={null}
      />,
    );
    expect(screen.getByRole('img', { name: 'Response image' })).toHaveAttribute(
      'src',
      'data:image/png;base64,iVBORw0KGgo=',
    );
  });

  it('says so when a binary response cannot be shown', () => {
    const base = result();
    render(
      <ResponseViewer
        result={result({
          response: {
            ...must(base.response),
            headers: { 'Content-Type': ['application/zip'] },
            body: 'UEsDBA==',
            bodyEncoding: 'base64',
          },
        })}
        pending={false}
        error={null}
      />,
    );
    expect(screen.getByText(/is not shown as text/)).toBeInTheDocument();
  });
});

describe('ResponseViewer documents', () => {
  // jsdom has no object URLs: stub them the way a browser provides them.
  const createObjectURL = vi.fn(() => 'blob:test/document');
  beforeEach(() => {
    createObjectURL.mockClear();
    Object.assign(URL, { createObjectURL, revokeObjectURL: vi.fn() });
  });
  afterEach(() => {
    Reflect.deleteProperty(URL, 'createObjectURL');
    Reflect.deleteProperty(URL, 'revokeObjectURL');
  });

  function document(over: Record<string, unknown>) {
    const base = result();
    return result({
      response: { ...must(base.response), bodyEncoding: 'base64', ...over },
    });
  }

  it('shows a PDF inline and offers it for download, even without a Content-Type', () => {
    render(
      <ResponseViewer
        result={document({ headers: {}, body: 'JVBERi0xLjQ=', bodyMime: 'application/pdf' })}
        pending={false}
        error={null}
      />,
    );
    expect(screen.getByTitle('PDF response')).toHaveAttribute(
      'src',
      'data:application/pdf;base64,JVBERi0xLjQ=',
    );
    expect(screen.getByRole('button', { name: 'Download response.pdf' })).toBeInTheDocument();
  });

  it('offers a Word file for download under the name the server sent', () => {
    render(
      <ResponseViewer
        result={document({
          headers: {
            'Content-Type': [
              'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
            ],
            'Content-Disposition': ['attachment; filename="report.docx"'],
          },
          body: 'UEsDBA==',
          bodyMime: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
        })}
        pending={false}
        error={null}
      />,
    );
    expect(screen.queryByTitle('PDF response')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Download report.docx' })).toBeInTheDocument();
    expect(screen.getByText(/is not shown as text/)).toBeInTheDocument();
  });

  it('says a truncated document cannot be shown or downloaded', () => {
    render(
      <ResponseViewer
        result={document({
          headers: {},
          body: 'JVBERi0xLjQ=',
          bodyMime: 'application/pdf',
          bodyTruncated: true,
        })}
        pending={false}
        error={null}
      />,
    );
    expect(screen.getByText(/cut at the display limit/)).toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });

  it('saves the file under its server name when the download button is used', async () => {
    const click = vi
      .spyOn(HTMLAnchorElement.prototype, 'click')
      .mockImplementation(() => undefined);
    const user = userEvent.setup();
    render(
      <ResponseViewer
        result={document({
          headers: { 'Content-Disposition': ['attachment; filename="report.docx"'] },
          body: 'UEsDBA==',
          bodyMime: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
        })}
        pending={false}
        error={null}
      />,
    );
    await user.click(screen.getByRole('button', { name: 'Download report.docx' }));
    expect(createObjectURL).toHaveBeenCalledTimes(1);
    expect(click).toHaveBeenCalledTimes(1);
    click.mockRestore();
  });
});
