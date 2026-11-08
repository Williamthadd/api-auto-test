import { useId } from 'react';
import type { AuthMode, AuthProfile, Collection, RequestSpec } from '../../api/types';
import { Alert, Badge, Button, Field, Select } from '../../components/ui';
import { authTypeLabel } from '../auth-profiles/authTypes';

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
  onTestAuth,
  testingAuth,
}: {
  spec: RequestSpec;
  onChange: (patch: Partial<RequestSpec>) => void;
  profiles: AuthProfile[];
  inherited: InheritedAuth;
  readOnly: boolean;
  onManageProfiles: () => void;
  onTestAuth?: (() => void) | undefined;
  testingAuth?: boolean;
}) {
  const group = useId();
  const selected = profiles.find((p) => p.id === spec.authProfileId);
  const effective =
    spec.authMode === 'profile'
      ? selected
      : spec.authMode === 'inherit'
        ? inherited.profile
        : undefined;

  return (
    <div className="flex max-w-2xl flex-col gap-4">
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
        {onTestAuth && (
          <Button onClick={onTestAuth} disabled={testingAuth === true || !effective}>
            {testingAuth ? 'Testing…' : 'Test auth'}
          </Button>
        )}
      </div>
    </div>
  );
}
