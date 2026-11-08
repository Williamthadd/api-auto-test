import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { createEnvironment, deleteEnvironment, updateEnvironment } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { Environment } from '../../api/types';
import { Alert, Button, ErrorAlert, Field, Input, Modal, Spinner } from '../../components/ui';
import { useCanEdit, useEnvironments, useSelectedEnvironment } from '../workspace/hooks';
import {
  draftFromEnvironment,
  envDraftErrors,
  toEnvironmentInput,
  type EnvDraft,
  type VarRow,
} from './envDraft';

function upsert(list: Environment[] | undefined, e: Environment): Environment[] {
  if (!list) return [e];
  return list.some((x) => x.id === e.id) ? list.map((x) => (x.id === e.id ? e : x)) : [...list, e];
}

/** Manage environments and their variables. Secret values are write-only and shown masked. */
export function EnvironmentsDialog({
  workspaceId,
  onClose,
}: {
  workspaceId: number;
  onClose: () => void;
}) {
  const envs = useEnvironments(workspaceId);
  const canEdit = useCanEdit();
  const { environmentId } = useSelectedEnvironment(workspaceId);
  const [selected, setSelected] = useState<number | 'new' | null>(environmentId);
  const current = selected === 'new' ? null : envs.data?.find((e) => e.id === selected);

  return (
    <Modal title="Environments" onClose={onClose} wide>
      <div className="grid gap-4 md:grid-cols-[14rem_1fr]">
        <nav aria-label="Environments" className="flex flex-col gap-1">
          {envs.isPending && <Spinner />}
          {envs.error && <ErrorAlert error={envs.error} />}
          {envs.data?.map((e) => (
            <button
              key={e.id}
              type="button"
              aria-current={selected === e.id ? 'true' : undefined}
              onClick={() => {
                setSelected(e.id);
              }}
              className={`rounded-md px-2.5 py-1.5 text-left text-sm ${selected === e.id ? 'bg-zinc-200 dark:bg-zinc-800' : 'hover:bg-zinc-100 dark:hover:bg-zinc-800/60'}`}
            >
              <span className="block font-medium">{e.name}</span>
              <span className="text-xs text-zinc-500">{e.variables.length} variables</span>
            </button>
          ))}
          {envs.data?.length === 0 && <p className="text-sm text-zinc-500">No environments yet.</p>}
          {canEdit && (
            <Button
              className="mt-2"
              onClick={() => {
                setSelected('new');
              }}
            >
              New environment
            </Button>
          )}
        </nav>
        <div>
          {selected === null || (selected !== 'new' && !current) ? (
            <p className="text-sm text-zinc-500">
              Select or create an environment. Use its variables as <code>{'{{name}}'}</code> in
              URLs, params, headers and bodies.
            </p>
          ) : (
            <EnvironmentForm
              key={String(selected)}
              workspaceId={workspaceId}
              environment={current ?? null}
              readOnly={!canEdit}
              onSaved={(e) => {
                setSelected(e.id);
              }}
              onDeleted={() => {
                setSelected(null);
              }}
            />
          )}
        </div>
      </div>
    </Modal>
  );
}

