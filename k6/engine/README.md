# k6 engine

The fixed k6 scripts that execute every run and every debug Send. They arrive in phase 2:
`main.js`, `protocols/`, `auth.js`, `helpers.js`, `vars.js`.

Contract (see [docs/architecture.md](../../docs/architecture.md)):

- The worker **copies** these files into an isolated per-run directory next to a generated
  `config.json` (non-secret run data), an optional `hooks.js` (the user's script, verbatim, as its own
  module) and dataset files.
- These files are never string-interpolated with user input. All templating (`{{var}}`) happens at
  runtime in `vars.js`.
- Secrets reach the engine only through `AAT_SECRET_<NAME>` environment variables.
- Only k6 built-in modules are used. No runtime network imports (no `jslib.k6.io`).
