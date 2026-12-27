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

## Phase 2 — Engine, runner, testbed, debug Send (2026-11-07)

**D37. k6 v1.8.2 is installed with `go install` into `./bin` (`make tools` / `make k6`).**
It's built unmodified from upstream source, so the version is pinned with the other tools and
the AGPL obligations are simple (docs/licenses.md). The worker looks for `K6_BIN`, then `PATH`,
then `./bin/k6`.

**D38. Security-relevant k6 settings go on the command line, not in script options.** CLI flags
take precedence over anything `options` sets: `--blacklist-ip` (guard CIDRs),
`--address ""` (no REST API server, so concurrent runs don't clash on port 6565),
`--no-usage-report`, `--system-tags`, `--log-format json`, `--console-output`.
`--summary-mode=disabled` also disables `--summary-export`, so the engine writes `summary.json`
from `handleSummary` instead.

**D39. The k6 process environment is built from scratch.** It contains only
`K6_NO_USAGE_REPORT` and the run's `AAT_SECRET_*` variables. k6 exposes the whole process
environment to scripts as `__ENV`, so inheriting the worker's environment would leak
`MYSQL_DSN` and `APP_ENCRYPTION_KEY` to user scripts. `config.json` maps secret names to these
variable names (`AAT_SECRET_V<n>` for environments, `AAT_SECRET_A<n>` for auth profiles) and
never contains values. k6's own `k6/secrets` sources were rejected: the only non-network one,
`file`, would put secrets on disk, which the spec forbids.

**D40. SSRF defense has two layers.**
1. Before queueing, the API resolves the target host and refuses any blocked address
   (`target_blocked`, HTTP 403, with the reason).
2. The same CIDRs go to k6 as `--blacklist-ip`, which k6 checks at connect time for every
   request, redirect hop and DNS answer. That defeats DNS rebinding and open redirects;
   verified end to end with a testbed redirect to 169.254.169.254.

The default list covers loopback, link-local/metadata, RFC 1918, CGNAT, unspecified, multicast,
benchmarking, reserved, ULA and NAT64. `GUARD_BLOCKED_CIDRS` adds more.
`ALLOW_PRIVATE_TARGETS` defaults to true in development (the testbed runs on loopback) and
false in production.

**D41. The target host must be knowable before the run.** The URL's scheme and host may only
use non-secret environment variables. `{{$...}}` built-ins, secrets and unknown variables are
rejected there, because the guard and the allowlist have to check the real host.

**D42. The queue is Redis lists of run ids; MySQL is the source of truth.** There are separate
lists for `load` and `debug`, so a long test never blocks a Send. Each worker has its own load
slots and debug slots. A worker claims a run with an atomic `UPDATE … WHERE status='queued'`,
so duplicate queue entries are harmless. The reaper re-enqueues runs that stay queued for more
than 30 s and fails running runs whose heartbeat is older than 60 s ("worker stopped
responding"). Runs are never resumed.

**D43. Quotas are checked inside the run-creation transaction**, under
`SELECT … FOR UPDATE` on the workspace's quota row, so concurrent starts can't exceed
`maxConcurrentRuns`. The checks are peak VUs, total duration, active runs, and runs since
00:00 UTC. A rejection is `quota_exceeded` (HTTP 403) and names the limit, the allowed value
and the requested value. Debug sends are excluded from quotas; the API rate limit covers them.

**D44. Abort.** Aborting a queued run marks it aborted directly. For a running run the API sets
`abort_requested_at` and publishes on `control:<id>`. The worker listens for that message and
also polls the flag on every heartbeat (5 s), so a missed message only delays the abort. It then
sends SIGINT to k6's process group. k6 stops gracefully (exit 105) and still writes its summary,
so aborted runs keep partial results. SIGKILL follows after a grace period. A wall-clock timeout
(test duration + graceful stop + 3 min, capped by `MAX_RUN_DURATION`) takes the same path and
ends as `error`.

**D45. Status mapping.**

| Situation | Status |
| --- | --- |
| Abort requested | `aborted` |
| Worker shut down during the run | `error` |
| Timeout | `error` |
| Exit 0 | `passed` |
| Exit 99 (thresholds crossed) | `failed` |
| Any other exit code | `error`, with the k6 error message (masked) |

A debug send is `failed` if any check failed and `error` if the engine threw.

**D46. Metrics.** The worker tails k6's `--out json` file (polling, so it also works with a
shared volume in a future Docker runner). It aggregates per second relative to the first point;
a bucket closes 2 s after newer points arrive. Each second records VUs, requests, failures,
average and p95 latency, error rate, checks, bytes and status-code counts. Seconds without
traffic are emitted as zero rows so charts stay continuous. Closed seconds go to `run_metrics`
and to Redis pub/sub.

`run_summaries` holds normalized values from `handleSummary`. Its `raw_summary` column keeps
k6's complete summary data, masked. The end-of-test summary has no status codes or VU
timeline, so those come from the aggregated stream.

**D47. Masking.** Every captured string (debug request and response, logs, errors, raw summary)
goes through a redactor seeded with the run's secret values. It also masks their URL-encoded and
base64 forms and the combined Basic-auth credential. Bodies are masked *before* truncation; the
engine sends 4 KiB more than the limit so a secret can't be cut in half at the boundary.

**D48. Debug Send.** `POST …/requests/:id/send` creates a run of kind `debug` and waits up to
`DEBUG_TIMEOUT` (default 30 s) plus a margin for the worker's result, which comes back on a
short-lived Redis list. The body may include unsaved editor state (`request`); auth inheritance
still follows the saved request's collection. On timeout the run is aborted if it is still
queued, and the API answers 504 `debug_timeout`. Debug runs don't appear in the default run
history (`?kind=debug` lists them) and aren't audited, to keep the audit log meaningful.

**D49. Engine layout.**
- `vars.js`, `random.js`, `jsonpath.js`, `checks.js`, `request.js` are portable and
  unit-tested with Node (`make test-engine`).
- `auth.js`, `protocols/rest.js`, `debug.js`, `main.js` use k6 modules and are covered by the
  e2e tests.
- Unresolved `{{templates}}` stay literal, as in Postman, and are reported as warnings in
  debug sends.
- With no configured checks, the default check is "status is 2xx". Duplicate check names get a
  `#n` suffix.
- Response bodies are only read (`responseType: 'text'`) for debug sends and when a body-based
  check needs them.

**D50. The live stream is a WebSocket at `GET …/runs/:runId/stream`** (coder/websocket). It
subscribes first, then sends the current status and stored history, then forwards live events,
so late joiners see no gap. It closes after the final status, which includes the summary.
Cross-origin upgrades are limited to the configured CORS origins. The server's read/write
deadlines are cleared for this connection only.

**D51. Phase 2 engine scope.** REST only, with auth types none, bearer, basic and api_key.
Starting a run with GraphQL or WebSocket, or with digest, OAuth2, login-flow or cookie-session
auth, returns a validation error that names the phase that adds it. `k6 inspect` validation of
`hooks.js` comes with custom scripts in phase 5; until then the worker writes an empty hooks
stub.

**D52. End-to-end tests** (`internal/e2e`) run the API in-process, a worker using the real k6
binary, MySQL, Redis and the testbed. They skip unless k6 and `AAT_TEST_TESTBED_URL` are
available. CI builds k6 and runs the testbed binary in the background. The testbed keeps a
bounded request log (`/_testbed/requests`) so tests can check what the target actually received.

## Phase 3 — frontend core

**D53. Routing and state.** react-router (URL = state for navigation) so a reload lands on the same
page: `/w/:workspaceId`, `…/r/:requestId`, `…/r/:requestId/load`, `…/runs`, `…/runs/:runId`.
Server data lives in TanStack Query; client-only state in one Zustand store
(`store/workspace-ui.ts`). Unsaved request edits ("drafts") and open tabs are kept **in memory**:
they survive navigation but not a reload, and a `beforeunload` prompt warns while drafts exist.
Only the selected environment per workspace is persisted (localStorage) as a per-viewer
convenience. A selector must never return a fresh `[]`/`{}` fallback (it loops forever); the shell
test guards this.

**D54. A request is edited as a draft of the full `RequestSpec`.** `specOf()` copies exactly the
editable fields, because the API rejects unknown fields. Save is `PUT` of the whole spec
(empty scratch rows removed). **Send uses the draft** (the API's `request` override), so you can
try an edit before saving; **load runs use the saved request**, so the Load test panel asks you to
save first rather than silently writing changes.

**D55. Secrets in the UI are write-only.** Environment and auth-profile forms never receive a secret
value; they show "stored" and send `value: null` / omit the key for an untouched secret, so
secrets never travel back unchanged. A browser check confirms the value is not in the DOM after
saving. New requests default to `{{baseUrl}}/` because the server rejects an empty URL.

**D56. Response validation is shallow on purpose.** `api/parse.ts` checks the top-level shape the UI
depends on and normalizes Go's `null` slices to `[]`; deeper fields trust the same-origin API whose
types in `api/types.ts` mirror the Go JSON tags. The Go domain stays the source of truth.

**D57. Load test form.** Presets (load, stress, spike, soak, custom) are sized to the **default
workspace quota** (100 VUs, 10 min) so they start unchanged. The form edits `constant-vus`,
`ramping-vus` and `constant-arrival-rate`; the API also supports the iteration executors, which
the UI will not offer until there is a need. Runs are started with an inline `load` spec (a
snapshot); "Save as load profile" and "start from a saved profile" are conveniences. Quota excesses
are named in the form before the request, and again from the server if they slip through.

**D58. Live dashboard.** Active runs stream over the WebSocket; the reducer keys samples by second
and logs by `seq`, so the history the server resends on every connect never duplicates points.
Reconnects back off 1, 2, 4, 8 s (5 attempts), then the page polls every 5 s. Finished runs are
read from REST, so reload and history use the same view. Logs are not streamed by the server, so
the page polls them while a run is active. Charts use Recharts (SVG; works in jsdom tests), with
animation off so a live view does not re-animate each second.

**D59. Run list items carry the summary and load name** (one extra batched query) so the history
table needs no request per row; they still omit the full request snapshot.

**D60. Drag and drop and menus.** Folders and requests can be dragged (drop on a folder appends;
drop on a request takes its place). Every move is also available from the "⋯" menu (Move up/down,
Move to top level) so nothing depends on dragging. Positions follow the API: an index in the
sibling list after the moved item is removed.

**D61. The worker prefers the pinned `./bin/k6`** when `K6_BIN` is unset, then falls back to PATH, and
logs the k6 version (warning when it is not v1.x). A system k6 v2 had silently been picked up from
PATH, which the engine was not verified against.

**D62. Browser verification is a scripted run in a real Chrome** (kept outside the repo). It found
four bugs unit tests missed (a selector loop in the tab bar, a modal that focused its close button,
a form that went blank after create, selects stretched to full width), each now covered by a test.

## Phase 4 — full auth

**D63. One auth runtime per VU, acquisition in HTTP calls of its own.** `k6/engine/auth.js` creates a
runtime per VU (k6 module scope is per VU). Static types add headers/query/URL credentials;
dynamic types (OAuth2, login flow, cookie session) call the token or login endpoint with k6's
`http` module, tagged `name: "auth: …"`. Those calls are real requests and count in `http_reqs`
and the latency metrics (they are few: once per token lifetime). Scope `once` acquires in
`setup()` and passes the credential to the VUs; each VU refreshes on its own when it expires, so
a token expiring mid-run never fails requests. The alternative, a shared refresh, is impossible in
k6 (VUs cannot share mutable state).

**D64. Refresh timing and refusal handling.** A token is refreshed after 80 % of its lifetime (at
most 30 s before expiry). OAuth2 uses the refresh token when there is one and falls back to the full
grant when it is refused; with rotating refresh tokens many VUs race for the same token, so the
refusal is expected and k6 is told not to count a refused refresh (400/401) as a failed request.
A `401` on a normal request triggers one re-acquisition and one retry, and that first `401`
is marked expected for the same reason. Without an expiry (no `expires_in`, `ttlSeconds` 0) a
credential is used until a `401`.

**D65. Credentials the worker cannot know are masked in the engine.** The worker's redactor knows
stored secrets; a token obtained at run time is unknown to it. The engine masks every acquired
token, refresh token and login cookie (plain, URL-encoded, base64) before emitting debug output,
and Test auth additionally scrubs token-like JSON keys and `Set-Cookie` values, because a login
can return secrets the engine never extracted. Tokens are never logged by the engine and
never appear in metrics (URLs are not metric tags).

**D66. Token and login URLs are targets.** They go through the same guard and allowlist as the
request URL and can use only static text or non-secret variables. Refusals name the auth profile.
The check runs for runs, Sends and Test auth.

**D67. Test auth.** `POST /auth-profiles/:id/test` is a debug run whose snapshot has `authTest` set:
the engine only acquires the credential and emits the exchange, plus structured `auth` steps. It
is available for OAuth2, login flow and cookie session (static types have nothing to acquire; the
API answers 400 and the UI explains). It runs the *saved* profile (the UI disables the button
while the form has unsaved changes), needs the editor role, and is audited.

**D68. Cookie sessions keep the jar.** k6 clears a VU's cookie jar every iteration; cookie-session
runs set `noCookiesReset` so the login done once per VU persists. Other auth types keep k6's default.

**D69. Digest through k6.** k6 performs digest itself when given `user:pass@host` in the URL and
`auth: 'digest'`; credentials are URL-encoded in, stripped from debug URLs, and the password is a
known secret for the redactor. The 401 challenge hop is not counted as a failed request by k6.

**D70. Testbed counters, not the request log, for auth assertions.** The request log is a bounded
ring that heavy runs overflow; `/_testbed/auth-stats` counts token requests per grant, logins and
protected-resource outcomes without a bound, and the e2e tests assert on deltas of those counters.

## Phase 5 — variables, datasets, custom scripts

**D71. Scripts are validated by a parser, not by `k6 inspect`.** The spec asks for `k6 inspect` "or
equivalent". `k6 inspect` loads the module, which runs its top-level code, so a script could do
work (or hang) during validation. The API instead parses the script with esbuild's JavaScript
parser (`internal/scriptcheck`): syntax errors come back with line and column, and every import
and `require`/`import()` call is recorded by a resolve plugin that marks it external (nothing is
resolved, fetched or run). This runs before queueing, and the worker repeats it before writing
`hooks.js`.

**D72. The import policy.** Hooks may import only k6 built-in modules (`k6`, `k6/http`,
`k6/crypto`, …; the list is `scriptcheck.AllowedModules`). A remote import would make k6 download
and run code at start-up through its module loader, which `--blacklist-ip` does not cover (verified:
the loader ignores the flag). File-system and process modules are excluded for the same reason
(`k6/experimental/fs`, `k6/browser`, extensions). `require()` and dynamic `import()` are refused.

**D73. The engine sandbox removes `open()` and `require()` from user code.** k6 gives every script
`open()` (reads any file the worker user can read) and `require()` (loads modules, including remote
ones, outside the guard). The engine's `sandbox.js` is the first module `main.js` imports: it keeps the
real `open()` for the engine's own reads (`readFile`) and replaces both globals with functions that
throw. Verified against k6 v1.8.2: direct and `globalThis` calls are blocked; the static import
policy above covers what the parser can see. Both are tested end to end (`TestScriptSandbox`).

**D74. A hook may not move the load to an unverified host.** When the workspace requires an
allowlist, the run snapshot records the verified hosts and the engine refuses a final URL whose host
is not on that list (a hook returning `url:` for another host, for example). The check is in the
engine so it applies per iteration.

**D75. Script errors do not fail the run; they are counted.** An exception in a hook ends that
iteration with a located message (`hooks.js:line:col`, computed from the stack), increments the
`script_errors` metric and is logged. Thresholds can use `script_errors`, so a run can still be made
to fail. Debug sends report the error and send nothing for that iteration.

**D76. Datasets.** CSV or JSON files are encrypted at rest like secrets. The run takes a snapshot of
the dataset's id, name, columns and row count (never its rows); the worker decrypts the rows at
claim time and writes `dataset.json` into the run directory, which is removed afterwards. Values in
credential-like columns (`password`, `token`, `secret`, `api_key`, `session`, `auth`, …) are masked
in all output, using the same redactor as secrets. Strategies: `sequential` (iteration number,
wrapping), `random`, `per-vu` (VU number: a stable row per user), `unique-once` (each row once; then
`stop` or `wrap`). Engine helper `pickIndex` is tested in Node; the strategies are tested end to end.

**D77. Dry runs.** A dry run resolves the request with its hooks for 1–10 iterations (the draft is
used, like Send). Without "also send" the engine does not send, does not apply authentication, and
reports each iteration's resolved request, checks and warnings. Dry runs do not count against
quotas. With "also send" each iteration is a debug send.

**D78. The script editor is Monaco, loaded on demand.** Monaco ships with its language workers
bundled by Vite (no CDN). Until it arrives, or if it cannot load, a text area with the same contract
is used. `ctx` and `res` types are registered for completion and hover; the checks above appear as
markers and a list with line numbers. The script is checked 600 ms after typing stops.

**D79. A script in a folder applies to its requests** unless the request has its own. The Scripts
tab shows the inherited folder's script and says so. The API applies the same rule as for auth
(nearest ancestor with a script).

**D80. `ctx.sequence`** is the iteration number across the whole test (all VUs), next to `ctx.iter`
(per VU), so a script can number its items uniquely.

## Phase 6 — GraphQL

**D81. GraphQL is a request body, not a new protocol path.** The engine builds `{query, variables,
operationName}` (`k6/engine/protocols/graphql.js`) and sends it through the same `prepareRest`, so
auth, headers, cookies, the target guard, the allowlist and debug output behave exactly as for REST.
Variables are JSON text: templates are resolved first, then the text is parsed, so a template can
produce any JSON value. Non-object variables are refused with a clear message.

**D82. Default checks.** A GraphQL request without checks gets `status is 2xx` and
`no GraphQL errors` (`graphql_no_errors`: no top-level `errors` array with entries). The run plan
adds them, so the engine and the API agree; the UI states them.

**D83. Query over GET only when it is safe.** `Send queries as: GET` is honored for queries; any
query that contains the word `mutation` is always sent as POST (a mutation over GET would be
replayable by a browser or a proxy).

**D84. Introspection autocomplete is not built.** The spec marks it optional for this phase. The
query editor is a plain text area; a schema fetch would need the same validation and masking work
as Send and was left out to keep the phase small. Subscriptions are phase 7's WebSocket work and
are not served over HTTP.

**D85. The testbed's `/graphql` is a fixed-field stub, not a GraphQL server.** A small scanner reads
the operation type and top-level field names (`hello`, `items`, `createItem`, `secret`, `boom`).
That is enough to test every behavior the engine and checks rely on: 200 with an errors array,
HTTP 400 for unknown fields, a protected field, and mutations with variables.

## Phase 7 — WebSocket (simple scope)

**D86. One engine path for WebSocket, on the k6 API that this k6 version ships.** The probe against
k6 v1.8.2 showed the browser-style `k6/websockets` module (`new WebSocket(url, protocols,
{headers})`, `onopen`, `onmessage`, `onclose`, `onerror`). `k6/ws` is not used. Steps are driven
by socket events and timers, not by polling: k6 delivers socket events only while the VU is not
blocked, so a `sleep`-based wait never sees the socket open (found by reproduction, and why the
session code is event-driven).

**D87. Session scope kept small.** Supported: send (text, JSON, binary base64), expect (contains,
regex, JSONPath equals, with a timeout), wait, close, and hold (one message every N ms for N
seconds). Each iteration is one connection. `ws_expect_latency_ms` is recorded per matched expect,
measured from the last send. Not built in this phase: GraphQL subscriptions over
`graphql-transport-ws`, ping on k6 sockets that lack it (the step reports a failed check instead),
the live dashboard's WebSocket charts (the summary shows the expect checks and the latency
threshold instead), and dry runs for WebSocket (the API refuses them).

**D88. A pending expect fails when the socket closes first.** The server may close after its last
message while an expect still waits; the expect is recorded as failed rather than dropped (found by
an e2e test, since a dropped expect let a broken run pass).

**D89. Think time and hooks do not apply to WebSocket iterations.** Think time would block socket
events; hooks are for HTTP exchanges and are not wired to socket messages yet.

**D90. The testbed uses `coder/websocket`** (ISC licence, already a dependency of the API). The
endpoints are `/ws/echo`, `/ws/auth` (bearer header or `?token=`, which is how an api key in the
query is tested) and `/ws/ticker` (numbered messages, then a close).

## Phase 8 — hardening and polish (what was done, and what was not)

**D91. Scope.** The spec's phase 8 is larger than one budgeted session. Done: migrations verified
up and down; the threat model in `docs/security.md`; licenses for everything added since phase 2;
a README that covers setup, the first run and the verification steps. Not built, and listed in
the README: the Docker and Kubernetes runner (the `Runner` interface is in place for it, and the
local runner still has no CPU or memory limits), OIDC (the config refuses `AUTH_MODE=oidc`), a
retention job for `run_metrics` and `audit_logs`, Postman v2.1 and cURL import, collection
export, HTML report export, comparing two runs, DNS and HTTP-file allowlist verification (manual
admin verification works), and screenshots.

## Documents and binary responses (follow-up)

**D92. Binary responses are sniffed, returned whole, and shown or saved.** A response with no
`Content-Type` (or `application/octet-stream`) was decoded as UTF-8 text, which destroyed PDFs, so
the engine now sniffs the type from the first bytes (PDF, PNG, JPEG, GIF, WebP, gzip, zip-based
Office files by their part names, legacy OLE) and reports it as `bodyMime`. A declared specific type
still wins. Binary bodies have their own limit, `MAX_DEBUG_BINARY_BYTES` (4 MiB by default, 8 MiB at
most): its base64 must fit one console line of the worker, so that line cap is 16 MiB. The text
limit (256 KiB) is unchanged, and a binary body cut at its limit is reported as cut, never shown
partly. The UI shows a PDF in an inline frame from a `data:` URL, which keeps the preview a plain
function of the response; any other binary gets a download button that creates its object URL only
on click, under the name the server sent in `Content-Disposition`. Not done: Office files preview
(download only), and documents above 8 MiB.

## Concurrent load tests (follow-up)

**D93. Five load tests at once by default.** The engine already isolated runs (own directory, no k6
REST port, per-run events and abort), so only limits changed: `workspace_quotas.max_concurrent_runs`
defaults to 5 (migration `000006`, which also moves workspaces still at the old default of 1), and
`WORKER_LOAD_SLOTS` defaults to 5 so those runs execute together instead of queueing. The quota is
still enforced under the row lock and refuses a run above the limit. The local runner has no CPU or
memory limits, so an operator on a small machine should lower the slots.

## cURL import (follow-up)

**D94. cURL commands are parsed in the browser, never run.** `apps/web/src/lib/curl.ts` tokenizes
bash (including `$'…'`, which browsers use) and Windows cmd quoting, maps the options onto a
request, and reports what it leaves out. No server endpoint is needed: the result is an ordinary
request created or saved through the existing API, so its validation, limits and target guard
apply unchanged. Choices: the query string stays in the URL exactly as given (re-encoding it into
the params table could break signed URLs); a URL-encoded body becomes form fields only when it is
plainly `key=value` pairs, otherwise it is kept as a raw body so it is sent byte for byte; JSON sent
without a `Content-Type` keeps curl's form content type, with a warning; redirects keep the app's
default (followed) unless the command sets them, because browser copies never include `-L`; `-u`
becomes a Basic `Authorization` header, but `--digest` credentials are not imported (a Digest auth
profile is the right place). Credentials from the command are stored as plain request text, so the
import says so and points to auth profiles and secret variables. Files (`@file`), proxies and
client certificates cannot be imported and are reported.

**D95. cURL both ways, and per folder or request.** `toCurl` writes the editor state (unsaved
changes included) as a bash command that the importer reads back to the same request: `{{variables}}`
stay as written (also unencoded in the query string), a raw body without a Content-Type is written
with `-H 'Content-Type:'` so curl does not add its form type, and the importer honours that
removal. A URL starting with `{{` is not given an `http://` scheme. Auth profile credentials are
never in the command (secrets stay on the server); the dialog names the profile left out.
"Replace with cURL" saves immediately and discards the request's unsaved draft, after saying so.

## Run history (follow-up)

**D96. Numbered pages with a total, and deletion of finished runs.** The runs list keeps its
`before` cursor and adds `?page=N` (offset paging with `COUNT(*)`), because users asked to jump
between pages. Migration `000007` adds `(workspace_id, kind, id)`, which serves both the count and
the newest-first page; offsets get slower on very deep pages, which page sizes up to 100 keep
rare. Deleting removes the run row; summaries, metrics and logs follow by `ON DELETE CASCADE`.
A bulk delete is one transaction, all or nothing, capped at 100 ids. Queued and running runs
cannot be deleted (abort first), so a worker never loses the row it is writing to. Every delete is
audited (`run.delete`).

## Auto-Auth (follow-up)

**D97. Auto-Auth applies the token at send time; it never writes it into the request.** The ask
was to "autofill the Bearer header". Writing the token into the request's headers would store a
live credential as plain request text (against the secrets rules), and it would stop working when
the token expires, mid load test included. Auto-Auth is therefore a focused UI over the OAuth2
auth profiles that already existed: the engine requests the token (per VU, refreshed before
expiry, retried after a 401), sets `Authorization: Bearer` on every request, and masks it in all
output. Additions: a per-request Auto-Auth client picker, a client dialog that is filled in from a
pasted cURL of the token request (Keycloak-style public clients included: the client secret is
optional for the password grant), and `extraParams` on OAuth2 profiles for further form fields a
token endpoint needs. Extra parameters are configuration, not secrets, and are not sent with a
refresh. A hand-written Authorization header is replaced by Auto-Auth, so the Headers tab says so
and offers to remove it.

## Running in Docker (follow-up)

**D98. `docker compose up` runs the whole app.** The root `compose.yaml` includes the infrastructure
file `make dev` uses, so both share the MySQL volume. One image holds the Go binaries and k6 (built
unmodified from upstream source); nginx serves the built UI and proxies `/api`, so the browser still
sees one origin. A one-shot `setup` service migrates and, when `.env` has no
`APP_ENCRYPTION_KEY`, generates one into a volume. nginx answers only to `localhost` and
`127.0.0.1`: dev mode has no login, and the Vite dev server's Host check is not there to stop DNS
rebinding.

**D99. `localhost` targets mean the Docker host.** In a container, `localhost` is the container, which
would break saved URLs and every service a user runs on their machine. `LOOPBACK_TARGET_HOST` makes
the worker resolve that host and pass it to k6's `hosts` option for `localhost` and `127.0.0.1`;
the URL and Host header stay as written. It applies only with `ALLOW_PRIVATE_TARGETS=true`. `[::1]`
is not redirected.


**D100. The URL bar shows the query params.** It displays the stored URL plus the enabled params, and
editing it writes the query back into `queryParams` (`apps/web/src/lib/url.ts`). The stored format,
API and engine are unchanged. Disabled rows stay in the table only. Typing `+` in the bar reads as a
space, as servers read it in a query.

**D101. Flow order comes from the drawing.** A flow is a graph, but its steps run one at a time: a box
after all its sources, and among the boxes that could run next the upper one first, then the left one.
Heights within 80 canvas units count as level, so boxes that are not quite aligned still run from left
to right. The API and the web app compute the order separately, and both test it with
`apps/api/internal/domain/testdata/flow_order.json`, so the numbers on the boxes are the real order.

**D102. A flow run is a run of kind `flow`.** It reuses the queue, live stream, abort, history and
deletion of runs. Its steps are rows in `run_steps`, inserted as `pending` when the run is created. The
snapshot of all requests is in `run_flows`, not in `runs`, because lists and heartbeats read whole `runs`
rows. When a run ends early, the leftover steps are shown as skipped or failed at read time; their rows
are not rewritten.

**D103. Flow runs have a daily limit of their own** (`max_flow_runs_per_day`, default 500). They send a
handful of requests and are repeated often while a flow is being built, so counting them as load tests
would use up that limit (50) within an hour. They do share the concurrency limit.

**D104. A flow is one k6 process with one user and one iteration** (`k6/engine/flow.js`). Starting k6 for
every step would cost about 0.3 s each and lose cookies, tokens and variables in between. Steps share the
cookie jar, one login per auth profile, and the variables set by lines or by `ctx.setVar`. The engine
prints a line when a step starts and ends; the worker follows the console file, so results are stored and
shown while the flow is still running. k6 has one TLS setting per process, so one step with "skip TLS
verification" switches verification off for the whole flow.

**D105. Passed values are data.** They are set after templates are resolved, so `{{secret}}` inside a
response is sent as text and never looked up. What a script returns still wins over a passed value. Large
integers are kept digit for digit (`passing.js`), because `JSON.parse` rounds 64-bit ids. A value that is
missing, null or empty fails the step before anything is sent, and so does a variable without a value: in
a chain of requests a silent empty parameter would test, or change, the wrong thing.

**D106. Flow results are stored, so credentials in them are scrubbed.** A Send is shown once; a flow run
keeps every request and response. Besides the workspace's own secrets, token-like fields, headers, cookies
and parameters are replaced by `***`, and their values are masked everywhere from the moment the engine
first sees them, including in script logs. Field names decide what counts, so a harmless field called
`sessionCount` is hidden too.

**D107. The canvas is React Flow (`@xyflow/react`), loaded only when a flow is opened.** Boxes, lines,
zooming, touch and keyboard control are its job. It does not own the flow: the draft in the workspace
store does, and the canvas only keeps the sizes the browser measured. The order of the boxes is computed
in the browser too (`flowGraph.ts`), so the numbers change while a box is dragged; the Go and TypeScript
versions are tested with the same cases. Its "React Flow" label stays, as its authors ask of free users.

**D108. Running a flow asks first when a step may change data.** Requests are saved against real systems,
and one click on Run sends all of them. Every step that is not GET, HEAD or OPTIONS, and every GraphQL
request with a mutation, is listed together with the environment. "Don't ask again" covers exactly those
requests on that environment, and only until the page is left. This protects against a slip; it is not
access control, and the API does not ask.

**D109. "Not sent" is said only when it is certain.** `httpStatus` is null when the engine stopped before
sending, and 0 when no response came. A step cut off by Stop, a time limit or a lost worker counts as the
latter, and its message says that the request may have been sent: whoever repeats a POST needs to know.

**D110. File scripts run in the user's browser, not on the server.** They turn the rows of a spreadsheet
into request bodies, and users want to write them in Python, which k6 cannot run. Running them on the server
would need a container per script and would bring the user's file there. In the browser a script can only
affect the person who starts it, and the file never leaves the computer. This is the one exception to "user
scripts run only inside k6"; the API stores the script as text and never runs it.

**D111. A file script gets a sealed place, because a colleague may have written it.** Scripts are saved with
the request, so an editor could write one that another member runs. It runs in a worker inside an
`<iframe sandbox="allow-scripts">`: no origin, so no cookies, storage or access to the app, and a Content
Security Policy without any connection. The worker cannot download anything, so the app hands Pyodide's files
over as data. Removing the frame stops a script at any point; there is a limit of 60 seconds. The result is
treated as untrusted: its shape is checked and every body must parse as JSON. (A module worker cannot be
started from a blob in a frame without an origin, so a classic worker imports the fixed runner.)

**D112. Python is Pyodide, the standard library only.** It is CPython compiled to WebAssembly, so dates,
f-strings and `json` behave as on a laptop. It is served from the app's own files (12 MB, loaded on the first
run of a Python script), so it works offline. pandas and openpyxl are left out: they would add tens of
megabytes, and the rows are already read.

