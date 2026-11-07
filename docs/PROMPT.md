# API Auto Test — Build Instructions for Claude Code

You are building **API Auto Test**: a self-hostable web application that lets users design API requests
(Postman/Hoppscotch-style UI) and run **load / stress / spike / soak tests** against them using **k6** as the engine.
It supports **REST, GraphQL and WebSocket**, **protected APIs (many auth types)**, all HTTP methods, and
**custom user scripts** to generate dynamic request data.

Read this whole file first. Then work **phase by phase** (section 10).

---

## 0. How you must work

1. Start by creating `CLAUDE.md` in the repo root summarizing: stack, folder layout, commands (`make dev`, `make test`, `make lint`, `make migrate-up`), coding conventions, and the security rules in section 8. Keep it updated as the project evolves.
2. Work in the phases of section 10. **After each phase: run all tests and linters, fix failures, write a short summary of what was built and how to verify it manually, make a git commit, then STOP and wait for me to say "continue".**
3. Do not guess external APIs. Check the installed versions (`go version`, `node -v`, `k6 version`, `docker --version`) and read the installed k6 docs/`--help` before using k6 modules (especially WebSocket modules, whose names differ between k6 versions).
4. Ask me a question only when you are truly blocked. Otherwise pick the sensible default, document it in `docs/decisions.md`, and continue.
5. Never put real credentials, tokens or keys in code, tests, fixtures or logs. Use `.env.example` with placeholders.
6. Write tests as you go (table-driven in Go). A phase is not done without tests for its core logic.
7. `docs/reference/schema.sql` (if present) is my initial MySQL schema draft. Use it as the base for migrations and **extend it** as required by this spec (section 5).

---

## 1. Tech stack (fixed)

- **Backend:** Go (latest stable), Gin, MySQL 8 (use Bob ORM or sqlc for queries; pick one and stay consistent), Redis (job queue + pub/sub), `log/slog` structured logging, `golang-migrate` for migrations.
- **Frontend:** React + TypeScript (strict) + Vite, Tailwind CSS, Zustand (or Redux Toolkit), TanStack Query, Monaco Editor (scripts, JSON body, GraphQL), a light charting lib (uPlot or Recharts).
- **Engine:** k6 binary executed as a child process by a worker (local mode) — design the runner behind an interface so a Docker/Kubernetes-Job runner can be added later.
- **Dev infra:** `docker compose` for MySQL, Redis and the testbed (section 9). API, worker and web run locally via `make dev`.
- **Repo layout (monorepo):**

```
api-auto-test/
├── apps/
│   ├── api/            # Go: cmd/api, cmd/worker, internal/{config,http,domain,service,repository,secrets,guard,queue,runner,stream}, migrations/
│   └── web/            # React app: src/{api,components,features,store}
├── k6/engine/          # fixed k6 engine scripts (main.js, protocols/, auth.js, helpers.js, vars.js)
├── testbed/            # local target server for tests (section 9)
├── deploy/             # docker-compose.yml, Dockerfiles, k8s manifests (later)
├── docs/               # architecture.md, security.md, decisions.md, reference/schema.sql
├── Makefile
├── .env.example
└── CLAUDE.md
```

---

## 2. Core architecture and the "engine contract"

The UI never produces arbitrary JS. The flow is:

1. User defines requests, auth profiles, environments, load profile, optional dataset, optional hook script.
2. On "Run", the API validates (section 8 guards), stores a `runs` row with snapshots, and enqueues a job in Redis.
3. The **worker** picks up the job and creates an **isolated per-run temp directory** containing:
   - `config.json` — all non-secret run data: request definition (templates intact, e.g. `{{token}}`), protocol config, auth config (non-secret parts), non-secret environment variables, k6 `options` (scenarios, thresholds), dataset metadata.
   - `main.js` + helper modules — a copy of the **fixed engine** from `k6/engine/` (never string-interpolated with user input).
   - `hooks.js` — the user's custom script **verbatim, as its own module file** (only if provided). `main.js` imports it statically; if absent, the worker writes an empty stub module exporting no hooks.
   - dataset file(s) (CSV/JSON) if used.
