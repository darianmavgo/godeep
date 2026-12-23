#!/bin/sh
# The progress log (docs/TargetMyMacProgress.log and its parts) is frozen
# since 2026-12-09; progress is the table in docs/progress.db:
#
#   go run ./cmd/godeep godev progress set DRIVER CAPABILITY --native "YYYY-MM-DD HH:MM" --notes "..."
#   go run ./cmd/godeep godev progress commit
#
# What's left here is the hook's check that no part was edited:
#
#   tools/progress-log.sh --check [REV] [--staged]
#
# The work is done in Go: cmd/godev progress.go and internal/progress.
cd "$(dirname "$0")/.." || exit 1
exec go run ./cmd/godeep godev progress "$@"
