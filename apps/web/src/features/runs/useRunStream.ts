import { useEffect, useReducer, useRef, useState } from 'react';
import { parseRunEvent } from '../../api/parse';
import { NORMAL_CLOSURE, runStreamUrl } from '../../api/stream';
import type { Run, RunEvent } from '../../api/types';
import {
  applyRunEvent,
  emptyRunView,
  isActive,
  reconnectDelayMs,
  type RunViewState,
} from './runState';

export type Connection = 'connecting' | 'open' | 'reconnecting' | 'closed';

/** Give up after this many failed reconnects; the page then shows the last known state. */
const maxAttempts = 5;

interface Action {
  type: 'event';
  event: RunEvent;
}

function reducer(state: RunViewState, action: Action): RunViewState {
  return applyRunEvent(state, action.event);
}

export interface RunStreamResult extends RunViewState {
  connection: Connection;
}

/**
 * Subscribes to a run's WebSocket stream while `enabled`. Keyed by the caller
 * (remount per run), so state starts clean for every run. The stream resends
 * the stored history on every connect; the reducer merges it, so reconnects
 * do not duplicate points. `onFinished` runs once the run reports a final status.
 */
export function useRunStream(
  workspaceId: number,
  runId: string,
  enabled: boolean,
  onFinished: (run: Run) => void,
): RunStreamResult {
  const [view, dispatch] = useReducer(reducer, emptyRunView);
  const [connection, setConnection] = useState<Connection>('connecting');

  // The latest callback without re-subscribing when its identity changes.
  const finishedRef = useRef(onFinished);
  useEffect(() => {
    finishedRef.current = onFinished;
  }, [onFinished]);

  useEffect(() => {
    if (!enabled) return;
    let socket: WebSocket | null = null;
    let attempts = 0;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let stopped = false;

    const connect = () => {
      socket = new WebSocket(runStreamUrl(workspaceId, runId));
      socket.onopen = () => {
        attempts = 0;
        setConnection('open');
      };
      socket.onmessage = (ev: MessageEvent<unknown>) => {
        const event = parseMessage(ev.data);
        if (!event) return;
        dispatch({ type: 'event', event });
        if (event.type === 'status' && !isActive(event.run.status)) finishedRef.current(event.run);
      };
      socket.onclose = (ev: CloseEvent) => {
        if (stopped) return;
        if (ev.code === NORMAL_CLOSURE) {
          setConnection('closed');
          return;
        }
        attempts++;
        if (attempts > maxAttempts) {
          setConnection('closed');
          return;
        }
        setConnection('reconnecting');
        timer = setTimeout(connect, reconnectDelayMs(attempts));
      };
    };
    connect();

    return () => {
      stopped = true;
      clearTimeout(timer);
      socket?.close();
    };
  }, [enabled, workspaceId, runId]);

  return { ...view, connection };
}

function parseMessage(data: unknown): RunEvent | null {
  if (typeof data !== 'string') return null;
  try {
    return parseRunEvent(JSON.parse(data) as unknown);
  } catch {
    return null;
  }
}