function EnvironmentForm({
  workspaceId,
  environment,
  readOnly,
  onSaved,
  onDeleted,
}: {
  workspaceId: number;
  environment: Environment | null;
  readOnly: boolean;
  onSaved: (e: Environment) => void;
  onDeleted: () => void;
}) {
  const qc = useQueryClient();
  const [draft, setDraft] = useState<EnvDraft>(() => draftFromEnvironment(environment));
  const [showErrors, setShowErrors] = useState(false);
  const errors = envDraftErrors(draft);
  const invalidate = () => qc.invalidateQueries({ queryKey: qk.environments(workspaceId) });

  const save = useMutation({
    mutationFn: () => {
      const input = toEnvironmentInput(draft);
      return environment
        ? updateEnvironment(workspaceId, environment.id, input)
        : createEnvironment(workspaceId, input);
    },
    onSuccess: (e) => {
      // Put the saved environment in the cache before selecting it: the list
      // refetch is asynchronous and the form must not mount without it.
      qc.setQueryData<Environment[]>(qk.environments(workspaceId), (old) => upsert(old, e));
      void invalidate();
      onSaved(e);
    },
  });
  const remove = useMutation({
    mutationFn: () =>
      environment ? deleteEnvironment(workspaceId, environment.id) : Promise.resolve(),
    onSuccess: () => {
      void invalidate();
      onDeleted();
    },
  });

  const setRow = (i: number, patch: Partial<VarRow>) => {
    setDraft({ ...draft, rows: draft.rows.map((r, j) => (j === i ? { ...r, ...patch } : r)) });
  };

  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        setShowErrors(true);
        if (errors.length === 0) save.mutate();
      }}
    >
      <Field label="Name" className="max-w-sm">
        {(id) => (
          <Input
            id={id}
            value={draft.name}
            readOnly={readOnly}
            onChange={(e) => {
              setDraft({ ...draft, name: e.target.value });
            }}
          />
        )}
      </Field>

      <table className="w-full text-sm" aria-label="Variables">
        <thead>
          <tr className="text-left text-xs text-zinc-500">
            <th className="py-1 font-normal">Variable</th>
            <th className="py-1 font-normal">Value</th>
            <th className="w-20 py-1 font-normal">Secret</th>
            <th className="w-10 py-1 font-normal">
              <span className="sr-only">Remove</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {draft.rows.map((r, i) => {
            const n = String(i + 1);
            return (
              <tr key={i} className="border-t border-zinc-200 dark:border-zinc-800">
                <td className="py-1 pr-2">
                  <Input
                    aria-label={`Variable ${n} name`}
                    className="font-mono"
                    value={r.key}
                    readOnly={readOnly}
                    onChange={(e) => {
                      setRow(i, { key: e.target.value });
                    }}
                  />
                </td>
                <td className="py-1 pr-2">
                  <Input
                    aria-label={`Variable ${n} value`}
                    className="font-mono"
                    type={r.isSecret ? 'password' : 'text'}
                    autoComplete={r.isSecret ? 'new-password' : 'off'}
                    value={r.value}
                    readOnly={readOnly}
                    placeholder={r.isSecret && r.stored ? '•••••• stored — type to replace' : ''}
                    onChange={(e) => {
                      setRow(i, { value: e.target.value });
                    }}
                  />
                </td>
                <td className="py-1">
                  <input
                    type="checkbox"
                    aria-label={`Variable ${n} is secret`}
                    checked={r.isSecret}
                    disabled={readOnly}
                    onChange={(e) => {
                      // A stored secret cannot be revealed: turning it into a plain
                      // variable starts with an empty value.
                      setRow(
                        i,
                        e.target.checked
                          ? { isSecret: true }
                          : { isSecret: false, stored: false, value: r.stored ? '' : r.value },
                      );
                    }}
                    className="size-4"
                  />
                </td>
                <td className="py-1 text-right">
                  {!readOnly && (
                    <Button
                      variant="ghost"
                      size="sm"
                      aria-label={`Remove variable ${n}`}
                      onClick={() => {
                        setDraft({ ...draft, rows: draft.rows.filter((_, j) => j !== i) });
                      }}
                    >
                      ✕
                    </Button>
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
      {!readOnly && (
        <div>
          <Button
            size="sm"
            onClick={() => {
              setDraft({
                ...draft,
                rows: [...draft.rows, { key: '', value: '', isSecret: false, stored: false }],
              });
            }}
          >
            Add variable
          </Button>
        </div>
      )}
      <p className="text-xs text-zinc-500">
        Secrets are encrypted at rest, passed to k6 only as environment variables, masked as *** in
        all output, and never sent back to the browser. The URL’s scheme and host may only use
        non-secret variables.
      </p>

      {showErrors && errors.length > 0 && (
        <Alert>
          <ul className="list-disc pl-4">
            {errors.map((e) => (
              <li key={e}>{e}</li>
            ))}
          </ul>
        </Alert>
      )}
      {save.error && <ErrorAlert error={save.error} />}
      {remove.error && <ErrorAlert error={remove.error} />}

      {!readOnly && (
        <div className="flex flex-wrap justify-between gap-2">
          <Button type="submit" variant="primary" disabled={save.isPending}>
            {save.isPending ? 'Saving…' : environment ? 'Save environment' : 'Create environment'}
          </Button>
          {environment && (
            <Button
              variant="danger"
              disabled={remove.isPending}
              onClick={() => {
                if (window.confirm(`Delete environment “${environment.name}”?`)) remove.mutate();
              }}
            >
              Delete
            </Button>
          )}
        </div>
      )}
    </form>
  );
}
