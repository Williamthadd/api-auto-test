# Testbed

A small Go service (stdlib `net/http`, no dependencies) used as the target for integration tests
and local development. **Test-only: never expose it publicly.**

It runs in docker compose (`make infra-up`) on `http://127.0.0.1:8090`, or directly:

```sh
cd testbed && go run . -addr :8090      # TESTBED_DEBUG=1 logs every request
```

## Endpoints

| Endpoint | Description |
| --- | --- |
| `GET /healthz` | `{"status":"ok"}` |
| `ANY /echo`, `ANY /echo/...` | Reflects method, path, query, headers and body (UTF-8 as `body`, otherwise `bodyBase64`). HEAD returns no body |
| `GET/POST /items` | List items; create an item from a JSON body (`201`) |
| `GET/PUT/PATCH/DELETE /items/{id}` | Read, upsert (PUT and PATCH) or delete (`204`). `OPTIONS` returns `Allow` |
| `ANY /slow?ms=N` | Responds after N ms (max 30000) |
| `ANY /flaky?rate=R` | `500` with probability R (0..1, default 0.5), otherwise `200` |
| `ANY /status/{code}` | Responds with that status (200–599) |
| `GET /redirect/{n}` | A chain of n redirects ending at `/echo` |
| `GET /redirect-to?url=U` | Redirects to any URL. Test-only: used to prove the engine blocks redirects into private ranges |
| `ANY /auth/bearer` | `Authorization: Bearer testbed-token` |
| `ANY /auth/basic` | Basic `testuser` / `testpass` |
| `ANY /auth/apikey-header` | `X-API-Key: testbed-api-key` |
| `ANY /auth/apikey-query` | `?api_key=testbed-api-key` |
| `GET /_testbed/requests?path=` | The last 5000 requests (method, path, query, status, Authorization, body ≤ 64 KiB) |
| `POST /_testbed/reset` | Clears the request log and the items |
| `POST /login` accounts | `testuser`, `alice`, `bob`, `carol` (each with its own password, for per-VU login tests) |
| `ANY /auth/digest` | HTTP Digest (RFC 7616, MD5, `qop=auth`) for `testuser` / `testpass`; nonces are signed and expire after 5 minutes |
| `POST /oauth/token` | OAuth2: `client_credentials`, `password` and `refresh_token` grants (refresh tokens rotate and work once). Client auth in the form body or HTTP Basic |
| `ANY /oauth/protected` | Bearer access token from `/oauth/token`; `401` when unknown or expired |
| `POST /login?variant=json\|header\|cookie&ttl=N` | JSON `{username, password}` or form. Returns the session token in the JSON body (`token`, `expiresIn`), the `X-Auth-Token` header or a `session` cookie |
| `ANY /session/protected` | Accepts the session token as `Authorization: Bearer`, `X-Auth-Token` or the `session` cookie; reports which one in `via` |
| `GET /_testbed/auth-stats` | Counters for tests: token requests per grant, tokens issued, protected OK/401, distinct tokens and sessions seen, logins, digest challenges. Unlike the request log it is not bounded, so it survives heavy load runs |
| `GET/POST /graphql` | Fixed fields: `hello`, `items`, `createItem(name)` (mutation), `secret` (bearer protected), `boom` (error in body), unknown fields → 400. Not a GraphQL server; see `graphql.go` |
| `ANY /ws/echo` | Echoes every message |
| `GET /image` | A 64×64 PNG (`image/png`), for image responses |
| `GET /documents/pdf` | A one-page PDF (`application/pdf`) |
| `GET /documents/pdf-unlabeled` | The same PDF with no `Content-Type` header at all |
| `GET /documents/pdf-large` | A PDF over 256 KiB, labeled `application/octet-stream` |
| `GET /documents/docx` | A Word document, sent as an attachment (`report.docx`) |
| `ANY /ws/auth` | Needs the bearer token in `Authorization` or `?token=`; first message `{"authenticated":true,"via":...}` |
| `ANY /ws/ticker?everyMs=&count=` | Pushes `{"seq":n}` every `everyMs`, `count` messages, then closes |

Protected endpoints answer `200 {"authenticated": true, "method": …}` for any method, or `401`.

## Test credentials

These deterministic credentials are **test-only**. They protect nothing and must never be reused:

| Use | Value |
| --- | --- |
| Bearer token | `testbed-token` |
| Basic auth | `testuser` / `testpass` |
| API key | `testbed-api-key` |
| Digest, password grant, login | `testuser` / `testpass` (`alice`, `bob`, `carol` use `<name>-pw-<n>`, see `authz.go`) |
| OAuth client (tokens live 1 h) | `testbed-client` / `testbed-client-secret` |
| OAuth client with **3 s** tokens | `testbed-short` / `testbed-short-secret` |
| OAuth client whose tokens live 2 s but claim 1 h (exercises the retry after a 401) | `testbed-lying` / `testbed-lying-secret` |
