import { useQuery } from '@tanstack/react-query';
import { validateScript } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { ScriptIssue } from '../../api/types';
import { CodeEditor } from '../../components/CodeEditor';
import { Alert, Badge, Button } from '../../components/ui';
import { SCRIPT_TEMPLATE } from './ctxTypes';
import { useDebouncedValue } from './useDebouncedValue';

/** Problems found in a script, as the list shown under the editor. */
export function IssueList({ issues }: { issues: readonly ScriptIssue[] }) {
  return (
    <ul aria-label="Script problems" className="flex flex-col gap-1 text-sm">
      {issues.map((i, n) => (
        <li key={n} className="flex flex-wrap items-baseline gap-2 text-red-800 dark:text-red-300">
          {i.line > 0 && (
            <code className="rounded bg-red-100 px-1.5 py-0.5 text-xs dark:bg-red-950">
              line {i.line}:{i.column}
            </code>
          )}
          <span>{i.message}</span>
        </li>
      ))}
    </ul>
  );
}

/**
 * The hooks editor: Monaco with `ctx` completion, and the API's checks (syntax
 * with line numbers, and the rule that only k6 built-in modules may be
 * imported) shown as underlines and a list. Nothing in the script is run.
 */
export function ScriptEditorPanel({
  workspaceId,
  value,
  onChange,
  readOnly,
  label,
}: {
  workspaceId: number;
  value: string;
  onChange: (script: string) => void;
  readOnly: boolean;
  label: string;
}) {
  const settled = useDebouncedValue(value, 600);
  const check = useQuery({
    queryKey: qk.scriptCheck(workspaceId, settled),
    queryFn: () => validateScript(workspaceId, settled),
    enabled: settled.trim() !== '',
    staleTime: Infinity,
  });
  const stale = settled !== value;
  const issues = value.trim() === '' || stale ? [] : (check.data?.issues ?? []);

  return (
    <div className="flex flex-col gap-3">
      <CodeEditor
        label={label}
        value={value}
        onChange={onChange}
        readOnly={readOnly}
        markers={issues}
      />
      <div className="flex flex-wrap items-center gap-3 text-sm" aria-live="polite">
        {value.trim() === '' ? (
          <span className="text-zinc-500">
            {readOnly ? 'No script.' : 'No script. Hooks are optional.'}
          </span>
        ) : stale || check.isFetching ? (
          <span className="text-zinc-500">Checking…</span>
        ) : check.error ? (
          <Alert tone="warn" className="w-full">
            Could not check the script: {check.error.message}
          </Alert>
        ) : check.data?.valid ? (
          <Badge tone="ok">No problems found</Badge>
        ) : (
          <Badge tone="error">
            {issues.length} problem{issues.length === 1 ? '' : 's'}
          </Badge>
        )}
        {!readOnly && value.trim() === '' && (
          <Button
            size="sm"
            onClick={() => {
              onChange(SCRIPT_TEMPLATE);
            }}
          >
            Insert template
          </Button>
        )}
      </div>
      {issues.length > 0 && <IssueList issues={issues} />}
    </div>
  );
}