**D113. The file reader is our own, and follows openpyxl.** Scripts are often written against openpyxl, so a
date cell is a `datetime`, a time-only cell a `time`, and `_row` is the number in the spreadsheet. The reader
was compared with openpyxl on 1,756 cells in 26 number formats; it differs only for impossible dates (before
1900 or after 9999), which stay numbers with a notice. It needs one small dependency (`fflate`, to unzip).
CSV cells stay text, as with `csv.DictReader`: guessing types would turn the id `007` into 7. Anything the
reader decides that could surprise is shown as a notice: hidden rows, merged cells, formulas without a saved
result, renamed columns.

**D114. Bodies made from a file are sent literally** (`literalBody` on Send). Otherwise a cell with
`{{apiKey}}` would be replaced by the secret and sent to the target. The URL, headers and auth still use the
environment. Python's JSON text is sent as it is, so 64-bit ids and the order of the fields are kept.

**D115. The browser sends the bodies one by one, through the normal Send.** Auth, target guard, allowlist,
checks, masking and history then need nothing new. The view separates "could not send" from "no answer"
(D109): the first is safe to repeat, the second is left out of "Send the remaining". A body that the server
accepted is remembered per address and environment until the tab is closed, so generating again after a fix
does not send it twice. Sending stops when the page is closed, and the page warns about that.

