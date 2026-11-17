import { describe, expect, it } from 'vitest';
import type { AuthProfile } from '../../api/types';
import { CurlParseError } from '../../lib/curl';
import {
  autoAuthErrors,
  autoAuthFormFromProfile,
  autoAuthFromCurl,
  autoAuthInput,
  autoAuthTarget,
  emptyAutoAuthForm,
  isAutoAuth,
} from './autoAuth';

// The shape of a Keycloak password-grant request, with test-only values.
const KEYCLOAK = `curl 'https://sso.example.test/auth/realms/demo/protocol/openid-connect/token' \\
  --data-urlencode 'client_id=swagger-client' \\
  --data-urlencode 'grant_type=password' \\
  --data-urlencode 'username=tester@example.test' \\
  --data-urlencode 'password=not-a-real-password' \\
  -L \\
  --max-redirs 10`;

const profile = (over: Partial<AuthProfile>): AuthProfile => ({
  id: 3,
  name: 'p',
  type: 'oauth2_password',
  config: {},
  secrets: {},
  createdAt: '',
  updatedAt: '',
  ...over,
});

describe('autoAuthFromCurl', () => {
  it('reads a Keycloak password-grant request', () => {
    const { form, warnings } = autoAuthFromCurl(KEYCLOAK);
    expect(form).toEqual({
      tokenUrl: 'https://sso.example.test/auth/realms/demo/protocol/openid-connect/token',
      clientAuth: 'body',
      grant: 'password',
      clientId: 'swagger-client',
      username: 'tester@example.test',
      password: 'not-a-real-password',
      extraParams: [],
    });
    expect(warnings).toEqual([]);
  });

  it('keeps unknown fields as extra parameters and reads Basic client credentials', () => {
    const { form, warnings } = autoAuthFromCurl(
      `curl https://idp.test/token -u 'cid:csecret' -H 'X-Tenant: t1' -d grant_type=client_credentials -d scope=read -d realm=r1`,
    );
    expect(form).toMatchObject({
      grant: 'client_credentials',
      clientAuth: 'basic',
      clientId: 'cid',
      clientSecret: 'csecret',
      scope: 'read',
      extraParams: [{ key: 'realm', value: 'r1', enabled: true }],
    });
    expect(warnings).toEqual([
      'The header X-Tenant is not part of an Auto-Auth client and was not used.',
    ]);
  });

  it('refuses what is not an OAuth2 token request', () => {
    expect(() => autoAuthFromCurl(`curl https://x.test/login --json '{"u":"a"}'`)).toThrow(
      /form fields/,
    );
    expect(() =>
      autoAuthFromCurl('curl https://x.test/token -d grant_type=authorization_code -d code=1'),
    ).toThrow(CurlParseError);
  });
});

describe('autoAuthInput and autoAuthErrors', () => {
  it('builds a password-grant profile with the secrets write-only', () => {
    const form = { ...emptyAutoAuthForm(), ...autoAuthFromCurl(KEYCLOAK).form };
    expect(autoAuthErrors(form, null)).toEqual([]);
    expect(autoAuthInput(form)).toEqual({
      name: 'swagger-client · tester@example.test',
      type: 'oauth2_password',
      config: {
        tokenUrl: 'https://sso.example.test/auth/realms/demo/protocol/openid-connect/token',
        clientId: 'swagger-client',
        clientAuth: 'body',
        username: 'tester@example.test',
      },
      secrets: { password: 'not-a-real-password' },
    });
  });

  it('keeps stored secrets when their fields are left empty', () => {
    const existing = profile({ secrets: { password: { hasValue: true } } });
    const form = {
      ...autoAuthFormFromProfile(
        profile({ config: { tokenUrl: 'https://t.test', clientId: 'c', username: 'u' } }),
      ),
    };
    expect(autoAuthErrors(form, existing)).toEqual([]);
    expect(autoAuthInput(form).secrets).toEqual({});
  });

  it('lists what is missing', () => {
    expect(autoAuthErrors(emptyAutoAuthForm(), null)).toEqual([
      'Enter a name.',
      'Enter the token URL.',
      'Enter the client ID.',
      'Enter the username.',
      'Enter the password.',
    ]);
    expect(
      autoAuthErrors(
        {
          ...emptyAutoAuthForm(),
          name: 'n',
          tokenUrl: 't',
          clientId: 'c',
          grant: 'client_credentials',
        },
        null,
      ),
    ).toEqual(['Enter the client secret (the client credentials grant needs one).']);
  });
});

describe('Auto-Auth clients', () => {
  it('are the profiles that log in by themselves', () => {
    expect(isAutoAuth('oauth2_password')).toBe(true);
    expect(isAutoAuth('login_flow')).toBe(true);
    expect(isAutoAuth('bearer')).toBe(false);
  });

  it('say what they add to a request', () => {
    expect(autoAuthTarget(profile({}))).toBe('Authorization: Bearer ‹token›');
    expect(
      autoAuthTarget(
        profile({ type: 'login_flow', config: { apply: { as: 'cookie', name: 'sid' } } }),
      ),
    ).toBe('the cookie sid');
  });
});
