#!/bin/sh
# Append an entry to the progress log of the native-Mac work:
# docs/TargetMyMacProgress.log, then .2.log, .3.log ... (parts).
#
#   tools/progress-log.sh "one-line entry"
#   tools/progress-log.sh <<'END'        a multi-line entry from stdin
#   ...
#   END
#   tools/progress-log.sh --check [REV] [--staged]   every part only grew since REV
#
# The log is append-only: entries are never edited (append a correction),
# parts never renamed or deleted; tools/githooks/pre-commit runs --check.
# The work is done in Go: cmd/godev progress.go (PROGRESS_LOG_LIMIT: part size).
cd "$(dirname "$0")/.." || exit 1
exec go run ./cmd/godeep godev progress "$@"
