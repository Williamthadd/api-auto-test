// WebSocket sessions with k6/websockets. Each iteration opens one connection and runs
// its steps in order (or holds it), driven by socket events and timers: k6 delivers socket
// events only while the VU is not blocked, so the session never sleeps. The iteration ends
// when the socket closes, and checks are reported then. Hooks, dry runs and think time do
// not apply to WebSocket requests in this version.

import encoding from 'k6/encoding';
import { check } from 'k6';
import { WebSocket } from 'k6/websockets';
import { Trend } from 'k6/metrics';
import { emit } from '../debug.js';
import { buildCookies, buildHeaders, buildUrl, stripUserInfo } from '../request.js';
import { describeMatch, findFrom } from '../wsmatch.js';

const expectLatency = new Trend('ws_expect_latency_ms');
const DEFAULT_EXPECT_TIMEOUT_MS = 5000;
// A session never outlives this, however its steps are written.
const SESSION_MAX_MS = 60000;

function payloadOf(s, resolve) {
  const text = resolve(s.payload || '');
  return s.payloadType === 'binary' ? encoding.b64decode(text, 'rawstd') : text;
}

/**
 * Runs one WebSocket session for the configured request. opts = { debug, maxBodyBytes }.
 * Returns immediately; the session finishes when the socket closes.
 */
export function runWebSocket(config, resolver, auth, opts = {}) {
  const r = config.request;
  const spec = r.ws || {};
  const steps = spec.steps || [];
  const { resolve } = resolver;
  const req = {
    url: buildUrl(resolve(r.url), r.queryParams, resolve),
    headers: buildHeaders(r.headers, resolve),
    cookies: buildCookies(r.cookies, resolve),
    digest: null,
  };
  auth.apply(req);

  const state = { connected: false, closed: false, error: '' };
  const messages = [];
  const results = [];
  const timers = [];
  let cursor = 0; // messages before this index have been matched already
  let sentAt = 0; // when the last message was sent (expect latency is measured from here)
  let waiting = null; // the expect step waiting for a message
  let finished = false;

  const later = (fn, ms) => {
    timers.push(setTimeout(fn, ms));
  };
  const protocols = spec.subprotocols && spec.subprotocols.length > 0 ? spec.subprotocols : undefined;
  const socket = new WebSocket(req.url, protocols, { headers: req.headers });

  function finish() {
    if (finished) return;
    finished = true;
    for (const t of timers) clearTimeout(t);
    // The socket closed while an expect was still waiting: that expect failed.
    if (waiting) {
      results.push({ name: waiting.name, passed: false });
      waiting = null;
    }
    const all = [{ name: 'websocket connected', passed: state.connected }, ...results];
    const named = {};
    for (const res of all) named[res.name] = () => res.passed;
    check(state, named);
    if (opts.debug) {
      const headers = {};
      for (const [k, v] of Object.entries(req.headers)) headers[k] = [String(v)];
      emit('request', { method: 'GET', url: stripUserInfo(req.url), headers, body: '', bodyTruncated: false });
      const text = messages.join('\n');
      const max = opts.maxBodyBytes;
      emit('response', {
        status: state.connected ? 101 : 0,
        proto: 'WebSocket',
        headers: {},
        body: text.slice(0, max),
        bodyBytes: text.length,
        bodyTruncated: text.length > max,
        timings: {},
        error: state.error,
        errorCode: 0,
      });
      emit('checks', all);
    }
  }

  // Runs steps from index i. Returns when the next step has to wait for an event or a timer.
  function next(i) {
    if (finished) return;
    if (i >= steps.length) {
      socket.close();
      return;
    }
    const step = steps[i];
    const n = i + 1;
    if (step.type === 'send') {
      socket.send(payloadOf(step, resolve));
      sentAt = Date.now();
      next(i + 1);
    } else if (step.type === 'expect') {
      const name = `expect #${n} ${describeMatch(step.match)}`;
      const found = findFrom(step.match, messages, cursor);
      if (found >= 0) {
        cursor = found + 1;
        expectLatency.add(Date.now() - sentAt);
        results.push({ name, passed: true });
        next(i + 1);
        return;
      }
      const start = sentAt;
      waiting = { i, name, start };
      later(() => {
        if (waiting && waiting.i === i) {
          waiting = null;
          results.push({ name, passed: false });
          next(i + 1);
        }
      }, step.timeoutMs || DEFAULT_EXPECT_TIMEOUT_MS);
    } else if (step.type === 'wait') {
      later(() => {
        next(i + 1);
      }, step.durationMs || 0);
    } else if (step.type === 'ping') {
      // Not every k6 socket can ping; say so instead of pretending.
      if (typeof socket.ping === 'function') {
        socket.ping();
        next(i + 1);
      } else {
        results.push({ name: `ping #${n}`, passed: false });
        next(i + 1);
      }
    } else if (step.type === 'close') {
      socket.close();
    } else {
      next(i + 1);
    }
  }

  function hold() {
    const h = spec.hold || {};
    const end = Date.now() + (h.seconds || 0) * 1000;
    const every = Math.max(10, h.everyMs || 1000);
    const tick = () => {
      if (finished) return;
      if (Date.now() >= end) {
        socket.close();
        return;
      }
      socket.send(payloadOf(h, resolve));
      later(tick, every);
    };
    tick();
  }

  socket.onopen = () => {
    state.connected = true;
    sentAt = Date.now();
    if (spec.sessionMode === 'hold' && spec.hold) hold();
    else next(0);
  };
  socket.onmessage = (e) => {
    messages.push(String(e.data));
    if (!waiting) return;
    const found = findFrom(steps[waiting.i].match, messages, cursor);
    if (found < 0) return;
    const w = waiting;
    waiting = null;
    cursor = found + 1;
    expectLatency.add(Date.now() - w.start);
    results.push({ name: w.name, passed: true });
    next(w.i + 1);
  };
  socket.onerror = (e) => {
    state.error = String((e && e.error) || 'websocket error');
  };
  socket.onclose = () => {
    state.closed = true;
    finish();
  };
  // Safety net: the session ends even if the server never closes it.
  later(() => {
    if (!state.closed) socket.close();
  }, SESSION_MAX_MS);
  return results;
}
