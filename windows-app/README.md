# GoDeep Native Windows 11 App (`windows-app/`)

This directory contains **exclusively C# / XAML code** for **`GoDeepUI.exe`**, the native Windows 11 client that replaces `godeep`'s bare-metal software desktop on Windows.

## Architecture & Process Split

| Binary | Language | Source | Role |
|---|---|---|---|
| `godeep.exe` | Go (`CGO_ENABLED=0`) | `../cmd/godeep`, `../board/hosted`, `../kernel` | Runs in the background (`godeep.exe --tray`), owns the Windows System Tray icon, boots `kernel.Boot`, and serves the Named Pipe `\\.\pipe\godeep-<UserSID>` |
| `GoDeepUI.exe` | C# (`.NET 9` WPF Fluent) | `./src/GoDeep.UI` | Native Windows 11 UI (`WinExe`, zero console window). Auto-launches `godeep.exe --tray` if not running, sends user input over Named Pipe IPC, and renders results natively |

## Building Both Binaries Together

From the repository root:

```powershell
# Builds bin/windows-<arch>/godeep.exe AND bin/windows-<arch>/GoDeepUI.exe
go run ./cmd/godeep godev winapp

# Or via standard go generate:
go generate ./...

# Install to %LOCALAPPDATA%\Programs\GoDeep and register "GoDeep" in Windows Search / Start Menu:
go run ./cmd/godeep godev winapp-install
```

To build or iterate on the C# project alone:

```powershell
dotnet build windows-app/GoDeep.Windows.sln
```
