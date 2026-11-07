# Decisions

Sensible defaults chosen where the spec left room. Newest last. Each entry: decision, why, and
what would change it.

## Phase 0 — Scaffold (2026-11-07)

**D1. Query layer: sqlc (not Bob).** Plain SQL files compiled to type-safe Go keep queries reviewable
and parameterized by construction, which matches the "no SQL string concatenation" rule. Dynamic
filters (run history) will use `sqlc.narg` optional parameters. Revisit only if dynamic query needs
outgrow that.

**D2. TypeScript pinned to `~6.0`.** `typescript@latest` is 7.x (the native compiler), but
typescript-eslint 8.72 requires `typescript <6.1` and its type-aware rules need the JS compiler API.
Upgrade when typescript-eslint supports TS 7.

**D3. `internal/httpapi` instead of `internal/http`.** A package named `http` shadows `net/http` in
every file that needs both. Same role as the spec's `internal/http`.

**D4. Migrations embedded in the binaries; `cmd/migrate` instead of the golang-migrate CLI.** No
extra tool to install, and the API/worker images can migrate themselves. `000001_init` is
`docs/reference/schema.sql` with comments translated to English and an explicit
`utf8mb4 / utf8mb4_0900_ai_ci` per table. The spec's extensions (§5) land as new migrations in phase 1
rather than by rewriting 000001.

**D5. Migration connections are built from a parsed `mysql.Config`.** golang-migrate's
`mysql://` URL form query-unescapes the password, which corrupts passwords containing `%` or `+`.
Only the migrator enables `multiStatements`; application pools never do.

**D6. Local ports.** web 5173, API **8088**, testbed 8090, MySQL **3307**, Redis **6390**, all
bound to 127.0.0.1. 3306, 6379, 6380 and 8080 were already taken on the dev machine by other
projects. Every port is overridable in `.env`.

**D7. `MYSQL_DSN` and `REDIS_URL` are required (no defaults).** A default like `:6379` could
silently share another project's local Redis. Other settings have defaults by `APP_ENV`
(development: loopback bind, text logs, localhost CORS; production: `:8080`, JSON logs, HSTS, no CORS
origins).

**D8. Dev runner: `scripts/dev.sh` with prebuilt binaries, no Go hot reload.** It's bash-3.2
compatible (macOS default), prefixes output, and stops everything on Ctrl-C or if any process exits.
After Go changes, restart `make dev` (it rebuilds). Vite has HMR. Add `air` later if reload becomes
a pain.

**D9. golangci-lint v2.15.0 via `go install` into `./bin`.** It's built with the local Go 1.27
toolchain, so there's no "linter built with older Go" mismatch, and CI runs the same
`make tools lint-go` targets as local development.

**D10. Integration tests are gated by env, not build tags.** `AAT_TEST_MYSQL_DSN` /
`AAT_TEST_REDIS_URL` enable them. They're skipped when unset and fail when set but unreachable. Each
MySQL test creates and drops its own `aat_test_<random>` database, so tests can run in parallel. They
always compile and get linted. CI runs them against service containers.

**D11. Health endpoints.** `/healthz` is liveness and never touches dependencies. `/readyz` returns
503 unless MySQL and Redis answer. `/api/v1/health` always returns 200 with per-dependency status
and an active-worker count, which the UI renders. Dependency errors are logged, never returned,
because driver errors can contain hostnames. Workers heartbeat into a Redis sorted set
(`aat:workers`, score = last beat) and the API counts entries newer than 15 s.

**D12. CORS: exact origins only, and an empty allowlist still rejects cross-origin requests (403).**
Same-origin requests always pass. Wildcards are rejected at config load because the API allows
credentials.

**D13. Images: `mysql:8.4` (LTS), `redis:8.2-alpine`, testbed on
`gcr.io/distroless/static-debian13:nonroot`.** The testbed binary has a `-healthcheck` flag because
distroless has no curl/wget.

**D14. Testbed uses stdlib `net/http`.** Go 1.22+ routing patterns are enough, and a test target
should not share a framework (or its bugs) with the system under test.

**D15. Go module paths are `github.com/williamthadd/api-auto-test/{apps/api,testbed}`.** They're
derived from the git remote and lowercased. The two independent modules have no `go.work`; gopls
handles multi-module repos.

**D16. Node 26 (`.nvmrc`), engines `>=24`.** Node 26 is the current LTS line, and Vitest 5 requires
Node ^22.12, ^24 or >=26.

**D17. k6 is not installed yet.** Phase 2 installs it, reads `k6 version` and its docs, and records
the WebSocket module choice (`k6/websockets` vs `k6/experimental/websockets` vs `k6/ws`) here.
