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
| Settings: every choice in one window | Cmd+, | `prefs [PANE]` | `settingsgio.go`, `settingsnet.go` |
| Wi-Fi and Bluetooth menus in the bar: pick a network or device, on and off | | `wifi`, `bt`, `netset` | `radios.go` |
| Keyboard: layouts with accents, repeat, what Caps Lock is | Ctrl+Space: next layout, when there are several | `kbd` | `inputprefs.go`; `kernel/input/layout.go`, `tuning.go` |
| Trackpad and mouse: speeds, natural scrolling, tap to click | | `mouse` | `inputprefs.go`; `kernel/wm` `SetPointer`; `drivers/apple/spihid/trackpad.go` |
| Time zone, first day of the week, the bar's clock | | `timezone`, `date format` | `clock.go` |
| Night color | | `night` | `deskprefs.go`; `pkg/compositor/filter.go` |
| Zoom | Opt+Cmd+=, Opt+Cmd+- | `zoom` | `deskprefs.go`; `pkg/compositor/filter.go` |
| Narrator; Ctrl silences it | Cmd+F5 | `narrator`, `speak TEXT` | `narrator.go`; `pkg/speech` |

In Files: Return renames, Cmd+O or Cmd+Down opens, Cmd+Up goes up, Cmd+[ back, Space looks inside, Shift+Cmd+N makes a folder, Cmd+C and Cmd+V copy files.

Shift+Cmd+3 to 5 used to move a window to workspaces 3 to 5. Ctrl+Cmd+1 to 0 does that now for all ten. The system panel is Cmd alone, or Cmd+`.

One goroutine, the housekeeper (`deskhouse.go`), applies the choices in `desktop.prefs`, shows notices and follows the clock, the battery and the monitor. Commands only write to the database, so a change made over ssh works too.

The HDMI port mirrors the panel until the desktop takes it. `Present` on the extended monitor only copies the damage; the port's own goroutine swaps it in, so a slow monitor never holds up the panel.

## Keyboard and pointer

The keyboard decoder (`kernel/input`) turns keys into text in the chosen layout and puts that text in the event, so terminals and Gio apps type the same. A held key sends `KeyRepeat` events. Drivers take an `input.Tuning` (layouts, repeat, Caps Lock, tap to click) from the housekeeper, which hands it out again every second so a keyboard plugged in later has it too. Command shortcuts stay where they are on a US keyboard.

Natural scrolling is on, as on a Mac (`mouse natural off`); before 2026-12-17 godeep scrolled the other way.

## Networks

The Wi-Fi menu lists what's in range. A click joins a saved or an open network; a locked one opens Settings at its password. A network is saved once it was joined. Afterwards the keeper (`radios.go`) joins the strongest saved network whenever there is none, unless the person left it (`WiFiSnap.Left`), every 30 s and then more rarely, up to 5 min. Wi-Fi or Bluetooth turned off stays off across boots (`desktop.prefs`, key `radios`).

Each Wi-Fi network has its own address and DNS servers in `net.setup` (`netset`, the Network pane). The network stack (`net/netstack/setup.go`) keeps a fixed address over any lease, and the DHCP follower (`kernel/net.go`) asks again at once when another network is joined.

In the Bluetooth menu a click connects or disconnects. A device the person disconnected isn't connected again by itself until they connect it.

Not tested on the Mac yet (2026-12-17): the scan, switching the radios, joining from the menu, DHCP after a change of network. Needs a native boot.

Tests: `go test ./apps/sh` (Files, Search and Screenshots through Gio's event router; `DESKAPPS_PNG=DIR` writes their pictures), and `selftest TestDesktop` on a real display.
