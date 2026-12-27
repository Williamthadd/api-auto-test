# CLAUDE.md — Bichon Test

Self-hostable web app to design API requests (REST, GraphQL, WebSocket) Postman-style, connect them into
automation tests (flows), send bodies made from a spreadsheet, and run load / stress / spike / soak tests against them with **k6**. Full spec: [docs/PROMPT.md](docs/PROMPT.md).
Work proceeds in the phases of PROMPT.md §10; after each phase: tests + lint green, summary, commit, stop.

## Stack

- **Backend** (`apps/api`): Go 1.27, Gin, MySQL 8.4 via `database/sql` + go-sql-driver, **sqlc**
  for all queries, Redis (go-redis v9) for queue + pub/sub, `log/slog`, golang-migrate
  (migrations embedded in the binaries).
- **Frontend** (`apps/web`): React 19 + TypeScript 6.0 (strict) + Vite 8, Tailwind CSS 4,
  Zustand, TanStack Query; Vitest + Testing Library. Recharts for charts, Monaco for scripts, React Flow for the automation canvas,
  Pyodide for Python file scripts, fflate for reading .xlsx.
- **Engine**: k6 binary spawned by the worker (local runner behind a `Runner` interface; Docker/K8s later).
- **Dev infra**: docker compose (`deploy/docker-compose.yml`): MySQL, Redis, testbed.

## Layout

```
apps/api/            Go module github.com/williamthadd/api-auto-test/apps/api
  cmd/api            HTTP API server
  cmd/worker         run executor: queue slots → k6 (internal/worker)
  cmd/migrate        schema migrations CLI (embedded SQL)
  cmd/admin          operator CLI: gen-key, key-status, rotate-keys
  internal/config    env config (12-factor), validation, keyring construction
  internal/domain    types + validation + errors; JSON tags are the API contract (docs/api.md)
  internal/service   use cases: roles, transactions, encryption, audit
  internal/repository  sqlc output (*.gen.go — never edit) + store.go (Tx, error helpers)
    queries/         *.sql source for sqlc; dbtypes/ custom column types
  internal/secrets   AES-256-GCM keyring (versioned, AAD-bound)
  internal/authn     app authentication (dev mode; OIDC in phase 8)
  internal/httpapi   Gin router, middleware, handlers   (named httpapi, not http — see decisions)
  internal/mcpserver MCP server for AI tools at /api/mcp: tools, hiding of credentials, activity log (service side: agent.go, mcp_activity.go)
  internal/ai        clients for AI providers (Claude; OpenAI, ChatGPT, OpenRouter) behind one interface, and their logins; aitest/ has fake providers
  internal/aichat    the AI chat: the loop between the provider and the tools of mcpserver.Local
  internal/database  MySQL open (safe DSN defaults) + migrator
  internal/queue     Redis: job lists, run events pub/sub, abort control, debug results, worker registry
  internal/guard     SSRF target guard (resolve + CIDR blocklist; same CIDRs → k6 --blacklist-ip)
  internal/runplan   snapshot → config.json + k6 args + env (pure, security-tested)
  internal/runner    Runner interface; Local spawns k6 (process group, abort, timeout, metrics tail)
  internal/k6out     parse k6 JSON metrics (per-second aggregation), summary, console/debug lines
  internal/redact    masks secret values (and encodings) in captured output
  internal/worker    claims runs, prepares run dirs, executes, persists, publishes, reaps
  internal/e2e       end-to-end tests with real k6 + testbed (skip without them)
  internal/logging   slog setup
  internal/testutil  integration-test helpers (fresh MySQL DB, Redis)
  internal/version   build metadata
  migrations/        NNNNNN_name.{up,down}.sql (embedded via migrations.go)
  sqlc.yaml          sqlc config (schema = migrations/)
apps/web/src/        api/ (fetch client, types mirroring the Go JSON, parse guards, typed endpoints, query keys)
                     components/ (ui primitives, Menu), lib/ (tree math, template tokenizer, formatting)
                     features/ (shell, collections, requests, environments, auth-profiles, load, flows, file-body, runs, ai-activity, ai-chat, workspace)
                     store/ (theme, workspace-ui), test/ (routeFetch/renderApp, FakeSocket, flowPage helpers)
k6/engine/           fixed k6 engine scripts (phase 2)
testbed/             Go module: local target server for integration tests (stdlib net/http)
compose.yaml         the whole app in Docker (includes deploy/docker-compose.yml)
deploy/              docker-compose.yml (MySQL, Redis, testbed), docker/ (Dockerfiles, nginx, entrypoint)
scripts/             dev.sh (runs api+worker+web), with-env.sh (exports .env for a command)
docs/                architecture.md, security.md, decisions.md, licenses.md, mcp.md (user guide), reference/schema.sql
```

