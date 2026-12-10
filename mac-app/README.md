# GoDeep for macOS (`mac-app/`)

godeep's icon in the menu bar and its native window, the Mac half of what
`windows-app/` and `linux-app/` do: godeep runs in the background
(`godeep --tray`) and a native app drives it over `pkg/hostipc` on
`$TMPDIR/godeep/control.sock`. Started from
[sqlswift](https://github.com/darianmavgo/sqlswift): the same design tokens,
smart cell formatting and grid chrome, zero dependencies.

| Target | Role |
|---|---|
| `GoDeepKit` | No UI. The hostipc client (`HostIPCClient`, `Frame`), the DTOs, `DaemonLauncher`, and the table engine: sort, filter language, group, pivot, column stats, export, `TextTable` (command output → table), `CellFormat` |
| `GoDeep` (`GoDeepApp`) | The menu bar app: `NSStatusItem` with live vitals, the window, every page a grid |
| `godeep-checks` | Tests as an executable (Command Line Tools have no XCTest): pure logic, then the real `godeep --tray` |

```sh
bin/build            # build/GoDeep.app (CONFIG=debug for debug)
bin/run --page sql   # build and open
bin/test             # REPEAT=50, UNIT=1
bin/shots            # every page rendered against a private daemon → build/shots/
```

From the repo root: `make macos`, `make macos-run`, `make macos-test`,
`make macos-shots`. Design and status: [`docs/mac/TargetMacUI.md`](../docs/mac/TargetMacUI.md).

| Key | Does |
|---|---|
| ⌘1 … ⌘9 | Overview, Processes, Goroutines, Command → Table, Shell, SQL, Settings, Files, Kernel Log |
| ⌘R | Refresh the table |
| ⌘C | Copy selected rows (TSV) |
| ⏎ / double-click | Open the row (a folder, a process's goroutines, a command, a setting) or inspect it |
| ⌫ | Kill (Processes), delete (Settings, Focus) |
| ⇧-click a header | Add a sort key |
| ⌘↩ | Run the SQL query / the command |
| ⌘W | Close the window (godeep keeps running) |
| ⌘Q | Quit GoDeep (stops the daemon too) |
