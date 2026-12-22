#!/usr/bin/env bash
# Git external diff driver for SQLite databases (*.db, *.sqlite) using sqldiff.
#
# Installed via .gitattributes (`*.db -text diff=sqlite`) and git config:
#   git config diff.sqlite.command "tools/sqlite-diff.sh"
#
# Git calls this with seven arguments (GIT_EXTERNAL_DIFF):
#   $1 path
#   $2 old-file
#   $3 old-hex
#   $4 old-mode
#   $5 new-file
#   $6 new-hex
#   $7 new-mode
#
# Prints a human-readable SQL diff of row changes (primary-key aware).

set -euo pipefail

PATH_IN_REPO="${1:-}"
OLD="${2:-/dev/null}"
NEW="${5:-/dev/null}"

need_bin() {
	if ! command -v "$1" >/dev/null 2>&1; then
		echo "sqlite-diff ($PATH_IN_REPO): missing required tool '$1' in PATH" >&2
		echo "  macOS: brew install sqlite && export PATH=\"\$(brew --prefix sqlite)/bin:\$PATH\"" >&2
		echo "  Linux: see tools/githooks/install.sh (sqldiff is often missing from distro sqlite3 packages)" >&2
		exit 1
	fi
}

need_bin sqldiff
need_bin sqlite3

echo "diff --git a/$PATH_IN_REPO b/$PATH_IN_REPO"

# Added: show a SQL dump of the new database.
if [ ! -f "$OLD" ] || [ "$OLD" = "/dev/null" ]; then
	echo "--- /dev/null"
	echo "+++ b/$PATH_IN_REPO"
	sqlite3 "$NEW" .dump
	exit 0
fi

# Deleted: show a SQL dump of the old database as removals.
if [ ! -f "$NEW" ] || [ "$NEW" = "/dev/null" ]; then
	echo "--- a/$PATH_IN_REPO"
	echo "+++ /dev/null"
	sqlite3 "$OLD" .dump | sed 's/^/-/'
	exit 0
fi

if cmp -s "$OLD" "$NEW"; then
	exit 0
fi

echo "--- a/$PATH_IN_REPO"
echo "+++ b/$PATH_IN_REPO"
# sqldiff exits 0 even when there are differences; it only fails on errors.
sqldiff --primarykey "$OLD" "$NEW"
