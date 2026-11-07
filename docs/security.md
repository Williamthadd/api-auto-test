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

## Implemented (phase 1)

| Control | Where |
| --- | --- |
| **Secrets at rest:** AES-256-GCM, random 96-bit nonce per value, versioned keyring (`key_version`), AAD = purpose + workspace id (a ciphertext copied to another workspace won't decrypt) | `internal/secrets` |
| Dataset files encrypted the same way (they often hold per-VU credentials) | `service/datasets.go` |
| Secret values are **write-only**: responses carry `hasValue`, never the value. Verified by an integration test that scans every response body and every text/JSON/blob column of the database for a sentinel | `TestSecretsNeverReturnedIntegration` |
| Decryption only through `EnvironmentValues`, `AuthProfileSecretValues` and `DatasetContent`, which are for the run pipeline and never exposed over HTTP | `internal/service` |
| **Workspace scoping in SQL** (every query filters `workspace_id`), cross-entity references checked inside the workspace, 404 for non-members. Verified by `TestWorkspaceScopingIntegration` | `internal/repository/queries`, `service` |
| Roles (viewer / editor / owner) and global admin, enforced in the service layer | `domain.Actor.Require` |
| Audit log for secret, allowlist, quota, member, auth-profile and dataset changes (keys and names only, never values) | `service.audit` |
| `AUTH_MODE=dev` refused when `APP_ENV=production` | `internal/config` |
| Strict JSON: `Content-Type: application/json` required (no cross-site form posts), unknown fields rejected; multipart uploads streamed with a hard cap | `httpapi/errors.go`, `handlers_datasets.go` |
| Input limits: secret 4000 B, script 256 KiB, stored body 1 MiB, dataset 5 MiB, WS payload 64 KiB, header / KV / variable counts and sizes; header-injection (CR/LF) rejected | `internal/domain` |
| Per-user API rate limit (token bucket, `Retry-After`) | `httpapi/ratelimit.go` |
| Load profiles accept only a validated model (no raw k6 options such as `hosts`); thresholds built from allowlisted parts | `domain/loadprofile.go` |
| Allowlist hosts normalized (IDNA, no wildcards or ports); quota changes and manual verification are admin-only | `domain/allowlist.go`, `/admin` routes |

### Key rotation

1. Move the current key into `APP_ENCRYPTION_PREVIOUS_KEYS` as `N:<key>`.
2. Set a new `APP_ENCRYPTION_KEY` (`make gen-key`) and set `APP_ENCRYPTION_KEY_VERSION=N+1`.
3. Restart the API and workers, then run `make rotate-keys`. It's idempotent and safe to re-run.
4. Once `make key-status` lists only version `N+1`, remove the old key from
   `APP_ENCRYPTION_PREVIOUS_KEYS`.

Losing every copy of a key makes the secrets sealed with it unrecoverable. Back keys up in a
secret manager, not in git.

## Planned, by phase

| Requirement | Phase |
| --- | --- |
| Audit `run.start` / `run.abort` | 2 |
| Allowlist DNS-TXT / HTTP-file verification (the HTTP check goes through the target guard) | 2 |
| Target guard (SSRF): private/loopback/link-local/metadata blocking, post-DNS re-check, redirect re-validation, token/login URLs | 2 |
| Quotas + `RUNS_DISABLED` kill-switch; reject with the limit named | 2 |
| Secrets passed to k6 only via `AAT_SECRET_*` env; masked in captured output | 2 |
| Per-run isolated temp dir, wall-clock timeout, resource limits, cleanup | 2 |
| Debug response body limit; shared (Redis) rate limiter for multi-instance APIs | 2–8 |
| Production allowlist verification (DNS TXT / HTTP file / manual admin) | 2 / 8 |
| Docker/K8s runner: no host mounts, CPU/memory limits, egress restricted to target | 8 |
| OIDC (JWKS validation, `sub` → `users.external_sub`) | 8 |

## Residual risk (to be expanded)

User hook scripts run inside k6's JavaScript runtime, which has no `require`, filesystem or
`process`. But k6 can make arbitrary network requests, and a script can read the secrets of its own
workspace (by design: `ctx.secret(name)`). With the local runner, isolation relies on the target
guard and OS-level limits. Hard isolation (network egress control, no host mounts) needs the
Docker/K8s runner. This section is completed in phases 2, 5 and 8.