**D116. The MCP server is a route of the API** (`/api/mcp`, streamable HTTP without sessions), not a program of
its own. One address works from every project and editor, nothing is installed, and it is updated with the app. It
uses the official Go SDK. The UI refreshes its requests when the window gets the focus, because changes now
come from outside; TanStack Query's own focus detection misses a switch between two visible windows.

**D117. The MCP server cannot send, by construction.** Saved requests may point at production, and an AI that
misreads a task must not reach it. `mcpserver.Backend`, its only access to the app, has no method that sends or
runs, and a test fixes the list of methods and tools. It also does not show credentials, in three steps: auth
profiles are reduced to id, name and type; secret values are never decrypted; and credentials written into
requests are replaced by `[[hidden]]`, because people do paste tokens into headers. Text that cannot be read
for certain is hidden as a whole. On an update the mark is replaced by the stored value at the same place, and
refused where the place is unclear (inside a list, which may have been reordered).

**D118. An AI may not add a request twice.** Same protocol, method, host and path is the same request; ids in the
path and variables with known values are ignored (`domain/duplicate.go`). Different parameters or bodies alone do
not make a new one, as an AI invents those, but people do keep variants on purpose. So a variant is accepted only
with `variantOf`, the id of the existing request, and never if it is identical. The check runs with the workspace
row locked, as AI tools call in parallel. The UI has no such rule. Deleting needs the id and the name, and refuses
requests that an automation test uses; changes are audited, since nobody watches each one.

