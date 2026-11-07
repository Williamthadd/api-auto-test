# Testbed

A small Go service (stdlib `net/http`, no dependencies) used as the target for integration tests
and local development. **Test-only: never expose it publicly.**

It runs in docker compose (`make infra-up`) on `http://127.0.0.1:8090`, or directly:

```sh
cd testbed && go run . -addr :8090      # TESTBED_DEBUG=1 logs every request
```

## Endpoints

| Endpoint | Status | Description |
| --- | --- | --- |
| `GET /healthz` | ✅ | `{"status":"ok"}` |
| `ANY /echo`, `ANY /echo/...` | ✅ | Reflects method, path, query, headers and body (UTF-8 as `body`, otherwise `bodyBase64`). HEAD returns no body |
| CRUD endpoints, `/slow?ms=`, `/flaky?rate=`, `/status/:code` | phase 2 | |
| `/auth/bearer`, `/auth/basic`, `/auth/apikey-header`, `/auth/apikey-query` | phase 2 | |
| `/auth/digest`, `/oauth/token`, `/oauth/protected`, `/login`, `/session/protected` | phase 4 | |
| `/graphql` (+ `graphql-transport-ws` subscription) | phase 6 | |
| `/ws/echo`, `/ws/auth`, `/ws/ticker` | phase 7 | |

## Test credentials

Deterministic, test-only credentials for the protected endpoints will be documented here as those
endpoints land (phase 2+). They are not secrets and must never be reused anywhere real.
