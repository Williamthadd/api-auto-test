# API Auto Test

Design API requests Postman-style (REST, GraphQL, WebSocket) and run **load, stress, spike and soak
tests** against them with [k6](https://k6.io). Self-hostable: Go API + worker, React UI, MySQL, Redis.

> Status: **phase 1 (data layer)**. The REST API supports workspaces, members, collections, requests
> (REST, GraphQL and WebSocket definitions), environments with encrypted secrets, auth profiles,
> load profiles, datasets, quotas, the target allowlist and an audit log ([docs/api.md](docs/api.md)).
> The request editor UI and test runs arrive in later phases (see [docs/PROMPT.md](docs/PROMPT.md) §10).

## Prerequisites

- Go 1.27+
- Node.js 24+ (26 recommended, see `apps/web/.nvmrc`)
- Docker with Compose v2
- GNU make and bash (the macOS defaults are fine)
- k6 (from phase 2)

## Quick start

```sh
make dev
```

This creates `.env` from `.env.example` if needed (and generates a local `APP_ENCRYPTION_KEY`),
installs web dependencies, starts MySQL, Redis and the testbed in Docker, applies migrations, builds
the Go binaries, then runs the API, worker and Vite dev server together. Ctrl-C stops all of them.
In dev mode every request is authenticated as a local user who owns a "Dev Workspace". Try:

```sh
curl -s http://127.0.0.1:8088/api/v1/me
curl -s http://127.0.0.1:8088/api/v1/workspaces/1/collections
```

| URL | What |
| --- | --- |
| http://localhost:5173 | Web app (the System status panel should show MySQL, Redis and 1 worker as healthy) |
| http://127.0.0.1:8088/api/v1/health | API health (JSON) |
| http://127.0.0.1:8090/echo | Testbed echo endpoint |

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
