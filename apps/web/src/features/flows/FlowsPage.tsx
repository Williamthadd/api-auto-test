import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { Link, useNavigate } from 'react-router';
import { createFlow, deleteFlow, fetchFlows } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { Flow, FlowSpec } from '../../api/types';
import { Menu } from '../../components/Menu';
import { Button, EmptyState, ErrorAlert, Field, Input, Modal, Spinner } from '../../components/ui';
import { formatDateTime } from '../../lib/format';
import { useWorkspaceUI } from '../../store/workspace-ui';
import { RunStatusBadge } from '../runs/RunStatusBadge';
import { isActive } from '../runs/runState';
import { useCanEdit, useWorkspaceId } from '../workspace/hooks';
import { flowSpecOf } from './flowGraph';

/** Route element for /w/:workspaceId/flows: the saved automation tests. */
export function FlowsPage() {
  const ws = useWorkspaceId();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const canEdit = useCanEdit();
  const clearFlowDraft = useWorkspaceUI((s) => s.clearFlowDraft);
  const [creating, setCreating] = useState(false);
  const q = useQuery({
    queryKey: qk.flows(ws),
    queryFn: () => fetchFlows(ws),
    refetchInterval: (query) =>
      query.state.data?.some((f) => f.lastRun && isActive(f.lastRun.status)) ? 3000 : false,
  });

  const create = useMutation({
    mutationFn: (spec: FlowSpec) => createFlow(ws, spec),
    onSuccess: (f) => {
      qc.setQueryData(qk.flow(ws, f.id), f);
      void qc.invalidateQueries({ queryKey: qk.flows(ws) });
      void navigate(`/w/${String(ws)}/flows/${String(f.id)}`);
    },
  });
  const remove = useMutation({
    mutationFn: (f: Flow) => deleteFlow(ws, f.id),
    onSuccess: (_, f) => {
      clearFlowDraft(f.id);
      qc.removeQueries({ queryKey: qk.flow(ws, f.id) });
      return qc.invalidateQueries({ queryKey: qk.flows(ws) });
    },
  });

  const flows = q.data ?? [];
  return (
    <div className="flex flex-col gap-4 p-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-semibold">Automation tests</h2>
          <p className="text-sm text-zinc-600 dark:text-zinc-400">
            Run several requests one after another, and use values of one response in the next
            request.
          </p>
        </div>
        {canEdit && (
          <Button
            variant="primary"
            onClick={() => {
              setCreating(true);
            }}
          >
            New automation test
          </Button>
        )}
      </div>

      {q.isPending && <Spinner />}
      {q.error && <ErrorAlert error={q.error} />}
      {create.error && !creating && <ErrorAlert error={create.error} />}
      {remove.error && <ErrorAlert error={remove.error} />}
      {q.isSuccess && flows.length === 0 && (
        <EmptyState title="No automation tests yet">
          {canEdit
            ? 'Create one, then drag requests from the sidebar onto the canvas and connect them.'
            : 'An editor of this workspace can create one.'}
        </EmptyState>
      )}

      {flows.length > 0 && (
        <div className="overflow-x-auto rounded-lg border border-zinc-200 dark:border-zinc-800">
          <table className="w-full min-w-[40rem] text-sm">
            <thead className="bg-zinc-100 text-left text-xs text-zinc-600 dark:bg-zinc-900 dark:text-zinc-400">
              <tr>
                <th className="px-3 py-2 font-medium">Name</th>
                <th className="px-3 py-2 text-right font-medium">Steps</th>
                <th className="px-3 py-2 font-medium">Last run</th>
                <th className="px-3 py-2 font-medium">Changed</th>
                {canEdit && (
                  <th className="w-10 px-3 py-2">
                    <span className="sr-only">Actions</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody>
              {flows.map((f) => (
                <tr
                  key={f.id}
                  className="border-t border-zinc-200 hover:bg-zinc-50 dark:border-zinc-800 dark:hover:bg-zinc-900/60"
                >
                  <td className="px-3 py-2">
                    <Link
                      to={`/w/${String(ws)}/flows/${String(f.id)}`}
                      className="font-medium underline-offset-2 hover:underline"
                    >
                      {f.name}
                    </Link>
                  </td>
                  <td className="px-3 py-2 text-right tabular-nums">
                    {f.nodes.filter((n) => !n.disabled).length}
                  </td>
                  <td className="px-3 py-2 whitespace-nowrap">
                    {f.lastRun ? (
                      <span className="flex items-center gap-2">
                        <RunStatusBadge status={f.lastRun.status} kind="flow" />
                        {formatDateTime(f.lastRun.queuedAt)}
                      </span>
                    ) : (
                      <span className="text-zinc-500">Never run</span>
                    )}
                  </td>
                  <td className="px-3 py-2 whitespace-nowrap">{formatDateTime(f.updatedAt)}</td>
                  {canEdit && (
                    <td className="px-3 py-2">
                      <Menu
                        label={`Actions for ${f.name}`}
                        items={[
                          {
                            label: 'Duplicate',
                            disabled: create.isPending,
                            onSelect: () => {
                              create.mutate({ ...flowSpecOf(f), name: `${f.name} (copy)` });
                            },
                          },
                          {
                            label: 'Delete',
                            danger: true,
                            onSelect: () => {
                              if (
                                window.confirm(
                                  `Delete the automation test “${f.name}”? Its past runs stay under Runs.`,
                                )
                              )
                                remove.mutate(f);
                            },
                          },
                        ]}
                      />
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {creating && (
        <NewFlowDialog
          pending={create.isPending}
          error={create.error}
          onCreate={(name) => {
            create.mutate({ name, nodes: [], edges: [] });
          }}
          onClose={() => {
            create.reset();
            setCreating(false);
          }}
        />
      )}
    </div>
  );
}

function NewFlowDialog({
  pending,
  error,
  onCreate,
  onClose,
}: {
  pending: boolean;
  error: unknown;
  onCreate: (name: string) => void;
  onClose: () => void;
}) {
  const [name, setName] = useState('');
  return (
    <Modal title="New automation test" onClose={onClose}>
      <form
        className="flex flex-col gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          if (name.trim() !== '') onCreate(name.trim());
        }}
      >
        <Field label="Name">
          {(id) => (
            <Input
              id={id}
              value={name}
              placeholder="Case smoke test"
              onChange={(e) => {
                setName(e.target.value);
              }}
            />
          )}
        </Field>
        {error !== null && <ErrorAlert error={error} />}
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" variant="primary" disabled={name.trim() === '' || pending}>
            Create
          </Button>
        </div>
      </form>
    </Modal>
  );
}
