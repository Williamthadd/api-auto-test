import type { AuthProfile, AuthProfileInput, AuthType, KV } from '../../api/types';
import { isRecord } from '../../api/parse';
import { authTypeInfo } from './authTypes';

/** One configuration field of an auth type. Keys are dotted paths into `config`. */
export interface ConfigField {
  key: string;
  label: string;
  kind: 'text' | 'select' | 'number' | 'textarea' | 'kv';
  options?: readonly string[];
  required?: boolean;
  placeholder?: string;
  hint?: string;
  showIf?: (config: Record<string, unknown>) => boolean;
}

const loginRequestFields = (prefix: string, opts: { optional: boolean }): ConfigField[] => [
  {
    key: `${prefix}.method`,
    label: 'Login method',
    kind: 'select',
    options: ['POST', 'GET', 'PUT', 'PATCH'],
  },
  {
    key: `${prefix}.url`,
    label: 'Login URL',
    kind: 'text',
    required: !opts.optional,
    placeholder: '{{baseUrl}}/login',
    hint: opts.optional ? 'Leave empty to send only the stored cookies.' : undefined,
  },
  { key: `${prefix}.headers`, label: 'Login headers', kind: 'kv' },
  {
    key: `${prefix}.bodyType`,
    label: 'Login body type',
    kind: 'select',
    options: ['json', 'form_urlencoded', 'raw', 'none'],
  },
  {
    key: `${prefix}.body`,
    label: 'Login body',
    kind: 'textarea',
    placeholder: '{"username": "{{username}}", "password": "{{$auth.password}}"}',
    hint: 'Reference this profile’s secrets as {{$auth.<name>}}.',
  },
];

/** Non-secret configuration per auth type (mirrors domain/authprofile.go). */
export const CONFIG_FIELDS: Record<AuthType, ConfigField[]> = {
  none: [],
  bearer: [
    { key: 'headerName', label: 'Header', kind: 'text', placeholder: 'Authorization' },
    { key: 'prefix', label: 'Prefix', kind: 'text', placeholder: 'Bearer' },
  ],
  basic: [{ key: 'username', label: 'Username', kind: 'text', required: true }],
  digest: [{ key: 'username', label: 'Username', kind: 'text', required: true }],
  api_key: [
    { key: 'in', label: 'Send in', kind: 'select', options: ['header', 'query'] },
    { key: 'name', label: 'Name', kind: 'text', required: true, placeholder: 'X-API-Key' },
  ],
  oauth2_client_credentials: [
    { key: 'tokenUrl', label: 'Token URL', kind: 'text', required: true },
    { key: 'clientId', label: 'Client ID', kind: 'text', required: true },
    { key: 'scope', label: 'Scope', kind: 'text' },
    { key: 'audience', label: 'Audience', kind: 'text' },
    { key: 'extraParams', label: 'Other login parameters', kind: 'kv' },
    {
      key: 'clientAuth',
      label: 'Client authentication',
      kind: 'select',
      options: ['body', 'basic'],
      hint: 'body: client_id/client_secret form fields · basic: HTTP Basic header',
    },
  ],
  oauth2_password: [
    { key: 'tokenUrl', label: 'Token URL', kind: 'text', required: true },
    { key: 'clientId', label: 'Client ID', kind: 'text', required: true },
    { key: 'username', label: 'Username', kind: 'text', required: true },
    { key: 'scope', label: 'Scope', kind: 'text' },
    { key: 'audience', label: 'Audience', kind: 'text' },
    { key: 'extraParams', label: 'Other login parameters', kind: 'kv' },
    {
      key: 'clientAuth',
      label: 'Client authentication',
      kind: 'select',
      options: ['body', 'basic'],
    },
  ],
  login_flow: [
    ...loginRequestFields('request', { optional: false }),
    {
      key: 'extract.from',
      label: 'Take the token from',
      kind: 'select',
      options: ['json', 'header', 'cookie'],
    },
    {
      key: 'extract.path',
      label: 'JSONPath',
      kind: 'text',
      placeholder: '$.access_token',
      showIf: (c) => get(c, 'extract.from') === 'json',
    },
    {
      key: 'extract.name',
      label: 'Header or cookie name',
      kind: 'text',
      showIf: (c) => get(c, 'extract.from') !== 'json',
    },
    {
      key: 'apply.as',
      label: 'Send it as',
      kind: 'select',
      options: ['bearer', 'header', 'cookie'],
    },
    {
      key: 'apply.name',
      label: 'Header or cookie name',
      kind: 'text',
      showIf: (c) => get(c, 'apply.as') !== 'bearer',
    },
    {
      key: 'apply.prefix',
      label: 'Prefix',
      kind: 'text',
      placeholder: 'Bearer',
      showIf: (c) => get(c, 'apply.as') !== 'cookie',
    },
    {
      key: 'scope',
      label: 'Log in',
      kind: 'select',
      options: ['once', 'per-vu'],
      hint: 'once: one login in setup, shared by all VUs · per-vu: every VU logs in itself',
    },
    {
      key: 'ttlSeconds',
      label: 'Token lifetime (s)',
      kind: 'number',
      hint: '0 = never refresh. Otherwise the login is repeated before it expires.',
    },
  ],
  cookie_session: loginRequestFields('login', { optional: true }),
};

