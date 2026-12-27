# Third-party licenses

## k6 (AGPL-3.0)

[k6](https://github.com/grafana/k6) is licensed under the GNU Affero General Public License v3.0.
Bichon Test uses k6 only as an **unmodified, separately installed binary** that the worker runs as
a child process. k6 source is not linked, vendored, patched or bundled. The fixed engine scripts in
`k6/engine/` are this project's own JavaScript, executed by k6 as input.

For development and CI, `make tools` builds k6 v1.8.2 from the unmodified upstream module
(`go install go.k6.io/k6@v1.8.2`) into `./bin`. That binary is not committed. If a future container
image ships k6, it must ship the unmodified upstream binary together with its license and a pointer
to its source. Do not distribute a modified k6.

Other dependencies added in phase 2: coder/websocket (ISC) and oklog/ulid (Apache-2.0).

## Runtime dependencies (summary)

| Component | License |
| --- | --- |
| Gin, gin-contrib/cors | MIT |
| go-sql-driver/mysql | MPL-2.0 |
| redis/go-redis | BSD-2-Clause |
| golang-migrate | MIT |
| React, TanStack Query, Zustand, Tailwind CSS, Vite | MIT |

## Development infrastructure (not distributed)

MySQL Community Server (GPL-2.0) and Redis 8 (RSALv2 / SSPLv1 / AGPLv3) run as upstream container
images for local development and CI only.

The project's own license has not been chosen yet. That is the repository owner's decision.

## Phase 3–8 dependencies

| Component | License | Used by |
| --- | --- | --- |
| react-router | MIT | web routing |
| Recharts | MIT | live charts |
| Monaco editor (monaco-editor) | MIT | script editor (bundled, no CDN) |
| React Flow (@xyflow/react) | MIT | automation canvas |
| Pyodide (includes CPython, PSF-2.0) | MPL-2.0 | Python file scripts in the browser; unmodified files from the npm package |
| fflate | MIT | unzipping .xlsx files in the browser |
| esbuild (Go package `github.com/evanw/esbuild`) | MIT | parsing hooks scripts before they run |
| modelcontextprotocol/go-sdk | Apache-2.0 (older parts MIT) | MCP server in the API |
| anthropics/anthropic-sdk-go | Apache-2.0 (older parts MIT) | AI chat with Claude, in the API |
| coder/websocket | ISC | API and testbed WebSocket support |
