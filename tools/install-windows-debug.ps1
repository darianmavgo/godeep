<#
.SYNOPSIS
    One-line installer for the GoDeep Windows 11 Debug Suite (logrecv + godeep-hosted).

.DESCRIPTION
    Downloads logrecv.exe (live MJPEG screen + dmesg + goroutine stack receiver)
    and godeep-hosted.exe from GitHub Releases. GoOutside, the QUIC peer client,
    is `godeep-hosted gooutside`. Installs them to %LOCALAPPDATA%\godeep\bin,
    adds that folder to your User PATH, and creates a Desktop shortcut
    ("GoDeep Debug Dashboard").

.EXAMPLE
    irm https://raw.githubusercontent.com/darianmavgo/godeep/main/tools/install-windows-debug.ps1 | iex
#>
$ErrorActionPreference = "Stop"

$Repo       = "darianmavgo/godeep"
$ReleaseTag = "debug-latest"
$BaseUrl    = "https://github.com/$Repo/releases/download/$ReleaseTag"

# Detect Windows architecture (amd64 vs arm64).
$rawArch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLower()
$Arch = switch ($rawArch) {
    "arm64" { "arm64" }
    default { "amd64" }
}

$InstallDir = Join-Path $env:LOCALAPPDATA "godeep\bin"
$LogsDir    = Join-Path $env:USERPROFILE  "godeep-debug-logs"
New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
New-Item -ItemType Directory -Force -Path $LogsDir    | Out-Null

Write-Host ""
Write-Host "=== GoDeep Windows 11 Debug App Installer ($Arch) ===" -ForegroundColor Cyan
Write-Host "Install dir : $InstallDir"
Write-Host "Logs dir    : $LogsDir"
Write-Host ""

$Apps = @(
    @{ Name = "logrecv"; Pkg = "./tools/logrecv"; Asset = "logrecv-windows-$Arch.exe"; Dest = (Join-Path $InstallDir "logrecv.exe") },
    @{ Name = "godeep-hosted"; Pkg = "./cmd/godeep-hosted"; Asset = "godeep-hosted-windows-$Arch.exe"; Dest = (Join-Path $InstallDir "godeep-hosted.exe") }
)

foreach ($app in $Apps) {
    $url = "$BaseUrl/$($app.Asset)"
    Write-Host "Downloading $($app.Asset)..." -ForegroundColor Yellow
    try {
        Invoke-WebRequest -Uri $url -OutFile $app.Dest -UseBasicParsing
        Write-Host "  Saved -> $($app.Dest)" -ForegroundColor Green
    } catch {
        Write-Host "  Release asset not found at $url." -ForegroundColor DarkYellow
        if (Get-Command go -ErrorAction SilentlyContinue) {
            Write-Host "  Falling back to building $($app.Name) from source with Go..." -ForegroundColor Yellow
            $tmp = Join-Path $env:TEMP "godeep-src-$(Get-Random)"
            git clone --depth 1 "https://github.com/$Repo.git" $tmp | Out-Null
            Push-Location $tmp
            try {
                $env:CGO_ENABLED = "0"
                go build -trimpath -ldflags "-s -w" -o $app.Dest $app.Pkg
                Write-Host "  Built -> $($app.Dest)" -ForegroundColor Green
            } finally {
                Pop-Location
                Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
            }
        } else {
            throw "Could not download $($app.Asset) and Go is not installed. Push to main to publish the '$ReleaseTag' release first."
        }
    }
}

# Add %LOCALAPPDATA%\godeep\bin to User PATH if missing.
$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
if (-not $userPath) { $userPath = "" }
if ($userPath.Split(";") -notcontains $InstallDir) {
    $newPath = if ($userPath) { "$userPath;$InstallDir" } else { $InstallDir }
    [Environment]::SetEnvironmentVariable("Path", $newPath, "User")
    $env:Path = "$env:Path;$InstallDir"
    Write-Host "Added $InstallDir to User PATH." -ForegroundColor Green
}

# Create launcher batch script that opens the dashboard and starts logrecv.
$Launcher = Join-Path $InstallDir "start-godeep-debug.cmd"
@"
@echo off
title GoDeep Live Debug Receiver (:5642 ingest / :5643 dashboard)
start "" http://127.0.0.1:5643
"$InstallDir\logrecv.exe" -ingest 0.0.0.0:5642 -ui 127.0.0.1:5643 -out "$LogsDir"
pause
"@ | Set-Content -Path $Launcher -Encoding ASCII

# The godeep logo for the shortcut (assets/logo/godeep.ico, made by tools/mklogo).
$Icon = Join-Path $InstallDir "godeep.ico"
try {
    Invoke-WebRequest -Uri "https://raw.githubusercontent.com/$Repo/main/assets/logo/godeep.ico" -OutFile $Icon -UseBasicParsing
} catch {
    $Icon = $null # the shortcut keeps the default icon
}

# Create Desktop shortcut ("GoDeep Debug Dashboard").
try {
    $desktop  = [Environment]::GetFolderPath("Desktop")
    $shortcut = (New-Object -ComObject WScript.Shell).CreateShortcut((Join-Path $desktop "GoDeep Debug Dashboard.lnk"))
    $shortcut.TargetPath       = $Launcher
    $shortcut.WorkingDirectory = $LogsDir
    $shortcut.Description      = "Start GoDeep Live Debug Receiver & open http://127.0.0.1:5643"
    if ($Icon) { $shortcut.IconLocation = "$Icon,0" }
    $shortcut.Save()
    Write-Host "Created Desktop shortcut: GoDeep Debug Dashboard.lnk" -ForegroundColor Green
} catch {
    Write-Host "Note: could not create Desktop shortcut ($($_.Exception.Message))" -ForegroundColor DarkYellow
}

# Detect local IPv4 addresses to make the Mac bootarg copy-pasteable.
$ips = Get-NetIPAddress -AddressFamily IPv4 -ErrorAction SilentlyContinue |
    Where-Object { $_.IPAddress -notlike "127.*" -and $_.IPAddress -notlike "169.254.*" } |
    Select-Object -ExpandProperty IPAddress

Write-Host ""
Write-Host "=== Installation Complete ===" -ForegroundColor Green
Write-Host "1. Double-click 'GoDeep Debug Dashboard' on your Desktop (or run: logrecv -out `"$LogsDir`")."
Write-Host "2. Live dashboard opens at: http://127.0.0.1:5643"
if ($ips) {
    $firstIP = ($ips | Select-Object -First 1)
    Write-Host "3. On your Mac, install/boot godeep with:" -ForegroundColor Cyan
    Write-Host "   make native install BOOTARGS=`"godeep.ssdwrites godeep.debughost=${firstIP}:5642`"" -ForegroundColor White
} else {
    Write-Host "3. On your Mac, install/boot godeep with:" -ForegroundColor Cyan
    Write-Host "   make native install BOOTARGS=`"godeep.ssdwrites godeep.debughost=<WINDOWS_IP>:5642`"" -ForegroundColor White
}
Write-Host "4. Remote QUIC control: godeep-hosted gooutside <MAC_IP>:5640 view"
Write-Host ""
Write-Host "Note: When Windows Firewall prompts for logrecv.exe, click 'Allow' on Private networks (port 5642/TCP)." -ForegroundColor DarkGray
