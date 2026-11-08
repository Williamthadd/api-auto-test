import type { Collection, RequestSpec } from '../../api/types';
import { Alert } from '../../components/ui';
import { DryRunPanel } from '../scripts/DryRunPanel';
import { ScriptEditorPanel } from '../scripts/ScriptEditorPanel';
import { useWorkspaceId } from '../workspace/hooks';

/**
 * The Scripts tab: the request's hooks (setup, beforeRequest, afterResponse),
 * validation and a dry run. A request without a script of its own runs the
 * nearest folder's, which is shown here but edited on the folder.
 */
export function ScriptsEditor({
  value,
  readOnly,
  requestId,
  environmentId,
  spec,
  onChange,
  inheritedFrom,
}: {
  value: string | null;
  readOnly: boolean;
  requestId: number;
  environmentId: number | null;
  spec: RequestSpec;
  onChange: (value: string | null) => void;
  /** The folder whose script applies when this request has none. */
  inheritedFrom: Collection | null;
}) {
  const ws = useWorkspaceId();
  const own = value ?? '';
  return (
    <div className="flex max-w-5xl flex-col gap-4">
      <p className="text-sm text-zinc-600 dark:text-zinc-400">
        Hooks run inside k6 (not Node): no <code>require</code> and no files. Export any of{' '}
        <code>setup(ctx)</code>, <code>beforeRequest(ctx)</code> and{' '}
        <code>afterResponse(ctx, res)</code>. Only k6 built-in modules can be imported.
      </p>
      {own.trim() === '' && inheritedFrom?.hooksScript && (
        <Alert tone="info">
          This request has no script of its own, so it runs the script of the folder{' '}
          <strong>{inheritedFrom.name}</strong>. Writing a script here replaces it for this request.
        </Alert>
      )}
      <ScriptEditorPanel
        workspaceId={ws}
        label="Hooks script"
        value={own}
        readOnly={readOnly}
        onChange={(script) => {
          onChange(script === '' ? null : script);
        }}
      />
      {!readOnly && (
        <DryRunPanel
          workspaceId={ws}
          requestId={requestId}
          environmentId={environmentId}
          spec={spec}
        />
      )}
    </div>
  );
}