4. **Secrets are passed only through environment variables** of the k6 process (`AAT_SECRET_<NAME>`), decrypted by the worker just before spawn. They are never written to disk, `config.json`, snapshots, logs, or the `runs` table.
5. Before queuing, run `k6 inspect` (or equivalent) on the generated run dir to catch syntax errors in `hooks.js`, and return them to the UI with line numbers.
6. The worker spawns `k6 run` with `--out json=<file>` (or another streaming output), parses output incrementally, aggregates **per second** (VUs, RPS, avg, p95, error rate, status-code counts), publishes to Redis pub/sub → API WebSocket → UI, and persists per-second rows to `run_metrics` and the final summary to `run_summaries` (use `--summary-export` or `handleSummary`).
7. Exit code handling: `0` = passed, `99` = thresholds crossed (status `failed`), other = `error`. Support abort (SIGTERM/context cancel) → `aborted`.
8. Always apply a hard wall-clock timeout, CPU/memory limits where the OS allows it, and clean up the run dir.

---

## 3. Features

### 3.1 Protocols

**REST** — methods: GET, POST, PUT, PATCH, DELETE, HEAD, OPTIONS. Query params, headers, cookies, bodies: none, JSON, raw text, `x-www-form-urlencoded`, `multipart/form-data` (text fields and small files), binary. Configurable checks (status in set/range, response time under X ms, body contains, JSONPath equals). Default check: 2xx.

**GraphQL** — endpoint URL, query/mutation text, variables (JSON, may contain templates), operationName, headers. Sent as POST `application/json` (option: GET for queries). Default check: HTTP 2xx **and** no top-level `errors` field (configurable). Optional: "Fetch schema" via introspection to power editor autocomplete (nice-to-have; do it in the GraphQL phase only if time allows). GraphQL **subscriptions** run over WebSocket using the `graphql-transport-ws` subprotocol (see below).

**WebSocket** — URL (`ws://`/`wss://`), subprotocols, headers/query (for auth), and a **step sequence**:
`connect → [send | expect | wait | ping] … → close`.
- `send`: text, JSON (templated), or base64 binary.
- `expect`: wait up to `timeoutMs` for a message matching `contains | regex | jsonpath-equals`; record latency in a custom Trend `ws_expect_latency_ms`; failure increments a counter/check.
- `wait`: fixed delay. `ping`: send ping.
- Session modes: (a) one connection per iteration running the steps once, (b) hold the connection for N seconds sending a message every M ms.
- Use k6's WebSocket support from the **installed version** (check `k6 version`; prefer the stable `k6/websockets` if present, otherwise `k6/experimental/websockets` or `k6/ws`). Record the decision in `docs/decisions.md`.

### 3.2 Authentication (applies to REST, GraphQL, and the WS handshake)

Auth is defined as reusable **auth profiles** (workspace-level), attachable to a collection (inherited by children, nearest ancestor wins) or a request (`inherit | none | profile`). Types:

1. **None**
2. **Bearer token** (configurable prefix, default `Bearer`)
3. **Basic** (username/password)
4. **Digest** (via k6 `auth: 'digest'` http param)
5. **API key** (header or query param; name + value)
6. **OAuth2 client credentials** (token URL, client id, client secret, scope, audience, client auth in body or Basic header)
7. **OAuth2 password grant** (token URL, username, password, client id/secret)
8. **Login flow (custom)**: an arbitrary request (method/URL/headers/body, templated) → extract a value from the response via JSONPath, header, or cookie → apply as Bearer/header/cookie. Scope option: **once per test (setup)** shared by all VUs, or **per VU** (each VU logs in with its own credentials from a dataset row — essential for testing per-user sessions).
9. **Cookie session** (k6 cookie jar kept per VU).

Requirements:
- Token acquisition runs in the engine (`k6/engine/auth.js`), once in `setup()` for shared mode, or lazily per VU for per-VU mode.
- **Automatic refresh** for long tests: track expiry (`expires_in` or JWT `exp`) and re-acquire before it lapses; avoid thundering herd (jitter, single refresh per VU).
- Per-request option `insecureSkipTLSVerify` (default **off**, UI shows a warning when on). mTLS client certs: out of scope for now (document as future work).
- Secret fields in the UI are write-only: the API never returns secret values, only `hasValue: true`.

### 3.3 Variables and dynamic values

