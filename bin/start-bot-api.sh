#!/usr/bin/env bash
# Starts the local Telegram Bot API server on port 8081.
# The api_id and api_hash come from ~/.config/squeak/botapi.env.
set -eu

ENV_FILE="$HOME/.config/squeak/botapi.env"

if [ ! -f "$ENV_FILE" ]; then
  echo "botapi.env: API_ID and API_HASH must be set" >&2
  echo "missing file: $ENV_FILE" >&2
  exit 1
fi

set -a
# shellcheck source=/dev/null
. "$ENV_FILE"
set +a

if [ -z "${API_ID:-}" ] || [ -z "${API_HASH:-}" ]; then
  echo "botapi.env: API_ID and API_HASH must be set" >&2
  echo "fill both values in $ENV_FILE, then start again" >&2
  exit 1
fi

DATA_DIR="$HOME/.local/share/telegram-bot-api"
mkdir -p "$DATA_DIR"

exec "$HOME/bin/telegram-bot-api" \
  --local \
  --api-id="$API_ID" \
  --api-hash="$API_HASH" \
  --http-port=8081 \
  --http-ip-address=127.0.0.1 \
  --dir="$DATA_DIR"
