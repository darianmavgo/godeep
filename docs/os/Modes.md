# Desktop modes

A mode is how the desktop is organized: its bar, menus, keys, and whether windows float or tile. There are two, **macos** (the default) and **omarchy**. Each is one row in godeep.db.

Status 2026-12-17: host tests pass, both kernels build, and the two modes' windows, bars and menus were looked at in pictures drawn on the host. **Not yet run on the Mac or Parallels:** the desktop's main loop (keys, switching, opening menus) needs a native boot; the `modes` step of TestDesktop covers it there.

| | macos | omarchy |
|---|---|---|
| Bar | logo, app in front, File Edit View Go Window Help; tray, search, clock at the right | logo, workspaces; clock in the middle; tray at the right |
| Menus | hang from the bar | one centered list, narrowed by typing |
| Windows | float, title bar with close / minimize / zoom at the left, resized by their edges | tile, no title bars |
| Keys | macOS's | Omarchy's |

Colors are separate: any theme works in either mode.

**Notch:** Omarchy centers its clock where the Mac's notch is. Here the clock stands just left of it and the tray stays right. In both modes full-screen windows, and windows when the bar is hidden, start under the notch.

**Left out on purpose:** lock, log out and login entries (godeep has none), a dock, and Omarchy's Install and Remove menus (every program is compiled in).

## Switching

- Logo menu ▸ Desktop Mode (macos), or Appearance ▸ Desktop Mode (omarchy)
- Settings ▸ Desktop
- Shell: `mode omarchy`. `mode` lists them, `mode reset NAME` puts one back as it came

A switch takes effect at once. It also makes the mode's keybinding profile (`keybind`) the active one; where the profile applies stays as it was, and the host's own files aren't touched.

## Storage

| What | Where |
|---|---|
| The modes | namespace `desktop.modes`, one JSON row each; view `desktop_modes` |
| The one in use | `desktop.prefs`, key `mode` |
| Their bars | UI documents `bar-macos` and `bar-omarchy` ([GDL.md](GDL.md)) |

The rows come from `apps/deskmode/modes/*.json`. A newer image refreshes a row nobody edited (its `seed` is the hash of what was written) and leaves an edited one alone.

A mode's fields: `bar`, `profile`, `windows` (`float`, `tile`), `title_height`, `buttons` (`left`, `right`, `none`), `keycaps` (`symbols`: ⇧⌘3, `words`: Super+Shift+3), `menus` and `keys`. A menu item has one of `action`, `items`, `list` (`apps`, `windows`, `styles`, `modes`) or `rule`. A menu with a `title` is centered; one without hangs from the bar. In a key, `1..0` stands for the ten digits and `N` in its action for the number.

## Actions

Keys, menus, bars (`do ACTION`) and keybinding profiles share one list, `plainActions` in `apps/sh/deskmodes.go`, and these with an argument: `workspace:N`, `move_ws:N` (and go there), `send_ws:N` (and stay), `app:NAME`, `run:COMMAND`, `files:PATH`, `settings:PANE`, `menu:ID`, `key:COMBO`, `mode:NAME`, `style:NAME`.

The keybinding profile is asked first, then the mode's keys.
