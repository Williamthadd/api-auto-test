#!/usr/bin/env bash
# Runs a command with the repo-root .env exported into its environment.
# The working directory is left unchanged.
# Usage: scripts/with-env.sh <command> [args...]
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
if [[ -f "$root/.env" ]]; then
  set -a
  # shellcheck disable=SC1091
  . "$root/.env"
  set +a
fi
exec "$@"
