#!/usr/bin/env bash
# Runs the API, worker and Vite dev server side by side with prefixed output.
# Started by `make dev` after the infrastructure is up and binaries are built.
# Ctrl-C stops everything; if any process exits, the others are stopped too.
# Compatible with macOS's bash 3.2 (no `wait -n`).
set -euo pipefail
cd "$(dirname "$0")/.."

if [[ -f .env ]]; then
  set -a
  # shellcheck disable=SC1091
  . ./.env
  set +a
fi

pids=""

# start NAME COLOR CMD... — run CMD in the background, prefixing each output line.
start() {
  local name="$1" color="$2"
  shift 2
  local prefix
  prefix="$(printf '\033[%sm%-7s|\033[0m ' "$color" "$name")"
  "$@" </dev/null > >(awk -v p="$prefix" '{ print p $0; fflush() }') 2>&1 &
  pids="$pids $!"
}

stopping=0
stop() {
  [[ $stopping == 1 ]] && return
  stopping=1
  for pid in $pids; do
    kill -TERM "$pid" 2>/dev/null || true
  done
  for pid in $pids; do
    wait "$pid" 2>/dev/null || true
  done
}
trap 'stop; exit 130' INT
trap 'stop; exit 143' TERM
trap stop EXIT

start api 34 ./bin/api
start worker 35 ./bin/worker
start web 32 bash -c 'cd apps/web && exec ./node_modules/.bin/vite'

printf '\n  web:    http://localhost:5173\n  api:    http://%s\n  testbed: http://127.0.0.1:%s\n\n' \
  "${HTTP_ADDR:-127.0.0.1:8088}" "${TESTBED_PORT:-8090}"

while :; do
  for pid in $pids; do
    if ! kill -0 "$pid" 2>/dev/null; then
      echo "dev: a process (pid $pid) exited; stopping the others" >&2
      exit 1
    fi
  done
  sleep 1
done
