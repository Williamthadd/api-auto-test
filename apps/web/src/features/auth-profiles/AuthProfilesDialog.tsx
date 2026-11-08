import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { createAuthProfile, deleteAuthProfile, updateAuthProfile } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { AuthProfile, AuthType, KV } from '../../api/types';
import {
  Alert,
  Button,
  ErrorAlert,
  Field,
  Input,
  Modal,
  Select,
  Spinner,
  Textarea,
} from '../../components/ui';
import { KeyValueEditor } from '../requests/KeyValueEditor';
import { useAuthProfiles, useCanEdit } from '../workspace/hooks';
import {
  CONFIG_FIELDS,
  changeType,
  draftErrors,
  draftFromProfile,
  get,
  set,
  toInput,
  type AuthDraft,
  type SecretRow,
} from './authProfileDraft';
import { deepEqual } from '../../lib/deepEqual';
import { AuthTest } from './AuthTest';
import { AUTH_TYPES, authTypeInfo, authTypeLabel } from './authTypes';

const noVars: ReadonlySet<string> = new Set();

function upsert(list: AuthProfile[] | undefined, p: AuthProfile): AuthProfile[] {
  if (!list) return [p];
  return list.some((x) => x.id === p.id) ? list.map((x) => (x.id === p.id ? p : x)) : [...list, p];
}

