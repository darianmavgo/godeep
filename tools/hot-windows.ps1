# Hot-reload runner for the Windows 11 hosted Gio build (no extra tools needed).
#
# Usage:
#   powershell -ExecutionPolicy Bypass -File .\tools\hot-windows.ps1
#   # pass extra flags to godeep-hosted.exe (e.g. -headless):
#   powershell -ExecutionPolicy Bypass -File .\tools\hot-windows.ps1 -- -headless

param(
    [int]$DebounceMs = 300,
    [string]$OutExe = "bin\windows-amd64\godeep-hosted.exe",
    [Parameter(ValueFromRemainingArguments = $true)]
    [string[]]$AppArgs
)

$ErrorActionPreference = "Stop"
$RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
Set-Location $RepoRoot

# Prefer `air` if installed (in PATH or GOPATH/bin), matching `make hot-gofar` / `qlink-hot`.
$airCmd = Get-Command air -ErrorAction SilentlyContinue
if (-not $airCmd) {
    $gopath = (& go env GOPATH 2>$null).Trim()
    if ($gopath) {
        $candidate = Join-Path $gopath "bin\air.exe"
        if (Test-Path $candidate) { $airCmd = $candidate }
    }
}
if ($airCmd) {
    $airExe = if ($airCmd -is [System.Management.Automation.CommandInfo]) { $airCmd.Source } else { $airCmd }
    Write-Host "Using air ($airExe -c .air.windows.toml)..." -ForegroundColor Cyan
    & $airExe -c .air.windows.toml
    exit $LASTEXITCODE
}

$watchDirs = @("apps", "assets\logo", "board\hosted", "cmd\godeep-hosted", "fs", "kernel", "net", "pkg")
$watchExts = @(".go", ".gss", ".png", ".ico")

$script:proc = $null

function Stop-Hosted {
    if ($null -ne $script:proc -and -not $script:proc.HasExited) {
        try {
            $script:proc.CloseMainWindow() | Out-Null
            if (-not $script:proc.WaitForExit(1500)) {
                Stop-Process -Id $script:proc.Id -Force -ErrorAction SilentlyContinue
            }
        } catch {
            Stop-Process -Id $script:proc.Id -Force -ErrorAction SilentlyContinue
        }
    }
    $script:proc = $null
}

function Build-And-Run {
    Stop-Hosted
    $ts = Get-Date -Format "HH:mm:ss"
    Write-Host "[$ts] building $OutExe ..." -ForegroundColor Cyan
    $env:CGO_ENABLED = "0"
    & go build -o $OutExe ./cmd/godeep-hosted
    if ($LASTEXITCODE -ne 0) {
        Write-Host "[$ts] build failed (waiting for next change)" -ForegroundColor Red
        return
    }
    Write-Host "[$ts] launching $OutExe" -ForegroundColor Green
    $fullExe = Join-Path $RepoRoot $OutExe
    if ($AppArgs -and $AppArgs.Count -gt 0) {
        $cleanArgs = $AppArgs | Where-Object { $_ -ne "--" }
        $script:proc = Start-Process -FilePath $fullExe -ArgumentList $cleanArgs -PassThru
    } else {
        $script:proc = Start-Process -FilePath $fullExe -PassThru
    }
}

$watchers = @()
$script:dirty = $false
$script:lastChange = [DateTime]::MinValue

$onChange = {
    $path = $Event.SourceEventArgs.FullPath
    if ($path -match "_test\.go$") { return }
    $ext = [System.IO.Path]::GetExtension($path).ToLowerInvariant()
    if ($Event.MessageData -notcontains $ext) { return }
    $script:dirty = $true
    $script:lastChange = Get-Date
}

try {
    foreach ($rel in $watchDirs) {
        $dir = Join-Path $RepoRoot $rel
        if (-not (Test-Path $dir)) { continue }
        $w = New-Object System.IO.FileSystemWatcher
        $w.Path = $dir
        $w.IncludeSubdirectories = $true
        $w.NotifyFilter = [System.IO.NotifyFilters]'FileName, LastWrite, Size'
        $w.EnableRaisingEvents = $true
        Register-ObjectEvent $w Changed -Action $onChange -MessageData $watchExts | Out-Null
        Register-ObjectEvent $w Created -Action $onChange -MessageData $watchExts | Out-Null
        Register-ObjectEvent $w Renamed -Action $onChange -MessageData $watchExts | Out-Null
        $watchers += $w
    }

    Write-Host "Watching $($watchers.Count) directories for changes (Ctrl+C to stop)..." -ForegroundColor DarkGray
    Build-And-Run

    while ($true) {
        Start-Sleep -Milliseconds 100
        if ($script:dirty -and ((Get-Date) - $script:lastChange).TotalMilliseconds -ge $DebounceMs) {
            $script:dirty = $false
            Build-And-Run
        }
    }
} finally {
    Stop-Hosted
    foreach ($w in $watchers) {
        $w.EnableRaisingEvents = $false
        $w.Dispose()
    }
    Get-EventSubscriber | Unregister-Event -ErrorAction SilentlyContinue
}
