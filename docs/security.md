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
| Decryption only through `EnvironmentValues`, `AuthProfileSecretValues` and `DatasetContent`, which are for the run pipeline and never exposed over HTTP. `AICredential` is only for the AI chat | `internal/service` |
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

## Implemented (phase 2)

| Control | Where |
| --- | --- |
| **Target guard (SSRF)**, layer 1: before queueing, the target host is resolved and refused if any address is in a blocked range (loopback, link-local/metadata, RFC 1918, CGNAT, ULA, multicast, reserved, NAT64, plus `GUARD_BLOCKED_CIDRS`). Off only with `ALLOW_PRIVATE_TARGETS=true` (dev default) | `internal/guard`, `service.buildRequestSnapshot` |
| **Target guard**, layer 2: the same CIDRs go to k6 `--blacklist-ip`, enforced at connect time for every request, redirect hop and DNS answer (defeats DNS rebinding and open redirects). Verified by an e2e test that redirects to 169.254.169.254 | `runplan`, `TestDebugSend` |
| The target host must be static or come from non-secret environment variables, so the guard and allowlist check the real host | `domain.TargetHostFor` |
| Allowlist enforcement (`REQUIRE_TARGET_ALLOWLIST`, on by default in production) | `service.buildRequestSnapshot` |
| Quotas checked under a row lock (peak VUs, duration, concurrency, runs per day); rejections name the limit; `RUNS_DISABLED` kill switch | `service.checkQuota` |
| Secrets reach k6 **only** as `AAT_SECRET_*` environment variables, never in `config.json`, argv, snapshots or the `runs` table | `runplan.Build` (tested) |
| k6's environment is built from scratch (no `MYSQL_DSN` or `APP_ENCRYPTION_KEY` in `__ENV`) | `runner.Local` (tested) |
| Captured output (debug request and response, logs, errors, raw summary) masked, including URL-encoded, base64 and Basic-auth forms; masked before truncation | `internal/redact`, `worker.buildDebugResult` |
| Per-run isolated directory (0700, files 0600), removed after the run; engine copied verbatim; user input never interpolated into JS | `worker.prepareDir` |
| Wall-clock timeout; graceful SIGINT then SIGKILL of the k6 process group; k6 REST API disabled (`--address ""`) | `runner.Local` |
| Load profiles cannot set k6 options; security flags go on the command line, which overrides script options | `runplan` |
| Debug body limits (`MAX_DEBUG_BODY_BYTES` for text, `MAX_DEBUG_BINARY_BYTES` for binary), bounded run logs (`MAX_RUN_LOG_LINES`) | config, worker |
| Audit `run.start` / `run.abort` | `service.StartRun` / `AbortRun` |
| Live stream: membership checked before the WebSocket upgrade; cross-origin upgrades only from configured origins | `httpapi.streamRun` |

## Implemented (phase 4)

| Control | Where |
| --- | --- |
| **Token and login URLs are targets.** Every OAuth2 `tokenUrl`, login-flow request URL and cookie-session login URL goes through the same guard and allowlist as the request URL, before anything is queued (runs, sends and Test auth). The refusal names the profile. At run time `--blacklist-ip` covers them too | `service.checkTarget`, `domain.AuthProfile.AuthURLs`, `TestGuardBlocksPrivateAuthURLs` |
| **Credentials obtained at run time are masked by the engine.** An access token or session id only exists inside k6, so the worker's redactor cannot know it. The engine registers every acquired credential, refresh token and cookie a login sets, and masks them (plain, URL-encoded, base64) in everything it emits | `k6/engine/mask.js`, `debug.js` |
| Acquisition exchanges shown by Test auth are also **scrubbed**: JSON fields whose names look like credentials (`*token*`, `*secret*`, `*passw*`, `session`, `jwt`, `api_key`, …) and `Set-Cookie` values become `***`, even when the engine did not extract them | `mask.scrubBody`, `scrubSetCookie` |
| Error messages from failed token requests or logins contain the HTTP status and the OAuth `error` code only, never a response body | `tokens.parseOAuthResponse`, `extractCredential` (tested) |
| Digest credentials are stripped from URLs before they reach debug output; the Basic-auth form of an OAuth2 client (`base64(id:secret)`) and digest `user:pass@` URLs are in the redactor | `request.stripUserInfo`, `runplan.Build` |
| Secrets of every auth type (including free-form login-flow secrets) reach k6 only as `AAT_SECRET_A<n>` variables; `config.json` holds just the mapping | `runplan` (table test over all types) |
| A failed login or token request is retried at most once per second per VU, so wrong credentials cannot hammer the auth server | `auth.js` cooldown |
| A run whose credentials are wrong fails at setup with the reason instead of sending thousands of unauthenticated requests | `TestLoginFlowVariants` |
| Test auth is an editor action, uses the guard and allowlist, and is audited (`auth_profile.test`) | `service.TestAuthProfile` |

