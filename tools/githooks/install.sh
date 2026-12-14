#!/bin/sh
# Configure this repository's git hooks and sqldiff SQLite merge driver.
set -eu
top="$(git rev-parse --show-toplevel)"
cd "$top"

git config core.hooksPath tools/githooks
git config merge.sqlite.name "SQLite 3-way row merge using sqldiff"
git config merge.sqlite.driver "tools/sqlite-merge.sh %O %A %B %P"

echo "godeep git hooks and sqldiff merge driver installed:"
echo "  core.hooksPath       = $(git config --get core.hooksPath)"
echo "  merge.sqlite.driver  = $(git config --get merge.sqlite.driver)"
