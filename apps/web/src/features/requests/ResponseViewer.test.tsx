import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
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