## Implemented (phase 5)

| Control | Where |
| --- | --- |
| **Hooks are parsed, not run, before anything is queued.** Syntax errors come back with line and column. The API checks the script when a run, Send or dry run is created, and the worker checks it again before writing `hooks.js` | `internal/scriptcheck`, `service.buildRequestSnapshot`, `worker.prepareDir` |
| **Import policy:** only k6 built-in modules. Remote imports (k6 would fetch and run them outside the target guard), file-system and process modules, `require()` and dynamic `import()` are refused. Verified that k6's `--blacklist-ip` does not cover the module loader | `scriptcheck.AllowedModules`, `TestScriptSandbox`, `TestValidateAndRefuseScripts` |
| **Run-time sandbox:** `open()` and `require()` are removed from user code by the engine's first module (`sandbox.js`); the engine keeps the real `open()` for its own reads | `k6/engine/sandbox.js` (verified against k6 v1.8.2) |
| **Hooks cannot move load to another host.** With a required allowlist, the engine refuses a final URL whose host is not verified for the workspace | `runplan` (`allowedHosts`), `hostOf`, `TestHookCannotLeaveTheAllowlist` |
| Dataset content is encrypted at rest; runs store its metadata only; rows reach the run directory (removed afterwards) at claim time | `service.loadDataset`, `TestDatasetDrivenPerVULogin` |
| Credential-like dataset columns are masked in all output, like secrets | `domain.SensitiveColumns`, `runplan.Build` (`DatasetSecrets`) |
| `script_errors` counts hook failures without leaking the stack or the data: messages carry the line only | `scripting.js`, `TestScriptErrors` |
| Dry runs do not contact the target unless asked; without it no credential is applied | `DryRun`, `TestDryRun` |

## Implemented (phase 6-7)

| Control | Where |
| --- | --- |
| GraphQL runs through the REST path: same auth, guards, allowlist and debug masking | `prepareRest` |
| Mutations are never sent with GET (replayable by proxies and browsers) | `protocols/graphql.js` `isMutation` |
| WebSocket handshakes go through the target guard (the API resolves the host before queueing) and every auth type applies to the handshake | `service.checkTarget`, `runWebSocket` |
| A pending expect whose socket closes early is a failure, so a broken session cannot pass | `websocket.js` `finish` (tested) |

**Not verified in phase 7:** k6's `--blacklist-ip` is documented for HTTP connections; that it also
covers WebSocket connections was not tested. The API guard (layer 1) is tested for `ws://`
targets. Treat layer 2 for WebSockets as unverified until a test shows it.

## Implemented (automation flows)

| Control | Where |
| --- | --- |
| Every step passes the same guard, allowlist and script policy as a run of its own, before anything is queued; a passed value or a script cannot move a request to a host that is not allowed | `service.StartFlow`, `TestFlowTargetGuardIntegration`, `TestFlowStaysOnTheAllowlist` |
| Values from responses are data: `{{secret}}` inside a response is never resolved, and line breaks in a header value are refused | `k6/engine/flow.js`, `passing.js` |
| Stored results hold no credentials: workspace secrets, acquired tokens, and token-like fields, headers, cookies and parameters are masked in bodies, URLs, received values and script logs | `k6/engine/mask.js`, `TestFlowKeepsCredentialsOutOfResults` |
| The UI asks before a run with steps that may change data, and says "not sent" only when that is certain. This guards against slips and is not access control: an editor can start any flow through the API | `ConfirmRun.tsx`, D108, D109 |

## Implemented (bodies from a file)

