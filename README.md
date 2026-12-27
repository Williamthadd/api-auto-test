# Bichon Test

Design API requests Postman-style (REST, GraphQL, WebSocket), connect them into **automation tests** that
run in order and pass values along, **send the rows of a spreadsheet** as JSON bodies, and run **load,
stress, spike and soak tests** against them with [k6](https://k6.io). An **AI chat** creates and changes requests and automation
tests for you, and an AI such as Claude Code can do the same **from your other projects** over MCP. Self-hostable: a Go API and worker, a React UI, MySQL and Redis.

> Status: **phase 8 (hardening and docs)**. All phases of [docs/PROMPT.md](docs/PROMPT.md) §10 have
> a working core. The list of what is **not** built yet is at the end of this file.

## Run everything in Docker

The only prerequisite is Docker with Compose v2.20+ (Docker Desktop is enough). No Go, Node.js or
make. From the repository root:

```sh
docker compose up -d --build
```

The first build takes a few minutes. Then open <http://localhost:5173>. This runs MySQL, Redis, the
testbed, the migrations, the API, the worker (with k6) and the web UI, all bound to 127.0.0.1.

| To | Do |
| --- | --- |
| Stop, keeping the data | `docker compose down` (or stop the `aat` group in Docker Desktop) |
| Start again | `docker compose up -d` |
| Apply code changes (`git pull`) | `docker compose up -d --build` |
| See logs | `docker compose logs -f api worker` |
| Delete all data | `docker compose down -v` (cannot be undone) |

The containers restart by themselves when Docker starts, unless you stopped them. To have the app
ready after a reboot, let Docker Desktop start at login (Settings → General).

- **Targets on your own computer:** `http://localhost:PORT` and `http://127.0.0.1:PORT` reach your
  computer, not the worker container, so URLs work as they do with `make dev`. The testbed stays at
  `http://127.0.0.1:8090`. On Linux the service must listen on more than loopback.
- **API:** same origin as the UI, `http://localhost:5173/api/v1/…` (port 8088 is not published).
- **Settings:** `.env` in the repository root is optional and used if present (`WEB_PORT`, limits,
  passwords, …).
- **Encryption key:** `APP_ENCRYPTION_KEY` from `.env` wins. Without one, a key is generated into the
  `aat_app-secrets` volume. Keep whichever you use: stored secrets are unreadable with another key,
  also when switching between Docker and `make dev`.
- **Data** is shared with `make dev` (same MySQL volume). Do not run both at once: first
  `docker compose stop web api worker`.

The login-less dev mode is used, so keep this on your own machine (see [Security](#security)).

## Quick start for development (about 10 minutes, mostly downloads)

Prerequisites: Go 1.27+, Node.js 24+ (see `apps/web/.nvmrc`), Docker with Compose v2, GNU make and bash.

```sh
make dev
```

`make dev` creates `.env` from `.env.example` and generates a local `APP_ENCRYPTION_KEY` (never
printed), installs web dependencies, starts MySQL, Redis and the testbed in Docker, applies the
migrations, builds the Go binaries and the pinned, unmodified k6 into `./bin`, and runs the API,
worker and web server together. Ctrl-C stops them all.

Open <http://localhost:5173>. Dev mode signs you in as a local user who owns "Dev Workspace".

### First run in the UI

1. ⚙ next to the environment picker: create an environment with `baseUrl = http://127.0.0.1:8090`
   (the testbed). Add a secret variable too if you like; it is shown masked and never sent back.
2. In the sidebar: **New folder**, then ⋯ → **New request**.
3. Set the URL to `{{baseUrl}}/items` and press **Send** (Ctrl/⌘+Enter). Save with Ctrl/⌘+S.
4. Open **Load test**, pick a preset and **Start load test**. The live dashboard opens; finished
   runs stay under **Runs**, also after a reload.

The testbed (`testbed/README.md`) is a target for every feature: REST methods, all auth types
(bearer, basic, digest, API key, OAuth2, login flows, cookie sessions), GraphQL and WebSocket.

### Query parameters

The URL bar shows the full URL, including the enabled rows of **Params**
(`{{baseUrl}}/echo?page=1&limit=10`). Editing either one updates the other. Unticking a row removes it
from the URL but keeps it in the table.

### Import a cURL command

Instead of filling in a request field by field, paste a cURL command, for example from your
browser's developer tools (Network tab → right-click a request → *Copy as cURL*) or from API
documentation:

- **New request:** **Import** in the sidebar, paste the command, check the preview, choose the
  folder and press **Import**. The request opens.
- **Into a folder:** ⋯ on the folder → **Import cURL…** (the folder is preselected).
- **Replace a request:** ⋯ on the request → **Replace with cURL…**. The command's method, URL,
  headers, cookies, body and options replace the request's and are saved; its name, folder,
  checks, auth and scripts stay.
- **Existing request:** paste the command into its URL bar. The method, URL, headers, cookies, body
  and options replace the current ones as unsaved changes; the name, checks, auth choice and
  scripts stay. Save to keep it.

Both the bash and the Windows (cmd) forms are understood, including `-X`, `-H`, `-d`/`--data-*`,
`--json`, `-F`, `-u`, `-b`, `-G`, `-k`, `-L`, `-m` and `--max-redirs`. What cannot be imported (files
such as `-d @body.json`, proxies, client certificates) is listed as a warning. Credentials in the
command (an `Authorization` header, cookies) are stored as plain text in the request, and the import
says so: move them to an auth profile or a secret environment variable to keep them encrypted.

### Auto-Auth: log in automatically

Instead of pasting a Bearer token into every request, let the request log in by itself:

1. Open the request's **Auth** tab. Under **Auto-Auth**, press **New client…**.
2. Paste the login (token) call as cURL, for example the OAuth2 / Keycloak token request with
   `client_id`, `grant_type=password`, `username` and `password`, and press **Fill in from cURL**,
   or fill in the token URL, client ID, username and password yourself. Other form fields the
   login needs go under **Other login parameters**. Press **Create client**.
3. The request now uses that client. Every **Send** and every load test asks the token URL for
   an access token and adds `Authorization: Bearer <access_token>`; the token is refreshed when
   it expires. Use **Test auth** to try the login.

For other requests, just pick the client from the **Auto-Auth client** list. To give a whole
folder Auto-Auth, set the client on the folder (⋯ → **Folder auth…**) and leave its requests on
*Off* (they inherit it). The password and client secret are stored encrypted and never shown
again; the token itself is never saved in a request or shown in the output (it appears as `***`).
If a request still has a Bearer header you pasted by hand, its **Headers** tab offers to remove
it, since Auto-Auth replaces it anyway.

### Copy a request as cURL

**cURL** in the request header (or ⋯ → **Copy as cURL** in the sidebar) shows the request, with
any unsaved changes, as a bash command, with a **Copy** button. `{{variables}}` are kept as
written, so the command can be pasted into another request here (see above) or run elsewhere
after replacing them. Credentials from an auth profile are not included: its secrets never leave
the server, and the dialog says so. WebSocket requests cannot be copied.

### Send data from a spreadsheet

A POST, PUT or PATCH request can take its body from an Excel (`.xlsx`) or CSV file. A script of yours, in Python
or JavaScript, turns the rows into JSON; each item it returns is sent as one request. Open the request and
press **From file** at the top.

1. **File.** Choose the file or drop it on the page. Pick the sheet, and the header row if it is not the
   first one. The table shows what the script will get.
2. **Script.** Write `transform(rows, ctx)`, or start from an example made for your columns. **Generate
   requests** (Ctrl/⌘+Enter) runs it. Nothing is sent yet.
3. **Requests.** Look at the JSON of each request, then send them all or one by one.

```python
def transform(rows, ctx):
    items = []
    for row in rows:
        if not row["email"]:
            ctx.skip(f"row {row['_row']}", "no email")   # shown in the list of skipped rows
            continue
        items.append({"label": row["email"], "body": {"email": row["email"], "date": row["date"].date().isoformat()}})
    return items          # one request per item; [] sends nothing
```

- **`rows`** has one dict (JavaScript: object) per row, with the column names as keys, and `_row`, the row
  number in the spreadsheet. In Python, Excel cells have the types that openpyxl gives: a date is a
  `datetime`, a time is a `time`, an empty cell is `None`. In JavaScript, dates and times are text
  (`2026-11-16`, `08:00:00`). In a CSV file every cell is text.
- **One request with all rows:** return one item whose `body` is a list.
- **What is sent:** the URL, parameters, headers, auth and checks of the request, with the new body.
  `{{…}}` in the file stays text, so a cell can never pull in a secret.
- **Before many requests are sent**, a dialog shows the real address and the environment. They go one after
  another, and stop at the first failure unless you change that. **Send the remaining …** continues; what
  the server accepted is not sent again, also after you generate the requests again. A request that got no
  answer may have arrived, so it is only sent again when you choose it.
- **Privacy:** the file and the script stay in your browser. The script cannot reach the network, your
  files or this app. The JSON bodies are sent through the API server and, like every Send, kept in the run
  history. The script is saved with the request (press **Save**); the file is not.
- **Limits:** 10 MB, 50,000 rows and 1,000 requests per file, 60 seconds for the script, and 1 MB per
  body (`MAX_STORED_BODY_BYTES`).

Not possible: packages outside Python's standard library, such as pandas; the old `.xls` format; and
workbooks with a password.

### Request tabs

Right-click a tab (or press the context-menu key on it) for **Close**, **Close others**, **Close
tabs to the right** and **Close all**. Unsaved changes in the tabs being closed are discarded only
after one confirmation.

### The same through the API

```sh
API=http://127.0.0.1:8088/api/v1/workspaces/1; J='Content-Type: application/json'
ENV=$(curl -s -H "$J" -X POST $API/environments -d '{"name":"local","variables":[{"key":"baseUrl","value":"http://127.0.0.1:8090","isSecret":false}]}' | jq .id)
COL=$(curl -s -H "$J" -X POST $API/collections -d '{"name":"Testbed"}' | jq .id)
REQ=$(curl -s -H "$J" -X POST $API/requests -d "{\"collectionId\":$COL,\"name\":\"items\",\"url\":\"{{baseUrl}}/items\"}" | jq .id)
curl -s -H "$J" -X POST $API/requests/$REQ/send -d "{\"environmentId\":$ENV}" | jq .response.status
curl -s -H "$J" -X POST $API/runs -d "{\"requestId\":$REQ,\"environmentId\":$ENV,\"load\":{\"name\":\"try\",\"kind\":\"load\",\"spec\":{\"executor\":\"constant-vus\",\"vus\":5,\"durationSec\":10,\"thinkTime\":{\"minMs\":0,\"maxMs\":0}},\"thresholds\":[]}}" | jq .id
```

The full API is in [docs/api.md](docs/api.md).

## Let the AI chat do it

**✦ AI chat** at the top right opens a chat beside the page. Tell it what to create, change or delete:

- *"Add these routes to a new collection named Orders: GET /orders, POST /orders with an example body"*
- *"Add a page parameter to this request"* (it knows which request or automation test is open)
- *"Create an automation test that logs in and then loads the profile with the token"*

To start, choose a provider in the panel and connect it:

| Provider | How to connect |
| --- | --- |
| Claude | An API key from the [Claude Console](https://platform.claude.com/settings/keys). A Claude Pro or Max subscription cannot be used here: Anthropic does not allow it for other apps |
| ChatGPT | **Continue with ChatGPT**: log in and allow the app to use your plan. It works only on the computer that runs the app. **Manage usage** below the chat shows what it uses |
| OpenAI | An API key from the [OpenAI Platform](https://platform.openai.com/api-keys), paid by use. A ChatGPT plan does not include it |
| OpenRouter | **Log in with OpenRouter**, or an API key from [OpenRouter](https://openrouter.ai/keys). It has models of many companies, paid from your credits there. The login creates a key in your OpenRouter account that stays there until you delete it |

Keys and logins are stored encrypted and never shown again. You can connect several providers and choose the model for each new chat.
**Disconnect** in the panel deletes the key or login.

- **It asks before it deletes.** A box in the chat lists the requests with **Delete** and **Keep**. The server
  deletes nothing without that click, whatever the AI says.
- **It cannot send requests or run tests**, just like an AI over MCP: the same tools, rules and limits as in
  the next section apply. Everything it does is also listed under **AI activity**.
- **You see each change** with the values before and after, right in the chat. If you have unsaved edits in the
  same request, it says so.
- **Values taken from a response are a guess**, because the AI has not seen one. The page of the automation test
  lists them; check them on the first run.
- **What the provider gets:** your messages, and what the AI reads with its tools: names, URLs, parameters and
  bodies of the saved requests. Known credentials are replaced by `[[hidden]]` first, in your messages too. A
  secret in a field with a harmless name can still be seen.
- You can close the panel while the AI works. Closing the page stops it.

## Let an AI in another project manage requests (MCP)

Bichon Test has an MCP server, so that Claude Code (or another AI tool that supports MCP) can add, change
and delete saved requests, and create automation tests, while you work in a different project. This app only has to be running.
**Step-by-step guide with prompts to copy: [docs/mcp.md](docs/mcp.md).**

Register it once, for all your projects:

```sh
claude mcp add --transport http --scope user bichon-test http://localhost:5173/api/mcp
```

Without the `claude` command, or for one project only, put this into a file named `.mcp.json` in the root of
the other project:

```json
{ "mcpServers": { "bichon-test": { "type": "http", "url": "http://localhost:5173/api/mcp" } } }
```

Start a new Claude Code session there and ask, for example: *"Add all routes of this project to Bichon Test,
in a collection named Orders API. Show me a preview first."* The requests are saved at once, and appear in
the app when you return to its window.

| The AI can | The AI cannot |
| --- | --- |
| List collections, requests, environments and auth profiles | Send a request, or start a load or automation test |
| Create collections; add up to 100 requests per call | Delete collections; change environments or auth profiles |
| Change requests, field by field | See or change scripts |
| Delete requests, by id and name | Delete a request that an automation test uses |
| Create and change automation tests | Run or delete them |

- **No duplicates.** A request is not added if the workspace already has one with the same method and address.
  `/orders/{{id}}`, `/orders/:id` and `/orders/42` count as the same address, and `{{baseUrl}}` is compared
  with its values in your environments. If you want a second request for the same address, with other
  parameters, body or auth, say so: the AI then has to name the existing one. An exact copy is never added.
- **No passwords.** For an auth profile the AI sees only id, name and type. Credentials inside requests and
  variables (an `Authorization` header, the password of a login form, `?api_key=`) are shown as `[[hidden]]`
  and stay as they are when the AI changes something else. They are found by the name of the field and by
  known patterns, so a secret in a field with a harmless name can still be seen.
- **No sending.** The MCP server has no function for it. An AI that may run commands on your computer could
  still call an API with `curl`, as it could without Bichon Test. It is told not to; to be sure, do not
  approve such commands.
- **Unsaved changes win.** If you have unsaved changes in a request that the AI changed, saving yours
  replaces the AI's.
- **You can see everything it did.** The page **AI activity** lists every call through the MCP server: what was
  read, added, changed (with the values before and after) and deleted, and what was refused. It updates by
  itself, and passwords are hidden there too.

The MCP server has no login of its own: like the rest of the app, it is for your own computer only.

## Automation tests

An automation test sends several saved requests one after the other and shows which ones work. Open
**Automation** in the top bar and create one.

1. **Choose requests.** Drag them from the sidebar onto the canvas, or press **+ Add request**. The
   same request may be used more than once. Dragging a folder adds all of its requests, already
   connected in order. REST and GraphQL requests can be steps; WebSocket requests cannot yet.
2. **Connect them.** Drag from the dot on the right of a box to the next box. The numbers on the boxes
   show the order: a box runs after every box with a line to it, and of several that could be next, the
   upper one goes first. Steps run one at a time. A line that would close a loop is refused.
3. **Pass values (optional).** Click a line, press **+ Add value** and choose what to take from the
   first response (a field of the JSON body, a header, a cookie or the status code) and where to put it
   in the next request (a parameter, a header, a body field or a `{{variable}}`). **Choose…** shows a
   real response, so you can click the value. A line without values only sets the order.
4. **Run** (Ctrl/⌘+Enter). This saves the test first. The boxes turn green or red while it runs, and the
   results below show the status, the time, and what was sent and received per step.

Example: *List items* → *Item detail*, whose URL is `{{baseUrl}}/items/{{itemId}}`. On the line, take
`$.items[0].id` from the JSON body and set the variable `itemId`.

- **When does a step pass?** When all checks of its request pass, or with a 2xx status if it has none.
- **When a step fails**, the steps after it are skipped. Click a box to change that, to add a wait or
  retries, or to leave the step out of runs. A step whose value is missing from the earlier response
  fails with that reason, and its request is not sent.
- **Steps that may change data:** before a run with POST, PUT, PATCH or DELETE requests or GraphQL
  mutations, a dialog lists them together with the environment. Check that environment: the
  requests are really sent.
- **Saved requests never change.** Passed values count for that run only. A run uses the saved version of
  each request, and tells you when one has unsaved changes.
- **History** next to the results keeps past runs with their times, responses included (large bodies are
  cut). They are also listed under **Runs** with *Kind: Automation tests*, where they can be deleted; nothing
  deletes them automatically.
- **Hidden values:** secrets, and fields that look like credentials (`token`, `session…`, `password`),
  are stored and shown as `***`. They are still passed on correctly.
- **Limits:** 50 steps per test, 500 runs a day per workspace (`maxFlowRunsPerDay`), and the
  workspace's maximum duration for a whole run. If one step skips TLS verification, the whole run does.

Not possible yet: conditions on lines, repeating a test for rows of a dataset, steps in parallel, and
running a test on a schedule or as a load test.

## Load tests

1. Open a request and choose **Load test** (next to **Request** in the request header).
2. Pick a preset, adjust any field, and press **Start load test**. The live dashboard opens; finished
   runs stay under **Runs**.

The presets fit the default workspace quota (100 virtual users, 10 minutes), so they start without
changes:

| Preset | Shape | Use it to |
| --- | --- | --- |
| **Load** | Ramp to 10 VUs over 30 s, hold for 60 s, ramp down over 15 s | Check that normal expected traffic meets your thresholds |
| **Stress** | Step up 20 → 50 → 100 VUs, holding each step, then ramp down | Find where response times or errors start to degrade |
| **Spike** | 2 VUs, jump to 100 for 30 s, back to 2 | See how the target copes with a sudden burst and recovers |
| **Soak** | 10 VUs for 10 min, with 0.5–1.5 s think time between iterations | Reveal slow leaks (memory, connections, expiring tokens) that short runs miss. Raise the duration if your quota allows |
| **Custom** | 5 VUs for 30 s | Start point for a shape of your own |

Every preset can be changed:

- **Executor:** *Constant VUs* (a fixed number of virtual users for a duration), *Ramping VUs
  (stages)* (VUs move linearly to each stage's target), or *Constant arrival rate* (a fixed number of
  iterations per time unit, adding VUs as needed).
- **Thresholds:** a run fails when one is broken. The defaults are p95 `http_req_duration` under
  500 ms and `http_req_failed` rate under 1%. Turn on *abort on fail* to stop a run as soon as a
  threshold breaks.
- **Think time:** a random pause between iterations, to imitate a user reading between requests.
- **Graceful stop:** how long running iterations may finish after the test ends.

You can run several load tests at the same time: up to 5 per workspace by default
(`maxConcurrentRuns`), on the same request or on different ones. Start each one from its request; every
run has its own live dashboard, and all of them are listed under **Runs**. One worker executes 5 at
once (`WORKER_LOAD_SLOTS`); past that, runs wait in the queue. Together they add up on the target and
on the machine running k6, so size them accordingly.

**Runs** lists every load test (and, with *Kind*, automation tests and debug sends), newest first, a page
at a time: choose 20, 50 or 100 per page, move with « ‹ › » or type a page number. Editors can
delete finished runs with their results and logs, one at a time (**Delete** on the row) or several
at once (tick them, then **Delete selected**). A queued or running run cannot be deleted: abort it
first. Deleting cannot be undone.

A run over the workspace quota (VUs, duration, concurrent runs, runs per day) is rejected, and the
error names the limit that was hit. Quotas are stored per workspace (`workspace_quotas`). Runs can also be started
through the API (see the example above and [docs/api.md](docs/api.md)).

## Architecture

```
  browser ──HTTP/WebSocket──▶ API (Gin) ──SQL──▶ MySQL 8
   (React)                      │   │
                                │   └──queue, pub/sub, debug results──▶ Redis
                                │
                    guard + allowlist + quotas (checked before anything is queued)
                                │
                                ▼
                         worker (Go) ──spawns──▶ k6 (unmodified, separate process)
                                │                  │  runs k6/engine/*.js
                                │                  │  reads config.json, hooks.js, dataset.json
                                │                  ▼
                                └◀── JSON metrics, console lines, summary ──  target services
```

- **Runs:** the MySQL `runs` table is the source of truth; the Redis queue carries ids only. The
  worker claims a run atomically, writes an isolated run directory, executes k6, aggregates
  per-second metrics and persists them. Abort and heartbeats keep the state honest.
- **Engine:** the fixed scripts in `k6/engine/` read everything from `config.json`. User code
  (hooks) is never interpolated into JavaScript; it is written verbatim, parsed and policy-checked
  first, and cannot use `open()` or `require()`.
- **Secrets:** AES-256-GCM at rest; reach k6 only as environment variables; masked in every output.
- Details: [docs/architecture.md](docs/architecture.md), decisions: [docs/decisions.md](docs/decisions.md),
  threat model: [docs/security.md](docs/security.md).

Repository layout: `apps/api` (Go: `cmd/api`, `cmd/worker`, `cmd/migrate`, `cmd/admin`,
`internal/...`), `apps/web` (React), `k6/engine` (k6 scripts), `testbed` (test target),
`deploy` (Compose), `docs`.

## Commands

| Command | What it does |
| --- | --- |
| `make dev` | Everything above, then the dev servers |
| `make test` | Go unit tests (race), engine tests (Node), web tests (Vitest) |
| `make test-integration` | Also MySQL, Redis and end-to-end k6 runs against the testbed |
| `make lint` | golangci-lint, ESLint, Prettier, TypeScript, sqlc check |
| `make migrate-up` / `migrate-down` / `migrate-version` | Schema migrations |
| `make gen-key` / `key-status` / `rotate-keys` | Encryption key management (see docs/security.md) |
| `make infra-down` / `infra-reset` | Stop the containers / also delete the local data |

## Configuration

Environment variables only, documented in `.env.example`. The important ones:
`ALLOW_PRIVATE_TARGETS` (true in dev, false in production), `REQUIRE_TARGET_ALLOWLIST`,
`RUNS_DISABLED` (kill switch), `APP_ENCRYPTION_KEY` (keep it: losing it makes stored secrets
unreadable), `K6_BIN` (defaults to the pinned `./bin/k6`).

## What is not built yet

These are real gaps, not planned polish. Each is recorded in `docs/decisions.md` (D91):

- A Docker or Kubernetes runner. The `Runner` interface is ready for it, but the local runner has
  **no CPU or memory limits** and k6 runs as the worker's user.
- OIDC authentication (`AUTH_MODE=oidc` is refused); only the dev user works.
- A retention job for `run_metrics`, `run_steps`, `audit_logs` and `mcp_activities`.
- Postman v2.1 import, collection export, HTML report export, and comparing two runs.
- DNS and HTTP-file allowlist verification (manual verification by an admin works).
- WebSocket and GraphQL subscriptions, and WebSocket charts on the live dashboard (WebSocket
  runs report their expect checks and latency threshold, not live charts).
- Introspection autocomplete for GraphQL.
- A shared rate limiter: the per-user limit is in memory, so it applies per API instance.
- Screenshots (the UI is described above instead).

## Security

Read [docs/security.md](docs/security.md) before exposing the API anywhere. In short: the target
guard refuses private and metadata addresses unless you allow them, production requires a verified
allowlist, quotas are enforced before anything is queued, secrets are write-only, and hook scripts
run inside k6 without file or module access. The default development setup is for your own machine
only; it binds to 127.0.0.1.

## Licenses

k6 is AGPL-3.0 and runs unmodified as a separate process. Dependencies and their licenses are in
[docs/licenses.md](docs/licenses.md). The project's own license has not been chosen yet.