- `{{var}}` resolves from, in order: iteration/VU vars set by hooks → dataset row (`{{$data.column}}`) → environment variables → secrets.
- Built-in dynamic variables (no script needed): `{{$uuid}}`, `{{$timestamp}}` (unix s), `{{$timestampMs}}`, `{{$isoTimestamp}}`, `{{$iteration}}`, `{{$vu}}`, `{{$randomInt(min,max)}}`, `{{$randomString(len)}}`, `{{$randomEmail}}`, `{{$randomItem(a,b,c)}}`, `{{$sequence}}` (global incrementing per VU+iteration).
- Resolution of all templates happens **at runtime inside the engine** (`k6/engine/vars.js`), applied to URL, headers, query, body, GraphQL query/variables, and WS payloads. Write thorough unit tests (run them with `k6 run` against a small test script, or with a Node harness if the module is written to be portable — document which).

### 3.4 Custom scripts (user hooks)

The user writes JavaScript in a Monaco editor (per request, with optional collection-level inheritance). It runs **inside k6's JS runtime** (not Node: no `require`, no filesystem, no `process`). Contract for `hooks.js`:

```js
// All exports are optional.

// Runs once per test, before VUs start. Return value is shared (read-only) with all VUs as ctx.setupData.
export function setup(ctx) { return { /* anything JSON-serializable */ }; }

// Runs before every request/iteration. May return overrides.
export function beforeRequest(ctx) {
  return {
    vars:    { userId: ctx.helpers.randomInt(1, 10000) },     // available as {{userId}}
    headers: { 'X-Trace-Id': ctx.helpers.uuid() },
    query:   { page: String(ctx.iter % 50) },
    body:    { name: 'user-' + ctx.iter },                    // object => JSON, string => raw. Replaces the templated body.
    url:     undefined,                                       // optional full URL override
  };
}

// Runs after every response (REST/GraphQL) or after each received WS message.
export function afterResponse(ctx, res) {
  // res: { status, headers, body (string), json() , timings }
  if (res.status === 200) ctx.setVar('orderId', res.json().id);   // chain values to later iterations/requests
  ctx.check('has id', () => !!res.json().id);                      // custom check recorded in k6 metrics
}
```

`ctx` provides: `vu`, `iter`, `scenario`, `env` (non-secret vars, read-only), `vars` (VU-scoped, mutable via `setVar`), `data` (current dataset row), `setupData`, `secret(name)` (reads from `AAT_SECRET_*`; document that scripts can read secrets of their own workspace), `setVar`, `check`, `log(...)` (captured and shown in UI), and `helpers`: `uuid()`, `randomInt(min,max)`, `randomString(len, charset?)`, `randomItem(arr)`, `randomEmail()`, `now()`, `isoNow()`, `sleep(sec)`, `base64Encode/Decode`, `sha256Hex(str)`, `hmacSha256Hex(key,str)`. Implement helpers yourself in `k6/engine/helpers.js` using only k6 built-in modules (`k6/crypto`, `k6/encoding`) — **no runtime network imports** (no `jslib.k6.io`).

Script UX requirements:
- Monaco with **type definitions / autocomplete for `ctx`** (ship a `.d.ts` string).
- A **"Dry-run script"** button: runs 1 VU / 1 iteration (or N iterations) in debug mode and shows the resolved request that would be sent plus script logs and errors, **without** hitting the target if possible (option "also send").
- Script errors surface with line numbers; a thrown error in a hook fails that iteration and is counted in a `script_errors` counter.

### 3.5 Datasets (data-driven tests)

Users can upload CSV or JSON array files (size limit e.g. 5 MB, configurable) per workspace, and attach one to a run. Engine loads via `SharedArray`. Selection strategy: `sequential` (iteration index), `random`, `per-vu` (row = VU id mod N), `unique-once` (each row used once, stop or wrap per option). Row available as `{{$data.col}}` and `ctx.data`.

### 3.6 Load profiles and scenarios

Presets + custom: constant VUs, ramping VUs (stages), constant arrival rate (target RPS), ramping arrival rate, per-VU iterations, shared iterations. Kinds: load, stress, spike, soak. Think-time (fixed or random range). Thresholds editor (metric, aggregation, value) with an "abort on fail" option. **Server-side clamps** from workspace quotas (max VUs, max duration, max concurrent runs, runs/day) — reject, don't silently trim, and say which limit was hit.

