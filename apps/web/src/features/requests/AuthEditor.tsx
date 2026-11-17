import { useId, useState } from 'react';
import type { AuthMode, AuthProfile, Collection, RequestSpec } from '../../api/types';
import { Alert, Badge, Button, Field, Select } from '../../components/ui';
import { AuthTest } from '../auth-profiles/AuthTest';
import { AutoAuthDialog } from '../auth-profiles/AutoAuthDialog';
import { autoAuthTarget, isAutoAuth, isOAuthClient } from '../auth-profiles/autoAuth';
import { authTypeLabel } from '../auth-profiles/authTypes';
import { useWorkspaceId } from '../workspace/hooks';

export interface InheritedAuth {
  /** The folder that sets the inherited profile, or null when none does. */
  from: Collection | null;
  profile: AuthProfile | undefined;
}

const MODES: { id: AuthMode; label: string; hint: string }[] = [
  { id: 'inherit', label: 'Inherit', hint: 'Use the auth set on the nearest folder above.' },
  { id: 'none', label: 'No auth', hint: 'Send without credentials, even if a folder sets auth.' },
  { id: 'profile', label: 'Auth profile', hint: 'Use a saved, reusable auth profile.' },
];

export function AuthEditor({
  spec,
  onChange,
  profiles,
  inherited,
  readOnly,
  onManageProfiles,
}: {
  spec: RequestSpec;
  onChange: (patch: Partial<RequestSpec>) => void;
  profiles: AuthProfile[];
  inherited: InheritedAuth;
  readOnly: boolean;
  onManageProfiles: () => void;
}) {
  const ws = useWorkspaceId();
  const group = useId();
  const selected = profiles.find((p) => p.id === spec.authProfileId);
  const effective =
    spec.authMode === 'profile'
      ? selected
      : spec.authMode === 'inherit'
        ? inherited.profile
        : undefined;
  const autoClients = profiles.filter((p) => isAutoAuth(p.type));
  const chosen =
    spec.authMode === 'profile' && selected && isAutoAuth(selected.type) ? selected : undefined;
  const inheritedAuto =
    spec.authMode === 'inherit' && inherited.profile && isAutoAuth(inherited.profile.type)
      ? inherited.profile
      : undefined;
  const shown = chosen ?? inheritedAuto;
  // The Auto-Auth dialog: a new client, or the one to edit.
  const [dialog, setDialog] = useState<{ edit?: AuthProfile } | null>(null);

  return (
    <div className="flex max-w-2xl flex-col gap-4">
      <section
        aria-label="Auto-Auth"
        className="flex flex-col gap-3 rounded-lg border border-indigo-200 bg-indigo-50/50 p-3 dark:border-indigo-900 dark:bg-indigo-950/20"
      >
        <div>
          <h3 className="text-sm font-semibold">Auto-Auth</h3>
          <p className="text-xs text-zinc-600 dark:text-zinc-400">
            Choose a login client and this request gets <code>Authorization: Bearer ‹token›</code>{' '}
            with a fresh token every time it is sent, also in load tests. No token to copy.
          </p>
        </div>
        <div className="flex flex-wrap items-end gap-2">
          <Field label="Auto-Auth client" className="min-w-64 flex-1">
            {(id) => (
              <Select
                id={id}
                value={chosen ? String(chosen.id) : ''}
                disabled={readOnly}
                onChange={(e) => {
                  if (e.target.value === '') onChange({ authMode: 'inherit', authProfileId: null });
                  else onChange({ authMode: 'profile', authProfileId: Number(e.target.value) });
                }}
              >
                <option value="">
                  {inheritedAuto ? `Off (the folder's “${inheritedAuto.name}” applies)` : 'Off'}
                </option>
                {autoClients.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </Select>
            )}
          </Field>
          {!readOnly && (
            <Button
              onClick={() => {
                setDialog({});
              }}
            >
              New client…
            </Button>
          )}
          {!readOnly && chosen && isOAuthClient(chosen.type) && (
            <Button
              onClick={() => {
                setDialog({ edit: chosen });
              }}
            >
              Edit client…
            </Button>
          )}
        </div>
        {shown && (
          <p className="text-sm">
            Sent with <strong>{autoAuthTarget(shown)}</strong> from “{shown.name}”. Use{' '}
            <strong>Test auth</strong> below to try the login.
          </p>
        )}
      </section>
      {dialog && (
        <AutoAuthDialog
          workspaceId={ws}
          profile={dialog.edit}
          onClose={() => {
            setDialog(null);
          }}
          onSaved={(p) => {
            setDialog(null);
            onChange({ authMode: 'profile', authProfileId: p.id });
          }}
        />
      )}

      <fieldset className="flex flex-col gap-2">
        <legend className="mb-1 text-xs font-medium text-zinc-600 dark:text-zinc-400">
          Authentication
        </legend>
        {MODES.map((m) => (
          <label key={m.id} className="flex items-start gap-2 text-sm">
            <input
              type="radio"
              name={`${group}-auth-mode`}
              className="mt-0.5"
              value={m.id}
              checked={spec.authMode === m.id}
              disabled={readOnly}
              onChange={() => {
                onChange({
                  authMode: m.id,
                  authProfileId:
                    m.id === 'profile' ? (spec.authProfileId ?? profiles[0]?.id ?? null) : null,
                });
              }}
            />
            <span>
              <span className="font-medium">{m.label}</span>
              <span className="block text-xs text-zinc-500">{m.hint}</span>
            </span>
          </label>
        ))}
      </fieldset>

      {spec.authMode === 'inherit' && (
        <Alert tone="info">
          {inherited.from && inherited.profile ? (
            <>
              Inherited from folder <strong>{inherited.from.name}</strong>:{' '}
              <strong>{inherited.profile.name}</strong> ({authTypeLabel(inherited.profile.type)}).
            </>
          ) : inherited.from ? (
            <>
              Folder <strong>{inherited.from.name}</strong> sets an auth profile that no longer
              exists.
            </>
          ) : (
            <>No folder above this request sets auth, so it is sent without credentials.</>
          )}
        </Alert>
      )}

      {spec.authMode === 'profile' && (
        <Field label="Profile">
          {(id) => (
            <Select
              id={id}
              value={spec.authProfileId ?? ''}
              disabled={readOnly}
              onChange={(e) => {
                onChange({ authProfileId: e.target.value ? Number(e.target.value) : null });
              }}
            >
              <option value="">Choose a profile…</option>
              {profiles.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name} ({authTypeLabel(p.type)})
                </option>
              ))}
            </Select>
          )}
        </Field>
      )}

      {effective && (
        <p className="flex flex-wrap items-center gap-2 text-sm text-zinc-600 dark:text-zinc-400">
          Effective: <Badge tone="info">{authTypeLabel(effective.type)}</Badge> {effective.name}.
          Secrets are stored encrypted and never shown.
        </p>
      )}

      <div className="flex flex-wrap gap-2">
        <Button onClick={onManageProfiles}>Manage auth profiles</Button>
      </div>
      {effective && <AuthTest key={effective.id} workspaceId={ws} profile={effective} />}
    </div>
  );
}