k6/engine/: `main.js` (entry; never generated), `vars.js` `random.js` `jsonpath.js` `checks.js`
`request.js` `tokens.js` `mask.js` `passing.js` (portable, Node-tested), `auth.js` `protocols/rest.js` `debug.js`
(k6-only). `flow.js` is the entry of automation tests (k6-only).

## Commands

| Command | What it does |
| --- | --- |
| `docker compose up -d --build` | the whole app in Docker on http://localhost:5173 (no Go/Node needed) |
| `make dev` | `.env` if missing → web deps → `infra-up` → `migrate-up` → build → run api + worker + web |
| `make test` | Go unit tests (race) + engine tests (`node --test`) + Vitest. Integration tests skip unless `AAT_TEST_*` set |
| `make test-integration` | `infra-up`, then all Go tests incl. MySQL/Redis and end-to-end k6 runs against the testbed |
| `make test-engine` | k6 engine portable modules (Node) |
| `make lint` | golangci-lint (both modules) + ESLint + Prettier check + `tsc -b` |
| `make fmt` | gofmt/goimports via golangci-lint + Prettier write |
| `make migrate-up` / `migrate-down` / `migrate-version` | schema migrations (down = 1 step) |
| `make migrate-create NAME=x` | new numbered migration pair |
| `make sqlc` / `make sqlc-check` | regenerate repository code from `queries/*.sql` / verify it's current (part of `lint`) |
| `make gen-key` / `key-status` / `rotate-keys` | encryption key management (docs/security.md) |
| `make env` | create `.env`; generates `APP_ENCRYPTION_KEY` if unset (never prints it) |
| `make infra-up` / `infra-down` / `infra-reset` | compose up (waits healthy) / down / down + delete volumes |
| `make tools` | installs pinned golangci-lint, sqlc and k6 into `./bin` |

Local ports (all bound to 127.0.0.1, overridable in `.env`): web 5173, API 8088, testbed 8090,
MySQL 3307, Redis 6390. Vite proxies `/api` → API, so the browser sees one origin.

## Conventions

- **Go**: table-driven tests; `fmt.Errorf("doing x: %w", err)` wrapping; `context.Context` first arg;
  no global state in constructors (`gin.SetMode` only in `main`/`TestMain`); `slog` with key/value
  attrs, never `log.Printf`. Integration tests call `testutil.FreshMySQL(t)` / `testutil.Redis(t)`
  (they skip without env, fail if configured but unreachable). Each MySQL test gets its own DB.
- **HTTP API**: versioned under `/api/v1`, resources nested under `/workspaces/:workspaceId`; errors
  use `{"error":{"code","message","requestId","fields"}}`; stable snake_case `code`s; JSON fields
  camelCase; `PUT` = full replace; lists return `{"items": [...]}`. Document new endpoints in
  `docs/api.md`. Handlers return `(status, body, error)` through `h.handle`; return domain errors
  (`domain.NotFound`, `Invalid`, `Conflict`, `Forbidden`), never write ad-hoc error JSON.
- **Data access**: add SQL to `internal/repository/queries/*.sql`, run `make sqlc`. Every query on
  workspace data **must** filter by `workspace_id` (requests: via the collection subquery). The
  service validates cross-entity ids against the actor's workspace. Use `Store.Tx` for multi-step
  writes; audit inside the same transaction.
- **Secrets**: encrypt via `Service.createSecret/updateSecret` (AAD = purpose + workspace). Never
  put secret values in responses, logs, audit meta, errors or snapshots. Decrypting helpers
  (`EnvironmentValues`, `AuthProfileSecretValues`, `DatasetContent`) are for the run pipeline only; `AICredential` is for the AI chat only.
- **Authorization**: every workspace-scoped service method takes a `domain.Actor` and calls
  `a.Require(role)` for writes. Non-members get 404.
- **Migrations**: never edit an applied migration — add a new pair. Every up has a down; numbering
  is contiguous (enforced by a test). Base schema is `000001_init` (from docs/reference/schema.sql);
  `000002`/`000003` extend it. Nullable JSON columns map to `dbtypes.NullJSON`.
- **Web UI rules**: types in `api/types.ts` mirror the Go JSON tags; add a `parse*` guard for every new
  response and normalize Go `null` lists to `[]`. Zustand selectors must return stable references (no
  `?? []` inside the selector). Secrets are write-only in forms (send `null`/omit to keep). Anything that
  persists a server entity then selects it must write it to the query cache first (a refetch is async).
  Components that show server errors use `ErrorAlert`. Test with `routeFetch` + `renderApp`; run the
  real flow in a browser for UI changes (D62).
