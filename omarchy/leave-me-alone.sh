#!/usr/bin/env bash
set -euo pipefail

MINUTES="${1:-60}"
SECONDS_TO_WAIT=$((MINUTES * 60))

HYPRIDLE_WAS_RUNNING=0
if pgrep -x hypridle >/dev/null 2>&1; then
  HYPRIDLE_WAS_RUNNING=1
  pkill -x hypridle
fi

cleanup() {
  if [[ "$HYPRIDLE_WAS_RUNNING" -eq 1 ]] && ! pgrep -x hypridle >/dev/null 2>&1; then
    nohup hypridle >/dev/null 2>&1 &
    disown
  fi
  echo "Restored idle/lock behavior."
}
trap cleanup EXIT INT TERM

echo "Screensaver, lock screen, and sleep disabled for ${MINUTES}m (Ctrl+C to re-enable early)."
systemd-inhibit \
  --what=idle:sleep \
  --who="stay-awake" \
  --why="User requested no screensaver or lock for ${MINUTES}m" \
  --mode=block \
  sleep "$SECONDS_TO_WAIT"
