import { useMemo, useState } from 'react';
import type { Environment, RequestSpec } from '../../api/types';
import {
  Alert,
  Badge,
  Button,
  Checkbox,
  Modal,
  Spinner,
  TabList,
  type Tone,
} from '../../components/ui';
import { formatBytes, formatInt, prettyBody } from '../../lib/format';
import { fillTemplate } from '../../lib/template';
import { composeUrl } from '../../lib/url';
import { methodClass, statusTone } from '../requests/methods';
import { ExchangeView } from '../requests/ResponseViewer';
import type { Outcome } from './outcome';
import type { ScriptItem } from './sandbox/runScript';
import { sendItems, stopSending, targetKey, type FileSession, type Generated } from './session';

/** The server's default limit for a body (MAX_STORED_BODY_BYTES); the server enforces the real one. */
const SOFT_BODY_LIMIT = 1024 * 1024;
const MAX_PREVIEW = 200_000;
const MAX_SKIPPED_SHOWN = 200;

const plural = (n: number, one: string) => `${formatInt(n)} ${n === 1 ? one : `${one}s`}`;
const byteLength = (text: string) => new TextEncoder().encode(text).length;

type ItemState = Outcome | 'sending' | 'before' | undefined;

/** Short text and color for what became of a request. */
function describe(state: ItemState): { label: string; tone: Tone } {
  if (state === undefined) return { label: 'Not sent', tone: 'neutral' };
  if (state === 'sending') return { label: 'Sending', tone: 'info' };
  if (state === 'before') return { label: 'Sent before', tone: 'ok' };
  const status = state.result?.response?.status ?? 0;
  switch (state.state) {
    case 'ok':
      return { label: String(status), tone: statusTone(status) };
    case 'failed':
      return status < 400
        ? { label: `${String(status)}, check failed`, tone: 'error' }
        : { label: String(status), tone: 'error' };
    case 'notSent':
      return { label: 'Could not send', tone: 'error' };
    case 'unknown':
      return { label: 'No answer', tone: 'warn' };
  }
}