- **Web**: strict TS (`noUncheckedIndexedAccess`, `erasableSyntaxOnly` — no enums/parameter
  properties); `import type` for types; server state in TanStack Query, client state in Zustand;
  API responses are `unknown` until validated by a type guard; accessible markup (labels, native
  inputs, `role="status"`); dark mode via `dark` class on `<html>`.
- **Auth**: every URL an auth profile calls (token, login) must pass `service.checkTarget` like the request
  URL. Any credential the engine obtains at run time must be registered with the masker
  (`mask.add`) before it can reach `emit`; add tests that scan output for it (`assertClean` in e2e).
- **Engine (k6/engine)**: never string-build JS; all run data via `config.json`, secrets via
  `__ENV[config.*.secretEnv[name]]`. Keep `vars/random/jsonpath/checks/request.js` free of k6
  imports (Node tests). Security-relevant k6 settings belong on the CLI in `runplan`, not in
  `options`. Add new k6 env vars to `runplan` only — the k6 environment is built from scratch.
- **Runs**: the runs table is the source of truth; the Redis queue carries ids only. Worker-facing
  service methods live in `service/runs_worker.go`. Everything captured from k6 passes through the
  run's `redact.Redactor` before it is stored, streamed or returned.
- **Flows** (automation tests; D101–D109): a flow run is a run of kind `flow` with one `run_steps` row per
  step. The order of boxes is computed in Go (`domain/flow.go`) and TypeScript (`features/flows/flowGraph.ts`);
  change both together, they share test cases. Passed values are data, set after templates are resolved. `httpStatus`
  null means nothing was sent, 0 means no response: never report the second as the first.
- **MCP server** (`internal/mcpserver`; D116–D123): it must never be able to send or run a request, nor decrypt a secret: add no such
  method to `Backend`. Everything a tool returns goes through `view`, `hideValue`, `hideURL` or `hideText`; extend
  `TestMCPShowsNoCredentials` with every new field. AI writes go through `service/agent.go`, which locks the workspace and refuses duplicates.
  Every call is recorded by `server.record` (`activity.go`) before it runs. A new tool needs an entry in `toolActions`, takes its workspace
  from `callFrom(ctx).workspace()`, and calls `c.done(...)` as soon as its work is committed; a new request field needs one in `requestFields`.
  Automation tests are lists of steps for the AI; `flows.go` turns them into boxes and lines and back.
- **AI chat** (`internal/aichat`, `features/ai-chat`; D124–D134): it has only the tools of the MCP server, through `mcpserver.Local`. A tool
  that deletes must stop until the person has approved that call (`s.local.ask`); `TestLocalAsksBeforeEveryDelete` covers
  every tool with `domain.MCPDelete`. What a provider gets may only grow: never change or reorder stored entries, and give
  every call a result. Provider credentials leave `service.AICredential` only for `internal/ai`.
  Get the token of a provider with `Engine.token`, which renews logins; never renew one elsewhere (D134).
- **Bodies from a file** (`features/file-body`; D110–D115): everything happens in the browser, and the API sees normal Sends with
  `literalBody: true`. `sandbox/runner.js` and `harness.py` are fixed code loaded as text (`?raw`): the script and rows arrive as data,
  and the frame's policy (`runScript.ts`) must never allow a connection. Cells follow openpyxl. jsdom cannot run the sandbox:
  `runner.test.ts` tests the runner with real Pyodide in Node; check changes to the sandbox itself in a browser.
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
   One exception (D110): file scripts run in the browser of the person who starts them, in a sealed frame
   without origin or network. The server stores them and never runs them.
5. **Secrets**: AES-256-GCM at rest (`APP_ENCRYPTION_KEY`, `key_version`); passed to k6 **only** as
   `AAT_SECRET_*` env vars; never on disk, in `config.json`, snapshots, logs, `runs`, or API responses
   (write-only, `hasValue: true`); mask known secret values in captured k6 output.
6. **Input limits**: script, body, dataset, WS payload, debug response size; per-user rate limit.
7. **Audit log** for run start/abort, secret changes, allowlist changes.
8. **Web hygiene**: CORS exact-origin allowlist, secure headers, input validation, parameterized
   queries only (no SQL string concatenation), no multi-statement app connections.
9. **k6 is AGPL-3.0**: run unmodified as a separate process; never bundle a modified k6 (docs/licenses.md).
10. Never commit real credentials, tokens or keys (code, tests, fixtures, logs). `.env` is gitignored.
