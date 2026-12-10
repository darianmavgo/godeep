---
name: one-app
description: >-
  godeep's one-app rule: every app is a godeep program with the same name and
  behaviour on every target (bare metal, Parallels, hosted on macOS, Windows,
  Linux); there are no "hosted apps"; all app logic and all state live in
  godeep and its one godeep.db; the native UIs (mac-app, windows-app,
  linux-app, ios-app) only render what godeep publishes and send back what
  the user does. Use when adding or renaming a command or app, when touching
  build-tagged (`godeep` / `!godeep`) files in apps/, when changing any
  native UI, when anything wants to remember state, or when auditing for
  violations. Applies to Claude, Grok and Gemini alike.
---

# One app, one name, one database

godeep is the app. The hosted binary (`godeep-hosted`, `godeep --tray`) is
godeep running on another board (`board/hosted`), not a second product. The
native windows are views onto it.

## The rules

1. **One name everywhere.** A program (`prog.Register`) or shell builtin
   (`apps/sh` `builtins[...]`) has the same name, usage and meaning on every
   target. Never register a name under `//go:build !godeep` only, or only
   under `godeep`, and never give one command two names. Where a target
   can't do the work, the command still exists there and says why (see
   `apps/gocmd/gocmd_host.go`, `apps/sh/buildcmd_godeep.go`).
2. **No hosted apps.** Nothing is an app "for the hosted build". Build tags
   in `apps/` may only swap the *implementation* of one step (how the hosts
   file is found, where the host's `go` is), behind one shared command file.
   Platform code proper belongs in `board/*`.
3. **All logic in godeep.** Parsing, validation, planning, presets,
   snippets, help text, page lists, completion, escape handling: Go, in
   godeep, once. A native UI never re-implements them in Swift, C#, C++ or
   QML.
4. **All state in godeep.db** (`pkg/settings`, CLAUDE.md "Everything kept
   between boots goes in SQLite"). A native UI keeps **nothing** between
   launches: no SQLite of its own, no UserDefaults / `@AppStorage`, no
   QSettings, no registry, no files under LocalAppData / Application
   Support / `~/.config`, no plist, JSON or txt. If it must survive a
   restart, godeep stores it (a namespace via `settings.set`, or a new
   `pkg/hostipc` method) and the UI asks for it. There is no per-OS
   database: not one for macOS, one for Windows 11, one for Linux. A value
   that differs by platform goes in `settings_for` with its target, inside
   the one godeep.db.
5. **The native UI contract.** A native UI knows only two things:
   - what godeep publishes for its components (`pkg/hostipc`
     `protocol.go`, `pkg/uilink`: catalog, pages, tables, telemetry,
     dmesg, tty streams), and
   - what the user did, which it sends back as calls (`exec.run`,
     `tty.open`, `focus.action`, `settings.set`, ...).
   Anything else it knows is a violation.
6. **Pages are godeep's views.** A new or rewritten page is a view in
   godeep (`pkg/uiview`, registered in `kernel/hostipc_views.go`, its
   templates in `kernel/views/<view>.xaml|.qml|.swiftui`, written with
   `xaml/template`, `qml/template`, `swiftui/template`, html/template's
   API with contextual escaping). The UI hosts it with its one generic
   view host (`GoDeepView`: `linux-app/src/viewhost.cpp`,
   `windows-app/.../Controls/GoDeepView.cs`, `mac-app/.../DocView.swift`
   + `GoDeepKit/ViewDoc.swift`) over `ui.view` (the document once, then
   patches to components by id: objectName, x:Name, `.id("…")`) and
   `ui.input` (id, event, value). The view's `Input` decides what a click
   means. Focus is the first; never add page logic to a host
   (`docs/os/NativeViews.md`).
7. **Only godeep opens godeep.db** (and kernel.db, its live tables): the
   daemon and its own subcommands (`godev`, `focus-root`, …). A UI, a
   script or another tool goes through `pkg/hostipc` or a shell command.
8. **The one exception:** how to reach godeep before there is a connection
   (the daemon launcher's binary search, iOS's embedded/remote address).
   Keep it minimal and say so in a comment.

## Checking a change

Run these from the repo root; every hit outside the allowed spots is a
violation to delete (or move into godeep), not to justify.

```sh
# native-side state
grep -rn "UserDefaults\|@AppStorage\|QSettings\|LocalApplicationData\|ApplicationData\|Registry\.\|sqlite3_\|Microsoft.Data.Sqlite\|QSqlDatabase\|import SQLite\|GRDB" \
  mac-app/Sources ios-app/Sources windows-app/src linux-app/src
# names registered on one target only
grep -ln '^//go:build.*godeep' apps -r | xargs grep -n 'prog.Register\|builtins\["'
# native-side logic that has a Go twin: compare against docs/os/NativeUIDuplication.md
```

For each command in a `_host.go` / `_godeep.go` pair, check that the other
side registers the same name. After a change, `go vet ./apps/...` and the
bare-metal build (`make kernel`) must both pass; native UI changes that
can't be compiled on this machine are said to be "not compiled" in the
commit and progress notes.

## Known violations (2026-12-09)

Fixed that day: Mac, iOS and Windows UIs' remembered SQL paths, queries,
file paths, sidebar and command/shell histories (now in memory only);
`build` existed only hosted (now on every target).

Still open, needing a decision because removing them loses a feature until
godeep does it:

- ~~Focus page logic~~ 2026-12-10: the Focus page on Linux, Windows and
  macOS is godeep's `focus` view (rule 6); iOS has no Focus page yet.
- ~~Focus "apply to the whole computer"~~ moved into godeep 2026-12-10
  (`apps/focus` `system.go`, `root_*.go`; `godeep focus-root`); the Mac and
  Windows copies are deleted and the UIs call `focus.action apply`.
- The duplicated logic listed in `docs/os/NativeUIDuplication.md`
  (escape cleaning, completion, page lists, presets and snippets, DTOs).
