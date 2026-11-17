// Auto-Auth: an auth profile that logs in by itself (an OAuth2 token request) and puts the
// token on every request that uses it. These helpers turn the Auto-Auth form, or a pasted cURL
// of the token request, into an auth profile.

import type { AuthProfile, AuthProfileInput, AuthType, KV } from '../../api/types';
import { CurlParseError, parseCurl } from '../../lib/curl';

export type AutoAuthGrant = 'password' | 'client_credentials';

/** What the Auto-Auth form edits. Secrets are write-only: '' keeps the stored value. */
export interface AutoAuthForm {
  name: string;
  tokenUrl: string;
  grant: AutoAuthGrant;
  clientId: string;
  clientSecret: string;
  username: string;
  password: string;
  scope: string;
  audience: string;
  clientAuth: 'body' | 'basic';
  extraParams: KV[];
}

/** Profile types that obtain a credential by themselves, so they act as Auto-Auth clients. */
export function isAutoAuth(type: AuthType): boolean {
  return (
    type === 'oauth2_password' || type === 'oauth2_client_credentials' || type === 'login_flow'
  );
}

/** True for the Auto-Auth clients this form can edit (OAuth2). */
export function isOAuthClient(type: AuthType): boolean {
  return type === 'oauth2_password' || type === 'oauth2_client_credentials';
}

/** What an Auto-Auth client adds to a request, e.g. "Authorization: Bearer ‹token›". */
export function autoAuthTarget(p: AuthProfile): string {
  if (p.type === 'login_flow') {
    const apply = (p.config.apply ?? {}) as { as?: string; name?: string; prefix?: string };
    if (apply.as === 'header') return `the header ${apply.name ?? ''}`;
    if (apply.as === 'cookie') return `the cookie ${apply.name ?? ''}`;
    return `Authorization: ${apply.prefix ?? 'Bearer'} ‹token›`;
  }
  return 'Authorization: Bearer ‹token›';
}

export function emptyAutoAuthForm(): AutoAuthForm {
  return {
    name: '',
    tokenUrl: '',
    grant: 'password',
    clientId: '',
    clientSecret: '',
    username: '',
    password: '',
    scope: '',
    audience: '',
    clientAuth: 'body',
    extraParams: [],
  };
}

const str = (v: unknown) => (typeof v === 'string' ? v : '');

/** The form for an existing OAuth2 client (secrets stay empty: they are never sent back). */
export function autoAuthFormFromProfile(p: AuthProfile): AutoAuthForm {
  const c = p.config;
  return {
    ...emptyAutoAuthForm(),
    name: p.name,
    tokenUrl: str(c.tokenUrl),
    grant: p.type === 'oauth2_client_credentials' ? 'client_credentials' : 'password',
    clientId: str(c.clientId),
    username: str(c.username),
    scope: str(c.scope),
    audience: str(c.audience),
    clientAuth: c.clientAuth === 'basic' ? 'basic' : 'body',
    extraParams: Array.isArray(c.extraParams) ? (c.extraParams as KV[]) : [],
  };
}

/** A name for a new client: "client · user". */
export function suggestAutoAuthName(form: AutoAuthForm): string {
  const parts = [form.clientId.trim(), form.grant === 'password' ? form.username.trim() : ''];
  return parts.filter(Boolean).join(' · ').slice(0, 120);
}

const KNOWN_FIELDS = new Set([
  'grant_type',
  'client_id',
  'client_secret',
  'username',
  'password',
  'scope',
  'audience',
]);
const IGNORED_HEADERS = new Set(['content-type', 'accept', 'user-agent', 'authorization']);

/**
 * Reads a cURL of the token request (form fields such as grant_type, client_id, username and
 * password) into the form. Throws CurlParseError when it is not such a request.
 */
