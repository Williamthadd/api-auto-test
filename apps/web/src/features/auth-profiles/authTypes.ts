import type { AuthType } from '../../api/types';

export interface SecretSpec {
  key: string;
  label: string;
  required: boolean;
}

export interface AuthTypeInfo {
  type: AuthType;
  label: string;
  /** Fixed secret keys; null means free-form names (login flow, cookie session). */
  secrets: SecretSpec[] | null;
}

/** Mirrors authTypes in apps/api/internal/domain/authprofile.go. */
export const AUTH_TYPES: AuthTypeInfo[] = [
  { type: 'none', label: 'No auth', secrets: [] },
  {
    type: 'bearer',
    label: 'Bearer token',
    secrets: [{ key: 'token', label: 'Token', required: true }],
  },
  {
    type: 'basic',
    label: 'Basic',
    secrets: [{ key: 'password', label: 'Password', required: true }],
  },
  {
    type: 'digest',
    label: 'Digest',
    secrets: [{ key: 'password', label: 'Password', required: true }],
  },
  {
    type: 'api_key',
    label: 'API key',
    secrets: [{ key: 'value', label: 'Key value', required: true }],
  },
  {
    type: 'oauth2_client_credentials',
    label: 'OAuth2 client credentials',
    secrets: [{ key: 'clientSecret', label: 'Client secret', required: true }],
  },
  {
    type: 'oauth2_password',
    label: 'OAuth2 password',
    secrets: [
      { key: 'password', label: 'Password', required: true },
      { key: 'clientSecret', label: 'Client secret', required: false },
    ],
  },
  { type: 'login_flow', label: 'Login flow', secrets: null },
  { type: 'cookie_session', label: 'Cookie session', secrets: null },
];

/** Types whose credential is acquired at run time (a token request or a login), so Test auth applies. */
export function isAcquiredType(t: AuthType): boolean {
  return (
    t === 'oauth2_client_credentials' ||
    t === 'oauth2_password' ||
    t === 'login_flow' ||
    t === 'cookie_session'
  );
}

export function authTypeLabel(t: AuthType): string {
  return AUTH_TYPES.find((a) => a.type === t)?.label ?? t;
}

export function authTypeInfo(t: AuthType): AuthTypeInfo {
  return AUTH_TYPES.find((a) => a.type === t) ?? { type: t, label: t, secrets: null };
}
