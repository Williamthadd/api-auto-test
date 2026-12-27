import { useState } from 'react';
import type { AiChatEntry, AiConfirm, AiStop, McpStatus } from '../../api/types';
import { Alert, Badge, Button, Spinner, type Tone } from '../../components/ui';
import { ActivityDetail } from '../ai-activity/ActivityDetail';
import { methodClass } from '../requests/methods';
import { Markdown } from './Markdown';
import { isRead, type Live } from './session';

/** What the AI does right now, by tool. */
const working: Record<string, string> = {
  list_requests: 'Looking at the requests',
  get_request: 'Reading a request',
  list_environments: 'Looking at the environments',
  list_auth_profiles: 'Looking at the auth profiles',
  create_collection: 'Adding a collection',
  create_requests: 'Adding requests',
  update_request: 'Changing a request',
  delete_requests: 'Preparing to delete',
  list_automation_tests: 'Looking at the automation tests',
  get_automation_test: 'Reading an automation test',
  create_automation_test: 'Creating an automation test',
  update_automation_test: 'Changing an automation test',
};

const stops: Record<Exclude<AiStop, 'error'>, string> = {
  stopped: 'Stopped.',
  length: 'The answer was cut off because it got too long.',
  refused: 'The AI declined to do this.',
  steps: 'Stopped after many steps. Write “go on” if it should continue.',
};

export function UserEntry({ entry }: { entry: AiChatEntry }) {
  return (
    <div className="ml-8 self-end rounded-lg bg-indigo-100 px-3 py-2 text-sm dark:bg-indigo-950">
      <p className="break-words whitespace-pre-wrap">{entry.text}</p>
      {entry.masked && (
        <p className="mt-1 text-xs text-amber-700 dark:text-amber-400">
          A password or token was replaced by [[hidden]]. The AI did not get it.
        </p>
      )}
    </div>
  );
}

function Notes({ notes }: { notes: readonly string[] }) {
  return notes.map((n, i) => (
    <p key={i} className="text-xs text-zinc-500 italic">
      {n}
    </p>
  ));
}

export function AssistantEntry({ entry }: { entry: AiChatEntry }) {
  const { stop } = entry;
  if (entry.text === '' && entry.notes.length === 0 && stop === null) return null;
  return (
    <div className="flex flex-col gap-2">
      <Notes notes={entry.notes} />
      {entry.text !== '' && <Markdown text={entry.text} />}
      {stop === 'error' && <Alert>{entry.problem}</Alert>}
      {stop !== null && stop !== 'error' && <p className="text-xs text-zinc-500">{stops[stop]}</p>}
    </div>
  );
}

/** What is there of the answer that is being written. */
export function LiveEntry({ live }: { live: Live }) {
  return (
    <div className="flex flex-col gap-2">
      <Notes notes={live.notes} />
      {live.text !== '' && <Markdown text={live.text} />}
      <Spinner label={working[live.tool] ?? (live.text === '' ? 'Thinking' : 'Writing')} />
    </div>
  );
}

function resultOf(tool: string, status: McpStatus | null): { tone: Tone; label: string } {
  switch (status) {
    case 'done':
      if (tool.startsWith('create_')) return { tone: 'ok', label: 'Added' };
      if (tool.startsWith('update_')) return { tone: 'info', label: 'Changed' };
      if (tool.startsWith('delete_')) return { tone: 'warn', label: 'Deleted' };
      return { tone: 'neutral', label: 'Read' };
    case 'refused':
      return { tone: 'neutral', label: 'Not done' };
    case 'unchanged':
      return { tone: 'neutral', label: 'No change' };
    case 'interrupted':
      return { tone: 'error', label: 'Interrupted' };
    default:
      return { tone: 'error', label: 'Failed' };
  }
}

/** A card with what a call of the AI did. `recent`: show at once what it changed. */
export function ResultEntry({ entry, recent }: { entry: AiChatEntry; recent: boolean }) {
  const { tool, status, activityId } = entry;
  const [open, setOpen] = useState(recent && status === 'done' && !isRead(entry));
  if (status === 'done' && isRead(entry)) {
    return <p className="text-xs break-words text-zinc-500">{entry.text}</p>;
  }
  const result = resultOf(tool, status);
  return (
    <section
      aria-label={entry.text}
      className="rounded-lg border border-zinc-200 bg-white text-sm dark:border-zinc-800 dark:bg-zinc-900"
    >
      <header className="flex items-start gap-2 px-3 py-2">
        <Badge tone={result.tone}>{result.label}</Badge>
        <span className="min-w-0 flex-1 break-words">{entry.text}</span>
        {activityId > 0 && status !== null && (
          <button
            type="button"
            aria-expanded={open}
            className="shrink-0 rounded text-xs text-indigo-600 hover:underline focus-visible:ring-2 focus-visible:ring-indigo-500 focus-visible:outline-none dark:text-indigo-400"
            onClick={() => {
              setOpen(!open);
            }}
          >
            {open ? 'Hide details' : 'Details'}
          </button>
        )}
      </header>
      {open && status !== null && (
        <div className="border-t border-zinc-200 p-2 dark:border-zinc-800">
          <ActivityDetail activity={{ id: activityId, status }} narrow />
        </div>
      )}
    </section>
  );
}

/** Asks before the AI deletes something. The server does not delete anything without it. */
export function ConfirmDelete({
  confirm,
  disabled,
  onDecide,
}: {
  confirm: AiConfirm;
  disabled: boolean;
  onDecide: (approve: boolean) => void;
}) {
  const n = confirm.items.length;
  const what = n === 1 ? 'this request' : `these ${String(n)} requests`;
  return (
    <section
      aria-label="Confirm deleting"
      className="flex flex-col gap-2 rounded-lg border-2 border-red-400 bg-red-50 p-3 text-sm dark:border-red-800 dark:bg-red-950/40"
    >
      <p className="font-medium">The AI wants to delete {what}:</p>
      <ul className="flex max-h-60 flex-col gap-1.5 overflow-y-auto">
        {confirm.items.map((r) => (
          <li key={r.id}>
            <span className={`mr-1.5 font-mono text-xs font-semibold ${methodClass(r.method)}`}>
              {r.method}
            </span>
            <span className="font-medium break-words">{r.name}</span>
            <code className="block font-mono text-xs break-all text-zinc-600 dark:text-zinc-400">
              {r.url}
            </code>
          </li>
        ))}
      </ul>
      <p className="text-xs">This cannot be undone.</p>
      <div className="flex flex-wrap gap-2">
        <Button
          variant="danger"
          size="sm"
          disabled={disabled}
          onClick={() => {
            onDecide(true);
          }}
        >
          {n === 1 ? 'Delete request' : `Delete ${String(n)} requests`}
        </Button>
        <Button
          size="sm"
          disabled={disabled}
          onClick={() => {
            onDecide(false);
          }}
        >
          Keep
        </Button>
      </div>
    </section>
  );
}