export function autoAuthFromCurl(text: string): {
  form: Partial<AutoAuthForm>;
  warnings: string[];
} {
  const imp = parseCurl(text);
  if (imp.bodyType !== 'form_urlencoded') {
    throw new CurlParseError(
      'Auto-Auth reads an OAuth2 token request: its body must be form fields such as grant_type, client_id, username and password.',
    );
  }
  const form: Partial<AutoAuthForm> = { tokenUrl: imp.url, clientAuth: 'body' };
  const extra: KV[] = [];
  for (const f of imp.form) {
    const value = f.value ?? '';
    switch (f.key) {
      case 'grant_type':
        if (value !== 'password' && value !== 'client_credentials') {
          throw new CurlParseError(
            `The grant_type "${value}" is not supported: use password or client_credentials.`,
          );
        }
        form.grant = value;
        break;
      case 'client_id':
        form.clientId = value;
        break;
      case 'client_secret':
        form.clientSecret = value;
        break;
      case 'username':
        form.username = value;
        break;
      case 'password':
        form.password = value;
        break;
      case 'scope':
        form.scope = value;
        break;
      case 'audience':
        form.audience = value;
        break;
      default:
        if (!KNOWN_FIELDS.has(f.key)) extra.push({ key: f.key, value, enabled: true });
    }
  }
  form.extraParams = extra;
  form.grant ??= form.username ? 'password' : 'client_credentials';

  const warnings: string[] = [];
  for (const h of imp.headers) {
    const name = h.key.toLowerCase();
    // Client credentials in an HTTP Basic header (client authentication "basic").
    if (name === 'authorization' && /^basic\s+/i.test(h.value)) {
      try {
        const decoded = atob(h.value.replace(/^basic\s+/i, ''));
        const colon = decoded.indexOf(':');
        form.clientAuth = 'basic';
        form.clientId = colon < 0 ? decoded : decoded.slice(0, colon);
        if (colon >= 0) form.clientSecret = decoded.slice(colon + 1);
      } catch {
        warnings.push(
          'The Basic Authorization header could not be read; enter the client ID and secret.',
        );
      }
    } else if (!IGNORED_HEADERS.has(name)) {
      warnings.push(`The header ${h.key} is not part of an Auto-Auth client and was not used.`);
    }
  }
  if (imp.method !== 'POST') warnings.push(`The token request is sent as POST, not ${imp.method}.`);
  return { form, warnings };
}

/** What is missing before the client can be saved (empty when it is complete). */
export function autoAuthErrors(form: AutoAuthForm, existing: AuthProfile | null): string[] {
  const has = (key: string) => existing?.secrets[key]?.hasValue === true;
  const out: string[] = [];
  if (form.name.trim() === '' && suggestAutoAuthName(form) === '') out.push('Enter a name.');
  if (form.tokenUrl.trim() === '') out.push('Enter the token URL.');
  if (form.clientId.trim() === '') out.push('Enter the client ID.');
  if (form.grant === 'password') {
    if (form.username.trim() === '') out.push('Enter the username.');
    if (form.password === '' && !(existing?.type === 'oauth2_password' && has('password'))) {
      out.push('Enter the password.');
    }
  } else if (form.clientSecret === '' && !has('clientSecret')) {
    out.push('Enter the client secret (the client credentials grant needs one).');
  }
  return out;
}

/** The API input for the form. Empty secret fields keep what is stored. */
export function autoAuthInput(form: AutoAuthForm): AuthProfileInput {
  const password = form.grant === 'password';
  const config: Record<string, unknown> = {
    tokenUrl: form.tokenUrl.trim(),
    clientId: form.clientId.trim(),
    clientAuth: form.clientAuth,
  };
  if (password) config.username = form.username.trim();
  if (form.scope.trim() !== '') config.scope = form.scope.trim();
  if (form.audience.trim() !== '') config.audience = form.audience.trim();
  const extra = form.extraParams.filter((p) => p.key.trim() !== '' || p.value !== '');
  if (extra.length > 0) config.extraParams = extra;

  const secrets: Record<string, string | null> = {};
  if (password && form.password !== '') secrets.password = form.password;
  if (form.clientSecret !== '') secrets.clientSecret = form.clientSecret;
  return {
    name: form.name.trim() || suggestAutoAuthName(form),
    type: password ? 'oauth2_password' : 'oauth2_client_credentials',
    config,
    secrets,
  };
}
