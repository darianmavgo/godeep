<#
.SYNOPSIS
  Windows 11 iteration harness for GoDeepUI.exe + godeep.exe:
  build (full or Go-only), launch, hot-reload (air), and capture window screenshots.

.EXAMPLES
  # Full rebuild, launch, and capture screenshot:
  powershell -ExecutionPolicy Bypass -File .\tools\win11-iter.ps1 -Build -Launch -Screenshot bin\win11-look\latest.png

  # Fast Go-only rebuild (when only Go / kernel/views/*.xaml changed), relaunch, capture:
  powershell -ExecutionPolicy Bypass -File .\tools\win11-iter.ps1 -GoOnly -Launch -Screenshot bin\win11-look\latest.png

  # Capture screenshot of already-running GoDeepUI window:
  powershell -ExecutionPolicy Bypass -File .\tools\win11-iter.ps1 -Screenshot bin\win11-look\latest.png

  # Run hot-reload loop via air (.air.win11.toml):
  powershell -ExecutionPolicy Bypass -File .\tools\win11-iter.ps1 -Hot
#>
param(
    [switch]$Build,
    [switch]$GoOnly,
    [switch]$Launch,
    [switch]$Stop,
    [switch]$Hot,
    [string]$Screenshot = "",
    [string]$Page = "",
    [string]$BanquetUrl = "",
    [int]$WaitMs = 2500,
    [string]$OutDir = "bin\win11-look"
)

$ErrorActionPreference = "Stop"
$RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
Set-Location $RepoRoot

# Ensure user-local dotnet SDK is on PATH if present.
$localDotnet = Join-Path $env:LOCALAPPDATA "Microsoft\dotnet"
if ((Test-Path (Join-Path $localDotnet "dotnet.exe")) -and ($env:PATH -notlike "*$localDotnet*")) {
    $env:PATH = "$localDotnet;$env:PATH"
}

function Stop-GoDeepWin11 {
    Write-Host "[win11-iter] Stopping GoDeepUI and godeep..."
    & go run ./cmd/godeep godev stop win11
    Start-Sleep -Milliseconds 300
}

if ($Hot) {
    Write-Host "[win11-iter] Starting hot-reload loop (air -c tools/air/.air.win11.toml)..."
    & go tool air -c tools/air/.air.win11.toml
    exit $LASTEXITCODE
}

if ($Stop) {
    Stop-GoDeepWin11
    if (-not $Build -and -not $GoOnly -and -not $Launch -and -not $Screenshot) {
        exit 0
    }
}

if ($Build) {
    Stop-GoDeepWin11
    Write-Host "[win11-iter] Building godeep.exe + GoDeepUI.exe (godev win11)..."
    & go run ./cmd/godeep godev win11
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
} elseif ($GoOnly) {
    Stop-GoDeepWin11
    Write-Host "[win11-iter] Building godeep.exe only..."
    $env:CGO_ENABLED = "0"
    & go build -o "bin\windows-amd64\godeep.exe" ./cmd/godeep
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
}

if ($Launch) {
    if ($Page -ne "") { $env:GODEEP_START_PAGE = $Page }
    if ($BanquetUrl -ne "") { $env:GODEEP_BANQUET_URL = $BanquetUrl }
    $uiExe = Join-Path $RepoRoot "bin\windows-amd64\GoDeepUI.exe"
    if (-not (Test-Path $uiExe)) {
        throw "GoDeepUI.exe not found at $uiExe. Run with -Build first."
    }
    Write-Host "[win11-iter] Launching $uiExe..."
    Start-Process -FilePath $uiExe -WorkingDirectory $RepoRoot
    $deadline = (Get-Date).AddSeconds(20)
    $proc = $null
    while ((Get-Date) -lt $deadline) {
        $proc = Get-Process -Name "GoDeepUI" -ErrorAction SilentlyContinue | Where-Object { $_.MainWindowHandle -ne 0 } | Select-Object -First 1
        if ($proc) { break }
        Start-Sleep -Milliseconds 250
    }
    if (-not $proc) {
        throw "Timed out waiting for GoDeepUI main window."
    }
    Write-Host "[win11-iter] GoDeepUI window ready (PID=$($proc.Id), HWND=$($proc.MainWindowHandle)). Waiting ${WaitMs}ms for render..."
    Start-Sleep -Milliseconds $WaitMs
}

if ($Screenshot -ne "") {
    $outPath = if ([System.IO.Path]::IsPathRooted($Screenshot)) { $Screenshot } else { Join-Path $RepoRoot $Screenshot }
    $parent = Split-Path -Parent $outPath
    if ($parent -and -not (Test-Path $parent)) {
        New-Item -ItemType Directory -Path $parent -Force | Out-Null
    }

    Add-Type -AssemblyName System.Drawing
    if (-not ("Win32Capture" -as [type])) {
        Add-Type @"
using System;
using System.Drawing;
using System.Drawing.Imaging;
using System.Runtime.InteropServices;

public static class Win32Capture {
    [StructLayout(LayoutKind.Sequential)]
    public struct RECT {
        public int Left;
        public int Top;
        public int Right;
        public int Bottom;
    }

    [DllImport("user32.dll")]
    public static extern bool GetWindowRect(IntPtr hWnd, out RECT lpRect);

    [DllImport("user32.dll")]
    public static extern bool PrintWindow(IntPtr hWnd, IntPtr hdcBlt, uint nFlags);

    [DllImport("user32.dll")]
    public static extern bool SetForegroundWindow(IntPtr hWnd);

    [DllImport("user32.dll")]
    public static extern bool ShowWindow(IntPtr hWnd, int nCmdShow);

    [DllImport("user32.dll")]
    public static extern bool SetProcessDpiAwarenessContext(IntPtr dpiContext);

    public const uint PW_RENDERFULLCONTENT = 0x00000002;

    public static void CaptureWindow(IntPtr hWnd, string path) {
        try { SetProcessDpiAwarenessContext(new IntPtr(-4)); } catch {}
        ShowWindow(hWnd, 9); // SW_RESTORE
        RECT rc;
        if (!GetWindowRect(hWnd, out rc)) {
            throw new Exception("GetWindowRect failed");
        }
        int w = rc.Right - rc.Left;
        int h = rc.Bottom - rc.Top;
        if (w <= 0 || h <= 0) {
            throw new Exception("Window has non-positive dimensions: " + w + "x" + h);
        }
        using (var bmp = new Bitmap(w, h, PixelFormat.Format32bppArgb)) {
            using (var g = Graphics.FromImage(bmp)) {
                IntPtr hdc = g.GetHdc();
                bool ok = PrintWindow(hWnd, hdc, PW_RENDERFULLCONTENT);
                g.ReleaseHdc(hdc);
                if (!ok) {
                    g.CopyFromScreen(rc.Left, rc.Top, 0, 0, new Size(w, h), CopyPixelOperation.SourceCopy);
                }
            }
            bmp.Save(path, ImageFormat.Png);
        }
    }
}
"@ -ReferencedAssemblies System.Drawing
    }

    $proc = Get-Process -Name "GoDeepUI" -ErrorAction SilentlyContinue | Where-Object { $_.MainWindowHandle -ne 0 } | Select-Object -First 1
    if (-not $proc) {
        throw "No running GoDeepUI window found to screenshot."
    }
    [Win32Capture]::CaptureWindow($proc.MainWindowHandle, $outPath)
    Write-Host "[win11-iter] Saved screenshot: $outPath"
}
