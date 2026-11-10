import { describe, expect, it } from 'vitest';
import { newRequestSpec } from '../features/requests/requestSpec';
import type { RequestSpec } from '../api/types';
import {
  CurlParseError,
  applyCurl,
  describeImport,
  looksLikeCurl,
  parseCurl,
  toCurl,
} from './curl';

const header = (key: string, value: string) => ({ key, value, enabled: true });

describe('looksLikeCurl', () => {
  it('recognizes curl commands, also with a path or .exe', () => {
    for (const t of [
      'curl https://x.test',
      '  CURL.exe "x"',
      '/usr/bin/curl x',
      'C:\\tools\\curl.exe x',
      'curl',
    ]) {
      expect(looksLikeCurl(t), t).toBe(true);
    }
    for (const t of ['curly x', 'https://x.test/curl', '', 'wget x']) {
      expect(looksLikeCurl(t), t).toBe(false);
    }
  });
});

describe('parseCurl', () => {
  it('imports a plain GET', () => {
    const imp = parseCurl('curl https://x.test/items');
    expect(imp).toMatchObject({
      name: 'GET /items',
      method: 'GET',
      url: 'https://x.test/items',
      headers: [],
      cookies: [],
      bodyType: 'none',
      body: null,
      insecureSkipTlsVerify: false,
      warnings: [],
    });
  });

  it('imports a browser "Copy as cURL (bash)" command', () => {
    const cmd = String.raw`curl 'https://api.example.com/v1/items?page=2' \
  -H 'accept: application/json' \
  -H 'authorization: Bearer abc.def' \
  -H 'content-type: application/json' \
  -b 'sid=xyz; theme=dark' \
  --data-raw $'{"name":"it\'s","note":"caf\xc3\xa9"}'`;
    const imp = parseCurl(cmd);
    expect(imp.method).toBe('POST');
    expect(imp.url).toBe('https://api.example.com/v1/items?page=2');
    expect(imp.headers).toEqual([
      header('accept', 'application/json'),
      header('authorization', 'Bearer abc.def'),
      header('content-type', 'application/json'),
    ]);
    expect(imp.cookies).toEqual([header('sid', 'xyz'), header('theme', 'dark')]);
    expect(imp.bodyType).toBe('json');
    expect(imp.body).toBe(`{"name":"it's","note":"café"}`);
    expect(imp.warnings.join(' ')).toMatch(/plain text.*authorization, cookies/);
  });

  it('imports a browser "Copy as cURL (cmd)" command', () => {
    const cmd = [
      'curl ^"https://x.test/a?b=1^&c=2^" ^',
      '  -H ^"accept: */*^" ^',
      '  -H ^"content-type: application/json^" ^',
      '  --data-raw ^"^{^\\^"a^\\^":1^}^"',
    ].join('\n');
    const imp = parseCurl(cmd);
    expect(imp.url).toBe('https://x.test/a?b=1&c=2');
    expect(imp.headers).toEqual([
      header('accept', '*/*'),
      header('content-type', 'application/json'),
    ]);
    expect(imp.body).toBe('{"a":1}');
  });

  it('turns a URL-encoded body into form fields', () => {
    const imp = parseCurl(`curl -X PUT 'https://x.test/a' -d 'name=Jo+Doe&tags[]=a%26b' -d n=1`);
    expect(imp.method).toBe('PUT');
    expect(imp.bodyType).toBe('form_urlencoded');
    expect(imp.form).toEqual([
      { key: 'name', type: 'text', value: 'Jo Doe', enabled: true },
      { key: 'tags[]', type: 'text', value: 'a&b', enabled: true },
      { key: 'n', type: 'text', value: '1', enabled: true },
    ]);
  });

  it('keeps JSON sent without a Content-Type as curl sends it, and says so', () => {
    const imp = parseCurl(`curl https://x.test/a -d '{"a":"b=c"}'`);
    expect(imp.bodyType).toBe('raw');
    expect(imp.body).toBe('{"a":"b=c"}');
    expect(imp.headers).toEqual([header('Content-Type', 'application/x-www-form-urlencoded')]);
    expect(imp.warnings.join(' ')).toMatch(/body is JSON/);
  });

  it('supports --json', () => {
    const imp = parseCurl(`curl --json '{"a":1}' https://x.test/a`);
    expect(imp).toMatchObject({ method: 'POST', bodyType: 'json', body: '{"a":1}' });
    expect(imp.headers).toEqual([
      header('Content-Type', 'application/json'),
      header('Accept', 'application/json'),
    ]);
  });

  it('turns -u into a Basic Authorization header', () => {
    const imp = parseCurl('curl -u user:pass https://x.test/');
    expect(imp.headers).toEqual([header('Authorization', 'Basic dXNlcjpwYXNz')]);
    expect(imp.name).toBe('GET x.test');
  });

  it('does not import Digest credentials as Basic', () => {
    const imp = parseCurl('curl --digest -u user:pass https://x.test/');
    expect(imp.headers).toEqual([]);
    expect(imp.warnings.join(' ')).toMatch(/Digest auth profile/);
  });

  it('imports multipart forms, leaving out files and the copied boundary', () => {
    const imp = parseCurl(
      `curl https://x.test/up -H 'Content-Type: multipart/form-data; boundary=abc' -F name=jo -F 'file=@photo.png' -F 'note="a;b"'`,
    );
    expect(imp.method).toBe('POST');
    expect(imp.bodyType).toBe('multipart');
    expect(imp.headers).toEqual([]);
    expect(imp.form).toEqual([
      { key: 'name', type: 'text', value: 'jo', enabled: true },
      { key: 'note', type: 'text', value: 'a;b', enabled: true },
    ]);
    expect(imp.warnings.join(' ')).toMatch(/photo\.png/);
  });

  it('moves the data of -G into the query string', () => {
    const imp = parseCurl('curl -G https://x.test/search?a=1 -d q=cat --data-urlencode "t=a b"');
    expect(imp).toMatchObject({
      method: 'GET',
      url: 'https://x.test/search?a=1&q=cat&t=a%20b',
      bodyType: 'none',
      body: null,
    });
  });

  it('reads grouped and attached short options and request settings', () => {
    const imp = parseCurl('curl -sSLk -XPATCH -m 5 --max-redirs 3 --compressed https://x.test/');
    expect(imp).toMatchObject({
      method: 'PATCH',
      insecureSkipTlsVerify: true,
      followRedirects: true,
      timeoutMs: 5000,
      maxRedirects: 3,
      warnings: [],
    });
  });

  it('adds http:// to a URL without a scheme, like curl', () => {
    expect(parseCurl('curl example.com/ping').url).toBe('http://example.com/ping');
    expect(parseCurl("curl '{{baseUrl}}/ping'").url).toBe('{{baseUrl}}/ping');
  });

  it('moves Cookie headers to cookies and drops Content-Length', () => {
    const imp = parseCurl(
      `curl https://x.test -H 'Cookie: a=1; b=2' -H 'Content-Length: 9' -H 'X-Trace: t'`,
    );
    expect(imp.cookies).toEqual([header('a', '1'), header('b', '2')]);
    expect(imp.headers).toEqual([header('X-Trace', 't')]);
  });

  it('ignores what follows a pipe, and reports files it cannot read', () => {
    const imp = parseCurl('curl https://x.test/a -d @body.json | jq .');
    expect(imp.url).toBe('https://x.test/a');
    expect(imp.bodyType).toBe('none');
    expect(imp.warnings.join(' ')).toMatch(/after the command: \| jq/);
    expect(imp.warnings.join(' ')).toMatch(/@body\.json reads from a file/);
  });

  it('reports options it cannot import', () => {
    const imp = parseCurl('curl --cert c.pem -x http://proxy:8080 --frobnicate https://x.test');
    expect(imp.url).toBe('https://x.test');
    expect(imp.warnings).toEqual([
      '--cert uses a client certificate, which is not supported; it was ignored.',
      '--proxy uses a proxy, which is not supported; it was ignored.',
      'Ignored the unknown option --frobnicate.',
    ]);
  });

  it('refuses what it cannot import, with a reason', () => {
    const cases: [string, RegExp][] = [
      ['fetch("https://x.test")', /must start with "curl"/],
      [`curl -H 'a: b'`, /no URL/],
      ['curl -X TRACE https://x.test', /TRACE is not supported/],
      [`curl 'https://x.test`, /not closed/],
    ];
    for (const [cmd, msg] of cases) {
      expect(() => parseCurl(cmd), cmd).toThrow(CurlParseError);
      expect(() => parseCurl(cmd), cmd).toThrow(msg);
    }
  });
});

