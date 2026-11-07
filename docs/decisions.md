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

## Phase 1 — Data layer and core CRUD (2026-11-07)

**D18. Resources are nested under `/api/v1/workspaces/:workspaceId/...`.** Membership is resolved
once per request; non-members get **404**, never 403, so workspace ids cannot be probed. Flat paths
in the spec sketch (`POST /requests/:id/send`) become `/workspaces/:wid/requests/:id/send`.
Operator-only actions live under `/api/v1/admin/...`.

**D19. Layers: `domain` → `repository` (sqlc) → `service` → `httpapi`.**
- `domain` holds types, validation and errors. Its JSON tags are the API shapes, so there is no
  parallel DTO layer. Secret-bearing inputs are separate types with write-only semantics.
- `service` does authorization (roles), transactions, encryption and auditing.
- Handlers only decode, call and encode.

**D20. Scoping is enforced in SQL.** Every query on workspace data filters by `workspace_id`.
Requests are filtered through a subquery on their collection. Foreign keys don't scope, so the
service checks every cross-entity reference (auth profile, parent collection, target collection)
belongs to the actor's workspace.

**D21. Schema extensions are new migrations (`000002`, `000003`), not edits to `000001`.**
- `users.is_admin`
- `updated_at` on workspaces, secrets and environments
- an `auth_profile_secrets` join table (replaces `auth_profiles.secret_id`, data migrated)
- request columns `protocol`, `graphql_*`, `ws_config`, `checks`, `settings`, `cookies`,
  `insecure_skip_tls`, `hooks_script`, plus the `binary` body type
- `collections.hooks_script`
- `load_profiles.k6_options` renamed to `spec`; `think_time_ms` moves into the spec
- `datasets` plus `dataset_contents` (encrypted)
- `runs.kind`, `dataset_id`, `dataset_strategy`, `log_lines_dropped`, and a bounded `run_logs`
  table

`run_metrics` gets its extra columns in phase 2, together with the aggregator that fills them.

**D22. Load profiles store a validated `LoadSpec`, never raw k6 options.** Raw options include
fields like `hosts` (DNS overrides) that would bypass the target guard. Thresholds are structured:
the metric comes from an allowlist, the stat must fit the metric type, and the operator is one of
`< <= > >=`. They're rendered to k6 syntax only from these validated parts.

**D23. Encryption at rest.** AES-256-GCM with a versioned keyring:
- `APP_ENCRYPTION_KEY` (+ `_VERSION`) is the current key; `APP_ENCRYPTION_PREVIOUS_KEYS` holds
  old keys during rotation.
- The AAD is purpose + workspace id, so ciphertext can't be moved between workspaces or purposes.
- `admin rotate-keys` re-encrypts all rows; `admin key-status` shows when an old key can be
  retired.
- Secret values are capped at 4000 bytes (the `VARBINARY(4096)` column).
- Dataset files are encrypted the same way, because they often hold per-VU credentials.

**D24. Secret write semantics.**
- *Environment variables:* a secret sent without `value` keeps the stored one. A new secret must
  have a value. Turning a secret into a plain variable deletes the stored secret.
- *Auth profiles:* in `secrets`, a string sets the value, `null` deletes it, and an absent key
  keeps it. Changing the type drops secrets the new type doesn't define. Required secrets (e.g.
  bearer `token`) are enforced.
- Every secret change is audited, by key name only.

**D25. Deleting an auth profile that's still in use returns 409.** Silently falling back to "no
auth" would turn a load test into unauthenticated traffic.

**D26. Roles.**
- *viewer:* read-only.
- *editor:* all content, plus adding and removing allowlist hosts.
- *owner:* rename the workspace, manage members, read the audit log.
- *Global admin* (`users.is_admin`): change quotas and verify allowlist hosts manually. An admin
  needn't be a member.
- The last owner can't leave or be demoted.

**D27. Dev auth.** `AUTH_MODE=dev` authenticates every request as `dev-user` / `dev@localhost`
(an admin). The API provisions that user and a "Dev Workspace" at startup. Config rejects dev mode
when `APP_ENV=production`. `oidc` is accepted by config, but the API refuses to start with it
until phase 8. Users are created on first sight (just-in-time) from the identity's `sub`.

**D28. Allowlist.** Hosts are normalized: lowercase, IDNA punycode, no scheme, port, path or
wildcard. IP literals are allowed. The verify token is 16 random bytes, hex encoded. DNS-TXT and
HTTP-file verification come in phase 2: the HTTP fetch must go through the target guard. Admin
manual verification works now.

**D29. Request model details.**
- `settings` fields left out get their defaults.
- Multipart files are inlined as base64 (they're small). Binary bodies are base64 too.
- Cookies are their own list.
- GraphQL requests always use POST unless `settings.graphqlMethod` is `GET`.
- The WebSocket step model (send/expect/wait/ping/close, steps or hold mode) is defined and
  validated now; phase 7 may refine it.
- JSONPath supports the subset `$.a[0]['b']`, which the engine will implement.

**D30. HTTP conventions.**
- JSON endpoints require `Content-Type: application/json`, which also forces a CORS preflight for
  cross-site callers. Unknown fields are rejected.
- `PUT` replaces the whole resource. Move and duplicate are `POST` actions.
- Lists return `{"items": [...]}`.
- The collections tree comes back as flat `collections` plus request summaries; the client builds
  the tree.
- Malformed path ids return 404.

**D31. Rate limiting is an in-memory token bucket per user** (default 20 req/s, burst 60) with
`Retry-After`. It becomes a Redis bucket once the API runs as several instances.

**D32. The MySQL connection uses `clientFoundRows=true`.** An `UPDATE` that writes identical
values then counts as a matched row, so it isn't mistaken for a missing one (which would be a
false 404).

**D33. Nullable JSON columns use `dbtypes.NullJSON`** (a sqlc override), because `database/sql`
can't scan SQL NULL into `json.RawMessage`.

**D34. Hooks inheritance.** A request whose `hooksScript` is NULL inherits the script of its
nearest ancestor collection. Phase 5 settles the exact merge rules.

**D35. API behavior is tested over HTTP against a fresh MySQL database per test**, in parallel.
Domain rules have table-driven unit tests.

**D36. Audit actions so far:**
- `secret.create`, `secret.update`, `secret.delete`
- `allowlist.add`, `allowlist.remove`, `allowlist.verify`
- `quota.update`
- `member.add`, `member.update`, `member.remove`
- `workspace.create`
- `auth_profile.write`, `auth_profile.delete`
- `dataset.upload`, `dataset.delete`

Meta holds ids, keys and names, never values. `audit_logs` has no foreign keys, so history
survives deletions. `run.start` and `run.abort` arrive in phase 2.