**D119. The activity log of the MCP server is a table of its own.** The audit log answers "who changed this" for an
owner, one entry per object, written in the transaction of the change. The person who lets an AI work wants
something else: every call, reads and refused attempts included, with what it changed. Both are kept. All members
may read it, as it holds nothing a viewer cannot see. Older `mcp.*` audit entries are taken over once by the
migration, without values, because the audit log has none.

**D120. A call is recorded before it runs.** Middleware around `tools/call` writes the row as `started`, then runs the
tool, then writes the outcome. If the first write fails, the call is refused, so nothing happens without a trace; if
the app stops in between, the row stays and is shown as interrupted, which says "not known" instead of nothing.
Middleware also sees what never reaches a tool: a tool that does not exist (an AI looking for a way to send) and
arguments of the wrong form. The workspace is resolved there once and handed to the tool, so a call cannot be
recorded in one workspace and act in another. A call that names no workspace, or a wrong one, can do nothing. It is
recorded in every workspace of the caller, so that an attempt to send is never missed, but only as "tried to add
requests": other members read these entries.

**D121. The log shows values, but no credentials.** "Changed: headers" is not enough to judge what an AI did, so the
values before and after are kept, and all of a deleted request. They go through the same masking as the tools'
output. Whether a field changed is decided by the stored values, so a replaced password shows up as a change "in a
part that is not shown". Arguments that fail the schema check are not kept at all: they can hold a credential in any
place. Values are cut at 4,000 characters and left out beyond 200 KB per call. There is no retention job yet, as for
the other logs. The page asks for news every 5 seconds; a push channel is not worth it for one page.