### 3.7 Single "Send" (Postman-style debug request)

Besides load runs, each request has a **Send** button: executes exactly one iteration through the **same k6 engine** (1 VU, 1 iteration) so auth, variables and hooks behave identically, and returns status, headers, body (truncated to a limit), timings, resolved request, and script logs. The engine emits structured debug lines (prefix e.g. `__AAT_DEBUG__ {json}`) that the worker parses. Debug sends are synchronous from the UI's point of view (short timeout, e.g. 30 s) and not stored as full runs (or stored with kind=`debug`).

### 3.8 Runs, results, history

Live dashboard (VUs, RPS, avg/p95 latency, error rate, status-code breakdown, WS metrics when relevant, check pass rates, script logs tail), Abort button, final summary with threshold pass/fail, run history list with filters, and **compare two runs** (nice-to-have, phase 8). Export run summary as JSON and as a self-contained HTML report.

### 3.9 Import / export (phase 8)

Import: Postman Collection v2.1 and cURL command. Export: collection JSON (secrets excluded).

---

## 4. Environments and secrets

Environments hold key/value variables; each can be marked secret. Secrets are encrypted at rest with **AES-256-GCM** using `APP_ENCRYPTION_KEY` (base64, 32 bytes, from env; `key_version` column enables rotation). Implement `internal/secrets` with `Encrypt/Decrypt`, rotation helper, and tests. Secrets are decrypted only inside the worker immediately before spawning k6.

---

## 5. Database

Start from `docs/reference/schema.sql` and implement as numbered `golang-migrate` migrations (up and down). **Extend** it with at least:

- `requests.protocol ENUM('rest','graphql','websocket')`, plus `graphql_query MEDIUMTEXT`, `graphql_variables MEDIUMTEXT`, `graphql_operation_name`, `ws_config JSON` (subprotocols, steps, session mode), `checks JSON`, `insecure_skip_tls TINYINT(1)`.
- `requests.pre_script MEDIUMTEXT`/`hooks_script MEDIUMTEXT` (single hooks module per request) and the same on `collections` for inheritance.
- `datasets` (workspace_id, name, format, row_count, columns JSON, storage path or MEDIUMBLOB, size_bytes) and `runs.dataset_id`, `runs.dataset_strategy`.
- Auth profile types expanded to: `none, bearer, basic, digest, api_key, oauth2_client_credentials, oauth2_password, login_flow, cookie_session`; allow multiple secrets per profile via a join table `auth_profile_secrets (auth_profile_id, secret_key, secret_id)`.
- `runs.kind ENUM('load','debug')`, and a `run_logs` table or log file reference for script logs (bounded).
- Keep: snapshots on `runs`, `run_metrics` (per-second), `run_summaries`, `workspace_quotas`, `target_allowlist`, `audit_logs`, `users.external_sub`.

Run snapshots store the **templated** request definition and the names/values of **non-secret** variables used — never secret values.

---

## 6. HTTP API (sketch — refine as needed, keep it RESTful and versioned under `/api/v1`)

- Collections / requests CRUD, reorder (drag-and-drop persists `sort_order`), duplicate.
- Environments + variables CRUD (secret values write-only).
- Auth profiles CRUD (+ "test auth" endpoint that performs the token fetch once and reports success without exposing the token).
- Datasets upload/list/delete/preview first rows.
- Load profiles CRUD.
- `POST /requests/:id/send` (debug), `POST /requests/:id/script/validate`.
- `POST /runs` (start), `GET /runs`, `GET /runs/:publicId`, `POST /runs/:publicId/abort`, `GET /runs/:publicId/stream` (WebSocket live metrics), `GET /runs/:publicId/report`.
- `GET /me`, workspace endpoints, target allowlist endpoints (add host, verify).
- Auth for the app itself: `AUTH_MODE=dev|oidc`. `dev` = a fixed local user and workspace (no login screen) for development; `oidc` = validate JWTs from an OIDC provider such as Keycloak (JWKS), mapping `sub` → `users.external_sub`. Implement `dev` fully; implement `oidc` behind the same middleware interface.

