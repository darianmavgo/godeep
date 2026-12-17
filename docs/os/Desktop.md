# Desktop tools

What macOS and Windows 11 both have beside the windows, in godeep. The keys are the Mac's. Everything kept is in `godeep.db` (`docs/os/Settings.md`).

| Tool | Keys | Command | Code (`apps/sh` unless said) |
|---|---|---|---|
| Files: volumes, folders, trash | Cmd+E | `files [PATH]` | `filesgio.go`, `fileops.go` |
| Trash, with put back | Cmd+Delete in Files | `trash` | `trash.go` |
| Search apps and files, sums | Cmd+Space, F4 | `search TEXT` | `search.go` |
| Screenshots: screen, part or window, menu | Shift+Cmd+3, 4, 5 | `screenshot` | `shot.go`; `kernel/wm/pick.go` |
| Notifications; the list is in the clock's menu | | `notify TITLE [BODY]` | `notify.go`; `kernel/wm/toast.go` |
| Mission Control: every window, live | Ctrl+Up, F3 | | `kernel/wm/overview.go` |
| Drag files and text between windows; Option copies | | | `kernel/wm/dnd.go` |
| Second monitor: extends to the right, or mirrors | | `displays extend`, `displays mirror` | `deskhouse.go`; `kernel/wm/outputs.go`; `drivers/apple/dcp/extend.go` |
| Night color | | `night` | `deskprefs.go`; `pkg/compositor/filter.go` |
| Zoom | Opt+Cmd+=, Opt+Cmd+- | `zoom` | `deskprefs.go`; `pkg/compositor/filter.go` |
| Narrator; Ctrl silences it | Cmd+F5 | `narrator`, `speak TEXT` | `narrator.go`; `pkg/speech` |

In Files: Return renames, Cmd+O or Cmd+Down opens, Cmd+Up goes up, Cmd+[ back, Space looks inside, Shift+Cmd+N makes a folder, Cmd+C and Cmd+V copy files.

Shift+Cmd+3 to 5 used to move a window to workspaces 3 to 5. Ctrl+Cmd+1 to 0 does that now for all ten. The system panel is Cmd alone, or Cmd+`.

One goroutine, the housekeeper (`deskhouse.go`), applies the choices in `desktop.prefs`, shows notices and follows the clock, the battery and the monitor. Commands only write to the database, so a change made over ssh works too.

The HDMI port mirrors the panel until the desktop takes it. `Present` on the extended monitor only copies the damage; the port's own goroutine swaps it in, so a slow monitor never holds up the panel.

Tests: `go test ./apps/sh` (Files, Search and Screenshots through Gio's event router; `DESKAPPS_PNG=DIR` writes their pictures), and `selftest TestDesktop` on a real display.
