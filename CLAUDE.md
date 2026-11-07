# CLAUDE.md — API Auto Test

Self-hostable web app to design API requests (REST, GraphQL, WebSocket) Postman-style and run
load / stress / spike / soak tests against them with **k6**. Full spec: [docs/PROMPT.md](docs/PROMPT.md).
Work proceeds in the phases of PROMPT.md §10; after each phase: tests + lint green, summary, commit, stop.

## Stack

- **Backend** (`apps/api`): Go 1.27, Gin, MySQL 8.4 via `database/sql` + go-sql-driver (sqlc for
  queries from phase 1), Redis (go-redis v9) for queue + pub/sub, `log/slog`, golang-migrate
  (migrations embedded in the binaries).
- **Frontend** (`apps/web`): React 19 + TypeScript 6.0 (strict) + Vite 8, Tailwind CSS 4,
  Zustand, TanStack Query; Vitest + Testing Library. Monaco + uPlot/Recharts arrive in later phases.
- **Engine**: k6 binary spawned by the worker (local runner behind a `Runner` interface; Docker/K8s later).
- **Dev infra**: docker compose (`deploy/docker-compose.yml`): MySQL, Redis, testbed.

## Layout

```
apps/api/            Go module github.com/williamthadd/api-auto-test/apps/api
  cmd/api            HTTP API server
  cmd/worker         run executor (phase 0: heartbeat only)
  cmd/migrate        schema migrations CLI (embedded SQL)
  internal/config    env config (12-factor), validation
  internal/httpapi   Gin router, middleware, handlers   (named httpapi, not http — see decisions)
  internal/database  MySQL open (safe DSN defaults) + migrator
  internal/queue     Redis client, worker registry (job queue in phase 2)
  internal/logging   slog setup
  internal/testutil  integration-test helpers (fresh MySQL DB, Redis)
  internal/version   build metadata
  migrations/        NNNNNN_name.{up,down}.sql (embedded via migrations.go)
apps/web/src/        api/ (fetch client + typed endpoints), components/, features/, store/, test/
k6/engine/           fixed k6 engine scripts (phase 2)
testbed/             Go module: local target server for integration tests (stdlib net/http)
deploy/              docker-compose.yml, docker/*.Dockerfile
scripts/             dev.sh (runs api+worker+web), with-env.sh (exports .env for a command)
docs/                architecture.md, security.md, decisions.md, licenses.md, reference/schema.sql
```

Planned internal packages (create when needed, not before): `domain`, `service`, `repository`,
`secrets`, `guard`, `runner`, `stream`.

## Commands

| Command | What it does |
| --- | --- |
| `make dev` | `.env` if missing → web deps → `infra-up` → `migrate-up` → build → run api + worker + web |
| `make test` | Go unit tests (race) for all modules + Vitest. Integration tests skip unless `AAT_TEST_*` set |
| `make test-integration` | `infra-up`, then all Go tests with `.env` exported (real MySQL/Redis) |
| `make lint` | golangci-lint (both modules) + ESLint + Prettier check + `tsc -b` |
| `make fmt` | gofmt/goimports via golangci-lint + Prettier write |
| `make migrate-up` / `migrate-down` / `migrate-version` | schema migrations (down = 1 step) |
| `make migrate-create NAME=x` | new numbered migration pair |
| `make infra-up` / `infra-down` / `infra-reset` | compose up (waits healthy) / down / down + delete volumes |
| `make tools` | installs pinned golangci-lint into `./bin` |

Local ports (all bound to 127.0.0.1, overridable in `.env`): web 5173, API 8088, testbed 8090,
MySQL 3307, Redis 6390. Vite proxies `/api` → API, so the browser sees one origin.

## Conventions

- **Go**: table-driven tests; `fmt.Errorf("doing x: %w", err)` wrapping; `context.Context` first arg;
  no global state in constructors (`gin.SetMode` only in `main`/`TestMain`); `slog` with key/value
  attrs, never `log.Printf`. Integration tests call `testutil.FreshMySQL(t)` / `testutil.Redis(t)`
  (they skip without env, fail if configured but unreachable). Each MySQL test gets its own DB.
- **HTTP API**: versioned under `/api/v1`; errors use `{"error":{"code","message","requestId"}}`
  (`writeError`); stable snake_case `code`s; JSON fields camelCase.
- **Migrations**: never edit an applied migration — add a new pair. Every up has a down; numbering
  is contiguous (enforced by a test). Base schema is `000001_init` (from docs/reference/schema.sql).
- **Web**: strict TS (`noUncheckedIndexedAccess`, `erasableSyntaxOnly` — no enums/parameter
  properties); `import type` for types; server state in TanStack Query, client state in Zustand;
  API responses are `unknown` until validated by a type guard; accessible markup (labels, native
  inputs, `role="status"`); dark mode via `dark` class on `<html>`.
- **Config**: env vars only (see `.env.example`); add new vars to `.env.example` and `config.go`
  validation together. Required connection strings have no defaults.
- **Docs**: record non-obvious choices in `docs/decisions.md`; keep this file and README accurate.

## Security rules (non-negotiable — PROMPT.md §8)

1. **Target guard** (`internal/guard`): block loopback, link-local (incl. 169.254.169.254), private and
   cluster ranges unless `ALLOW_PRIVATE_TARGETS=true` (dev default true, prod false). Re-check after DNS
   resolution, on every redirect hop, and for token/login URLs.
2. **Allowlist**: in production a run's target host must be verified in `target_allowlist`.
3. **Quotas**: enforce `workspace_quotas` at run creation (VUs, duration, concurrency, per-day); reject,
   never silently trim, and name the limit hit. `RUNS_DISABLED` kill-switch.
4. **User scripts** run only inside k6, in an isolated per-run temp dir, with wall-clock timeout,
   resource limits, non-root. The engine is fixed code; user input is never string-interpolated into JS.
5. **Secrets**: AES-256-GCM at rest (`APP_ENCRYPTION_KEY`, `key_version`); passed to k6 **only** as
   `AAT_SECRET_*` env vars; never on disk, in `config.json`, snapshots, logs, `runs`, or API responses
   (write-only, `hasValue: true`); mask known secret values in captured k6 output.
6. **Input limits**: script, body, dataset, WS payload, debug response size; per-user rate limit.
7. **Audit log** for run start/abort, secret changes, allowlist changes.
8. **Web hygiene**: CORS exact-origin allowlist, secure headers, input validation, parameterized
   queries only (no SQL string concatenation), no multi-statement app connections.
9. **k6 is AGPL-3.0**: run unmodified as a separate process; never bundle a modified k6 (docs/licenses.md).
10. Never commit real credentials, tokens or keys (code, tests, fixtures, logs). `.env` is gitignored.
