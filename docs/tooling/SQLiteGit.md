# SQLite in git: `docs/progress.db` (and other `*.db`)

Progress and a few other inventories live as real SQLite files in the tree (`docs/progress.db`, `docs/mac/hardware.db`, …). Git would otherwise treat them as opaque binaries: useless diffs and hard merge conflicts when two agents update different rows.

## One-time setup

```sh
make hooks   # == tools/githooks/install.sh
```

That sets:

| Config | Value |
|---|---|
| `core.hooksPath` | `tools/githooks` (or left alone if Cursor agent-hooks already owns it; wrappers go in `.git/hooks`) |
| `merge.sqlite.driver` | `tools/sqlite-merge.sh %O %A %B %P` (on Windows: `sh tools/sqlite-merge.sh …`) |
| `diff.sqlite.command` | `tools/sqlite-diff.sh` (on Windows: `sh tools/sqlite-diff.sh`) |

`.gitattributes` marks `*.db` / `*.sqlite` as `-text diff=sqlite merge=sqlite`.

### `sqldiff` on PATH

| Host | How |
|---|---|
| macOS | `brew install sqlite`, then `export PATH="$(brew --prefix sqlite)/bin:$PATH"` (Homebrew's sqlite is keg-only and is what ships `sqldiff`) |
| Linux | Distro `sqlite3` packages often ship only `sqlite3` + a `sqldiff` man page. Build SQLite's `tool/sqldiff.c` against `-lsqlite3` and put the binary on PATH |
| Windows | `winget install SQLite.SQLite` (adds `sqldiff` + `sqlite3` via WinGet Links). Needs [Git for Windows](https://git-scm.com/download/win) so `make hooks` can wrap the `.sh` drivers with bash — Windows cannot `CreateProcess` a shebang script |

`make hooks` refuses to install if `sqldiff` or `sqlite3` is missing (or if Git Bash is missing on Windows).

## Diff

```sh
git diff docs/progress.db
```

Uses `sqldiff --primarykey` so you see `INSERT` / `UPDATE` / `DELETE` by primary key instead of a binary blob.

## Merge

When both sides change a `.db`, git runs `tools/sqlite-merge.sh`:

1. Fast-path if one side matches the ancestor.
2. Otherwise apply `sqldiff --primarykey --transaction BASE THEIRS` onto a copy of OURS.
3. The progress log (`events` in progress.db) is merged by what an event says, not by its `id`, which can differ between the two sides: every event is kept once, duplicates from earlier merges go, and one that either side committed is committed.
4. `PRAGMA integrity_check` must return `ok`.

True conflicts (same primary key, incompatible column values that SQLite rejects) still fail the merge with the SQL error; resolve those by hand or with `godev progress set`.

After a clean merge that touches `docs/progress.db`, the `post-merge` hook regenerates `docs/Progress.md`.

## Tests

```sh
go test ./tools/sqlitemerge/   # real git 3-way merge of two bots on a copy of progress.db
```

## In godeep's shell

`git merge` and `git pull` there merge three ways without other programs (`apps/sh/gitmerge.go`): text with `internal/merge3`, databases with `internal/sqlmerge`, which applies theirs' row changes to ours by the same rules as the script. Where both sides changed one value it keeps theirs and prints the row. It does not run the `post-merge` hook, and it does not follow renames: a file renamed on one side and edited on the other is a conflict.

## Manual merge without the driver

If hooks were never installed and git left a binary conflict on `docs/progress.db`:

```sh
make hooks
git checkout --ours docs/progress.db          # or --theirs, then apply the other side
# Or run the driver by hand with the three stages git left in the index:
tools/sqlite-merge.sh :1:docs/progress.db docs/progress.db :3:docs/progress.db docs/progress.db
go run ./cmd/godeep godev progress md
git add docs/progress.db docs/Progress.md
```

Prefer redoing the merge after `make hooks` so git invokes the driver itself.
