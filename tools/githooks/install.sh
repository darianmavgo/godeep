#!/bin/sh
# Configure this repository's git hooks and sqldiff SQLite diff/merge drivers.
#
# Run once per clone (or after a fresh checkout):
#   make hooks
#   # or: tools/githooks/install.sh
#
# Requires sqldiff and sqlite3 on PATH. On macOS Homebrew's sqlite is keg-only:
#   brew install sqlite
#   export PATH="$(brew --prefix sqlite)/bin:$PATH"
# On many Linux distros the sqlite3 package ships sqlite3 but not sqldiff; build
# tool/sqldiff.c from the SQLite source release against -lsqlite3, or install a
# package that provides /usr/bin/sqldiff.
set -eu
top="$(git rev-parse --show-toplevel)"
cd "$top"

# Prefer Homebrew's keg-only sqlite (provides sqldiff) when present.
if command -v brew >/dev/null 2>&1; then
	brew_sqlite="$(brew --prefix sqlite 2>/dev/null || true)"
	if [ -n "$brew_sqlite" ] && [ -x "$brew_sqlite/bin/sqldiff" ]; then
		PATH="$brew_sqlite/bin:$PATH"
		export PATH
	fi
fi

missing=0
for bin in sqldiff sqlite3; do
	if ! command -v "$bin" >/dev/null 2>&1; then
		echo "githooks/install: missing '$bin' in PATH" >&2
		missing=1
	fi
done
if [ "$missing" -ne 0 ]; then
	echo "githooks/install: install sqldiff + sqlite3, then re-run make hooks" >&2
	echo "  macOS: brew install sqlite && export PATH=\"\$(brew --prefix sqlite)/bin:\$PATH\"" >&2
	echo "  Linux: distro sqlite3 often omits sqldiff; compile SQLite's tool/sqldiff.c with -lsqlite3" >&2
	exit 1
fi

git config core.hooksPath tools/githooks

git config merge.sqlite.name "SQLite 3-way row merge using sqldiff"
git config merge.sqlite.driver "tools/sqlite-merge.sh %O %A %B %P"

git config diff.sqlite.command "tools/sqlite-diff.sh"

echo "godeep git hooks and sqldiff diff/merge drivers installed:"
echo "  core.hooksPath       = $(git config --get core.hooksPath)"
echo "  merge.sqlite.driver  = $(git config --get merge.sqlite.driver)"
echo "  diff.sqlite.command  = $(git config --get diff.sqlite.command)"
echo "  sqldiff              = $(command -v sqldiff)"
echo "  sqlite3              = $(command -v sqlite3)"
echo
echo "Diffs:  git diff docs/progress.db"
echo "Merges: git merge uses tools/sqlite-merge.sh for *.db / *.sqlite (see .gitattributes)"
