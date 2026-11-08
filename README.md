# API Auto Test

Design API requests Postman-style (REST, GraphQL, WebSocket) and run **load, stress, spike and soak
tests** against them with [k6](https://k6.io). Self-hostable: Go API + worker, React UI, MySQL, Redis.

> Status: **phase 7 (WebSocket)**. WebSocket requests send, expect, wait and close steps (or hold a
> connection), with every auth type on the handshake. Earlier: **phase 6 (GraphQL)**. GraphQL requests have a query/variables editor, default checks (2xx and no
> `errors`), the same auth and guards as REST, and run as load tests too. Earlier: **phase 5 (scripts and datasets)**. Hooks (`setup`, `beforeRequest`, `afterResponse`) run in k6 with a
> Monaco editor, live validation and a dry run; datasets drive per-VU data and logins. Open the app, create an environment (for example
> `baseUrl = http://127.0.0.1:8090`, the local testbed), a folder and a request, **Send** it, then
> start a **load test** and watch the live dashboard. All auth types work: static (bearer, basic,
> API key, digest) and acquired at run time (OAuth2, login flows, cookie sessions) with automatic
> refresh and a **Test auth** button. Finished runs stay under **Runs**. Secrets are
> encrypted and write-only; the SSRF guard, quotas and the allowlist are enforced. The HTTP API is in
> [docs/api.md](docs/api.md); the build plan is [docs/PROMPT.md](docs/PROMPT.md) §10.

## Prerequisites

- Go 1.27+
- Node.js 24+ (26 recommended, see `apps/web/.nvmrc`)
- Docker with Compose v2
- GNU make and bash (the macOS defaults are fine)
- k6 is optional: `make dev` / `make tools` builds the pinned, unmodified k6 into `./bin`

## Quick start

```sh
make dev
```

This creates `.env` from `.env.example` if needed (and generates a local `APP_ENCRYPTION_KEY`),
installs web dependencies, starts MySQL, Redis and the testbed in Docker, applies migrations, builds
the Go binaries, then runs the API, worker and Vite dev server together. Ctrl-C stops all of them.
Open http://localhost:5173. In dev mode every request is authenticated as a local user who owns a
"Dev Workspace". In the UI: ⚙ next to the environment picker → new environment with `baseUrl`; New
folder → ⋯ → New request; set the URL to `{{baseUrl}}/items`; **Send** (Ctrl/⌘+Enter); Save; **Load
test** → pick a preset → Start. The same through the API (uses `jq`):

```sh
API=http://127.0.0.1:8088/api/v1/workspaces/1; J='Content-Type: application/json'
COL=$(curl -s -H "$J" -X POST $API/collections -d '{"name":"Testbed"}' | jq .id)
REQ=$(curl -s -H "$J" -X POST $API/requests -d "{\"collectionId\":$COL,\"name\":\"items\",\"url\":\"http://127.0.0.1:8090/items\"}" | jq .id)
curl -s -H "$J" -X POST $API/requests/$REQ/send | jq .response.status          # one request through k6
curl -s -H "$J" -X POST $API/runs -d "{\"requestId\":$REQ,\"load\":{\"kind\":\"load\",\"spec\":{\"executor\":\"constant-vus\",\"vus\":5,\"durationSec\":10}}}" | jq .id
curl -s $API/runs | jq '.items[0] | {id, status}'                              # then GET $API/runs/<id>
```

| URL | What |
| --- | --- |
| http://localhost:5173 | Web app (the System status panel should show MySQL, Redis and 1 worker as healthy) |
| http://127.0.0.1:8088/api/v1/health | API health (JSON) |
| http://127.0.0.1:8090/echo | Testbed echo endpoint ([testbed/README.md](testbed/README.md)) |

The ports avoid common local clashes and are all bound to 127.0.0.1. Change them in `.env`.

## Everyday commands

```sh
make help              # list all targets
make test              # unit tests (Go + web)
make test-integration  # + MySQL/Redis integration tests (starts infra)
make lint              # golangci-lint, ESLint, Prettier, tsc
make fmt               # auto-format
make migrate-up        # apply migrations   (migrate-down: roll back one)
make infra-down        # stop containers    (infra-reset: also delete DB volume)
make sqlc              # regenerate repository code after editing queries/*.sql
make rotate-keys       # re-encrypt secrets after changing APP_ENCRYPTION_KEY (docs/security.md)
```

## Repository layout

```
apps/api     Go API, worker and migrate CLI (Gin, MySQL, Redis, slog)
apps/web     React + TypeScript + Vite + Tailwind UI
k6/engine    fixed k6 engine scripts
testbed      local target server for integration tests
deploy       docker compose + Dockerfiles
docs         architecture, security, decisions, licenses, spec
```

See [docs/api.md](docs/api.md) for the HTTP API,
[docs/architecture.md](docs/architecture.md) for how a run flows through the system,
[docs/security.md](docs/security.md) for the security model, and
[docs/decisions.md](docs/decisions.md) for the choices made along the way.

## License note

k6 is AGPL-3.0 and is used as an unmodified external binary. See [docs/licenses.md](docs/licenses.md).