| Control | Where |
| --- | --- |
| A file script runs in a worker inside a sandboxed frame without an origin, under a policy that forbids every connection. In Chrome, 15 ways out were tried and blocked: fetch, XHR, WebSocket, EventSource, beacon, remote and data imports, `importScripts`, nested workers, WebRTC, IndexedDB, Cache storage, the page itself | `sandbox/runScript.ts`, D111 |
| The runner and the Python harness are fixed files. They get the script and the rows as data; rows never become code, and the script runs only as its own module | `sandbox/runner.js`, `sandbox/harness.py`, `runner.test.ts` |
| The API stores the script and never runs it; runs and their snapshots leave it out | `service.buildRequestSnapshot`, `TestLiteralBodyIsNotResolved` |
| Text from a file is never a template: `{{secret}}` in a cell stays text | `literalBody`, `TestLiteralBodyIsNotResolved` |
| The file reader limits the file, the unpacked size, rows and cells, and has no support for XML document types, so entities cannot expand | `xlsx.ts`, `xml.ts`, `table.ts` |
| The file stays in the browser. The bodies made from it are stored with their runs, like the body of any Send | D110, D115 |

The sandbox was tested in Chrome only. It relies on standard features (`sandbox`, CSP), but other browsers
have not been checked.

## Implemented (MCP server)

| Control | Where |
| --- | --- |
| No tool sends a request or starts a run, and the server's interface to the app has no method for it | `mcpserver.Backend`, `TestMCPCannotSend` |
| Auth profiles: only id, name and type. Not even the settings, which hold user names and may hold a login body | `listAuthProfiles`, `TestMCPShowsNoCredentials` |
| Credentials inside requests, checks and variables are replaced by a mark, by field name and by known patterns; unreadable text is hidden as a whole | `mcpserver/credentials.go`, fuzz test |
| The mark is never stored: it becomes the stored value again, or the change is refused | `restore*`, `TestMCPShowsNoCredentials` |
| Scripts and the contents of files are not shown | `mcpserver.view` |
| Same authentication, roles, workspace scoping, body limit and rate limit as the API; other websites are refused by the CORS policy, DNS rebinding by nginx and the SDK | `httpapi/server.go`, `TestMCPAccess` |
| Every change is audited (`mcp.*`) | `service/agent.go` |
| Every call is recorded before it runs, and refused if that is not possible; calls for tools that do not exist and calls with a wrong form too | `mcpserver.record`, `TestMCPNothingUnrecorded` |
| The record is masked like the output. Arguments that did not pass the schema check are not kept, as they can hold anything | `mcpserver/activity.go`, `TestMCPShowsNoCredentials` |
| The person can read the record, nobody can change it over the API, and the AI has no tool for it | `handlers_mcp.go` |

## Implemented (AI chat)

| Control | Where |
| --- | --- |
| The same tools and limits as the MCP server: nothing is sent or run, credentials are hidden, every call is recorded | `mcpserver.Local`, `TestMCPCannotSend` |
| Nothing is deleted before the person has pressed the button for exactly that; enforced by the server | `mcpserver/server.go`, `TestLocalAsksBeforeEveryDelete`, `TestAIChatDeletesOnlyWhenConfirmed` |
| Provider keys: encrypted (AAD = purpose + user), never in a response, log, audit entry or prompt; never sent on to a redirect | `service/ai.go`, `internal/ai`, `assertKeyHidden` |
| Logins at ChatGPT and OpenRouter: PKCE, a one-time `state` that is known only to the browser that was sent there, 15 minutes; ID token checked (signature, issuer, audience, nonce, expiry); the page that takes the code shows nothing from the address and is not in the access log of nginx | `aichat/login.go`, `ai/chatgpt.go`, `TestAILoginProblems` |
| A login leads back only to this computer or over https. ChatGPT is not offered in production | `aichat/login.go`, `cmd/api/main.go` |
| Refresh tokens work once: they are renewed one at a time and replaced in the database; a login that has ended is removed | `aichat/login.go`, `TestAILoginRenewed` |
| Tokens that a person pastes into the chat are replaced by a mark if they are recognized, before they are stored or sent | `mcpserver.HideCredentials` |
| Chats belong to one user in one workspace; others get 404 | `queries/ai.sql`, `TestAIChatCreates` |

What the AI reads (names, addresses, headers and bodies of saved requests, without the credentials the app
recognizes) and the messages go to the provider the person chose.

## Planned, by phase

| Requirement | Phase |
| --- | --- |
| Allowlist DNS-TXT / HTTP-file verification (manual admin verification works now) | 8 |
| CPU/memory limits for k6 (container runner); shared (Redis) rate limiter for multi-instance APIs | 8 |
| Docker/K8s runner: no host mounts, CPU/memory limits, egress restricted to target | 8 |
| OIDC (JWKS validation, `sub` → `users.external_sub`) | 8 |

