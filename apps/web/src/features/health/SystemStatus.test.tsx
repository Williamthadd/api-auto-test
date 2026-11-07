import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import type { HealthResponse } from '../../api/health';
import { jsonResponse, mockFetch, renderWithQuery } from '../../test/utils';
import { SystemStatus } from './SystemStatus';

function health(overrides: Partial<HealthResponse> = {}): HealthResponse {
  return {
    status: 'ok',
    env: 'development',
    version: { version: 'v0.1.0', go: 'go1.27.3' },
    time: '2026-11-07T00:00:00Z',
    checks: [
      { name: 'mysql', status: 'ok', latencyMs: 2 },
      { name: 'redis', status: 'ok', latencyMs: 1 },
    ],
    workers: { status: 'ok', active: 1 },
    ...overrides,
  };
}

describe('SystemStatus', () => {
  it('shows every dependency when healthy', async () => {
    mockFetch(() => Promise.resolve(jsonResponse(health())));
    renderWithQuery(<SystemStatus />);

    expect(await screen.findByText('All systems operational')).toBeInTheDocument();
    expect(screen.getByText('MySQL')).toBeInTheDocument();
    expect(screen.getByText('Redis')).toBeInTheDocument();
    expect(screen.getByText('2 ms')).toBeInTheDocument();
    expect(screen.getByText('1 active')).toBeInTheDocument();
    expect(screen.getByText('v0.1.0 · development')).toBeInTheDocument();
  });

  it('flags a degraded dependency and missing workers', async () => {
    mockFetch(() =>
      Promise.resolve(
        jsonResponse(
          health({
            status: 'degraded',
            checks: [
              { name: 'mysql', status: 'unavailable', latencyMs: 2000 },
              { name: 'redis', status: 'ok', latencyMs: 1 },
            ],
            workers: { status: 'unavailable', active: 0 },
          }),
        ),
      ),
    );
    renderWithQuery(<SystemStatus />);

    expect(await screen.findByText('Degraded')).toBeInTheDocument();
    expect(screen.getByText('unavailable')).toBeInTheDocument();
    expect(screen.getByText('none running')).toBeInTheDocument();
  });

  it('reports an unreachable API and recovers on refresh', async () => {
    let up = false;
    mockFetch(() =>
      up
        ? Promise.resolve(jsonResponse(health()))
        : Promise.reject(new TypeError('Failed to fetch')),
    );
    renderWithQuery(<SystemStatus />);

    expect(await screen.findByText('API unreachable')).toBeInTheDocument();
    expect(screen.getByText('Cannot reach the API server.')).toBeInTheDocument();

    up = true;
    await userEvent.click(screen.getByRole('button', { name: 'Refresh' }));
    expect(await screen.findByText('All systems operational')).toBeInTheDocument();
  });

  it('rejects malformed responses', async () => {
    mockFetch(() => Promise.resolve(jsonResponse({ hello: 'world' })));
    renderWithQuery(<SystemStatus />);
    expect(await screen.findByText('Unexpected health response from the API.')).toBeInTheDocument();
  });
});
