# Bichon Test: Architecture Design

Bichon Test is a self-hostable web application for designing API requests (REST, GraphQL,
WebSocket) in a Postman-style editor and running load, stress, spike and soak tests against them
with [k6](https://k6.io).

This document describes the system as it is built today: its components, data, main flows, security
model and known gaps. Related documents:

- [api.md](api.md): the HTTP API reference
- [security.md](security.md): the threat model
- [decisions.md](decisions.md): why individual choices were made (referenced below as D-numbers)
- [PROMPT.md](PROMPT.md): the original specification

## 1. Design goals

| Goal | How the design meets it |
| --- | --- |
| A single request behaves the same in a debug Send and in a load test | Both go through the same fixed k6 engine; a Send is one VU and one iteration |
| Running other people's scripts and hitting arbitrary URLs is safe | Target guard, allowlist, quotas, sandboxed hooks, secrets only in environment variables |
| Run state survives crashes of any process | MySQL is the source of truth; Redis carries only ids and transient events |
| Workers scale horizontally | Stateless workers claim runs atomically in MySQL |
| k6 stays unmodified (AGPL-3.0) | k6 is spawned as a separate process and never linked or patched |
| The execution backend can change | The worker depends on a `Runner` interface; only a local runner exists today |

## 2. System overview

```
                    ┌────────────────────────┐
                    │  Browser (React SPA)   │
                    └───┬────────────────▲───┘
             REST /api/v1│                │WebSocket /runs/:id/stream
                    ┌───▼────────────────┴───┐        ┌─────────┐
                    │  API server (Go, Gin)  │──SQL──▶│ MySQL 8 │
                    │  cmd/api               │        └────▲────┘
                    └───┬────────────────▲───┘             │
              enqueue ids│                │events,          │SQL
                abort    │                │debug results    │
                    ┌───▼────────────────┴───┐             │
                    │         Redis          │             │
                    └───┬────────────────▲───┘             │
                 dequeue │                │publish          │
                    ┌───▼────────────────┴───┐             │
                    │  Worker (Go)           │─────────────┘
                    │  cmd/worker            │
                    └───┬────────────────▲───┘
             spawn, env  │                │metrics, console, summary files
                    ┌───▼────────────────┴───┐
                    │  k6 (separate process) │──traffic──▶ Target service
                    │  runs k6/engine/*.js   │
                    └────────────────────────┘
```

| Component | Location | Responsibility |
| --- | --- | --- |
| Web app | `apps/web` | Request editor, environments, auth profiles, datasets, load panel, live dashboard, run history |
| API server | `apps/api/cmd/api` | Authentication, authorization, CRUD, run validation and creation, live stream |
| Worker | `apps/api/cmd/worker` | Claims runs, prepares run directories, executes k6, stores and publishes results |
| Migrate CLI | `apps/api/cmd/migrate` | Applies the embedded SQL migrations |
| Admin CLI | `apps/api/cmd/admin` | Encryption key generation, status and rotation |
| Engine | `k6/engine` | Fixed JavaScript that k6 executes for every run |
| MySQL 8.4 | `deploy/docker-compose.yml` | System of record |
| Redis 8.2 | `deploy/docker-compose.yml` | Job queue, pub/sub, debug results, worker registry |
| Testbed | `testbed` | Local target for development and end-to-end tests; never deployed as a product part |

## 3. Technology stack

| Layer | Technology |
| --- | --- |
| Backend | Go 1.27, Gin, `database/sql` with go-sql-driver, sqlc, go-redis v9, `log/slog`, golang-migrate |
| Frontend | React 19, TypeScript 6 (strict), Vite 8, Tailwind CSS 4, Zustand, TanStack Query, Recharts, Monaco |
| Load engine | k6 v1.8.2, pinned and installed into `./bin` |
| Script validation | esbuild's parser (`internal/scriptcheck`) |
| Tests | Go race tests, `node --test` for the engine, Vitest and Testing Library, end-to-end runs with real k6 |

## 4. Backend design

### 4.1 Layers

```
httpapi      decode → call service → encode; middleware; error mapping
   │
service      roles, cross-entity validation, transactions, encryption, audit
   │
domain       types, validation, typed errors; JSON tags are the API contract
   │
repository   sqlc-generated queries + Store.Tx; every query scoped by workspace
```

Dependencies point downward only. Generated `*.gen.go` files are never edited; SQL lives in
`internal/repository/queries/*.sql`.

Supporting packages:

| Package | Role |
| --- | --- |
| `config` | Environment-only configuration, validated at startup |
| `authn` | Application authentication (dev mode only today) |
| `secrets` | AES-256-GCM keyring, versioned and bound to purpose and workspace |
| `guard` | SSRF target guard |
| `scriptcheck` | Parses hook scripts and enforces the import policy |
| `queue` | Redis jobs, events, control channel, debug results, worker registry |
| `runplan` | Pure function from a run snapshot to `config.json`, k6 arguments and environment |
| `runner` | `Runner` interface and the local process implementation |
| `k6out` | Parses k6 metrics, summary and console output |
| `redact` | Masks secret values and their encodings in captured output |
| `worker` | The run execution loop and the reaper |

### 4.2 HTTP API

- Versioned under `/api/v1`; workspace resources are nested under `/workspaces/:workspaceId`.
- Middleware order: request id, access log, panic recovery, secure headers, CORS (exact-origin
  allowlist), request body limit. Authenticated routes add a per-user rate limit.
- Errors have one shape: `{"error":{"code","message","requestId","fields"}}`.
- JSON fields are camelCase, `PUT` is a full replace, and lists return `{"items": [...]}`.
- Health: `/healthz` (liveness), `/readyz` (readiness), `/api/v1/health` (dependency and worker detail).

| Resource group | Operations |
| --- | --- |
| Workspaces | list, create, rename; members; quota (read); allowlist; audit logs |
| Collections | tree, CRUD, move, duplicate |
| Requests | CRUD, move, duplicate, **send**, script validate, script dry run |
| Environments, auth profiles, load profiles | CRUD; auth profiles also have a **test** action |
| Datasets | list, upload, read, preview, delete |
| Runs | start, list (by cursor or page number), detail, metrics, logs, abort, delete (one or many), **WebSocket stream** |
| Admin | set a workspace quota, verify an allowlist entry |

`/api/mcp` is the MCP server for AI tools (`internal/mcpserver`). It reaches the service through a small
interface without any way to send or run requests, hides credentials, and keeps duplicates out (D116–D118).
Every tool call is recorded in `mcp_activities` before it runs, and shown in the UI under AI activity (D119–D121).

### 4.3 Tenancy and authorization

- A **workspace** owns all data. Every query on workspace data filters by `workspace_id`.
- Roles are `owner`, `editor` and `viewer`. Service methods take a `domain.Actor` and call
  `a.Require(role)` for writes.
- Non-members receive 404, so the existence of a workspace is not revealed.
- The service validates that ids referenced across entities belong to the actor's workspace.

## 5. Data model

Schema migrations are numbered, embedded in the binaries, and each has a down script. An applied
migration is never edited.

```
users ──< workspace_members >── workspaces ──1:1── workspace_quotas
                                    │
       ┌──────────┬─────────────┬───┴────────┬───────────┬────────────┐
       ▼          ▼             ▼            ▼           ▼            ▼
  collections  environments  auth_profiles  datasets  load_profiles  target_allowlist
   (nested)       │             │            │
       │          ▼             ▼            ▼
    requests  environment_  auth_profile_  dataset_
       │      variables     secrets        contents
       │          └─────┬───────┘
       │                ▼
       │             secrets (encrypted)
       ▼
     runs ──1:1── run_summaries
       ├────────< run_metrics (per second)
       ├────────< run_logs
       └────────< run_steps (flow runs)

flows ──< runs (kept, with flow_id = NULL, when the flow is deleted)
audit_logs (workspace_id is optional)
mcp_activities (workspace_id, user_id)
```

| Table | Purpose |
| --- | --- |
| `users`, `workspaces`, `workspace_members` | Identity and tenancy |
| `workspace_quotas` | Peak VUs, duration, concurrent runs, runs per day |
| `target_allowlist` | Hosts a workspace may test, with verification state |
| `secrets` | AES-256-GCM ciphertext with `key_version` |
| `collections`, `requests` | Folder tree and request definitions, with their hook and file scripts |
| `environments`, `environment_variables` | Variables; secret values point to `secrets` |
| `auth_profiles`, `auth_profile_secrets` | Reusable auth configuration and its secrets |
| `datasets`, `dataset_contents` | CSV or JSON test data, stored encrypted |
| `load_profiles` | Saved load shapes and thresholds |
| `flows` | Automation tests: boxes, lines and value mappings as one JSON definition |
| `runs` | Status, templated request and load snapshots, heartbeat, runner reference |
| `run_summaries`, `run_metrics`, `run_logs` | Results |
| `run_steps` | State and masked request/response of every step of a flow run |
| `audit_logs` | Run start and abort, secret changes, allowlist changes |
| `mcp_activities` | Every call of an AI tool to the MCP server, reads and refusals included, with masked values before and after |

**Snapshots.** A run stores a copy of its request and load configuration with `{{templates}}` intact
and without secret values. Later edits therefore do not change the history of a run.

## 6. The run lifecycle

### 6.1 States

```
          claim                 k6 exit 0
queued ──────────▶ running ───────────────▶ passed
   │                  ├────── exit 99 ────▶ failed   (thresholds crossed)
   │                  ├────── user abort ─▶ aborted
   │ abort            └────── other ──────▶ error    (timeout, crash, worker lost)
   └──────────▶ aborted
```

### 6.2 Starting a load test

1. The UI posts to `/runs` with a request and a load profile (saved or inline).
2. `StartRun` checks the `RUNS_DISABLED` kill switch and the editor role.
3. It builds the request snapshot: effective auth, hooks, dataset, target guard and allowlist,
   including every token and login URL an auth profile will call.
4. In one transaction it locks the workspace quota row, checks the limits, inserts the run and
   writes the audit record. The lock serializes concurrent starts. Limits are never trimmed: a run
   over a limit is refused and the error names the limit.
5. The run id is pushed to Redis. If that fails, the run stays queued and the reaper enqueues it.

### 6.3 Executing a run

```
Dequeue id (BRPOP)
  → ClaimRun: UPDATE ... WHERE public_id = ? AND status = 'queued'
  → decrypt secrets, load dataset
  → runplan.Build: config.json (no secrets), k6 args, environment built from scratch
  → run directory (per run): engine files, config.json, hooks.js, dataset.json
  → runner.Local: k6 run --address "" --out json=... --console-output ... --blacklist-ip ...
       ├─ tail metrics → per-second aggregation → run_metrics + Redis pub/sub
       ├─ heartbeat every 5 s → runs.heartbeat_at (also detects abort requests)
       └─ control channel "abort" → SIGINT to the process group, SIGKILL after 15 s
  → read summary and console output through the redactor
  → map to final status, store results, publish, delete the run directory
```

Because a claim is an atomic conditional update, a duplicated queue entry is harmless.

**Concurrency.** Each worker runs `WORKER_LOAD_SLOTS` load tests (default 5) and
`WORKER_DEBUG_SLOTS` debug sends (default 4) and `WORKER_FLOW_SLOTS` flow runs (default 3) in separate
slots, so a long load test never delays a Send. A workspace may have `maxConcurrentRuns` load tests active (default 5). Runs are isolated by
their own directory and k6 process, and k6's REST port is disabled to avoid clashes.

**Recovery.** A reaper in every worker runs every 30 seconds. It marks running runs without a
heartbeat for 60 seconds as `error`, and re-enqueues runs that have stayed queued for 30 seconds.
On shutdown, runs in progress are recorded as `error`.

### 6.4 Debug Send

```
POST /requests/:id/send
  → snapshot → insert run (kind = debug, no quota)
  → enqueue on queue:debug → API blocks on the debug result in Redis
  → worker runs 1 VU × 1 iteration; the engine prints __AAT_DEBUG__ JSON lines
  → worker parses, masks and truncates → stores the result in Redis (2 min TTL)
  → API returns it to the browser
```

Response bodies are read as bytes. Text is decoded and limited by `MAX_DEBUG_BODY_BYTES` (256 KiB).
Binary content is detected from `Content-Type`, or from the first bytes when the header is missing
or generic, and returned as base64 up to `MAX_DEBUG_BINARY_BYTES` (4 MiB). The UI shows images and
PDFs inline and offers other files for download (D92).

Dry runs and auth profile tests reuse this path. A dry run resolves the request and runs the hooks
without sending the request.

**Bodies from a file.** The browser does the work, and the server only sees ordinary Sends (D110–D115):

```
.xlsx / .csv → reader (features/file-body) → rows
  → sandboxed frame → worker → transform(rows, ctx) in Python (Pyodide) or JavaScript
  → JSON bodies, checked and shown → POST /requests/:id/send per body, with literalBody: true
```

### 6.5 Flow runs (automation tests)

```
POST /flows/:id/run
  → order the boxes (topological, then position) → snapshot every request → guard and allowlist per step
  → insert run (kind = flow) and its run_steps → enqueue on queue:flow
  → worker runs flow.js: 1 VU × 1 iteration, the steps one after the other
  → the engine prints a line when a step starts and ends; the worker follows the console file, masks,
    stores the step and publishes it, while the flow is still running
```

One k6 process serves the whole flow, so the steps share cookies, logins and variables (D104). Values from
earlier responses are inserted as data, never as templates (D105). Results are kept, so credentials in
them are scrubbed more strictly than in a Send (D106).

### 6.6 Live updates

The worker publishes `RunEvent` messages (`status`, `metrics`, `log`, `steps`) on `run:<id>`. The API's
WebSocket endpoint subscribes before it reads history, so no event falls between the two. The
browser falls back to polling if the stream is unavailable.

## 7. The k6 engine

`k6/engine/main.js` is the fixed entry point. It is copied verbatim into the run directory and is
never generated. All run data arrives through `config.json`, so user input is never interpolated
into JavaScript. Secrets are read from `__ENV` using names listed in the config.

| Area | Modules |
| --- | --- |
| Isolation | `sandbox.js` (first import; removes `open()` and `require()` from user code) |
| Requests | `request.js`, `protocols/rest.js`, `protocols/graphql.js`, `protocols/websocket.js` |
| Variables and data | `vars.js`, `random.js`, `dataset.js` |
| Assertions | `checks.js`, `jsonpath.js`, `wsmatch.js` |
| Authentication | `auth.js`, `tokens.js` |
| Hooks | `scripting.js`, `helpers.js`, `errloc.js` |
| Output | `debug.js`, `body.js`, `mask.js` |
| Automation tests | `flow.js` (their entry point, instead of `main.js`), `passing.js` (reading and placing values) |

- **Variables** resolve in this order: hook variables, dataset, environment, secrets.
- **Auth types:** none, bearer, basic, digest, API key, OAuth2 client credentials, OAuth2 password,
  login flow, cookie session. Acquired credentials are per VU, refreshed before expiry, and a
  request is retried once after a 401.
- **Hooks:** `setup`, `beforeRequest` and `afterResponse`. Scripts are parsed and policy-checked
  before queueing, and only k6 built-in modules may be imported.
- **Datasets:** sequential, random, per-VU and unique-once row strategies.
- **WebSocket** sessions are event-driven, because k6 only delivers socket events while the VU is
  not blocked. Each session is capped at 60 seconds of steps or hold.
- Portable modules contain no k6 imports, so they are tested in Node.

## 8. Frontend design

| Concern | Approach |
| --- | --- |
| Server state | TanStack Query with typed endpoints and central query keys |
| Client state | Zustand (`store/`): theme, tabs, selected environment, persisted layout sizes |
| API boundary | Responses are `unknown` until validated by a `parse*` guard in `api/parse.ts` |
| Types | `api/types.ts` mirrors the Go JSON tags |
| Live data | `api/stream.ts` and `features/runs/useRunStream.ts` |
| Editors | Monaco, bundled and lazy-loaded |
| Automation canvas | React Flow, lazy-loaded; it draws the draft kept in the store (D107) |
| File scripts | Pyodide or JavaScript in a sealed worker, lazy-loaded; the session lives in `features/file-body/session.ts`, so sending goes on in another tab |
| Secrets | Write-only in forms; the server returns `hasValue` and never the value |

Feature folders: `shell`, `collections`, `requests`, `environments`, `auth-profiles`, `datasets`,
`scripts`, `load`, `flows`, `file-body`, `runs`, `workspace`, `health`.

In development Vite proxies `/api` to the API server, so the browser sees one origin.

## 9. Security architecture

Full threat model: [security.md](security.md).

| Control | Implementation |
| --- | --- |
| SSRF protection | `guard` blocks loopback, link-local (including 169.254.169.254), private and cluster ranges after DNS resolution; the same ranges go to k6 as `--blacklist-ip`. Disabled only by `ALLOW_PRIVATE_TARGETS=true` |
| Target allowlist | With `REQUIRE_TARGET_ALLOWLIST`, the host must be verified; the engine re-checks the final URL so a hook cannot redirect the load |
| Quotas | Enforced in the run-creation transaction; `RUNS_DISABLED` is a global kill switch |
| Secrets at rest | AES-256-GCM, versioned keys, additional data binds purpose and workspace |
| Secrets in use | Decrypted just before spawn; reach k6 only as `AAT_SECRET_*` environment variables; k6's environment is built from scratch |
| Secret leakage | The worker masks known values and their encodings; the engine masks credentials acquired at run time |
| User scripts | Parsed with an import allowlist, written to an isolated directory, no `open()` or `require()`, wall-clock timeout |
| File scripts | Run only in the browser of the person who starts them, in a frame without an origin or network (D111) |
| Input limits | Script, body, dataset, WebSocket payload and debug response sizes; per-user rate limit |
| Web hygiene | Exact-origin CORS, WebSocket origin check, secure headers, parameterized queries, no multi-statement connections |
| Audit | Run start and abort, secret changes, allowlist changes, written in the same transaction as the change |

## 10. Configuration

Configuration uses environment variables only, documented in `.env.example` and validated at
startup. Required connection strings have no defaults.

| Group | Variables |
| --- | --- |
| Core | `APP_ENV`, `HTTP_ADDR`, `LOG_LEVEL`, `LOG_FORMAT`, `SHUTDOWN_TIMEOUT`, `MYSQL_DSN`, `REDIS_URL` |
| Web and auth | `CORS_ALLOWED_ORIGINS`, `AUTH_MODE`, `RATE_LIMIT_RPS`, `RATE_LIMIT_BURST` |
| Encryption | `APP_ENCRYPTION_KEY`, `APP_ENCRYPTION_KEY_VERSION`, `APP_ENCRYPTION_PREVIOUS_KEYS` |
| Safety | `ALLOW_PRIVATE_TARGETS`, `REQUIRE_TARGET_ALLOWLIST`, `RUNS_DISABLED`, `GUARD_BLOCKED_CIDRS` |
| Worker | `K6_BIN`, `ENGINE_DIR`, `RUN_WORK_DIR`, `WORKER_LOAD_SLOTS`, `WORKER_DEBUG_SLOTS`, `WORKER_FLOW_SLOTS`, `DEBUG_TIMEOUT`, `MAX_RUN_DURATION` |
| Limits | `MAX_REQUEST_BODY_BYTES`, `MAX_DATASET_BYTES`, `MAX_SCRIPT_BYTES`, `MAX_STORED_BODY_BYTES`, `MAX_WS_PAYLOAD_BYTES`, `MAX_DEBUG_BODY_BYTES`, `MAX_DEBUG_BINARY_BYTES`, `MAX_RUN_LOG_LINES` |

## 11. Deployment and operations

**Development.** `make dev` starts MySQL, Redis and the testbed in Docker, applies migrations, builds
the Go binaries and the pinned k6, and runs the API, worker and web server. All ports bind to
127.0.0.1: web 5173, API 8088, testbed 8090, MySQL 3307, Redis 6390.

**Scaling.** API servers and workers can each be scaled out, because shared state lives in MySQL and
Redis. Two limits apply: the per-user rate limiter is in memory, so it counts per API instance, and
total load capacity is the sum of the workers' slots.

**Observability.** Structured `slog` logs with request ids, the health endpoints, and worker
heartbeats in Redis.

**Testing.** `make test` runs the unit tests, `make test-integration` adds MySQL, Redis and real k6
runs against the testbed, and `make lint` runs the static checks. CI is defined in
`.github/workflows/ci.yml`.

## 12. Known limitations

| Gap | Impact |
| --- | --- |
| Only the local runner exists | k6 runs as the worker's user with **no CPU or memory limits**. The `Runner` interface is ready for a Docker or Kubernetes implementation |
| Only dev authentication | `AUTH_MODE=oidc` is refused, so the system is not ready for shared or public use |
| No production packaging | `compose.yaml` runs the whole app in Docker, but in dev mode for one machine; there are no published images |
| No retention job | `run_metrics`, `run_steps`, `audit_logs` and `mcp_activities` grow without bound |
| Missing features | Postman import, collection export, HTML reports, run comparison, DNS and HTTP-file allowlist verification, WebSocket and GraphQL subscriptions, live WebSocket charts, GraphQL introspection |
| Exactly-once-per-VU load shape | The load form offers constant VUs, ramping VUs and constant arrival rate only |