**D122. An AI writes an automation test as a list of steps.** The canvas stores boxes, lines and positions, which an
AI gets wrong and has no use for. The MCP tools take steps in the order they run, each with its inputs, and
`mcpserver/flows.go` makes the drawing: lines for the inputs, lines between neighbors where the order needs them,
and boxes in the same grid as the app. Boxes and lines of a person keep their place, settings and ids. Errors name
steps, not boxes. There is no tool to delete a test: the app has it, and nobody asked for it.

**D123. Values nobody has seen are marked.** An AI cannot send a request, so a path such as `$.data.token` is often a
guess, and a wrong one only shows as a failed step. The AI has to say for each value whether the person showed it a
response with it (`seen`); otherwise the mapping is stored with `unverified: true`. That changes nothing in a run.
The page of the test lists these values until the person confirms them or chooses another path.

**D124. The AI chat runs in the API and uses the tools of the MCP server.** `mcpserver.Local` starts the same server
in memory for each call, so there is one set of tools, checks, masks and one activity log, and the chat gains nothing
an AI in another project does not have: no sending, no running, no secrets. Running it in the browser would have
needed the key there. A chat has one workspace; the argument is taken out of the tools, and ignored if it is sent.

**D125. The server asks before anything is deleted.** The tool itself stops (`Local.Call` without an approval), so
neither a prompt, nor a text in a saved request, nor a bug of the page can skip the question. The question names
what is in the database, not what the AI says. The answer belongs to one stored call and is used once; a message such
as "yes" is not an answer, because an AI would have to interpret it. If a request was renamed in between, the delete is
refused. AI tools in other projects ask their own user, as MCP clients do.

