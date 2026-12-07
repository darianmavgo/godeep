# Comparing Native UI Apps (`linux-app`, `mac-app`, `windows-app`)

Scorecard comparing the three independently built native UI apps—[`linux-app/`](../linux-app/README.md) (C++ / Qt Quick), [`mac-app/`](../mac-app/README.md) (SwiftUI / AppKit), and [`windows-app/`](../windows-app/README.md) (C# / .NET 9 WPF Fluent)—all talking to `godeep --tray` over [`pkg/hostipc`](../pkg/hostipc/protocol.go).

---

## Scorecard (1–10)

| Criterion | Linux (`linux-app`) | macOS (`mac-app`) | Windows 11 (`windows-app`) |
|---|:---:|:---:|:---:|
| **1. Easily makes available all the features of godeep** | **4 / 10** | **9 / 10** | **8.5 / 10** |
| **2. Understanding status of godeep & connections to other godeep peers** | **3 / 10** | **5.5 / 10** | **5 / 10** |
| **3. Easy dev with godeep native on Apple Silicon M1 (SSH updates & remote desktop)** | **1 / 10** | **2 / 10** | **1 / 10** |
| **Overall** | **2.7 / 10** | **5.5 / 10** | **4.8 / 10** |

---

## Feature Coverage Matrix

| Capability | Linux (`linux-app`) | macOS (`mac-app`) | Windows 11 (`windows-app`) |
|---|:---:|:---:|:---:|
| **Interactive Shell (`sh` over TTY)** | Yes (multi-tab, tab-complete, history, `^C`) | Yes (single shell + `Command → Table`) | Yes (multi-tab, tab-complete, history, `^C`) |
| **Command Catalog / Quick Runner** | Hub overview only | Yes (Commands table + `Command → Table` grid) | Yes (Capability Hub + `Ctrl+K` quick bar + console/table toggle) |
| **Processes & Goroutines** | Processes only (kill) | Processes + Goroutines (cross-filtered, kill) | Processes + Goroutines (cross-filtered, kill) |
| **VFS Files & Volumes** | No | Yes (Files + Volumes tables) | Yes (VFS browser + inline text editor + mkdir/delete) |
| **SQLite / GoTable** | No | Yes (SQL page + full grid engine: sort, filter, group, pivot, export) | Yes (GoTable schema browser + SQL editor + DataGrid) |
| **Focus Blocker & Settings** | No | Yes (separate Focus & Settings pages) | Yes (combined Focus & Settings page with preset buttons) |
| **Devices, IPC Ports, Features, `dmesg`** | `dmesg` only | Yes (dedicated pages for Devices, Ports, Features, `dmesg`) | Yes (Devices, Ports & `dmesg` page) |
| **Live Telemetry (Heap, GC, CPU, Uptime)** | Basic ping/status line | Yes (Menu bar live vitals + Telemetry history table) | Yes (Top telemetry pills: Procs, Goroutines, Heap, Focus, Daemon) |
| **Peer Status / Mesh / Other `godeep` Nodes** | No | No | No |
| **M1 Native Dev / SSH Updates / Remote Desktop** | No (only via raw shell) | No (only via raw shell) | No (only via raw shell) |

---

## Criterion Breakdown

### 1. Easily makes available all the features of godeep
- **macOS (`9/10`)** — Covers the entire `hostipc` surface across 16 organized pages ([`AppModel.swift`](../mac-app/Sources/GoDeepApp/AppModel.swift#L8-L61), [`RootView.swift`](../mac-app/Sources/GoDeepApp/RootView.swift#L93-L112)). Its standout is the `sqlswift`-derived grid engine (`GoDeepKit`): every page—including arbitrary command output via `Command → Table`—supports sorting, filtering, grouping, pivoting, and TSV export.
- **Windows 11 (`8.5/10`)** — Nearly full feature parity in 7 cohesive workspaces ([`MainWindow.xaml`](../windows-app/src/GoDeep.UI/MainWindow.xaml#L99-L108)). It actually beats macOS on **discoverability** (Capability Hub with quick action cards, `Ctrl+K` quick-run bar, inline VFS file editing, multi-tab shells, and one-click Focus presets), while macOS wins on data exploration/grid power.
- **Linux (`4/10`)** — Only exposes 4 pages: Hub, Shell, Processes, and Kernel Log ([`Main.qml`](../linux-app/src/Main.qml#L21-L26), [`backend.h`](../linux-app/src/backend.h#L17-L60)). VFS browsing, SQLite/GoTable, Goroutines, Focus, Settings, Devices, and IPC Ports are all absent from the UI.

### 2. Understanding status of godeep & connections to other godeep peers
- **Local daemon status:**
  - **macOS (`5.5/10`)** gives the clearest local health picture: live vitals in the macOS menu bar (`NSStatusItem`), a dedicated `Telemetry` history page, sidebar count badges, and a connection footer with version/PID ([`RootView.swift`](../mac-app/Sources/GoDeepApp/RootView.swift#L49-L91)).
  - **Windows 11 (`5/10`)** has strong always-visible top-bar telemetry pills (Procs, Goroutines, Heap, Focus, Tray Daemon) and a reconnect/shutdown card ([`MainWindow.xaml`](../windows-app/src/GoDeep.UI/MainWindow.xaml#L64-L81)).
  - **Linux (`3/10`)** only shows a basic connected/disconnected dot and status string at the bottom ([`Main.qml`](../linux-app/src/Main.qml#L166-L187)), without live telemetry pills or history.
- **Connections to other godeep peers (`0` across all three):**
  - **None of the 3 apps** show peer `godeep` instances (e.g., Parallels VM, M1 Mac over USB-C CDC-NCM / GoOutside, LAN/SSH peers, or clipboard/9P links).
  - The root bottleneck is [`pkg/hostipc/protocol.go`](../pkg/hostipc/protocol.go): the IPC protocol has no `peers.*` or `net.*` endpoints yet.

### 3. Easy dev with godeep native on Apple Silicon M1 (SSH updates & remote desktop)
- **All three score very low (`1–2 / 10`)** because none have dedicated M1 dev, SSH deployment/update, or remote desktop UI:
  - You can open the embedded `Shell` page in any of the three apps and manually run `ssh` or `godev` commands, which is why they aren't `0`, and **macOS gets a slight edge (`2/10`)** only because it runs natively on the same Mac host where `make native` / `make install` / `m1n1` tooling lives.
  - None of the three provide:
    - A target/device panel for an attached M1 Mac (e.g., USB-C CDC-NCM link state, `stable`/`latest` boot slots, `dmesg`/fault log pull).
    - One-click build/push/update over SSH.
    - An embedded remote desktop / framebuffer viewer (or launcher) for a remote `godeep` display.

---

## Summary Takeaway
- **Best overall today:** **`mac-app`** (broadest feature coverage + strongest telemetry/table tooling), closely followed by **`windows-app`** (best onboarding/discoverability and VFS editor). **`linux-app`** is currently a minimal shell/process/log client and needs VFS, SQL, Telemetry, and Focus/Settings to catch up.
- **Biggest shared gap:** Criteria 2 (peer visibility) and 3 (M1 native dev, SSH updates, remote desktop) aren't implemented in **any** of the three apps—and should start by adding peer/target/SSH/display-stream methods to [`pkg/hostipc`](../pkg/hostipc/protocol.go) so all three native UIs can surface them consistently.
