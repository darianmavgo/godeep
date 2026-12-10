# GoDeep for Omarchy (`linux-app/`)

![The Shell page](docs/screenshot-shell.png)

The native Omarchy window for godeep, and the Linux half of the architecture
`windows-app/` proved on Windows 11: godeep runs in the background with an
icon in the tray, and a native window drives it over a private local socket.

| Binary | Language | Source | Role |
|---|---|---|---|
| `godeep` | Go | `../cmd/godeep`, `../board/hosted`, `../kernel` | `godeep --tray`: boots the kernel headless, puts an icon in the bar's tray (StatusNotifierItem, `board/hosted/tray_linux.go`), and serves hostipc on `$XDG_RUNTIME_DIR/godeep/control.sock` (`board/hosted/control_linux.go`) |
| `godeep-ui` | C++ / Qt Quick | `./src` | The window. Starts `godeep --tray` if nothing answers on the socket, then talks hostipc to it (`src/hostipcclient.cpp`) |

The protocol is `pkg/hostipc`, the same one `GoDeepUI.exe` speaks over a
named pipe on Windows. Requests, responses, resize and the ui.listen,
telemetry and goshare events are protobuf (`pkg/hostipc/hostipc.proto`).
tty, exec and dmesg data frames stay raw bytes. Details: `docs/linux/TargetOmarchy.md`.

Building godeep-ui needs libprotobuf (`pacman -S protobuf`; pkg-config name
`protobuf`).

## Build, test, install

```sh
bin/build      # build/godeep-ui and build/godeep (the daemon, beside it)
bin/test       # Qt tests, offscreen
bin/install    # makepkg -fsi: godeep + godeep-ui in /usr/bin, "GoDeep" in the launcher
build/godeep-ui --page shell   # try it from the checkout
```

From the repository root the same steps are `godev linux`,
`godev linux-test`, `godev linux-install` and `godev linux-run`.

## Using it

Open **GoDeep** from the launcher (Super + Space), or click the godeep icon in
the bar's tray. Omarchy keeps tray icons in the drawer behind the `<` until
you pin them. The tray menu opens the Hub, a Shell, Files, Processes, Devices, the Kernel Log or Focus,
and **Quit GoDeep** stops the daemon. Closing the window leaves godeep running
in the tray, as on Windows. Opening GoDeep again while a window is open brings
that window forward instead of opening a second one.

| Key | Does |
|---|---|
| Ctrl+1 … Ctrl+8 | Hub, Shell, Files, Processes, Devices, Kernel Log, Focus, Notes |
| Ctrl+N (Notes) | New note; Ctrl+L the Banquet bar, Alt+Up/Down the previous/next note |
| Ctrl+T / Ctrl+W | New shell / close shell |
| Ctrl+PgUp / Ctrl+PgDown | Previous / next shell |
| Ctrl+L | Clear the shell |
| Ctrl+C | Interrupt the running command (when no text is selected) |
| Tab | Complete the command |
| Up / Down | Command history |
| Delete | Stop the selected process |
| Ctrl+R | Retry connecting |
| ? or F1 | Shortcuts |
| Q or Ctrl+Q | Close the window (godeep keeps running) |

`?` and `Q` act only when no text field has focus, since you type into the shell.
