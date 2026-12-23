#!/bin/sh
# Entry point of the app image.
#
# APP_ENCRYPTION_KEY from the environment (.env) always wins. Without one, the
# `setup` command generates a key once into a volume and every service reads it
# from there, so `docker compose up` works on a fresh clone. The key is never
# printed.
set -eu
key_file=/var/lib/aat/encryption.key

if [ "${1:-}" = "setup" ]; then
  if [ -z "${APP_ENCRYPTION_KEY:-}" ] && [ ! -s "$key_file" ]; then
    (umask 077 && admin gen-key > "$key_file.tmp" && mv "$key_file.tmp" "$key_file")
    echo "setup: generated an encryption key in the app-secrets volume"
  fi
  exec migrate up
fi

if [ -z "${APP_ENCRYPTION_KEY:-}" ] && [ -s "$key_file" ]; then
  APP_ENCRYPTION_KEY="$(cat "$key_file")"
  export APP_ENCRYPTION_KEY
fi
exec "$@"