**D126. A chat is stored as the provider sent it and only grows.** Models sign their thoughts for the conversation they
belong to and refuse one that was changed. So the instructions and tools are kept with the chat, answers are replayed
byte by byte, and every call gets a result, also if it was stopped, cut off or interrupted by a crash ("not known").
A tool call that has started is finished and recorded even if the person presses Stop. One message ends after 40
answers or 15 minutes.

**D127. The answer of a POST is the stream.** One JSON object per line, read with `fetch`. Closing it is the Stop
button; there is no state to clean up if the page is gone. A chat is locked while the AI works, and the lock runs out
by itself 3 minutes after the app died.

**D128. Keys of AI providers belong to a user and never come back.** They are encrypted like other secrets, but bound to
the user and not to a workspace, checked with the provider when they are saved, and rotated with the rest. Claude can
only be used with an API key: Anthropic does not allow other apps to log in with a Claude subscription. If the
model declines a harmless task, Anthropic's API may let another Claude model answer (`fallbacks: "default"`).
`AI_TEST_PROVIDER_URL` points the chat to a fake provider for tests and is refused in production.

**D129. The AI chat goes on without its panel.** What runs is kept outside React (`features/ai-chat/session.ts`), so
closing the panel or opening another page does not stop the AI; closing the window does, after a warning. Entries are
server data in the query cache; what is streamed is only shown until the stored entry arrives. The shown chat is
remembered over a reload, because the AI may be waiting for an answer about a delete. After each change the lists and
the open request are loaded again. Unsaved edits are never replaced: the card warns and offers to discard them.

