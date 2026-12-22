#!/usr/bin/env bash
# Git custom merge driver for SQLite databases (*.db, *.sqlite) using sqldiff.
#
# Installed by `make hooks` (tools/githooks/install.sh) with .gitattributes
# (`*.db -text diff=sqlite merge=sqlite`) and git config:
#   git config merge.sqlite.name "SQLite 3-way row merge using sqldiff"
#   git config merge.sqlite.driver "tools/sqlite-merge.sh %O %A %B %P"
# Needs sqldiff + sqlite3 on PATH (macOS: brew install sqlite; see docs/tooling/SQLiteGit.md).
#
# Arguments from Git:
#   $1 (%O) = ancestor (base)
#   $2 (%A) = ours (output must be written here on success)
#   $3 (%B) = theirs
#   $4 (%P) = repo path (optional, e.g. docs/progress.db)

set -euo pipefail

BASE="$1"
OURS="$2"
THEIRS="$3"
DBPATH="${4:-sqlite.db}"

for bin in sqldiff sqlite3; do
	if ! command -v "$bin" >/dev/null 2>&1; then
		echo "sqlite-merge ($DBPATH): missing required tool '$bin' in PATH" >&2
		echo "  run: make hooks   # after putting sqldiff on PATH; docs/tooling/SQLiteGit.md" >&2
		exit 1
	fi
done

# Fast paths when one side is unchanged relative to base.
if cmp -s "$BASE" "$THEIRS"; then
	exit 0
fi
if cmp -s "$BASE" "$OURS"; then
	cp "$THEIRS" "$OURS"
	exit 0
fi

TMP="$(mktemp -d "${TMPDIR:-/tmp}/sqlite-merge.XXXXXX")"
trap 'rm -rf "$TMP"' EXIT

DIFF_SQL="$TMP/theirs.sql"
MERGED="$TMP/merged.db"

cp "$OURS" "$MERGED"

# Produce primary-keyed SQL diff transforming BASE -> THEIRS.
if ! sqldiff --primarykey --transaction "$BASE" "$THEIRS" >"$DIFF_SQL"; then
	echo "sqlite-merge ($DBPATH): sqldiff failed" >&2
	exit 1
fi

# Empty SQL diff means no logical database changes in THEIRS.
if [ ! -s "$DIFF_SQL" ]; then
	exit 0
fi

# In append-only event log tables (such as docs/progress.db's `events` table),
# two bots branching from the same commit both allocate the same next integer
# primary key (`id`). Rewrite `INSERT INTO events(id,...) VALUES(<num>,` to
# `VALUES(NULL,` so SQLite allocates the next free id cleanly without colliding.
if grep -q '^INSERT INTO events(id,' "$DIFF_SQL"; then
	sed -E 's/^(INSERT INTO events\(id,[^)]*\) VALUES\()[0-9]+,/\1NULL,/' "$DIFF_SQL" >"$TMP/theirs.rewritten.sql"
	mv "$TMP/theirs.rewritten.sql" "$DIFF_SQL"
fi

if ! sqlite3 -bail "$MERGED" <"$DIFF_SQL" 2>"$TMP/err.txt"; then
	echo "sqlite-merge ($DBPATH): merge conflict applying sqldiff:" >&2
	cat "$TMP/err.txt" >&2
	exit 1
fi

CHECK="$(sqlite3 "$MERGED" "PRAGMA integrity_check;")"
if [ "$CHECK" != "ok" ]; then
	echo "sqlite-merge ($DBPATH): integrity_check failed: $CHECK" >&2
	exit 1
fi

mv "$MERGED" "$OURS"
exit 0
