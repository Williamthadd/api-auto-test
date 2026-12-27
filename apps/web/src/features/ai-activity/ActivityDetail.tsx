import { useQuery } from '@tanstack/react-query';
import { Link } from 'react-router';
import { fetchFlows, fetchMcpActivity } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { McpActivity, McpChange, McpItem } from '../../api/types';
import { Alert, Button, ErrorAlert, Spinner } from '../../components/ui';
import { useWorkspaceUI } from '../../store/workspace-ui';
import { methodClass } from '../requests/methods';
import { useTree, useWorkspaceId } from '../workspace/hooks';

const outcomes: Record<string, string> = {
  read: 'Read',
  created: 'Added',
  preview: 'Would be added',
  skipped: 'Exists already',
  updated: 'Changed',
  deleted: 'Deleted',
};

/** What exactly one call read or changed. `narrow` is for the AI chat beside the page. */
export function ActivityDetail({
  activity,
  narrow = false,
}: {
  activity: Pick<McpActivity, 'id' | 'status'>;
  narrow?: boolean;
}) {
  const ws = useWorkspaceId();
  const q = useQuery({
    queryKey: qk.mcpActivity(ws, activity.id, activity.status),
    queryFn: () => fetchMcpActivity(ws, activity.id),
    // An activity does not change once it has ended.
    staleTime: Infinity,
  });
  if (q.isPending) return <Spinner />;
  if (q.error) return <ErrorAlert error={q.error} />;
  const { error, items, warnings, shortened } = q.data.detail;

  return (
    <div className="flex flex-col gap-3 text-sm">
      {activity.status === 'interrupted' && (
        <Alert tone="warn">
          This call never ended, for example because the app was stopped. It is not known whether it
          changed something, so have a look at the requests.
        </Alert>
      )}
      {activity.status === 'started' && <p className="text-zinc-500">Still running…</p>}
      {activity.status === 'refused' && <p>Nothing was changed.</p>}
      {activity.status === 'failed' && (
        <Alert tone="warn">
          The app had an internal error. Its log has the details. Have a look at the requests to see
          whether something changed.
        </Alert>
      )}
      {error !== '' && (
        <p>
          <span className="text-zinc-500">What the AI was told: </span>
          <span className="break-words">{error}</span>
        </p>
      )}
      {warnings.map((w) => (
        <Alert key={w} tone="warn">
          {w}
        </Alert>
      ))}
      {items.map((item, i) => (
        <Item key={i} item={item} narrow={narrow} />
      ))}
      {shortened && (
        <p className="text-zinc-500">
          The call was too large to keep all of it, so some requests are shown without their values.
        </p>
      )}
      {activity.status === 'done' && items.length === 0 && (
        <p className="text-zinc-500">Nothing was changed.</p>
      )}
    </div>
  );
}