---

## 7. Frontend (Postman/Hoppscotch-like)

- Layout: left sidebar (workspace, collections tree with folders, drag-and-drop, context menu), top bar (environment selector, workspace switcher), central tabbed request editor, bottom/right response + results panel.
- Request editor: protocol switch (REST / GraphQL / WebSocket); method dropdown + URL bar (with `{{var}}` highlighting) + **Send** + **Load Test**; sub-tabs: Params, Headers, Body, Auth, Scripts, Checks, Settings. For WebSocket: a visual step builder instead of Body.
- Auth tab: type selector with the fields for each type of 3.2, "Test auth" button, "inherit from collection" indicator.
- Environments manager modal; secrets shown masked.
- Load Test panel: pick/create load profile (preset cards for load/stress/spike/soak + custom stages editor), thresholds, dataset + strategy, think time, Start; then switches to the **live dashboard**.
- Runs page: history table, detail view, compare (phase 8).
- Quality: keyboard shortcuts (Ctrl/Cmd+Enter = Send), unsaved-changes indicator, proper loading/error states, dark mode, responsive down to laptop widths, accessible forms.

---

## 8. Security requirements (non-negotiable)

This tool can generate heavy traffic and runs user-supplied code, so:

1. **Target guard** (`internal/guard`): resolve the target host; block loopback, link-local (incl. `169.254.169.254`), private ranges and the cluster/internal networks **unless** `ALLOW_PRIVATE_TARGETS=true` (dev default true, production default false). Re-check after DNS resolution to avoid DNS rebinding; apply to redirects too (limit redirects, re-validate each hop) and to login-flow/token URLs.
2. **Allowlist**: in production mode, a run is allowed only if the target host is in the workspace's verified `target_allowlist` (verification via DNS TXT or HTTP file; also `manual_admin`). In dev mode, skip.
3. **Quotas**: enforce `workspace_quotas` at run creation (VUs, duration, concurrency, per-day). Global kill-switch env `RUNS_DISABLED`.
4. **User script sandboxing**: scripts only run inside k6's runtime, in the isolated run dir, with a wall-clock timeout; the worker sets resource limits where possible, runs as a non-root user, and the future Docker/K8s runner must use no host mounts, CPU/memory limits, and egress restricted to the target. Document the residual risk in `docs/security.md`.
5. **Secrets**: AES-GCM at rest, env-only into k6, redacted in all logs and in captured k6 output (mask known secret values before storing/streaming logs and debug output). Never return secret values from any endpoint.
6. **Input limits**: max script size, max body size, max dataset size, max WS payload, max debug response body returned, rate-limit the API per user.
7. **Audit log** for run start/abort, secret changes, allowlist changes.
8. Standard web hygiene: CORS allowlist, secure headers, input validation, parameterized queries, no SQL string concatenation.
9. License note: k6 is AGPL-3.0. Run it as an unmodified separate process, keep a `NOTICE`/`docs/licenses.md` entry, and don't bundle a modified k6.

---

## 9. Testbed (build early, used by all integration tests)

`testbed/` is a small Go service (also in docker compose) exposing:

- **REST:** `/echo` (reflects method, headers, body, query), CRUD-like endpoints for all methods, `/slow?ms=`, `/flaky?rate=` (random 500s), `/status/:code`.
- **Protected endpoints for each auth type:** `/auth/bearer`, `/auth/basic`, `/auth/digest`, `/auth/apikey-header`, `/auth/apikey-query`, `/oauth/token` (client credentials and password grants, short-lived tokens, supports refresh testing) + `/oauth/protected`, `/login` (returns token in JSON, header and cookie variants) + `/session/protected`.
- **GraphQL:** `/graphql` with a couple of queries, a mutation, an auth-protected field, and a deliberate error case; plus a subscription over `graphql-transport-ws`.
- **WebSocket:** `/ws/echo`, `/ws/auth` (requires token in header or query), `/ws/ticker` (server pushes messages every N ms).
- Deterministic credentials documented in `testbed/README.md` (they are test-only).

---

## 10. Phases (stop after each; summarize; wait for "continue")

