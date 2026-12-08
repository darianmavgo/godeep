#!/usr/bin/env bash
set -euo pipefail

export PATH="$HOME/go/bin:$PATH"

if ! command -v air >/dev/null 2>&1; then
  echo "air not found; installing github.com/air-verse/air@latest..."
  go install github.com/air-verse/air@latest
fi

# Start the macOS clipboard bridge (pbcopy/pbpaste <-> godeep) in the background
# if nothing is already listening on :5641.
if ! lsof -iTCP:5641 -sTCP:LISTEN >/dev/null 2>&1; then
  go run ./cmd/godeep clipd >/dev/null 2>&1 &
  CLIPD_PID=$!
  trap 'kill "$CLIPD_PID" 2>/dev/null || true' EXIT
fi

exec air "$@"
