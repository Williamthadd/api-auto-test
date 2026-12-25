import { act, waitFor } from '@testing-library/react';
import { expect, vi } from 'vitest';
import { must } from './must';

/** Stands in for the browser's WebSocket; the test plays the server. */
export class FakeSocket {
  static instances: FakeSocket[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((e: { data: string }) => void) | null = null;
  onclose: ((e: { code: number }) => void) | null = null;
  closed = false;
  readonly url: string;
  constructor(url: string) {
    this.url = url;
    FakeSocket.instances.push(this);
  }
  close() {
    this.closed = true;
  }
  emit(event: unknown) {
    this.onmessage?.({ data: JSON.stringify(event) });
  }
}

/** Replaces WebSocket for the current test. */
export function stubSocket() {
  FakeSocket.instances = [];
  vi.stubGlobal('WebSocket', FakeSocket);
}

/** Waits for the page to connect, and returns a function that sends it events. */
export async function connectedSocket(): Promise<{
  socket: FakeSocket;
  send: (...events: unknown[]) => void;
}> {
  await waitFor(() => {
    expect(FakeSocket.instances).toHaveLength(1);
  });
  const socket = must(FakeSocket.instances[0], 'a socket');
  act(() => socket.onopen?.());
  return {
    socket,
    send: (...events) => {
      act(() => {
        for (const e of events) socket.emit(e);
      });
    },
  };
}
