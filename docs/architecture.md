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

## Current state (phase 1)

| Piece | Status |
| --- | --- |
| API | everything from phase 0, plus dev auth, workspaces and members, quotas, allowlist, audit log, CRUD for collections, requests, environments, auth profiles, load profiles and datasets ([api.md](api.md)) |
| Secrets | AES-256-GCM keyring with rotation (`cmd/admin`); write-only over HTTP |
| Worker | heartbeat only. Job processing arrives in phase 2 |
| Migrations | `000001_init` (base), `000002_extend_core`, `000003_datasets_runs` |
| Web | phase 0 shell (system status). The request editor arrives in phase 3 |
| Testbed | `/healthz`, `/echo` |

## Runner abstraction (phase 2+)

The worker executes runs through a `Runner` interface. `LocalRunner` spawns the k6 binary.
`DockerRunner` and a Kubernetes Job runner (phase 8) implement the same interface with no host
mounts, CPU/memory limits and egress restricted to the target.
