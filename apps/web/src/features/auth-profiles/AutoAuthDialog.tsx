import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { createAuthProfile, updateAuthProfile } from '../../api/endpoints';
import { qk } from '../../api/queryKeys';
import type { AuthProfile } from '../../api/types';
import {
  Alert,
  Button,
  ErrorAlert,
  Field,
  Input,
  Modal,
  Select,
  Textarea,
} from '../../components/ui';
import { CurlParseError } from '../../lib/curl';
import { KeyValueEditor } from '../requests/KeyValueEditor';
import {
  autoAuthErrors,
  autoAuthFormFromProfile,
  autoAuthFromCurl,
  autoAuthInput,
  emptyAutoAuthForm,
  suggestAutoAuthName,
  type AutoAuthForm,
} from './autoAuth';

const noVars: ReadonlySet<string> = new Set();

/**
 * Creates or edits an Auto-Auth client: an OAuth2 token request that runs before each request
 * that uses it. Secrets are write-only and stored encrypted.
 */
export function AutoAuthDialog({
  workspaceId,
  profile,
  onSaved,
  onClose,
}: {
  workspaceId: number;
  /** The client to edit; absent to create one. */
  profile?: AuthProfile;
  onSaved: (p: AuthProfile) => void;
  onClose: () => void;
}) {
  const qc = useQueryClient();
  const [form, setForm] = useState<AutoAuthForm>(() =>
    profile ? autoAuthFormFromProfile(profile) : emptyAutoAuthForm(),
  );
  const [curl, setCurl] = useState('');
  const [curlResult, setCurlResult] = useState<{ error?: string; warnings: string[] } | null>(null);
  const [submitted, setSubmitted] = useState(false);
  const errors = autoAuthErrors(form, profile ?? null);
  const set = (patch: Partial<AutoAuthForm>) => {
    setForm((f) => ({ ...f, ...patch }));
  };
  const stored = (key: string) => profile?.secrets[key]?.hasValue === true;

  const fillFromCurl = () => {
    try {
      const { form: filled, warnings } = autoAuthFromCurl(curl);
      setForm((f) => ({ ...f, ...filled }));
      setCurlResult({ warnings });
    } catch (e) {
      if (!(e instanceof CurlParseError)) throw e;
      setCurlResult({ error: e.message, warnings: [] });
    }
  };

  const save = useMutation({
    mutationFn: () =>
      profile
        ? updateAuthProfile(workspaceId, profile.id, autoAuthInput(form))
        : createAuthProfile(workspaceId, autoAuthInput(form)),
    onSuccess: (p) => {
      // The request selects the client right away: it must be in the cache first.
      qc.setQueryData<AuthProfile[]>(qk.authProfiles(workspaceId), (list) =>
        list?.some((x) => x.id === p.id)
          ? list.map((x) => (x.id === p.id ? p : x))
          : [...(list ?? []), p],
      );
      onSaved(p);
    },
  });

  return (
    <Modal
      title={profile ? `Edit Auto-Auth client “${profile.name}”` : 'New Auto-Auth client'}
      onClose={onClose}
      wide
    >
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          setSubmitted(true);
          if (errors.length === 0) save.mutate();
        }}
      >
        <p className="text-sm text-zinc-600 dark:text-zinc-400">
          Auto-Auth logs in for you. Before a request that uses this client is sent, the app asks
          the token URL for an access token and adds <code>Authorization: Bearer ‹token›</code>.
          Tokens are refreshed when they expire, also during load tests, and are never shown or
          saved in requests. The password and client secret are stored encrypted.
        </p>

        <details
          className="rounded-md border border-zinc-200 p-3 dark:border-zinc-800"
          open={!profile}
        >
          <summary className="cursor-pointer text-sm font-medium">
            Fill in from a cURL of the token request
          </summary>
          <div className="mt-3 flex flex-col gap-2">
            <Field
              label="Token request as cURL"
              hint="For example the login call copied from your browser or Postman. Nothing is sent until you save and use the client."
            >
              {(id) => (
                <Textarea
                  id={id}
                  rows={5}
                  value={curl}
                  spellCheck={false}
                  placeholder="curl 'https://sso.example.com/realms/demo/protocol/openid-connect/token' --data-urlencode 'client_id=…' --data-urlencode 'grant_type=password' …"
                  onChange={(e) => {
                    setCurl(e.target.value);
                  }}
                />
              )}
            </Field>
            <div>
              <Button disabled={curl.trim() === ''} onClick={fillFromCurl}>
                Fill in from cURL
              </Button>
            </div>
            {curlResult?.error !== undefined && <Alert>{curlResult.error}</Alert>}
            {curlResult && curlResult.error === undefined && (
              <Alert tone={curlResult.warnings.length > 0 ? 'warn' : 'info'}>
                The fields below were filled in. Check them and save.
                {curlResult.warnings.length > 0 && (
                  <ul className="mt-1 list-disc pl-4">
                    {curlResult.warnings.map((w) => (
                      <li key={w}>{w}</li>
                    ))}
                  </ul>
                )}
              </Alert>
            )}
          </div>
        </details>

        <div className="grid gap-3 sm:grid-cols-2">
          <Field
            label="Name"
            hint={form.name === '' ? 'Leave empty to use “client · user”.' : undefined}
          >
            {(id) => (
              <Input
                id={id}
                value={form.name}
                placeholder={suggestAutoAuthName(form) || 'CCMS development'}
                onChange={(e) => {
                  set({ name: e.target.value });
                }}
              />
            )}
          </Field>
          <Field label="Grant type">
            {(id) => (
              <Select
                id={id}
                value={form.grant}
                onChange={(e) => {
                  set({
                    grant:
                      e.target.value === 'client_credentials' ? 'client_credentials' : 'password',
                  });
                }}
              >
                <option value="password">Password (username and password)</option>
                <option value="client_credentials">Client credentials (service account)</option>
              </Select>
            )}
          </Field>
          <Field label="Token URL" className="sm:col-span-2">
            {(id) => (
              <Input
                id={id}
                value={form.tokenUrl}
                placeholder="https://sso.example.com/realms/demo/protocol/openid-connect/token or {{authUrl}}"
                onChange={(e) => {
                  set({ tokenUrl: e.target.value });
                }}
              />
            )}
          </Field>
          <Field label="Client ID">
            {(id) => (
              <Input
                id={id}
                value={form.clientId}
                onChange={(e) => {
                  set({ clientId: e.target.value });
                }}
              />
            )}
          </Field>
          <Field
            label="Client secret"
            hint={
              stored('clientSecret')
                ? 'Stored. Leave empty to keep it.'
                : form.grant === 'password'
                  ? 'Only for confidential clients; public clients have none.'
                  : undefined
            }
          >
            {(id) => (
              <Input
                id={id}
                type="password"
                autoComplete="off"
                value={form.clientSecret}
                onChange={(e) => {
                  set({ clientSecret: e.target.value });
                }}
              />
            )}
          </Field>
          {form.grant === 'password' && (
            <>
              <Field label="Username">
                {(id) => (
                  <Input
                    id={id}
                    autoComplete="off"
                    value={form.username}
                    onChange={(e) => {
                      set({ username: e.target.value });
                    }}
                  />
                )}
              </Field>
              <Field
                label="Password"
                hint={
                  stored('password') && profile?.type === 'oauth2_password'
                    ? 'Stored. Leave empty to keep it.'
                    : undefined
                }
              >
                {(id) => (
                  <Input
                    id={id}
                    type="password"
                    autoComplete="new-password"
                    value={form.password}
                    onChange={(e) => {
                      set({ password: e.target.value });
                    }}
                  />
                )}
              </Field>
            </>
          )}
          <Field label="Scope" hint="Optional, e.g. openid profile">
            {(id) => (
              <Input
                id={id}
                value={form.scope}
                onChange={(e) => {
                  set({ scope: e.target.value });
                }}
              />
            )}
          </Field>
          <Field label="Audience" hint="Optional">
            {(id) => (
              <Input
                id={id}
                value={form.audience}
                onChange={(e) => {
                  set({ audience: e.target.value });
                }}
              />
            )}
          </Field>
        </div>

        <div className="flex flex-col gap-1">
          <p className="text-xs font-medium text-zinc-600 dark:text-zinc-400">
            Other login parameters
          </p>
          <KeyValueEditor
            label="Other login parameters"
            keyPlaceholder="Parameter"
            rows={form.extraParams}
            knownVariables={noVars}
            onChange={(extraParams) => {
              set({ extraParams });
            }}
          />
          <p className="text-xs text-zinc-500">
            Further form fields the token URL needs. They are stored as plain settings, so do not
            put passwords or secrets here.
          </p>
        </div>

        <Field label="Client authentication">
          {(id) => (
            <Select
              id={id}
              className="w-auto"
              value={form.clientAuth}
              onChange={(e) => {
                set({ clientAuth: e.target.value === 'basic' ? 'basic' : 'body' });
              }}
            >
              <option value="body">client_id (and secret) in the form body</option>
              <option value="basic">HTTP Basic header</option>
            </Select>
          )}
        </Field>

        {submitted && errors.length > 0 && (
          <Alert>
            <ul className="list-disc pl-4">
              {errors.map((e) => (
                <li key={e}>{e}</li>
              ))}
            </ul>
          </Alert>
        )}
        {save.error && <ErrorAlert error={save.error} />}
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" variant="primary" disabled={save.isPending}>
            {save.isPending ? 'Saving…' : profile ? 'Save client' : 'Create client'}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