/** Default config for a new profile of the type (what the server would fill in). */
export function defaultConfig(type: AuthType): Record<string, unknown> {
  const login = { method: 'POST', url: '', headers: [], bodyType: 'json', body: '' };
  switch (type) {
    case 'bearer':
      return { headerName: 'Authorization', prefix: 'Bearer' };
    case 'basic':
    case 'digest':
      return { username: '' };
    case 'api_key':
      return { in: 'header', name: '' };
    case 'oauth2_client_credentials':
      return { tokenUrl: '', clientId: '', scope: '', audience: '', clientAuth: 'body' };
    case 'oauth2_password':
      return {
        tokenUrl: '',
        clientId: '',
        username: '',
        scope: '',
        audience: '',
        clientAuth: 'body',
      };
    case 'login_flow':
      return {
        request: login,
        extract: { from: 'json', path: '$.token' },
        apply: { as: 'bearer', prefix: 'Bearer' },
        scope: 'once',
        ttlSeconds: 0,
      };
    case 'cookie_session':
      return { login };
    default:
      return {};
  }
}

export function get(config: Record<string, unknown>, path: string): unknown {
  let cur: unknown = config;
  for (const part of path.split('.')) {
    if (!isRecord(cur)) return undefined;
    cur = cur[part];
  }
  return cur;
}

/** Returns a copy of config with the dotted path set (intermediate objects are created). */
export function set(
  config: Record<string, unknown>,
  path: string,
  value: unknown,
): Record<string, unknown> {
  const [head, ...rest] = path.split('.');
  if (head === undefined) return config;
  if (rest.length === 0) return { ...config, [head]: value };
  const child = isRecord(config[head]) ? config[head] : {};
  return { ...config, [head]: set(child, rest.join('.'), value) };
}

export interface SecretRow {
  key: string;
  /** Stored on the server (value never shown). */
  stored: boolean;
  /** New value typed by the user; '' keeps the stored value. */
  value: string;
  /** Marked for deletion. */
  remove: boolean;
}

export interface AuthDraft {
  name: string;
  type: AuthType;
  config: Record<string, unknown>;
  secrets: SecretRow[];
  /** Secret keys stored on the server when the dialog opened. */
  originalSecretKeys: string[];
}

export function draftFromProfile(p: AuthProfile | null): AuthDraft {
  if (!p) {
    return {
      name: '',
      type: 'bearer',
      config: defaultConfig('bearer'),
      secrets: secretRowsFor('bearer', []),
      originalSecretKeys: [],
    };
  }
  const stored = Object.entries(p.secrets)
    .filter(([, s]) => s.hasValue)
    .map(([k]) => k);
  return {
    name: p.name,
    type: p.type,
    config: { ...defaultConfig(p.type), ...p.config },
    secrets: secretRowsFor(p.type, stored),
    originalSecretKeys: stored,
  };
}

/** Rows for the type's fixed secret keys, or the stored free-form names. */
export function secretRowsFor(type: AuthType, stored: readonly string[]): SecretRow[] {
  const fixed = authTypeInfo(type).secrets;
  const keys = fixed ? fixed.map((s) => s.key) : [...stored];
  return keys.map((key) => ({ key, stored: stored.includes(key), value: '', remove: false }));
}

/** Changes the type, resetting config to the new type's defaults and secrets to its keys. */
export function changeType(d: AuthDraft, type: AuthType): AuthDraft {
  return {
    ...d,
    type,
    config: defaultConfig(type),
    secrets: secretRowsFor(type, d.originalSecretKeys),
  };
}

/**
 * Builds the API input. In `secrets` a string sets a value, null deletes it and
 * an absent key keeps it, so untouched secrets are never sent back. Stored
 * secrets the new type does not use are deleted.
 */
export function toInput(d: AuthDraft): AuthProfileInput {
  const secrets: Record<string, string | null> = {};
  const keep = new Set<string>();
  for (const row of d.secrets) {
    const key = row.key.trim();
    if (!key) continue;
    if (row.remove) {
      if (row.stored) secrets[key] = null;
      continue;
    }
    keep.add(key);
    if (row.value !== '') secrets[key] = row.value;
  }
  for (const k of d.originalSecretKeys) {
    if (!keep.has(k) && !(k in secrets)) secrets[k] = null;
  }

  let config = d.config;
  if (d.type === 'cookie_session') {
    const url = get(config, 'login.url');
    if (typeof url !== 'string' || url.trim() === '') {
      config = { ...config };
      delete config.login;
    }
  }
  for (const path of ['request.headers', 'login.headers']) {
    const kv = get(config, path);
    if (Array.isArray(kv)) {
      config = set(
        config,
        path,
        (kv as KV[]).filter((r) => r.key.trim() !== ''),
      );
    }
  }
  return { name: d.name.trim(), type: d.type, config, secrets };
}

/** Client-side checks that give immediate feedback; the server validates again. */
export function draftErrors(d: AuthDraft, isNew: boolean): string[] {
  const errors: string[] = [];
  if (d.name.trim() === '') errors.push('Name is required.');
  for (const f of CONFIG_FIELDS[d.type]) {
    if (!f.required || (f.showIf && !f.showIf(d.config))) continue;
    const v = get(d.config, f.key);
    if (typeof v !== 'string' || v.trim() === '') errors.push(`${f.label} is required.`);
  }
  const fixed = authTypeInfo(d.type).secrets ?? [];
  for (const s of fixed) {
    if (!s.required) continue;
    const row = d.secrets.find((r) => r.key === s.key);
    const hasStored = !isNew && row?.stored === true && !row.remove;
    if (!hasStored && (row?.value ?? '') === '') errors.push(`${s.label} is required.`);
  }
  return errors;
}
