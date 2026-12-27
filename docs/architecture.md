# Architecture

## Components

```
 Browser (React SPA)
     │  /api/v1/*  (Vite dev proxy in development; same origin in production)
     ▼
 ┌──────────────┐   SQL    ┌────────┐
 │  API (Gin)   │─────────▶│ MySQL  │  collections, requests, envs, encrypted secrets,
 │  cmd/api     │          └────────┘  runs + snapshots, run_metrics, run_summaries, audit
 │              │  enqueue ┌────────┐
 │              │─────────▶│ Redis  │  job queue · worker heartbeats · live-metrics pub/sub
 └──────▲───────┘          └───┬────┘
        │ WebSocket (live)     │ dequeue / publish
        │                 ┌────▼─────────┐  spawn   ┌──────────────┐  traffic  ┌────────┐
        └─────────────────│ Worker       │─────────▶│ k6 run       │──────────▶│ Target │
          (via Redis      │ cmd/worker   │◀─────────│ (child proc) │           │ (or    │
           pub/sub)       └──────────────┘  JSON    └──────────────┘           │testbed)│
                                            output                             └────────┘
```

## Run flow (the "engine contract", PROMPT.md §2)

1. The user defines requests, auth profiles, environments, a load profile, an optional dataset and
   an optional hook script.
2. **Run**: the API validates (target guard, allowlist, quotas, input limits), stores a `runs` row
   with *templated* snapshots, and enqueues a job in Redis.
3. The **worker** creates an isolated per-run temp dir containing:
   - `config.json`: all non-secret run data
   - `main.js` + helpers: a copy of the fixed engine in `k6/engine/`, never string-interpolated
   - `hooks.js`: the user script verbatim, or an empty stub
   - dataset files, if any
4. Secrets are decrypted just before spawn and passed **only** as `AAT_SECRET_<NAME>` env vars.
5. `k6 inspect` validates the run dir before queueing (syntax errors are reported with line numbers).
6. `k6 run --out json=…` output is parsed incrementally and aggregated per second. The aggregates
   are published over Redis pub/sub to the API WebSocket and the UI, and persisted to `run_metrics`.
   The final summary goes to `run_summaries`.
7. Exit codes map to statuses: `0` → passed, `99` → failed (thresholds), other → error.
   SIGTERM/cancel → aborted.
8. Every run has a hard wall-clock timeout, resource limits where the OS allows, and its run dir is
   cleaned up afterwards.

A single **Send** (debug) uses the same engine with 1 VU × 1 iteration, so auth, variables and hooks
behave identically.

## Code layers (API)

```
httpapi   decode → call service → encode; auth & workspace middleware; error mapping
service   roles, validation calls, transactions, encryption, audit (one method per use case)
domain    types + validation + errors; JSON tags = API shapes (docs/api.md)
repository  sqlc-generated queries (queries/*.sql) + Store.Tx; every query scoped by workspace_id
```

The AI chat sits beside these layers:

```
httpapi → aichat (the loop: ask the AI, run its calls, wait for the person before a delete)
             ├→ ai          one client per provider, all with the same interface; logins
             ├→ mcpserver   the tools, the same as for AI tools in other projects → service
             └→ service     chats and encrypted provider keys and logins
```

## Current state (phase 4)

| Piece | Status |
| --- | --- |
| API | CRUD (phase 1) plus runs: start (guard, allowlist, quotas), list, detail with summary, per-second metrics, logs, abort, live WebSocket stream, debug Send ([api.md](api.md)) |
| Worker | load and debug slots, claim → plan → isolated run dir → k6 → per-second aggregation → summary, with heartbeat, abort, timeout and a reaper |
| Engine | `k6/engine`: REST with every auth type (static, digest, OAuth2 with refresh, login flows, cookie sessions), templates and built-ins, checks, think time, debug output, run-time credential masking |
| Scripts | hooks (setup, beforeRequest, afterResponse) with `ctx` and helpers, parsed and policy-checked before queueing, run inside k6 with `open()`/`require()` removed; dry runs; datasets (CSV/JSON, four row strategies); Monaco editor with ctx typings |
| GraphQL | query/mutation with variables and operation name, POST or GET, default checks; runs through the REST path |
| WebSocket | steps (send, expect with contains/regex/JSONPath, wait, close) or hold; one connection per iteration; expect latency metric |
| Testbed | REST CRUD, slow/flaky/status/redirect endpoints, bearer/basic/API-key/digest, OAuth2 (3 clients incl. short-lived), login (json/header/cookie) and sessions, request log, auth counters |
| Web | collections tree (drag-and-drop), REST request editor (params, headers, body, auth, checks, settings), environments and auth-profile managers, debug Send with response viewer, Load Test panel with presets, live dashboard (WebSocket), run history and detail ([decisions](decisions.md) D53–D62) |

### Inside a run (worker)

```
claim (UPDATE … WHERE status='queued')
  → runplan.Build: config.json (no secrets) · k6 args (security flags) · env (AAT_SECRET_* only)
  → run dir 0700: main.js + engine modules · config.json · hooks.js (stub until phase 5)
  → runner.Local: k6 run --out json=metrics.json --console-output console.log --blacklist-ip …
        ├─ tail metrics.json → k6out.Aggregator → run_metrics + Redis pub/sub (every second)
        ├─ heartbeat (5 s): runs.heartbeat_at, polls abort_requested_at
        └─ control:<id> "abort" → SIGINT (graceful) → SIGKILL after grace
  → summary.json (handleSummary) → run_summaries · console.log → run_logs / debug result (masked)
  → status from abort/timeout/exit code · rm -r run dir
```

## Runner abstraction (phase 2+)

The worker executes runs through a `Runner` interface. `LocalRunner` spawns the k6 binary.
`DockerRunner` and a Kubernetes Job runner (phase 8) implement the same interface with no host
mounts, CPU/memory limits and egress restricted to the target.
