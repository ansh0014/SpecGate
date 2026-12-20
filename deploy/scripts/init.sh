#!/usr/bin/env bash
set -euo pipefail

docker swarm init || true

create_secret() {
  local name="$1"
  local value="${!2:-}"
  if [ -z "$value" ]; then
    echo "Missing env var $2 for secret $name" >&2
    exit 1
  fi
  if ! docker secret inspect "$name" >/dev/null 2>&1; then
    printf "%s" "$value" | docker secret create "$name" -
    echo "Created secret: $name"
  fi
}

create_secret specgate_hmac_secret SPECGATE_HMAC_SECRET
create_secret postgres_password POSTGRES_PASSWORD
create_secret postgres_dsn DATABASE_URL
create_secret embedding_api_key EMBEDDING_API_KEY