describe('applyCurl', () => {
  it('replaces what the command describes and keeps the rest of the request', () => {
    const base = {
      ...newRequestSpec('Mine'),
      protocol: 'graphql' as const,
      queryParams: [header('old', '1')],
      checks: [{ type: 'status_in', statuses: [200] }],
      authMode: 'none' as const,
    };
    const out = applyCurl(base, parseCurl(`curl -k -m 2 https://x.test/a -H 'X: 1'`));
    expect(out).toMatchObject({
      name: 'Mine',
      protocol: 'rest',
      method: 'GET',
      url: 'https://x.test/a',
      queryParams: [],
      headers: [header('X', '1')],
      checks: [{ type: 'status_in', statuses: [200] }],
      authMode: 'none',
      insecureSkipTlsVerify: true,
      graphql: null,
    });
    expect(out.settings).toEqual({ ...base.settings, timeoutMs: 2000 });
  });

  it('summarizes an import', () => {
    expect(describeImport(parseCurl(`curl https://x.test -H 'A: 1' -b c=1 -d a=1`))).toBe(
      '1 header · 1 cookie · form body (1 field)',
    );
  });
});

describe('toCurl', () => {
  const spec = (over: Partial<RequestSpec>): RequestSpec => ({ ...newRequestSpec('R'), ...over });

  it('writes the request as a bash command', () => {
    const { command, notes } = toCurl(
      spec({
        method: 'GET',
        url: 'https://x.test/items',
        queryParams: [header('q', 'a b'), { key: 'off', value: '1', enabled: false }],
        headers: [header('Accept', 'application/json'), header('X-Empty', '')],
        cookies: [header('sid', 'xyz')],
        insecureSkipTlsVerify: true,
      }),
    );
    expect(command).toBe(
      [
        "curl 'https://x.test/items?q=a%20b'",
        "-H 'Accept: application/json'",
        "-H 'X-Empty;'",
        "-b 'sid=xyz'",
        '-k',
        '-L',
        '--max-redirs 10',
      ].join(' \\\n  '),
    );
    expect(notes).toEqual([]);
  });

  it('round-trips through the importer', () => {
    const cases: Partial<RequestSpec>[] = [
      {
        method: 'POST',
        url: '{{baseUrl}}/items',
        bodyType: 'json',
        body: `{"name":"it's {{name}}"}`,
        headers: [
          header('Authorization', 'Bearer {{token}}'),
          header('Content-Type', 'application/json'),
        ],
      },
      {
        method: 'PUT',
        url: 'https://x.test/a',
        bodyType: 'form_urlencoded',
        form: [
          { key: 'name', type: 'text', value: 'Jo Doe & co', enabled: true },
          { key: 'n', type: 'text', value: '1+1', enabled: true },
        ],
      },
      { method: 'PATCH', url: 'https://x.test/a', bodyType: 'raw', body: 'a=1 plain text' },
      {
        method: 'POST',
        url: 'https://x.test/up',
        bodyType: 'multipart',
        form: [{ key: 'note', type: 'text', value: 'a;b @c', enabled: true }],
      },
      {
        method: 'DELETE',
        url: 'https://x.test/a/1',
        cookies: [header('a', '1'), header('b', '2')],
      },
      { method: 'HEAD', url: 'https://x.test/a' },
      {
        method: 'GET',
        url: 'https://x.test/a',
        settings: { ...newRequestSpec('').settings, followRedirects: false, timeoutMs: 2500 },
      },
    ];
    for (const c of cases) {
      const original = spec(c);
      const back = applyCurl(spec({}), parseCurl(toCurl(original).command));
      const pick = (r: RequestSpec) => ({
        method: r.method,
        url: r.url,
        headers: r.headers,
        cookies: r.cookies,
        bodyType: r.bodyType,
        body: r.bodyType === 'none' ? null : r.body,
        form: r.form,
        insecure: r.insecureSkipTlsVerify,
        timeoutMs: r.settings.timeoutMs,
      });
      expect(pick(back), JSON.stringify(c)).toEqual(pick(original));
    }
  });

  it('writes GraphQL as a JSON POST', () => {
    const { command } = toCurl(
      spec({
        protocol: 'graphql',
        url: 'https://x.test/graphql',
        graphql: { query: 'query { hello }', variables: '{"a":1}', operationName: '' },
      }),
    );
    const back = parseCurl(command);
    expect(back).toMatchObject({
      method: 'POST',
      bodyType: 'json',
      body: '{"query":"query { hello }","variables":{"a":1}}',
    });
  });

  it('notes what a command cannot carry', () => {
    const { notes } = toCurl(
      spec({
        url: '{{baseUrl}}/up',
        method: 'POST',
        bodyType: 'multipart',
        form: [
          { key: 'doc', type: 'file', fileName: 'a.pdf', contentBase64: 'JVBE', enabled: true },
        ],
        hooksScript: 'export function beforeRequest() {}',
      }),
    );
    expect(notes.join(' ')).toMatch(/@a\.pdf/);
    expect(notes.join(' ')).toMatch(/variables/);
    expect(notes.join(' ')).toMatch(/Scripts and checks/);
  });

  it('refuses WebSocket requests', () => {
    expect(() => toCurl(spec({ protocol: 'websocket', url: 'wss://x.test' }))).toThrow(/WebSocket/);
  });
});