/** Step 3: the requests that the script made, and sending them. */
export function RequestsSection({
  requestId,
  workspaceId,
  session,
  generated,
  outdated,
  spec,
  environmentId,
  environment,
  canSend,
}: {
  requestId: number;
  workspaceId: number;
  session: FileSession;
  generated: Generated;
  /** The file or the script changed since. */
  outdated: boolean;
  spec: RequestSpec;
  environmentId: number | null;
  environment: Environment | undefined;
  /** The user may send, and the request is a POST, PUT or PATCH. */
  canSend: boolean;
}) {
  const { items, skipped, outcomes, warnings } = generated;
  const { sending, accepted } = session;
  const [selected, setSelected] = useState(0);
  const [stopOnFailure, setStopOnFailure] = useState(true);
  const [confirming, setConfirming] = useState<readonly number[] | null>(null);

  const already = accepted[targetKey(spec, environmentId)];
  const states: ItemState[] = items.map(
    (item, i) => outcomes[i] ?? (already?.has(item.body) ? 'before' : undefined),
  );
  // What the main button sends. A request without an answer may have arrived, so it is
  // sent again only one by one, after a look at the server.
  const open = states.flatMap((s, i) =>
    s === undefined || (typeof s === 'object' && (s.state === 'failed' || s.state === 'notSent'))
      ? [i]
      : [],
  );
  const counts = {
    ok: states.filter((s) => s === 'before' || (typeof s === 'object' && s.state === 'ok')).length,
    failed: states.filter(
      (s) => typeof s === 'object' && (s.state === 'failed' || s.state === 'notSent'),
    ).length,
    unknown: states.filter((s) => typeof s === 'object' && s.state === 'unknown').length,
  };
  const started = counts.ok + counts.failed + counts.unknown > 0;
  const blocked = !canSend || outdated || sending !== null || session.phase !== null;

  const send = (indexes: readonly number[]) => {
    setConfirming(null);
    void sendItems(requestId, {
      workspaceId,
      spec,
      environmentId,
      indexes,
      stopOnFailure,
    }).then((problem) => {
      if (problem !== null) setSelected(problem);
    });
  };
  const current = Math.min(selected, items.length - 1);
  const item = items[current];

  return (
    <div className="flex flex-col gap-3">
      {outdated && (
        <Alert tone="warn">
          The file or the script has changed since these requests were made. Generate them again to
          send them.
        </Alert>
      )}
      {warnings.length > 0 && (
        <Alert tone="warn">
          <ul className="list-disc pl-4">
            {warnings.map((w) => (
              <li key={w}>{w}</li>
            ))}
          </ul>
        </Alert>
      )}
      {items.length === 0 ? (
        <p className="text-sm">
          The script returned no requests, so there is nothing to send.
          {skipped.length > 0 && ' Look at the skipped rows below for the reasons.'}
        </p>
      ) : (
        <>
          <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
            {sending ? (
              <>
                <Spinner
                  label={`Sending ${formatInt(Math.min(sending.done + 1, sending.total))} of ${formatInt(sending.total)}`}
                />
                <Button
                  size="sm"
                  disabled={sending.stopping}
                  onClick={() => {
                    stopSending(requestId);
                  }}
                >
                  {sending.stopping ? 'Stopping after this request…' : 'Stop'}
                </Button>
              </>
            ) : (
              open.length > 0 && (
                <Button
                  variant="primary"
                  disabled={blocked}
                  onClick={() => {
                    if (open.length > 1) setConfirming(open);
                    else send(open);
                  }}
                >
                  {started
                    ? `Send the remaining ${formatInt(open.length)}`
                    : `Send ${plural(open.length, 'request')}`}
                </Button>
              )
            )}
            {items.length > 1 && (
              <Checkbox
                label="Stop after the first failure"
                checked={stopOnFailure}
                disabled={sending !== null}
                onChange={(e) => {
                  setStopOnFailure(e.target.checked);
                }}
              />
            )}
            <p role="status" className="text-sm text-zinc-600 dark:text-zinc-400">
              {plural(items.length, 'request')}
              {skipped.length > 0 && ` · ${formatInt(skipped.length)} skipped`}
              {started && ` · ${formatInt(counts.ok)} succeeded`}
              {counts.failed > 0 && ` · ${formatInt(counts.failed)} failed`}
              {counts.unknown > 0 && ` · ${formatInt(counts.unknown)} without an answer`}
            </p>
          </div>
          {counts.unknown > 0 && !sending && (
            <Alert tone="warn">
              {plural(counts.unknown, 'request')} got no answer and may have arrived. Check on the
              server before you send {counts.unknown === 1 ? 'it' : 'them'} again, one by one.
            </Alert>
          )}

          <div className="grid gap-3 lg:grid-cols-[minmax(14rem,20rem)_minmax(0,1fr)]">
            <ul
              aria-label="Generated requests"
              className="max-h-[30rem] self-start overflow-y-auto rounded-md border border-zinc-200 dark:border-zinc-800"
            >
              {items.map((it, i) => {
                const { label, tone } = describe(states[i]);
                return (
                  <li
                    key={i}
                    className="border-b border-zinc-200 last:border-b-0 dark:border-zinc-800"
                  >
                    <button
                      type="button"
                      aria-current={i === current ? 'true' : undefined}
                      onClick={() => {
                        setSelected(i);
                      }}
                      className={`flex w-full items-center justify-between gap-2 px-3 py-1.5 text-left text-sm ${
                        i === current
                          ? 'bg-indigo-50 dark:bg-indigo-950/50'
                          : 'hover:bg-zinc-100 dark:hover:bg-zinc-800/60'
                      }`}
                    >
                      <span className="truncate" title={it.label}>
                        {it.label}
                      </span>
                      <span className="shrink-0">
                        <Badge tone={tone}>{label}</Badge>
                      </span>
                    </button>
                  </li>
                );
              })}
            </ul>
            {item && (
              <ItemDetail
                key={current}
                item={item}
                state={states[current]}
                canSend={!blocked}
                onSend={() => {
                  // One request is one deliberate click, unless it could be a duplicate.
                  const s = states[current];
                  const again = s === 'before' || (typeof s === 'object' && s.state !== 'notSent');
                  if (again) setConfirming([current]);
                  else send([current]);
                }}
              />
            )}
          </div>
        </>
      )}

      {skipped.length > 0 && (
        <details open className="text-sm">
          <summary className="cursor-pointer font-medium">
            Skipped by the script ({formatInt(skipped.length)})
          </summary>
          <ul aria-label="Skipped" className="mt-1 max-h-60 overflow-y-auto">
            {skipped.slice(0, MAX_SKIPPED_SHOWN).map((s, i) => (
              <li
                key={i}
                className="border-t border-zinc-200 py-1 first:border-t-0 dark:border-zinc-800"
              >
                <strong className="font-medium">{s.label}</strong>
                {s.reason !== '' && (
                  <span className="text-zinc-600 dark:text-zinc-400"> — {s.reason}</span>
                )}
              </li>
            ))}
          </ul>
          {skipped.length > MAX_SKIPPED_SHOWN && (
            <p className="text-zinc-500">
              and {formatInt(skipped.length - MAX_SKIPPED_SHOWN)} more
            </p>
          )}
        </details>
      )}

      {confirming && (
        <ConfirmSend
          count={confirming.length}
          again={confirming.length === 1 ? items[confirming[0] ?? 0]?.label : undefined}
          spec={spec}
          environment={environment}
          onClose={() => {
            setConfirming(null);
          }}
          onConfirm={() => {
            send(confirming);
          }}
        />
      )}
    </div>
  );
}

