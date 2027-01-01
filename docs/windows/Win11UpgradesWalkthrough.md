# GoDeep Windows 11 Upgrades — Easy-to-Follow Walkthrough

GoDeep now brings the best upgrades pioneered by [WinRust](https://github.com/HuhDept/WinRust) — and goes beyond them — directly into the native Windows 11 GoDeep app (`godeep.exe --tray` + `GoDeepUI.exe`), while obeying GoDeep's **`one-app`** architecture:

- **One engine, one database:** All logic and persistent state live in Go (`pkg/winshell/`, `apps/winshell/`, `kernel/hostipc_view_winshell.go`) and `GODEEPDATA:godeep/godeep.db`.
- **Zero state in C#:** `GoDeepUI.exe` is an empty WPF shell container that mounts Go-rendered XAML views (`app`, `winshell`, `launcher`, `bar`, `cliphist`, `quick`) over the per-user Named Pipe `\\.\pipe\godeep-<UserSID>`.
- **Safe & reversible by default:** Explorer's desktop stays alive (`NativeDesktop=true`), fullscreen games/video automatically pause bar/work-area changes (`SHQueryUserNotificationState`), every Windows change is logged in a transactional rollback journal in `godeep.db`, and **15-Minute Try Mode** auto-restores the Windows taskbar if the timer expires or GoDeep exits.

---

## Step 1 — Build & Launch GoDeep on Windows 11

From the repo root in PowerShell:

```powershell
# Build both bin/windows-amd64/godeep.exe and bin/windows-amd64/GoDeepUI.exe:
go run ./cmd/godeep godev win11

# Or install to %LOCALAPPDATA%\Programs\GoDeep (Start Menu / Windows Search) and launch:
go run ./cmd/godeep godev win11-run
```

What starts automatically:
1. **`godeep.exe --tray`** runs silently in your Windows System Tray, registers kernel-managed global hotkeys (`RegisterHotKey` / `WM_HOTKEY` — zero low-level keyboard hook, impossible to stick modifiers or swallow Space), listens for clipboard updates (`AddClipboardFormatListener`), and serves the Named Pipe IPC.
2. **`GoDeepUI.exe`** opens the native dark Windows 11 window with the new **Win11 Shell** tab in the left navigation rail and listens for borderless overlay surface commands (`launcher`, `bar`, `cliphist`, `quick`).

---

## Step 2 — Global Keyboard Shortcuts (Always Ready While Tray Runs)

Every shortcut is registered directly with the Windows kernel (`RegisterHotKey` / `WM_HOTKEY`, zero `WH_KEYBOARD_LL` interception so modifiers can never get stuck and Spacebar/typing can never be broken):

| Shortcut | What Opens / Happens |
|---|---|
| **`Alt + Space`** | **Command Launcher** — instant math (`2+2*10`), `kill <app>`, Start Menu apps, indexed NTFS/VFS files, tiling, focus timer, and GoDeep commands. |
| **`Win + Shift + V`** | **Clipboard History & Emoji Picker** — live Windows clipboard history persisted in `godeep.db` (`apps/cliphist`), pin/remove items, and click-to-copy UTF-8 emoji grid. |
| **`Win + Alt + Q`** | **Quick Settings & Volume Mixer** — direct COM Core Audio volume/mute, GDI gamma-ramp Night Light, EcoQoS Quiet Minimized toggle, Focus 25m, and Window Tiling. |
| **`Win + Alt + Y`** | **Tile Current Monitor** — arranges open windows (Dwindle / Master-Stack / Grid) with Win11 7 px DWM invisible border compensation (`DWMWA_EXTENDED_FRAME_BOUNDS`) and saves previous `WINDOWPLACEMENT` for 1-click undo. |
| **`Win + Alt + Arrows`** | **Directional Snap** — snaps the active window Left, Right, Top, or Bottom. |
| **`Win + Alt + T`** | **Always on Top** — toggles `WS_EX_TOPMOST` on the active window. |

You can also open any of these directly from the **GoDeep System Tray icon** (right-click the GoDeep tray icon) or from the **Win11 Shell** tab inside `GoDeepUI.exe`.

---

## Step 3 — Walkthrough of All 3 Phases

### Phase 1 — Instant Launcher, File Search, Keybinds & Tiling
1. **Command Launcher (`Alt+Space` or `godeep winshell search <query>`):**
   - Type `2+2*10` → evaluates instantly via GoDeep's pure-Go `apps/calc` (`= 22`); press Enter or click to copy to the Windows clipboard.
   - Type `kill notepad` → finds matching non-protected Windows processes and ends them directly via `TerminateProcess`.
   - Type any app name (discovered from Start Menu `.lnk` + Uninstall registry) or file name (indexed via raw NTFS `$MFT` at `IoPriorityHintVeryLow` when elevated, or fast Win32 walk unelevated).
2. **Window Tiling & Snapping (`Win+Alt+Y`, `Win+Alt+Arrows`, or Win11 Shell → Tiling & Windows):**
   - Automatically ignores `ForegroundStaging`, WSLg `RAIL_WINDOW`, cloaked windows (`DWMWA_CLOAKED`), tool windows, and GoDeep's own overlays.
   - Adjusts every target rectangle for Windows 11's 7 px invisible DWM shadow border so windows sit flush.
   - Moves windows in a single `BeginDeferWindowPos` batch (with async `SetWindowPos` fallback so hung apps never stall the desktop).
   - Click **Restore Window Positions** (or run `godeep winshell tile restore`) at any time to put every window back exactly where it was.
3. **Host Keybind Integration (`godeep keybind status` / `apply`):**
   - `apps/keybind` now recognizes Windows 11 as a native host target alongside Omarchy/Hyprland Linux.

### Phase 2 — Task Manager, EcoQoS Speed Mode, Boot Diagnostics & Disk Analyzer
1. **Live Process Manager & EcoQoS (`Win11 Shell → Task Manager & EcoQoS` or `godeep winshell ps`):**
   - Reads live Windows processes, Working Set RAM, threads, and CPU time directly via Win32 Toolhelp32 + `K32GetProcessMemoryInfo` (zero PowerShell spawns).
   - **Quiet Minimized Apps (`EcoQoS`):** applies Windows 11 Efficiency Mode (`SetProcessInformation(ProcessPowerThrottling)` + idle priority) to apps whose windows are all minimized, restoring them to full speed as soon as a window is visible again. Critical system processes (`csrss`, `dwm`, `lsass`, `audiodg`, `explorer`, `godeep`, `GoDeepUI`) are always protected.
2. **Boot-Time Diagnostics (`godeep winshell boot` & `godeep winshell startup`):**
   - Queries `Microsoft-Windows-Diagnostics-Performance/Operational` (Event ID 100) directly via `wevtapi.dll` (`EvtQuery`) and reads `HKCU`/`HKLM\...\Run` keys directly — no `wevtutil.exe` or PowerShell.
3. **Disk Usage Analyzer & Recycle Bin (`Win11 Shell → Launcher & Disk` or `godeep winshell du [path]`):**
   - Aggregates top directories and largest files using NTFS `$MFT` (when elevated) or fast Win32 scan, and parses `$Recycle.Bin\<SID>\$I*` metadata headers (`godeep winshell recycle`).
4. **Transactional Rollback Journal (`Win11 Shell → Journal` or `godeep winshell journal list|rollback`):**
   - Every system mutation (IFEO redirects like `godeep winshell ifeo taskmgr on`, taskbar hide, work area change) snapshots the exact prior value into `godeep.db` *before* writing.
   - `godeep winshell journal rollback` replays undo in strict reverse order (LIFO) and gracefully degrades `UCPD.sys` protected values to soft warnings.

### Phase 3 — Safe Bar Overlay, Quick Settings & 15-Minute Try Mode
1. **Try GoDeep Bar for 15 Minutes (Zero Risk):**
   - Open **Win11 Shell → Overview & Try Mode** (or right-click the GoDeep tray icon → **Try GoDeep Bar (15 min)**, or run `godeep winshell try 15`).
   - GoDeep hides only Explorer's PID-verified `Shell_TrayWnd` (`%SystemRoot%\explorer.exe`), reserves the chosen edge (`Top`, `Bottom`, or `Floating Dock` which reserves no strip), and mounts the borderless `GoDeepView("bar")` overlay showing:
     - **GoDeep Launcher** button, **Tile** button, **Clipboard** button
     - Live clickable pills for your open Windows desktop windows
     - Live **Core Audio volume**, **RAM/Battery**, and **Clock**
     - A prominent red **Restore Taskbar** button with live countdown
   - **Automatic Safety Net:** If the 15-minute timer expires, you click **Restore Taskbar**, or `godeep.exe --tray` exits for any reason, GoDeep automatically restores Explorer's taskbar, work areas, window placements, and EcoQoS states.
2. **Quick Settings & Volume Mixer (`Win+Alt+Q` or click the Audio/RAM pill on the bar):**
   - Direct COM Core Audio (`IMMDeviceEnumerator` + `IAudioEndpointVolume`) volume steps & mute toggle.
   - Direct GDI gamma-ramp **Night Light** filter (works independently of Windows' undocumented CloudStore blob).
   - One-click **Quiet Minimized (EcoQoS)**, **Focus 25m**, **Tile Windows**, and **Try Bar**.

---

## Step 4 — CLI Cheat Sheet (Identical Inside `godeep` Shell & PowerShell)

```powershell
godeep winshell status               # Full live snapshot (RAM, audio, monitors, windows, fullscreen brake, journal)
godeep winshell search "2+2*10"      # Unified launcher search (math, kill, commands, apps, files)
godeep winshell index C:\Users       # Build/refresh file index (NTFS $MFT when elevated, fast walk otherwise)
godeep winshell du C:\Users          # Disk usage breakdown (top directories & largest files)
godeep winshell ps                   # Top Windows processes by RAM
godeep winshell eco on               # Enable EcoQoS for minimized apps (off / apply / restore)
godeep winshell tile dwindle         # Tile windows (dwindle | master | grid | restore)
godeep winshell snap left            # Snap active window (left|right|top|bottom|tl|tr|bl|br|max)
godeep winshell startup              # List HKCU/HKLM logon Run entries
godeep winshell boot                 # Show Windows boot duration diagnostics (wevtapi EvtQuery)
godeep winshell recycle              # Inspect Windows Recycle Bin ($I* metadata)
godeep winshell quick                # Show audio, RAM, battery, Night Light (vol N | mute | nightlight on|off)
godeep winshell bar top              # Configure bar edge (top | bottom | dock | restore)
godeep winshell try 15               # Start 15-minute safe Try Mode (or `try stop` to restore immediately)
godeep winshell clip sync            # Sync Windows clipboard into apps/cliphist (godeep.db)
godeep winshell ifeo taskmgr on      # Reversible IFEO redirect (admin; `off` restores original debugger)
godeep winshell journal list         # Inspect recorded Windows changes (`rollback` undoes all in LIFO order)
```
