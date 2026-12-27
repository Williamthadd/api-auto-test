# HTTP API (v1)

Base path: `/api/v1`. Every resource lives under a workspace:
`/api/v1/workspaces/{workspaceId}/...`. Shapes are defined by the Go types in
[`apps/api/internal/domain`](../apps/api/internal/domain), whose JSON tags are the contract.

## Conventions

- **Auth:** `AUTH_MODE=dev` authenticates every request as the local dev user. `oidc` (phase 8)
  will expect a bearer JWT.
- **Workspace access:** non-members get `404` for anything in the workspace.
- **Roles:** writes need **editor**. Members, rename and audit log need **owner**. `/admin/*`
  needs a global admin.
- **JSON bodies:** `Content-Type: application/json` is required, and unknown fields are rejected
  (`400 bad_request`).
- **`PUT` replaces the whole resource.** Fields you leave out reset to their defaults, except the
  write-only secrets described below.
- **Lists** return `{"items": [...]}`. Create → `201`, update → `200`, delete → `204`.
- **Errors** look like this:

  ```json
  {"error": {"code": "validation_failed", "message": "...", "requestId": "...",
             "fields": [{"field": "headers[0].key", "message": "..."}]}}
  ```

  | Code | Status |
  | --- | --- |
  | `bad_request` | 400 |
  | `validation_failed` | 400 |
  | `unauthenticated` | 401 |
  | `forbidden` | 403 |
  | `not_found` | 404 |
  | `conflict` | 409 |
  | `body_too_large` | 413 |
  | `unsupported_media_type` | 415 |
  | `rate_limited` | 429 (with `Retry-After`) |
  | `quota_exceeded` | 403 (the message names the limit, the allowed value and the requested value) |
  | `target_blocked` | 403 (the target resolves to a blocked address; the reason is given) |
  | `target_not_allowlisted` | 403 (`REQUIRE_TARGET_ALLOWLIST` and the host isn't verified) |
  | `runs_disabled` | 503 (`RUNS_DISABLED`) |
  | `debug_timeout` | 504 (no worker finished the Send in time) |
  | `ai_key_rejected`, `ai_no_credit`, `ai_rate_limited`, `ai_unavailable`, `ai_rejected` | 502 (what the AI provider answered) |
  | `internal_error` | 500 |

- **Secrets are write-only.** Responses carry `hasValue: true` and never the value.

## Endpoints

| Method & path | Role | Notes |
| --- | --- | --- |
| `GET /health` | public | dependency status (MySQL, Redis, workers) |
| `GET /me` | any | the current user and their workspaces |
| `GET /workspaces` · `POST /workspaces` | any | the creator becomes owner; default quotas are created |
| `GET /workspaces/{w}` · `PUT` `{name}` | viewer · owner | |
| `GET /workspaces/{w}/members` · `POST` `{email, role}` | viewer · owner | the user must have signed in once |
| `PUT /workspaces/{w}/members/{userId}` `{role}` · `DELETE` | owner (or yourself, to leave) | the last owner is protected |
| `GET /workspaces/{w}/quota` | viewer | |
| `GET/POST /workspaces/{w}/allowlist` · `DELETE …/{id}` | viewer · editor | POST takes `{host, verifyMethod: dns_txt\|http_file}` |
| `GET /workspaces/{w}/audit-logs?limit=&before=` | owner | newest first; `nextBefore` cursor |
| `GET /workspaces/{w}/mcp-activities?filter=&page=&limit=` | viewer | what AI tools did through the MCP server, newest first: `{items, total, page, pageSize}`. `filter`: `changes`, `reads` or `problems` (refused, failed or not ended); `limit` 1–100, default 50 |
| `GET /workspaces/{w}/mcp-activities/{id}` | viewer | one of them with `detail` |
| `GET /workspaces/{w}/collections` | viewer | `{collections: [...], requests: [summary...]}` |
| `POST /workspaces/{w}/collections` | editor | `{parentId?, name, authProfileId?, hooksScript?}` |
| `GET/PUT/DELETE /workspaces/{w}/collections/{id}` | viewer/editor | DELETE cascades to children and requests |
| `POST /workspaces/{w}/collections/{id}/move` | editor | `{parentId, position}`; cycles and depth > 16 are rejected |
| `POST /workspaces/{w}/collections/{id}/duplicate` | editor | deep copy, placed after the original |
| `POST /workspaces/{w}/requests` | editor | `{collectionId, ...RequestSpec}` |
| `GET/PUT/DELETE /workspaces/{w}/requests/{id}` | viewer/editor | |
| `POST /workspaces/{w}/requests/{id}/move` · `/duplicate` | editor | move takes `{collectionId, position}` |
| `GET/POST /workspaces/{w}/environments` · `GET/PUT/DELETE …/{id}` | viewer/editor | PUT replaces the whole variable list |
| `GET/POST /workspaces/{w}/auth-profiles` · `GET/PUT/DELETE …/{id}` | viewer/editor | DELETE returns 409 while the profile is in use |
| `GET/POST /workspaces/{w}/load-profiles` · `GET/PUT/DELETE …/{id}` | viewer/editor | |
| `GET/POST /workspaces/{w}/datasets` · `GET/DELETE …/{id}` | viewer/editor | POST is multipart: `file` (required), `name`, `format` |
| `GET /workspaces/{w}/datasets/{id}/preview?limit=` | viewer | up to 100 rows (default 20) |
| `POST /workspaces/{w}/auth-profiles/{id}/test` | editor | "Test auth": `{environmentId?}`. The worker acquires the profile's credential once (OAuth2 token or login) and returns a `DebugResult` with the exchange and `auth` steps, all secrets masked. `400` for static types. Token/login URLs go through the guard and allowlist; audited as `auth_profile.test` |
| `POST /workspaces/{w}/script/validate` | viewer | `{script}` → `{valid, issues: [{line, column, message}]}`. Syntax and import policy; nothing is run |
| `POST /workspaces/{w}/requests/{id}/script/validate` | viewer | same, for the request's own script |
| `POST /workspaces/{w}/requests/{id}/script/dry-run` | editor | `{environmentId?, request?, iterations: 1–10, send, datasetId?, datasetStrategy?, datasetOnExhausted?}` → `DebugResult` with one entry per iteration in `iterations`. `send: false` (default in the UI) sends nothing and applies no auth |
| `GET /workspaces/{w}/datasets/{id}/preview?limit=` | viewer | first rows (already listed in phase 1) |
| `POST /workspaces/{w}/requests/{id}/send` | editor | debug Send (synchronous): `{environmentId?, request?, literalBody?}`, where `request` is unsaved editor state; returns a `DebugResult`. `literalBody: true` sends a `json` or `raw` body exactly as given: `{{…}}` in it stays text (used for bodies made from a file). The URL, parameters and headers are still resolved |
| `POST /workspaces/{w}/runs` | editor | start a load test (REST, GraphQL and WebSocket requests): `{requestId, environmentId?, loadProfileId \| load}`; returns `202` and the run |
| `GET/POST /workspaces/{w}/flows` · `GET/PUT/DELETE …/{id}` | viewer/editor | automation flows (below). Items include `lastRun`. DELETE keeps the flow's past runs |
| `POST /workspaces/{w}/flows/{id}/run` | editor | run the saved flow: `{environmentId?}`; returns `202` and the run (`kind: flow`) |
| `GET /workspaces/{w}/runs?kind=load\|debug\|flow&status=&requestId=&flowId=&limit=&before=` | viewer | newest first; `nextBefore` cursor. Items include `summary` (once finished) and the `load` name/spec, but not the request snapshot |
| `GET /workspaces/{w}/runs?…&page=N&limit=` | viewer | the same list by page number (1-based, `limit` 1–100, default 50): `{items, total, page, pageSize}` |
| `GET /workspaces/{w}/runs/{runId}` | viewer | snapshots, status, exit code, and the summary once finished |
| `GET /workspaces/{w}/runs/{runId}/metrics` | viewer | per-second samples |
| `GET /workspaces/{w}/runs/{runId}/logs?after=&limit=` | viewer | captured logs (masked, bounded) |
| `GET /workspaces/{w}/runs/{runId}/steps` | viewer | flow runs: every step in order, without requests and responses |
| `GET /workspaces/{w}/runs/{runId}/steps/{nodeId}` | viewer | one step with its request, response, checks and received values (masked, bounded) |
| `POST /workspaces/{w}/runs/{runId}/abort` | editor | `202`; `409` once the run has finished |
| `DELETE /workspaces/{w}/runs/{runId}` | editor | `204`; deletes a finished run with its summary, metrics, logs and steps; `409` while it is queued or running (abort it first) |
| `POST /workspaces/{w}/runs/delete` | editor | `{ids: [...]}` (1–100) → `{deleted: n}`; all or nothing: an unknown id is `404`, an active run `409` |
| `GET /workspaces/{w}/runs/{runId}/stream` | viewer | WebSocket of `RunEvent` JSON messages (below) |
| `GET /ai/providers` | signed in | the AI providers of the chat (below), with the user's own connections |
| `PUT /ai/connections/{provider}` | signed in | connect with an API key: `{key}`, which is checked with the provider; `204` |
| `DELETE /ai/connections/{provider}` | signed in | forget the key or login: `{loggedOut}`; `false` if the provider could not be told that a login has ended |
| `POST /ai/connections/{provider}/login` | signed in | start a login: `{otherAccount?}` → `{url}`, the page to open at the provider. It leads back to the `Origin` of this request, which has to be `http://localhost`, a loopback address or https (ChatGPT: not https); otherwise `409` |
| `DELETE /ai/connections/{provider}/login` | signed in | forget a login that was started; `204` |
| `GET /ai/login/callback/{provider}` | the `state` in the address | where the page of the provider leads back to; an HTML page for the person |
| `GET /ai/connections/{provider}/models` | signed in | `[{id, name}]` that can use tools, the recommended one first; `409` if not connected |
| `GET/POST /workspaces/{w}/ai-chats` · `GET/DELETE …/{id}` | viewer | the user's own chats, newest first; other members get `404`. POST takes `{provider, model, title?}` |
| `POST /workspaces/{w}/ai-chats/{id}/messages` | viewer | `{text, open?: {type: request\|flow, id}}`; streams what the AI does |
| `POST /workspaces/{w}/ai-chats/{id}/decision` | viewer | `{callId, approve}`: whether the AI may delete what it asked for; streams how it goes on |
| `PUT /admin/workspaces/{w}/quota` | admin | `{maxVus, maxDurationSec, maxConcurrentRuns, maxRunsPerDay, maxFlowRunsPerDay?}`; leaving out `maxFlowRunsPerDay` keeps its value |
| `POST /admin/workspaces/{w}/allowlist/{id}/verify` | admin | manual verification |

## MCP server

`POST /api/mcp` (no `/v1`: the protocol has its own versions) speaks the
[Model Context Protocol](https://modelcontextprotocol.io) over streamable HTTP, without sessions. It uses the
same authentication, CORS and rate limit as the API. The tools: `list_requests`, `get_request`,
`list_environments`, `list_auth_profiles`, `create_collection`, `create_requests`, `update_request`,
`delete_requests`, `list_automation_tests`, `get_automation_test`, `create_automation_test` and
`update_automation_test` (a test is a list of steps there, D122). Each takes an optional `workspaceId`, needed only if the user has several workspaces.
None of them sends a request or runs a test. See the README for what they do and D116–D118 for why.

Every tool call is recorded (D119–D121) and can be read, not changed, over the API:

```jsonc
{
  "id": 12, "userId": 1,
  "tool": "update_request",            // as the AI called it; "unknown" if that is not a valid name
  "action": "update",                  // read, create, update, delete, unknown (no such tool)
  "status": "done",                    // started, done, unchanged, refused, failed, interrupted
  "summary": "Changed the request \"List\": headers",
  "client": "claude-code/2.1.0",       // what the AI tool calls itself; can be empty
  "durationMs": 14,                    // null until the call has ended
  "createdAt": "2026-12-26T10:00:00Z",
  "detail": {                          // only when one activity is read; empty fields are left out
    "error": "…",                      // what the AI was told, if it was refused
    "warnings": ["…"],
    "items": [{
      "type": "request",               // request, collection, flow (an automation test)
      "id": 7, "name": "List", "method": "GET", "url": "{{baseUrl}}/orders",
      "outcome": "updated",            // read, created, preview, skipped, updated, deleted
      "reason": "…",                   // why it was skipped
      // created: only after; deleted: only before. hidden: the part that differs is not shown
      "changes": [{"field": "headers", "before": "Accept: a", "after": "Accept: b", "hidden": false}]
    }],
    "shortened": true                  // values were left out, there were too many
  }
}
```

## AI chat

The chat runs in the API (`internal/aichat`): it passes the messages to the provider and runs the tools the AI
asks for. They are the tools of the MCP server above, so the AI cannot send a request or run a test, what it needs
a role for needs that role here too, and every call is in the activity log (client `Bichon chat/<model>`).

A provider can be connected with each of its `methods`. After a login was started, ask for the list again until
`login` is `null` (it has worked) or has a `problem`:

```jsonc
{
  "id": "chatgpt", "name": "ChatGPT",       // claude, chatgpt, openai, openrouter
  "methods": ["login"],                     // key, login
  "connection": null,                       // or {"provider", "method", "account", "connectedAt"}
  "account": "ada@example.test",            // who was logged in last, if that is remembered; or ""
  "login": {"waiting": true, "problem": ""} // or null
}
```

A chat:

```jsonc
{
  "id": 3, "title": "Add the user requests", "provider": "claude", "model": "claude-opus-5-6",
  "busy": false,                       // the AI is answering; another message gets 409
  "confirm": {                         // or null: the AI wants to delete this and waits for an answer
    "callId": "toolu_…",
    "items": [{"id": 7, "name": "List", "method": "GET", "url": "{{baseUrl}}/orders"}]
  },
  "entries": [
    {"seq": 1, "kind": "user", "text": "…", "createdAt": "…", "open": {"type": "request", "id": 7},
     "masked": true},                  // a token in the text was replaced by a mark and not passed on
    {"seq": 2, "kind": "assistant", "text": "…", "createdAt": "…", "notes": ["…"],
     "stop": "error",                  // why it ended early: stopped, length, refused, error, steps
     "problem": "…"},                  // with stop "error": what went wrong
    {"seq": 3, "kind": "result", "tool": "update_request", "status": "done", "text": "Changed …",
     "createdAt": "…", "activityId": 12}  // what a call did; its details are in /mcp-activities/12
  ]
}
```

**Deleting.** A call that deletes does nothing at first. The stream ends with `confirm`, and only `decision` with
`approve: true` for that `callId` runs it. Any other message counts as "no". What is shown comes from the database,
not from the AI.

**Streams** are `application/x-ndjson`: one JSON object per line with one of `entry` (a new entry of the chat),
`text` and `note` (more of the next assistant entry), `tool` (a call starts), `confirm`, and at the end `done: true`,
with `error` if the app failed. An empty object only keeps the connection open. Errors before the first line are normal
error responses. Closing the connection stops the AI after the call that is running; what it has written is kept.

## Request definition (`RequestSpec`)

```jsonc
{
  "name": "List users",
  "protocol": "rest",                    // rest | graphql | websocket
  "method": "POST",                      // REST only; GraphQL: POST (or GET via settings); WS: GET
  "url": "{{baseUrl}}/users",            // absolute http(s)/ws(s) URL, or templated
  "queryParams": [{"key": "page", "value": "{{page}}", "enabled": true}],
  "headers": [{"key": "X-Trace", "value": "{{$uuid}}", "enabled": true}],
  "cookies": [],
  "bodyType": "json",                    // none | json | raw | form_urlencoded | multipart | binary (base64)
  "body": "{\"name\": \"{{name}}\"}",
  "form": [{"key": "f", "type": "file", "fileName": "a.png", "contentBase64": "...", "enabled": true}],
  "graphql": {"query": "...", "variables": "{}", "operationName": ""},
  "ws": {"subprotocols": [], "sessionMode": "steps", "steps": [{"type": "send", "payloadType": "json", "payload": "{}"}]},
  "checks": [{"type": "status_in", "statuses": [200]}],  // status_range, response_time_lt, body_contains, jsonpath_equals, graphql_no_errors
  "settings": {"timeoutMs": 30000, "followRedirects": true, "maxRedirects": 10, "graphqlMethod": "POST"},
  "insecureSkipTlsVerify": false,
  "authMode": "inherit",                 // inherit | none | profile
  "authProfileId": null,
  "hooksScript": null,                   // null = inherit from the nearest collection
  "fileScript": null                     // REST only: {"language": "python" | "javascript", "source": "..."}
}
```

`fileScript` turns the rows of an uploaded file into request bodies ("From file" in the UI). The server
only stores it: it runs in the user's browser, and the server never sees the file. Each body it makes is sent
with `POST …/requests/{id}/send`. Run snapshots leave the script out.

## Auth profiles

`{name, type, config, secrets}`. `config` holds only the non-secret settings for the type. In
`secrets`, a string sets a value, `null` deletes it, and an absent key keeps it.

| Type | config | secrets |
| --- | --- | --- |
| `none` | — | — |
| `bearer` | `prefix` (Bearer), `headerName` (Authorization) | `token`* |
| `basic`, `digest` | `username`* | `password`* |
| `api_key` | `in` (header\|query), `name`* | `value`* |
| `oauth2_client_credentials` | `tokenUrl`*, `clientId`*, `scope`, `audience`, `clientAuth` (body\|basic), `extraParams` (up to 20 `{key, value, enabled}` form fields sent with the grant, not with a refresh; not secret; names the profile sets itself are refused) | `clientSecret`* |
| `oauth2_password` | the above, plus `username`* | `password`*, `clientSecret` |
| `login_flow` | `request{method,url,headers,bodyType,body}`, `extract{from: json\|header\|cookie, path\|name}`, `apply{as: bearer\|header\|cookie, name, prefix}`, `scope` (once\|per-vu), `ttlSeconds` | any names; referenced as `{{$auth.<name>}}` |
| `cookie_session` | `login?` (same shape as `request` above) | any names |

\* required

**How each type authenticates** (engine behavior):

| Type | Behavior |
| --- | --- |
| `bearer`, `basic`, `api_key` | static header or query parameter |
| `digest` | k6 answers the 401 challenge (MD5, `qop=auth`); the challenge hop is not counted as a failed request |
| `oauth2_client_credentials`, `oauth2_password` | token fetched once in k6's `setup()` and shared; each VU refreshes it itself shortly before it expires (20 % of its lifetime, at most 30 s), using the refresh token when there is one and falling back to the full grant when that is refused. Client authentication in the form body or as HTTP Basic |
| `login_flow` | the login request runs with `{{$auth.<secret>}}` templates; the credential is extracted from the JSON body, a header or a cookie and applied as a bearer token, a header or a cookie. Scope `once` logs in a single time in `setup()`, `per-vu` once per VU; `ttlSeconds` > 0 logs in again after that many seconds |
| `cookie_session` | optional login per VU; the VU's cookie jar is kept across iterations (k6 normally clears it every iteration) |

For every acquired credential a `401` response triggers one re-acquisition and one retry of the
request (that first `401` is not counted as a failed request). A failed acquisition fails the run
at setup, or the iteration if it happens later.

## Load profiles

`{name, kind: load|stress|spike|soak|custom, spec, thresholds}`.

**`spec.executor`** decides which fields are used:

| Executor | Fields |
| --- | --- |
| `constant-vus` | `vus`, `durationSec` |
| `ramping-vus` | `startVus`, `stages[{durationSec, target}]` |
| `constant-arrival-rate` | `rate`, `timeUnitSec`, `durationSec`, `preAllocatedVus`, `maxVus` |
| `ramping-arrival-rate` | `startRate`, `timeUnitSec`, `stages`, `preAllocatedVus`, `maxVus` |
| `per-vu-iterations` · `shared-iterations` | `vus`, `iterations`, `maxDurationSec` |

Every spec also takes `thinkTime{minMs, maxMs}` and `gracefulStopSec`. Fields that don't belong to
the chosen executor are dropped on save.

**Thresholds** look like `{metric, stat, op, value, abortOnFail}`. For example
`{"metric": "http_req_duration", "stat": "p(95)", "op": "<", "value": 500}` becomes the k6
expression `p(95)<500`.

## Automation flows

A flow runs saved requests one after another and can pass values from one response into a later
request. REST and GraphQL requests are supported.

```jsonc
{
  "name": "Case smoke test",
  "nodes": [   // boxes, at most 50; the same request may be used by several
    {"id": "n1", "requestId": 12, "x": 0, "y": 0},
    {"id": "n2", "requestId": 15, "x": 320, "y": 0,
     "disabled": false,        // left out of runs
     "onFailure": "stop",      // or "continue": what happens to the later steps when this one fails
     "delayMs": 0,             // wait before the step (at most 300000)
     "retries": 0,             // extra attempts while it fails (at most 10)
     "retryDelayMs": 1000}
  ],
  "edges": [   // lines, at most 200: target runs after source
    {"id": "e1", "source": "n1", "target": "n2",
     "mappings": [{"from": "body", "path": "$.data[0].id", "to": "query", "name": "caseId"}]}
  ]
}
```

- **Order.** A box runs after every box with a line into it, one at a time. When several could run
  next, the upper one goes first, then the left one. Lines that form a loop are refused.
- **`mappings`** pass values along a line. An empty list only sets the order.

  | `from` | `path` |
  | --- | --- |
  | `body` | JSONPath into the JSON response, for example `$.data[0].id` |
  | `header` · `cookie` | the response header's or cookie's name |
  | `status` | unused; the value is the status code |

  | `to` | `name` |
  | --- | --- |
  | `query` · `header` | the parameter or header to set; it replaces one with the same name |
  | `body` | a field of a JSON or form body, or a GraphQL variable: `userId`, `user.id` or `$.items[0].id` |
  | `variable` | usable as `{{name}}` in the target and every later step, including the URL path |

  `"unverified": true` marks a value that an AI chose without having seen a response (D123). It changes nothing
  about a run; the page of the test asks the person to check it.

  JSON types are kept when a value goes into a JSON body. Received values are inserted as they are:
  `{{templates}}` inside a response are not resolved.
- **A step passes** when all its checks pass (without checks: a 2xx status). A value that is missing
  from the response, or a `{{variable}}` without a value, fails the step before anything is sent.
- **Saving** checks that every request belongs to the workspace. Boxes whose request was deleted later
  can still be saved, but not run.
- **Running** makes the same checks as other runs for every step (target guard, allowlist, script).
  Flow runs share `maxConcurrentRuns` with load tests, have their own daily limit
  (`maxFlowRunsPerDay`), and may take at most `maxDurationSec` in total.

**Steps** are `{seq, nodeId, name, method, status, httpStatus, attempts, durationMs, error}`. A step's
`status` is `pending`, `running`, `passed`, `failed` or `skipped`. `httpStatus` is `null` when nothing was
sent, and `0` when no response was received (a timeout, or a run that ended first: the request may have
reached the server). The detail adds `request`, `response`,
`checks` and `auth` as in `DebugResult` below, plus `inputs`: the values the step received. A flow
run's `steps` field counts them: `{total, passed, failed, skipped}`.

## Runs

A run's `id` is a ULID. Statuses: `queued`, `running`, `passed` (k6 exit 0), `failed` (thresholds
crossed, exit 99, or a flow step failed), `aborted`, `error`. Every start checks, in order:

1. Validation. Only REST requests can run in this phase. All auth types are supported (see below).
2. The target guard: the host is resolved, and private or metadata addresses are blocked unless
   `ALLOW_PRIVATE_TARGETS`. The same check applies to the token or login URL of the request's auth
   profile.
3. The allowlist, when required (also for token and login URLs).
4. Workspace quotas: peak VUs, duration, concurrent runs, runs per day.

The URL's scheme and host may only use non-secret environment variables, because the target must
be known before the run starts.

**`DebugResult`**

```jsonc
{
  "runId": "01J…", "status": "passed", "durationMs": 230,
  "request":  { "method": "POST", "url": "http://…/echo?x=1", "headers": {"Authorization": ["Bearer ***"]}, "body": "…", "bodyTruncated": false },
  "response": { "status": 200, "proto": "HTTP/1.1", "headers": {…}, "body": "…", "bodyBytes": 512, "bodyTruncated": false,
                "timings": {"duration": 1.2, "waiting": 0.9, …}, "error": "", "errorCode": 0 },
  "checks":   [{"name": "status is 2xx", "passed": true}],
  "iterations": [{"iteration": 0, "request": {…}, "response": null, "checks": [], "auth": [], "warnings": []}],  // dry runs and multi-iteration debug
  "auth":     [{"step": "oauth2 client_credentials", "method": "POST", "url": "http://…/oauth/token",
                "status": 200, "ok": true, "expiresInSec": 3600}],   // how credentials were obtained; never the credential
  "logs": [], "warnings": ["unresolved variable {{nope}}"], "error": ""
}
```

Secret values are masked as `***` in every field, including the URL-encoded, base64 and Basic-auth
forms. Text bodies are cut at `MAX_DEBUG_BODY_BYTES` (256 KiB). A binary body (an image, a PDF, a Word
file, ...) is returned whole up to `MAX_DEBUG_BINARY_BYTES` (4 MiB) as base64, with
`bodyEncoding: "base64"` and `bodyMime`: the type the bytes announce. The declared `Content-Type` is
used when it is specific; when it is missing or `application/octet-stream`, the type is sniffed from
the first bytes (PDF, PNG, JPEG, GIF, WebP, gzip, and the Office formats).

**Stream messages** (`RunEvent`):

- `{"type": "status", "run": Run}`: sent on connect, on every status change, and as the final
  message (which includes the summary).
- `{"type": "metrics", "samples": [MetricSample, …]}`: the stored history on connect, then each
  new second.
- `{"type": "steps", "steps": [step, …]}`: flow runs only. All steps on connect and at the end, and a
  step's new state whenever it changes.

`MetricSample` is
`{t, vus, requests, failed, rps, avgMs, p95Ms, errorRate, checksPassed, checksFailed, dataSent, dataReceived, statusCodes}`.
The server closes the socket with a normal closure once the run finishes.
