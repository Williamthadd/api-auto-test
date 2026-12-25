# k6 engine

The fixed k6 scripts that execute every run and every debug Send. The worker copies them
**verbatim** into an isolated per-run directory, next to:

- `config.json`: non-secret run data (request with `{{templates}}` intact, auth type and
  non-secret config, non-secret variables, k6 `options`), plus the _names_ of the
  `AAT_SECRET_*` environment variables that hold secrets
- `hooks.js`: the user's hooks module (phase 5), or an empty stub. Flow runs have one per step
  instead, in `step-N/hooks.js`

| File                | Role                                                                                                                                                     | Runtime  |
| ------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------- | -------- |
| `main.js`           | entry point: options from config, one request per iteration, checks, think time, `handleSummary` → `summary.json`                                        | k6       |
| `flow.js`           | entry point of automation flows: runs the steps once, in order, passes values between them and reports every step as it happens                          | k6       |
| `passing.js`        | reads values from a response and sets them in a request (query, header, JSON path, form field), keeping 64-bit integers exact                            | portable |
| `vars.js`           | `{{var}}` resolution (hook vars → dataset → env → secrets) and the built-ins `$uuid`, `$timestamp`, `$randomInt(a,b)`, …                                 | portable |
| `random.js`         | random helpers                                                                                                                                           | portable |
| `jsonpath.js`       | `$.a[0]['b']` subset, deep equality                                                                                                                      | portable |
| `checks.js`         | request checks (default: status is 2xx)                                                                                                                  | portable |
| `request.js`        | URL, query, header, cookie and form building                                                                                                             | portable |
| `sandbox.js`        | first import of both entry points: removes `open()` and `require()` from user code (the engine keeps `readFile`)                                                 | k6       |
| `scripting.js`      | runs the hooks (`setup`, `beforeRequest`, `afterResponse`): builds `ctx`, validates overrides, located errors                                            | portable |
| `helpers.js`        | `ctx.helpers` (uuid, random, now, sleep, base64, sha256, hmac) with injected k6 modules                                                                  | portable |
| `dataset.js`        | row selection for the four strategies                                                                                                                    | portable |
| `errloc.js`         | error messages with the line in `hooks.js`                                                                                                               | portable |
| `auth.js`           | static auth (none, bearer, basic, api_key, digest) and the per-VU runtime for OAuth2, login flows and cookie sessions: acquire, refresh, retry after 401 | k6       |
| `tokens.js`         | OAuth2 request/response parsing, expiry and refresh timing, credential extraction and application                                                        | portable |
| `mask.js`           | masks credentials that only exist at run time; finds and scrubs token-like fields for display                                                            | portable |
| `protocols/rest.js` | HTTP via `k6/http`                                                                                                                                       | k6       |
| `debug.js`          | `__AAT_DEBUG__ {json}` lines for debug sends (the worker masks secrets and truncates)                                                                    | k6       |

Rules:

- Never generate or interpolate JS from user input. Everything flows through `config.json`.
- Use only k6 built-in modules. No network imports (`jslib.k6.io`).
- Keep the portable modules free of k6 imports. They're tested with `make test-engine`
  (`node --test test/`). The k6-specific parts are covered by the end-to-end tests in
  `apps/api/internal/e2e`.
- Values are substituted verbatim (no JSON escaping). Unresolved templates stay literal and are
  reported as warnings in debug sends.
