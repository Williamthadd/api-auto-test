import { describe, expect, it } from 'vitest';
import { parseRunEvent } from './parse';
import { runStreamUrl } from './stream';

describe('runStreamUrl', () => {
  it('uses ws for http pages and wss for https pages on the same host', () => {
    expect(runStreamUrl(3, 'R1', { protocol: 'http:', host: 'localhost:5173' })).toBe(
      'ws://localhost:5173/api/v1/workspaces/3/runs/R1/stream',
    );
    expect(runStreamUrl(3, 'R1', { protocol: 'https:', host: 'app.example.com' })).toBe(
      'wss://app.example.com/api/v1/workspaces/3/runs/R1/stream',
    );
  });
});

describe('parseRunEvent', () => {
  it('parses status and metrics events', () => {
    expect(parseRunEvent({ type: 'status', run: { id: 'R1', status: 'running' } })).toMatchObject({
      type: 'status',
    });
    expect(parseRunEvent({ type: 'metrics', samples: [{ t: 0 }] })).toEqual({
      type: 'metrics',
      samples: [{ t: 0 }],
    });
    expect(parseRunEvent({ type: 'metrics', samples: null })).toEqual({
      type: 'metrics',
      samples: [],
    });
  });

  it.each([null, 'x', 7, {}, { type: 'other' }])('ignores %j', (v) => {
    expect(parseRunEvent(v)).toBeNull();
  });

  it('rejects a status event without a run', () => {
    expect(() => parseRunEvent({ type: 'status' })).toThrow();
  });
});