function Item({ item, narrow }: { item: McpItem; narrow: boolean }) {
  const ws = useWorkspaceId();
  const tree = useTree(ws);
  const flows = useQuery({
    queryKey: qk.flows(ws),
    queryFn: () => fetchFlows(ws),
    enabled: item.type === 'flow',
  });
  const isFlow = item.type === 'flow';
  const list = isFlow ? flows.data : item.type === 'request' ? tree.data?.requests : undefined;
  const exists = list?.some((x) => x.id === item.id) ?? false;
  const single = item.outcome !== 'updated';

  return (
    <section
      aria-label={item.name}
      className="rounded-md border border-zinc-200 dark:border-zinc-800"
    >
      <header className="flex flex-wrap items-baseline gap-x-2 gap-y-1 px-3 py-2">
        <span className="text-xs text-zinc-500">{outcomes[item.outcome] ?? item.outcome}</span>
        {item.method !== '' && (
          <span className={`font-mono text-xs font-semibold ${methodClass(item.method)}`}>
            {item.method}
          </span>
        )}
        <span className="font-medium">
          {item.type === 'collection' && 'Collection '}
          {isFlow && 'Automation test '}
          {item.name}
        </span>
        {item.url !== '' && (
          <code className="min-w-0 font-mono text-xs break-all text-zinc-600 dark:text-zinc-400">
            {item.url}
          </code>
        )}
        {exists && (
          <Link
            to={`/w/${String(ws)}/${isFlow ? 'flows' : 'r'}/${String(item.id)}`}
            className="ml-auto text-xs text-indigo-600 underline-offset-2 hover:underline dark:text-indigo-400"
          >
            {isFlow
              ? 'Open automation test'
              : item.outcome === 'skipped'
                ? 'Open the existing request'
                : 'Open request'}
          </Link>
        )}
      </header>
      {item.reason !== '' && (
        <p className="border-t border-zinc-200 px-3 py-2 text-xs break-words text-zinc-600 dark:border-zinc-800 dark:text-zinc-400">
          {item.reason}
        </p>
      )}
      {narrow && item.outcome === 'updated' && exists && <UnsavedEdits item={item} />}
      {narrow && item.changes.length > 0 && <StackedChanges item={item} />}
      {!narrow && item.changes.length > 0 && (
        <div className="overflow-x-auto border-t border-zinc-200 dark:border-zinc-800">
          <table className="w-full text-xs">
            <thead className="text-left text-zinc-500">
              <tr>
                <th className="w-28 px-3 py-1.5 font-medium">Field</th>
                {single ? (
                  <th className="px-3 py-1.5 font-medium">
                    {item.outcome === 'deleted' ? 'Value that was deleted' : 'Value'}
                  </th>
                ) : (
                  <>
                    <th className="w-1/2 px-3 py-1.5 font-medium">Before</th>
                    <th className="w-1/2 px-3 py-1.5 font-medium">After</th>
                  </>
                )}
              </tr>
            </thead>
            <tbody>
              {item.changes.map((c) => (
                <tr
                  key={c.field}
                  className="border-t border-zinc-100 align-top dark:border-zinc-900"
                >
                  <th scope="row" className="px-3 py-1.5 text-left font-medium">
                    {c.field}
                  </th>
                  <Values change={c} single={single} />
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

/** The person has edits that are not saved in something the AI has just changed. */
function UnsavedEdits({ item }: { item: McpItem }) {
  const isFlow = item.type === 'flow';
  const edited = useWorkspaceUI(
    (s) => (isFlow ? s.flowDrafts[item.id] : s.drafts[item.id]) !== undefined,
  );
  const clear = useWorkspaceUI((s) => (isFlow ? s.clearFlowDraft : s.clearDraft));
  if (!edited) return null;
  const what = isFlow ? 'automation test' : 'request';
  return (
    <div className="border-t border-zinc-200 p-2 dark:border-zinc-800">
      <Alert tone="warn">
        <p>
          You have unsaved edits in this {what}. The page still shows them, and saving them replaces
          what the AI changed.
        </p>
        <Button
          size="sm"
          className="mt-2"
          onClick={() => {
            if (window.confirm(`Discard your unsaved edits in “${item.name}”?`)) clear(item.id);
          }}
        >
          Discard my edits
        </Button>
      </Alert>
    </div>
  );
}

/** The values one below the other. Only changes are open: they are what has to be checked. */
function StackedChanges({ item }: { item: McpItem }) {
  const updated = item.outcome === 'updated';
  return (
    <details open={updated} className="border-t border-zinc-200 text-xs dark:border-zinc-800">
      <summary className="cursor-pointer px-3 py-1.5 text-zinc-500">
        {updated ? 'Before and after' : 'Values'}
      </summary>
      <dl className="flex flex-col gap-2 px-3 pb-2">
        {item.changes.map((c) => (
          <div key={c.field}>
            <dt className="font-medium">{c.field}</dt>
            {updated && !c.hidden ? (
              <>
                <dd className="mt-0.5 border-l-2 border-red-400 pl-2">
                  <span className="sr-only">Before: </span>
                  <Value text={c.before} />
                </dd>
                <dd className="mt-1 border-l-2 border-emerald-500 pl-2">
                  <span className="sr-only">After: </span>
                  <Value text={c.after} />
                </dd>
              </>
            ) : (
              <dd className="mt-0.5">
                <Value text={c.after || c.before} />
                {c.hidden && <HiddenChange />}
              </dd>
            )}
          </div>
        ))}
      </dl>
    </details>
  );
}

function HiddenChange() {
  return (
    <p className="mt-1 text-zinc-500">
      Changed in a part that is not shown: a password or token, or the end of a long text.
    </p>
  );
}

function Values({ change, single }: { change: McpChange; single: boolean }) {
  if (single) {
    return (
      <td className="px-3 py-1.5">
        <Value text={change.after || change.before} />
      </td>
    );
  }
  if (change.hidden) {
    return (
      <td colSpan={2} className="px-3 py-1.5">
        <Value text={change.after} />
        <HiddenChange />
      </td>
    );
  }
  return (
    <>
      <td className="px-3 py-1.5">
        <Value text={change.before} />
      </td>
      <td className="px-3 py-1.5">
        <Value text={change.after} />
      </td>
    </>
  );
}

function Value({ text }: { text: string }) {
  if (text === '') return <span className="text-zinc-500">empty</span>;
  return (
    <pre className="max-h-64 overflow-auto font-mono text-[12px] leading-relaxed break-words whitespace-pre-wrap">
      {text}
    </pre>
  );
}