**Phase 0 — Scaffold.** Monorepo layout, Makefile, docker-compose (MySQL, Redis), `.env.example`, Go module + Gin hello + health endpoints, Vite React app, linters (golangci-lint, ESLint, Prettier), GitHub Actions CI (lint + test), `CLAUDE.md`, `docs/`.
*Accept:* `make dev` brings everything up; `make test` and `make lint` pass; health endpoint reachable from the web app.

**Phase 1 — Data layer and core CRUD.** Migrations (extended schema), repositories, `internal/secrets`, dev auth mode, CRUD APIs for collections/requests/environments/auth profiles/load profiles/datasets, quotas & allowlist data model, audit log.
*Accept:* API tests cover CRUD and workspace scoping (a user cannot access another workspace's data); secrets round-trip encrypt/decrypt tests; secret values never appear in any API response.

**Phase 2 — Engine + runner (REST) + testbed.** `testbed/` (REST + REST auth endpoints first), `k6/engine/*` (main.js, vars.js, helpers.js, auth.js for none/bearer/basic/api_key), `configbuilder`, worker with Redis queue, `executor` spawning k6, output parser (per-second aggregation), pub/sub + WebSocket stream, summary persistence, abort, timeouts, guard + quota checks, **debug Send**.
*Accept:* integration test (skipped if `k6` not installed) runs a real k6 against the testbed for GET/POST/PUT/PATCH/DELETE with bearer and basic auth, asserts metrics rows and summary persisted, threshold failure → `failed`, abort → `aborted`, SSRF guard blocks `169.254.169.254` when `ALLOW_PRIVATE_TARGETS=false`.

**Phase 3 — Frontend core.** Collections tree, REST request editor (params/headers/body/auth), environments manager, Send (debug) with response viewer, Load Test panel with presets, live dashboard, run history/detail.
*Accept:* I can create a request against the testbed, Send it, start a 30 s load test and watch live charts; reload the page and see the finished run in history.

**Phase 4 — Full auth.** Digest, OAuth2 client credentials & password, login_flow (once and per-VU), cookie sessions, token auto-refresh, "Test auth" button, collection-level inheritance.
*Accept:* integration tests against testbed `/oauth/*`, `/login`, `/session/*` including a test where the token expires mid-run and the run continues successfully.

**Phase 5 — Variables, datasets, custom scripts.** Dynamic variable resolver, datasets upload/preview/strategies, `hooks.js` contract (setup/beforeRequest/afterResponse), `ctx` + helpers, `k6 inspect` validation with line numbers, Monaco editor with `ctx` typings, "Dry-run script", script log capture, `script_errors` metric.
*Accept:* tests for every dynamic variable and helper; an integration test where `beforeRequest` generates a different body per iteration (verified via testbed `/echo` log) and a dataset-driven per-VU login test passes.

**Phase 6 — GraphQL.** Editor UI, variables, operationName, default checks (no `errors`), optional introspection autocomplete, auth reuse.
*Accept:* integration tests for query, mutation, protected field, and error detection against the testbed.

**Phase 7 — WebSocket.** Step builder UI, engine support (send/expect/wait/ping/close, both session modes), `ws_expect_latency_ms`, auth via header/query, GraphQL subscriptions via `graphql-transport-ws`.
*Accept:* integration tests against `/ws/echo`, `/ws/auth`, `/ws/ticker`, and the GraphQL subscription; live dashboard shows WS metrics.

**Phase 8 — Hardening and polish.** Docker-based runner implementing the same `Runner` interface (resource limits, no host mounts, restricted egress) + Kubernetes Job manifests as documentation/optional, OIDC auth mode, retention job for `run_metrics`/`audit_logs`, Postman v2.1 + cURL import, collection export, HTML report export, compare two runs, `docs/security.md` with the threat model, `docs/licenses.md`, complete `README.md` (setup, architecture diagram, screenshots placeholder).
*Accept:* all tests green; `README.md` lets a new developer run everything in under 15 minutes.

---

## 11. Definition of done (every phase)

- `make lint` and `make test` pass; new logic has tests; migrations apply cleanly up and down on a fresh DB.
- No secrets in git history, logs, snapshots or API responses.
- `CLAUDE.md`, `docs/decisions.md` and the README stay accurate.
- A short "How to verify manually" list is printed at the end of the phase.

Begin with **Phase 0** now.