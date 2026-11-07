# Security

This tool generates heavy traffic on demand and executes user-supplied JavaScript, so it is treated
as a high-risk service. The requirements are in [PROMPT.md §8](PROMPT.md) and summarized in
[CLAUDE.md](../CLAUDE.md). This document tracks what is implemented. The full threat model is
completed in phase 8.

## Implemented (phase 0)

| Control | Where |
| --- | --- |
| Dev services bind to 127.0.0.1 only (API default `127.0.0.1:8088`; compose ports `127.0.0.1:…`) | `internal/config`, `deploy/docker-compose.yml` |
| CORS: exact-origin allowlist, wildcards rejected; foreign origins get 403 even with an empty list | `internal/httpapi/middleware.go` |
| Secure headers (`nosniff`, `X-Frame-Options: DENY`, CSP `default-src 'none'`, `no-referrer`, `no-store`; HSTS in production) | `secureHeaders` |
| Request body limit (default 8 MiB; declared and streamed bodies) | `bodyLimit` |
| No proxy headers trusted by default (`SetTrustedProxies(nil)`) | `NewRouter` |
| Panics return a generic 500; stack traces go to logs only | `recovery` |
| Access logs omit query strings (tokens) | `accessLog` |
| Health responses never include dependency error text (hostnames, users) | `internal/httpapi/health.go` |
| Config logging omits connection strings | `config.Config.LogValue` |
| App DB connections disable `multiStatements`; parameterized queries only | `internal/database` |
| HTTP server timeouts (header/read/write/idle) and max header size | `NewServer` |
| `.env` gitignored; `.env.example` holds local-only placeholders | repo root |
| Testbed and container images run as non-root (distroless `nonroot`) | `deploy/docker/` |

## Planned, by phase

| Requirement | Phase |
| --- | --- |
| `internal/secrets`: AES-256-GCM with `key_version` rotation; write-only secret fields | 1 |
| Audit log for run start/abort, secret changes, allowlist changes | 1 |
| Workspace scoping on every query (a user cannot read another workspace's data) | 1 |
| Target guard (SSRF): private/loopback/link-local/metadata blocking, post-DNS re-check, redirect re-validation, token/login URLs | 2 |
| Quotas + `RUNS_DISABLED` kill-switch; reject with the limit named | 2 |
| Secrets passed to k6 only via `AAT_SECRET_*` env; masked in captured output | 2 |
| Per-run isolated temp dir, wall-clock timeout, resource limits, cleanup | 2 |
| Script size / dataset size / WS payload / debug body limits; per-user rate limit | 2–5 |
| Production allowlist verification (DNS TXT / HTTP file / manual admin) | 2 / 8 |
| Docker/K8s runner: no host mounts, CPU/memory limits, egress restricted to target | 8 |
| OIDC (JWKS validation, `sub` → `users.external_sub`) | 8 |

## Residual risk (to be expanded)

User hook scripts run inside k6's JavaScript runtime, which has no `require`, filesystem or
`process`. But k6 can make arbitrary network requests, and a script can read the secrets of its own
workspace (by design: `ctx.secret(name)`). With the local runner, isolation relies on the target
guard and OS-level limits. Hard isolation (network egress control, no host mounts) needs the
Docker/K8s runner. This section is completed in phases 2, 5 and 8.