function ItemDetail({
  item,
  state,
  canSend,
  onSend,
}: {
  item: ScriptItem;
  state: ItemState;
  canSend: boolean;
  onSend: () => void;
}) {
  const outcome = typeof state === 'object' ? state : undefined;
  // The answer is shown once there is one, until the user chooses a tab.
  const [chosen, setChosen] = useState<'body' | 'response' | null>(null);
  const tab = chosen ?? (outcome ? 'response' : 'body');
  const [copied, setCopied] = useState(false);
  const pretty = useMemo(() => prettyBody(item.body), [item.body]);
  const size = useMemo(() => byteLength(item.body), [item.body]);
  return (
    <section
      aria-label={item.label}
      className="flex min-w-0 flex-col gap-2 rounded-md border border-zinc-200 p-3 dark:border-zinc-800"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h4 className="min-w-0 truncate text-sm font-semibold" title={item.label}>
          {item.label}
        </h4>
        <div className="flex gap-2">
          <Button
            size="sm"
            variant="ghost"
            onClick={() => {
              void navigator.clipboard.writeText(pretty).then(() => {
                setCopied(true);
              });
            }}
          >
            {copied ? 'Copied' : 'Copy JSON'}
          </Button>
          <Button size="sm" disabled={!canSend} onClick={onSend}>
            {outcome || state === 'before' ? 'Send again' : 'Send only this'}
          </Button>
        </div>
      </div>
      <TabList
        label="Generated request"
        tabs={[
          { id: 'body', label: `JSON body (${formatBytes(size)})` },
          { id: 'response', label: 'Response' },
        ]}
        value={tab}
        onChange={setChosen}
      />
      {tab === 'body' ? (
        <>
          {size > SOFT_BODY_LIMIT && (
            <Alert tone="warn">
              This body is larger than {formatBytes(SOFT_BODY_LIMIT)}, the server’s default limit.
              If it is refused, make smaller bodies, or raise MAX_STORED_BODY_BYTES on the server.
            </Alert>
          )}
          <pre
            aria-label="JSON body"
            className="max-h-[26rem] overflow-auto rounded-md bg-zinc-100 p-3 font-mono text-[12px] whitespace-pre-wrap dark:bg-zinc-900"
          >
            {pretty.length > MAX_PREVIEW ? `${pretty.slice(0, MAX_PREVIEW)}\n…` : pretty}
          </pre>
          {pretty.length > MAX_PREVIEW && (
            <p className="text-xs text-zinc-500">
              Only the start is shown. The whole body is sent and copied.
            </p>
          )}
        </>
      ) : state === 'sending' ? (
        <Spinner label="Sending" />
      ) : state === 'before' ? (
        <p className="text-sm text-zinc-600 dark:text-zinc-400">
          The server already accepted this exact body, before you generated the requests again.
        </p>
      ) : !outcome ? (
        <p className="text-sm text-zinc-500">Not sent yet.</p>
      ) : outcome.result ? (
        <div className="-m-1 max-h-[30rem] overflow-y-auto">
          <ExchangeView exchange={outcome.result} logs={outcome.result.logs} />
        </div>
      ) : (
        <Alert>{outcome.error}</Alert>
      )}
    </section>
  );
}

function ConfirmSend({
  count,
  again,
  spec,
  environment,
  onClose,
  onConfirm,
}: {
  count: number;
  /** Label of the one request that is sent a second time. */
  again: string | undefined;
  spec: RequestSpec;
  environment: Environment | undefined;
  onClose: () => void;
  onConfirm: () => void;
}) {
  // The real address, not {{baseUrl}}: this is the moment to notice the wrong server.
  const url = fillTemplate(
    composeUrl(spec.url, spec.queryParams),
    new Map(
      (environment?.variables ?? []).filter((v) => !v.isSecret).map((v) => [v.key, v.value ?? '']),
    ),
  );
  return (
    <Modal
      title={again === undefined ? `Send ${plural(count, 'request')}?` : `Send “${again}” again?`}
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" onClick={onConfirm}>
            {again === undefined ? `Send ${plural(count, 'request')}` : 'Send again'}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3 text-sm">
        <p>
          {again === undefined
            ? 'Each one is sent to this address, one after another:'
            : 'It was sent before, so the server may do the same thing twice:'}
        </p>
        <p className="font-mono text-[13px] break-all">
          <span className={`font-bold ${methodClass(spec.method)}`}>{spec.method}</span> {url}
        </p>
        <p>
          Environment: <strong>{environment?.name ?? 'none'}</strong>. Sending cannot be undone.
        </p>
      </div>
    </Modal>
  );
}