**D130. Answers of the AI have no links and no pictures.** The text can be influenced by what is in saved requests. A
picture would send data to any host as soon as it is shown, and a link with one click. So `Markdown.tsx` knows only
paragraphs, lists, headings, code and emphasis, makes React elements (never HTML), and shows an address as text.

**D131. One small client for OpenAI, ChatGPT and OpenRouter.** All three speak the Responses API over SSE, with small
differences (`ai/responses.go` names them). It is written by hand: the chat needs one call, and has to keep the items of
an answer byte by byte (D126), which the types of an SDK would not. Nothing is stored at the provider (`store: false`).
An answer that was cut off or refused is shown but not sent again, and its calls are not run.

**D132. Logins are kept in memory until they have worked.** The app creates `state`, the PKCE verifier and `nonce`; after
a restart the person starts again. The page of the provider leads back to `GET /api/v1/ai/login/callback/{provider}`,
which has no login of its own: the browser may come back at another address (ChatGPT accepts only `127.0.0.1`, while
the app is open at `localhost`), so the one-time `state` says whose login it is. The panel asks the server every 1.5
seconds how it went, because the two windows cannot talk to each other.

**D133. ChatGPT only works on the own computer.** OpenAI offers the use of a ChatGPT plan to apps that run locally, so it
is not offered in production, and the login has to start at a loopback address. The first login registers the
app; that registration (`ai_registrations`, no credentials) stays after a logout, because the same account has to use it
again. The first login shows a note about the plan, and **Using ChatGPT plan** with **Manage usage** stays below the
chat, as OpenAI asks for. The dev server listens on `127.0.0.1` for the way back.

**D134. Logins are renewed one at a time.** ChatGPT gives out each refresh token once: two renewals at the same
time, or one whose result is lost, would end the login. So a mutex covers renewing and disconnecting, and a started renewal is
finished even if the person leaves. That is enough because there is one API process. A login that has ended is removed, so
the panel offers to log in again. Disconnecting also logs out at ChatGPT, and says so if that did not work. A key
from OpenRouter can only be deleted by the person, on the website of OpenRouter.