## Threat model (phase 8)

**Assets:** environment and auth-profile secrets; datasets (often per-user credentials); the
workspace's ability to generate load; the API host (SSRF).

**Actors:** workspace members (viewer, editor, owner) who write requests and scripts; the
operator (global admin, kill switch, allowlist verification); the target services; any network
peer that can reach the API.

**Trust boundaries:** the browser to the API (session auth, CORS, rate limit); the API to the
worker (Redis carries ids only; the worker re-reads MySQL and re-checks scripts); the worker to k6
(a child process with a scrubbed environment and an isolated run directory); k6 to the target.

| Threat | Mitigation | Status |
| --- | --- | --- |
| SSRF through the request URL, a token URL, a login URL, a redirect or a hook | Guard before queueing (layer 1), `--blacklist-ip` at connect time (layer 2, verified for HTTP), allowlist in production, engine-side host check for hooks | Layer 2 unverified for WebSocket |
| Secret or token exfiltration through output | Redaction of stored values (plain, URL, base64, Basic), engine masking of acquired credentials, scrubbing of acquisition responses, write-only secrets | Implemented and tested |
| A user script reads files or loads code | Import allowlist (parser), `open()` and `require()` removed at run time, no remote modules | Implemented; the k6 process still runs as the worker user |
| A saved file script attacks the member who runs it | Sealed frame and worker without origin or network (D111); every body is shown before it is sent | Implemented; tested in Chrome |
| An AI tool sends requests to production through the MCP server | It has no such function (D117). An AI with a shell can still use `curl`, against the saved URL or this app's API; it is only told not to | Implemented; the shell is outside this app's control |
| An AI tool reads credentials through the MCP server | Hidden (D117). A secret in a field with a harmless name and without a known pattern is not recognized | Implemented, with that limit |
| A text in a saved request or a pasted text tells the AI of the chat to do something else | It can only do what its tools can: no sending, deletes need the person's button, changes are shown with before and after and recorded | Implemented; an unwanted change is seen, not prevented |
| Quota abuse (VUs, duration, concurrency, runs per day) | Checked under a row lock; rejected with the limit named; kill switch | Implemented |
| Credential stuffing through login flows | One retry per second per VU on a failed login; a bad login fails the run at setup | Implemented |
| Cross-workspace access | Every query filters by workspace; non-members get 404; tested | Implemented |
| Local runner escapes its limits (CPU, memory, files) | None: local runner has no resource limits | **Open**: container runner not built |
| Stored XSS in the UI | React escapes text; no `dangerouslySetInnerHTML`; Monaco is loaded from the bundle | Implemented |
| Denial of the API by load traffic | Per-user token-bucket rate limit (in memory: one API instance only) | Partly: a shared limiter is needed for several API instances |

## Residual risk (to be expanded)

- **Local runner isolation.** k6 runs as a child of the worker, with the worker's OS user and no
  CPU or memory limits. User scripts (from phase 5) can't use `require` or `process`, but k6's
  init context can `open()` files the worker user can read. Its network access is limited only by
  the guard CIDRs. Production deployments should use the container runner (phase 8): no host
  mounts, resource limits, egress restricted to the target.
- **Scripts can read their workspace's secrets** (by design: `ctx.secret(name)`). Masking covers
  exact values and common encodings, but a script that transforms a secret (for example
  reversing it) and logs the result defeats masking. Workspace membership is the trust boundary.
- **Targets that depend on templates** are limited to static hosts or non-secret environment
  variables, so the guard can check them. Requests a script sends itself (phase 5) are still
  enforced by `--blacklist-ip`.
- **Dynamic credentials live in k6's memory.** With scope "once" the token acquired in `setup()`
  is passed to the VUs through k6's setup data and, for OAuth2, may include a refresh token. It is
  never written to disk or logs, but anything with access to the k6 process can read it. A user
  script (phase 5) can read the credential it is given, like any secret of its workspace.
- **Masking depends on knowing the value.** A response field that a login returns but the engine
  does not extract is masked only by the key-name scrub in Test auth output; in a normal debug
  Send the response body of the target API is shown as is (it is the thing being debugged).
- **Load generation is the product.** The allowlist (production) and quotas are what keep it from
  being turned against third parties.
