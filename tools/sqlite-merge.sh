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

# Git names its files .merge_file_*, which newer sqlite3 programs take for a
# dot command.
case "$BASE" in .*) BASE="./$BASE" ;; esac
case "$OURS" in .*) OURS="./$OURS" ;; esac
case "$THEIRS" in .*) THEIRS="./$THEIRS" ;; esac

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

# The progress log (docs/progress.db's `events`) is merged by what an event
# says, not by its id: both sides number their new events alike, and one that
# came by way of an earlier merge has another id there. sqldiff then sees the
# databases without that table. internal/sqlmerge (godeep's own git) does the
# same.
EVENTS=1
for db in "$BASE" "$OURS" "$THEIRS"; do
	n="$(sqlite3 "$db" "SELECT count(*) FROM pragma_table_info('events') WHERE name IN ('id','at','agent','driver','capability','field','value','committed');" | tr -d '\r')"
	[ "$n" = 8 ] || EVENTS=0
done
if [ "$EVENTS" = 1 ]; then
	cp "$BASE" "$TMP/base.db"
	cp "$THEIRS" "$TMP/theirs.db"
	# From inside $TMP: SQL in a Windows sqlite3 can't name /tmp/... paths.
	(cd "$TMP" && for side in base theirs; do
		cp "$side.db" "$side.events.db"
		sqlite3 -bail "$side.db" "DROP VIEW IF EXISTS pending; DROP TABLE events;"
	done)
	BASE="$TMP/base.db"
	THEIRS="$TMP/theirs.db"
fi

# Produce primary-keyed SQL diff transforming BASE -> THEIRS.
if ! sqldiff --primarykey --transaction "$BASE" "$THEIRS" >"$DIFF_SQL"; then
	echo "sqlite-merge ($DBPATH): sqldiff failed" >&2
	exit 1
fi

if ! sqlite3 -bail "$MERGED" <"$DIFF_SQL" 2>"$TMP/err.txt"; then
	echo "sqlite-merge ($DBPATH): merge conflict applying sqldiff:" >&2
	cat "$TMP/err.txt" >&2
	exit 1
fi

if [ "$EVENTS" = 1 ]; then
	same() { echo "$1.at = $2.at AND $1.agent = $2.agent AND $1.driver = $2.driver AND $1.capability = $2.capability AND $1.field = $2.field AND $1.value = $2.value"; }
	cat >"$TMP/events.sql" <<EOF
ATTACH 'base.events.db' AS b;
ATTACH 'theirs.events.db' AS t;
BEGIN;
-- committed on any side is committed
UPDATE main.events AS o SET committed = coalesce(
	(SELECT max(d.committed) FROM main.events d WHERE $(same d o)),
	(SELECT max(d.committed) FROM t.events d WHERE $(same d o)))
WHERE o.committed IS NULL;
-- duplicates that earlier merges made
DELETE FROM main.events WHERE id NOT IN
	(SELECT min(id) FROM main.events GROUP BY at, agent, driver, capability, field, value);
-- deleted by theirs
DELETE FROM main.events AS o WHERE EXISTS (SELECT 1 FROM b.events d WHERE $(same d o))
	AND NOT EXISTS (SELECT 1 FROM t.events d WHERE $(same d o));
-- added by theirs
INSERT INTO main.events (at, agent, driver, capability, field, value, committed)
	SELECT at, agent, driver, capability, field, value, max(committed) FROM t.events AS n
	WHERE NOT EXISTS (SELECT 1 FROM main.events d WHERE $(same d n))
		AND NOT EXISTS (SELECT 1 FROM b.events d WHERE $(same d n))
	GROUP BY at, agent, driver, capability, field, value ORDER BY min(id);
COMMIT;
EOF
	if ! (cd "$TMP" && sqlite3 -bail merged.db <events.sql) 2>"$TMP/err.txt"; then
		echo "sqlite-merge ($DBPATH): merging the events failed:" >&2
		cat "$TMP/err.txt" >&2
		exit 1
	fi
fi

CHECK="$(sqlite3 "$MERGED" "PRAGMA integrity_check;")"
if [ "$CHECK" != "ok" ]; then
	echo "sqlite-merge ($DBPATH): integrity_check failed: $CHECK" >&2
	exit 1
fi

mv "$MERGED" "$OURS"
exit 0
