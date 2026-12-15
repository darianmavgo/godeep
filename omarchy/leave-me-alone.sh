#!/usr/bin/env bash
# Pause Omarchy's screensaver, lock, and sleep for a while.
# Ctrl+C puts idle back the way it was.
set -euo pipefail

MINUTES="${1:-60}"
if [[ ! "$MINUTES" =~ ^[1-9][0-9]*$ ]]; then
  echo "usage: leave-me-alone [minutes]" >&2
  exit 1
fi

STATE_FILE="${XDG_STATE_HOME:-$HOME/.local/state}/omarchy/indicators/stay-awake"
ALREADY_AWAKE=0
[[ -f "$STATE_FILE" ]] && ALREADY_AWAKE=1

cleanup() {
  if [[ "$ALREADY_AWAKE" -eq 0 ]]; then
    omarchy toggle idle allow-idle >/dev/null || true
    echo "Restored idle/lock behavior."
  else
    echo "Stay-awake was already on; left it that way."
  fi
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

if [[ "$ALREADY_AWAKE" -eq 0 ]]; then
  omarchy toggle idle stay-awake >/dev/null
fi

echo "Screensaver, lock screen, and sleep disabled for ${MINUTES}m (Ctrl+C to re-enable early)."
# Wait in the shell so a signal runs the trap now. A foreground sleep would
# hold the signal until it exited, and a Ctrl+C that reached only this shell
# would leave stay-awake on.
systemd-inhibit \
  --what=idle:sleep \
  --who="leave-me-alone" \
  --why="User requested no screensaver or lock for ${MINUTES}m" \
  --mode=block \
  sleep "$((MINUTES * 60))" &
inhibit_pid=$!
trap 'kill "$inhibit_pid" 2>/dev/null || true; exit 130' INT
trap 'kill "$inhibit_pid" 2>/dev/null || true; exit 143' TERM
wait "$inhibit_pid" || true