/** Lists, creates, edits and deletes the workspace's auth profiles. */
export function AuthProfilesDialog({
  workspaceId,
  onClose,
}: {
  workspaceId: number;
  onClose: () => void;
}) {
  const profiles = useAuthProfiles(workspaceId);
  const canEdit = useCanEdit();
  const [selected, setSelected] = useState<number | 'new' | null>(null);
  const current = selected === 'new' ? null : profiles.data?.find((p) => p.id === selected);

  return (
    <Modal title="Auth profiles" onClose={onClose} wide>
      <div className="grid gap-4 md:grid-cols-[14rem_1fr]">
        <nav aria-label="Auth profiles" className="flex flex-col gap-1">
          {profiles.isPending && <Spinner />}
          {profiles.error && <ErrorAlert error={profiles.error} />}
          {profiles.data?.map((p) => (
            <button
              key={p.id}
              type="button"
              aria-current={selected === p.id ? 'true' : undefined}
              onClick={() => {
                setSelected(p.id);
              }}
              className={`rounded-md px-2.5 py-1.5 text-left text-sm ${selected === p.id ? 'bg-zinc-200 dark:bg-zinc-800' : 'hover:bg-zinc-100 dark:hover:bg-zinc-800/60'}`}
            >
              <span className="block font-medium">{p.name}</span>
              <span className="text-xs text-zinc-500">{authTypeLabel(p.type)}</span>
            </button>
          ))}
          {profiles.data?.length === 0 && <p className="text-sm text-zinc-500">No profiles yet.</p>}
          {canEdit && (
            <Button
              className="mt-2"
              onClick={() => {
                setSelected('new');
              }}
            >
              New profile
            </Button>
          )}
        </nav>
        <div>
          {selected === null ? (
            <p className="text-sm text-zinc-500">
              Select a profile, or create one. Profiles hold credentials (encrypted at rest) and can
              be attached to folders, which their requests inherit.
            </p>
          ) : (
            <ProfileForm
              key={String(selected)}
              workspaceId={workspaceId}
              profile={current ?? null}
              readOnly={!canEdit}
              onSaved={(p) => {
                setSelected(p.id);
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

function ProfileForm({
  workspaceId,
  profile,
  readOnly,
  onSaved,
  onDeleted,
}: {
  workspaceId: number;
  profile: AuthProfile | null;
  readOnly: boolean;
  onSaved: (p: AuthProfile) => void;
  onDeleted: () => void;
}) {
  const qc = useQueryClient();
  const [draft, setDraft] = useState<AuthDraft>(() => draftFromProfile(profile));
  const [showErrors, setShowErrors] = useState(false);
  const isNew = profile === null;
  const errors = draftErrors(draft, isNew);
  const invalidate = () => qc.invalidateQueries({ queryKey: qk.authProfiles(workspaceId) });

  const save = useMutation({
    mutationFn: () => {
      const input = toInput(draft);
      return profile
        ? updateAuthProfile(workspaceId, profile.id, input)
        : createAuthProfile(workspaceId, input);
    },
    onSuccess: (p) => {
      // Put the saved profile in the cache before selecting it: the list refetch
      // is asynchronous and the form must not mount without its profile.
      qc.setQueryData<AuthProfile[]>(qk.authProfiles(workspaceId), (old) => upsert(old, p));
      void invalidate();
      onSaved(p);
    },
  });
  const remove = useMutation({
    mutationFn: () => (profile ? deleteAuthProfile(workspaceId, profile.id) : Promise.resolve()),
    onSuccess: () => {
      void invalidate();
      onDeleted();
    },
  });

  const info = authTypeInfo(draft.type);
  const fields = CONFIG_FIELDS[draft.type].filter((f) => !f.showIf || f.showIf(draft.config));
  const setSecret = (i: number, patch: Partial<SecretRow>) => {
    setDraft({
      ...draft,
      secrets: draft.secrets.map((r, j) => (j === i ? { ...r, ...patch } : r)),
    });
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
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label="Name">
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
        <Field label="Type">
          {(id) => (
            <Select
              id={id}
              value={draft.type}
              disabled={readOnly}
              onChange={(e) => {
                setDraft(changeType(draft, e.target.value as AuthType));
              }}
            >
              {AUTH_TYPES.map((t) => (
                <option key={t.type} value={t.type}>
                  {t.label}
                </option>
              ))}
            </Select>
          )}
        </Field>
      </div>

      {fields.length > 0 && (
        <fieldset className="grid gap-3 sm:grid-cols-2">
          <legend className="mb-2 text-xs font-semibold tracking-wide text-zinc-500 uppercase">
            Settings
          </legend>
          {fields.map((f) => {
            const value = get(draft.config, f.key);
            const setValue = (v: unknown) => {
              setDraft({ ...draft, config: set(draft.config, f.key, v) });
            };
            if (f.kind === 'kv') {
              return (
                <div key={f.key} className="sm:col-span-2">
                  <p className="mb-1 text-xs font-medium text-zinc-600 dark:text-zinc-400">
                    {f.label}
                  </p>
                  <KeyValueEditor
                    label={f.label}
                    rows={Array.isArray(value) ? (value as KV[]) : []}
                    readOnly={readOnly}
                    knownVariables={noVars}
                    onChange={setValue}
                  />
                </div>
              );
            }
            return (
              <Field
                key={f.key}
                label={`${f.label}${f.required ? ' *' : ''}`}
                hint={f.hint}
                className={f.kind === 'textarea' ? 'sm:col-span-2' : ''}
              >
                {(id) =>
                  f.kind === 'select' ? (
                    <Select
                      id={id}
                      value={typeof value === 'string' ? value : (f.options?.[0] ?? '')}
                      disabled={readOnly}
                      onChange={(e) => {
                        setValue(e.target.value);
                      }}
                    >
                      {f.options?.map((o) => (
                        <option key={o} value={o}>
                          {o}
                        </option>
                      ))}
                    </Select>
                  ) : f.kind === 'textarea' ? (
                    <Textarea
                      id={id}
                      rows={4}
                      value={typeof value === 'string' ? value : ''}
                      placeholder={f.placeholder}
                      readOnly={readOnly}
                      onChange={(e) => {
                        setValue(e.target.value);
                      }}
                    />
                  ) : (
                    <Input
                      id={id}
                      type={f.kind === 'number' ? 'number' : 'text'}
                      value={typeof value === 'string' || typeof value === 'number' ? value : ''}
                      placeholder={f.placeholder}
                      readOnly={readOnly}
                      onChange={(e) => {
                        setValue(f.kind === 'number' ? Number(e.target.value) : e.target.value);
                      }}
                    />
                  )
                }
              </Field>
            );
          })}
        </fieldset>
      )}

      {(info.secrets === null || info.secrets.length > 0) && (
        <fieldset className="flex flex-col gap-3">
          <legend className="mb-2 text-xs font-semibold tracking-wide text-zinc-500 uppercase">
            Secrets
          </legend>
          <p className="text-xs text-zinc-500">
            Write-only: stored values are never shown. Leave a field empty to keep the stored value.
            {info.secrets === null && ' Reference them in the login request as {{$auth.<name>}}.'}
          </p>
          {draft.secrets.map((row, i) => {
            const fixed = info.secrets?.find((s) => s.key === row.key);
            return (
              <div key={i} className="flex flex-wrap items-end gap-2">
                {fixed ? (
                  <span className="w-32 pb-1.5 text-sm font-medium">
                    {fixed.label}
                    {fixed.required ? ' *' : ''}
                  </span>
                ) : (
                  <Input
                    aria-label={`Secret ${String(i + 1)} name`}
                    className="w-40 font-mono"
                    value={row.key}
                    readOnly={readOnly || row.stored}
                    placeholder="name"
                    onChange={(e) => {
                      setSecret(i, { key: e.target.value });
                    }}
                  />
                )}
                <Input
                  aria-label={`${fixed?.label ?? row.key} value`}
                  type="password"
                  autoComplete="new-password"
                  className="min-w-48 flex-1"
                  value={row.value}
                  disabled={row.remove}
                  readOnly={readOnly}
                  placeholder={row.stored ? '•••••• stored — type to replace' : 'value'}
                  onChange={(e) => {
                    setSecret(i, { value: e.target.value });
                  }}
                />
                {!fixed && !readOnly && (
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => {
                      if (row.stored) setSecret(i, { remove: !row.remove, value: '' });
                      else setDraft({ ...draft, secrets: draft.secrets.filter((_, j) => j !== i) });
                    }}
                  >
                    {row.remove ? 'Keep' : 'Remove'}
                  </Button>
                )}
              </div>
            );
          })}
          {info.secrets === null && !readOnly && (
            <div>
              <Button
                size="sm"
                onClick={() => {
                  setDraft({
                    ...draft,
                    secrets: [
                      ...draft.secrets,
                      { key: '', value: '', stored: false, remove: false },
                    ],
                  });
                }}
              >
                Add secret
              </Button>
            </div>
          )}
        </fieldset>
      )}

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

      {profile && (
        <AuthTest
          key={profile.id}
          workspaceId={workspaceId}
          profile={profile}
          {...(deepEqual(draft, draftFromProfile(profile))
            ? {}
            : { disabledReason: 'Save your changes first: the test uses the saved profile.' })}
        />
      )}

      {!readOnly && (
        <div className="flex flex-wrap justify-between gap-2">
          <Button type="submit" variant="primary" disabled={save.isPending}>
            {save.isPending ? 'Saving…' : isNew ? 'Create profile' : 'Save profile'}
          </Button>
          {profile && (
            <Button
              variant="danger"
              disabled={remove.isPending}
              onClick={() => {
                if (window.confirm(`Delete auth profile “${profile.name}”?`)) remove.mutate();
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
