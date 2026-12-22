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
# On Windows: winget install SQLite.SQLite (sqldiff + sqlite3 via WinGet Links),
# and Git for Windows. Drivers are wrapped with `sh` because Windows cannot
# CreateProcess a .sh shebang (and quoted bash paths with spaces break spawn).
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
	echo "  Windows: winget install SQLite.SQLite  # adds sqldiff + sqlite3 to PATH" >&2
	exit 1
fi

# On Windows, Git cannot CreateProcess a .sh shebang. Wrap with `sh` (no
# spaces in the argv0). Quoted "C:/Program Files/Git/bin/bash.exe" fails:
# git splits on the space ("cannot spawn C:/Program"). Git for Windows
# resolves bare `sh` when spawning merge/diff drivers even if sh is not on PATH.
needs_sh_wrap=0
case "$(uname -s 2>/dev/null || echo unknown)" in
MINGW*|MSYS*|CYGWIN*) needs_sh_wrap=1 ;;
esac

if [ "$needs_sh_wrap" -eq 1 ]; then
	# Prefer a real Git sh over the WindowsApps WSL stub named bash.
	if [ ! -x "/c/Program Files/Git/bin/bash.exe" ] && \
		[ ! -x "/usr/bin/sh" ] && \
		! command -v sh >/dev/null 2>&1; then
		echo "githooks/install: Git for Windows sh not found (needed to run .sh diff/merge drivers)" >&2
		exit 1
	fi
	merge_driver="sh tools/sqlite-merge.sh %O %A %B %P"
	diff_command="sh tools/sqlite-diff.sh"
else
	merge_driver="tools/sqlite-merge.sh %O %A %B %P"
	diff_command="tools/sqlite-diff.sh"
fi

# Hooks path: leave Cursor's agent-hooks dispatcher alone when it owns
# core.hooksPath, and install thin wrappers into the original hooks dir it
# dispatches to (.git/hooks). Otherwise point core.hooksPath at tools/githooks.
current_hooks="$(git config --get core.hooksPath || true)"
hooks_note=""
case "$current_hooks" in
*agent-hooks*|*cursor*)
	orig=""
	if [ -f "$current_hooks/.cursor-original-hooks-path" ]; then
		orig="$(tr -d '\r\n' < "$current_hooks/.cursor-original-hooks-path")"
	fi
	if [ -z "$orig" ]; then
		orig="$(git rev-parse --git-path hooks)"
	fi
	mkdir -p "$orig"
	for hook in pre-commit post-merge; do
		# Thin wrapper so Cursor's dispatcher still runs godeep hooks.
		{
			echo '#!/bin/sh'
			echo 'top="$(git rev-parse --show-toplevel)"'
			echo "exec \"\$top/tools/githooks/$hook\" \"\$@\""
		} >"$orig/$hook"
		chmod +x "$orig/$hook" 2>/dev/null || true
	done
	hooks_note="core.hooksPath left as Cursor agent-hooks; wrappers in $orig"
	;;
*)
	git config core.hooksPath tools/githooks
	hooks_note="core.hooksPath = tools/githooks"
	;;
esac

git config merge.sqlite.name "SQLite 3-way row merge using sqldiff"
git config merge.sqlite.driver "$merge_driver"
git config diff.sqlite.command "$diff_command"

echo "godeep git hooks and sqldiff diff/merge drivers installed:"
echo "  $hooks_note"
echo "  merge.sqlite.driver  = $(git config --get merge.sqlite.driver)"
echo "  diff.sqlite.command  = $(git config --get diff.sqlite.command)"
echo "  sqldiff              = $(command -v sqldiff)"
echo "  sqlite3              = $(command -v sqlite3)"
echo
echo "Diffs:  git diff docs/progress.db"
echo "Merges: git merge uses tools/sqlite-merge.sh for *.db / *.sqlite (see .gitattributes)"
