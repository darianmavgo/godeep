<#
.SYNOPSIS
    One-line installer for Gomium (GoDeep's pure-Go web browser) on Windows 11.

.DESCRIPTION
    Installs Gomium to %LOCALAPPDATA%\Gomium (no admin prompt required, just like
    Google Chrome), registers Gomium as a Windows Web Browser (http/https/.html
    in Settings -> Default apps), creates Start Menu and Desktop shortcuts,
    registers an uninstaller in Installed apps, and adds Gomium to User PATH.

.PARAMETER Import
    Automatically import bookmarks, settings, search engine, and history from
    your default installed browser (Chrome, Edge, Brave, or Chromium) after install.

.PARAMETER NoLaunch
    Do not launch Gomium automatically when installation finishes.

.EXAMPLE
    irm https://raw.githubusercontent.com/darianmavgo/godeep/main/tools/install-gomium.ps1 | iex
#>
param(
    [switch]$Import,
    [switch]$NoLaunch
)

$ErrorActionPreference = "Stop"

$Repo       = "darianmavgo/godeep"
$ReleaseTag = "gomium-latest"
$BaseUrl    = "https://github.com/$Repo/releases/download/$ReleaseTag"
$RawUrl     = "https://raw.githubusercontent.com/$Repo/main"

# Detect Windows architecture (amd64 vs arm64).
$rawArch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLower()
$Arch = switch ($rawArch) {
    "arm64" { "arm64" }
    default { "amd64" }
}

$InstallDir = Join-Path $env:LOCALAPPDATA "Gomium"
$ExePath    = Join-Path $InstallDir "gomium.exe"
$IconPath   = Join-Path $InstallDir "gomium.ico"
$UninstPath = Join-Path $InstallDir "uninstall.ps1"
New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null

Write-Host ""
Write-Host "=== Installing Gomium ($Arch) ===" -ForegroundColor Cyan
Write-Host "Location : $InstallDir"

# Stop running installed gomium.exe if updating in place.
Get-Process gomium -ErrorAction SilentlyContinue |
    Where-Object { $_.Path -eq $ExePath } |
    Stop-Process -Force -ErrorAction SilentlyContinue

# 1. Obtain gomium.exe from GitHub Release (fallback: build from source if Go is installed).
$Asset = "gomium-windows-$Arch.exe"
$Url   = "$BaseUrl/$Asset"
Write-Host "Downloading $Asset..." -ForegroundColor Yellow
$downloaded = $false
try {
    Invoke-WebRequest -Uri $Url -OutFile $ExePath -UseBasicParsing
    $downloaded = $true
    Write-Host "  Saved -> $ExePath" -ForegroundColor Green
} catch {
    Write-Host "  Release asset not available at $Url." -ForegroundColor DarkYellow
}

if (-not $downloaded) {
    if (Get-Command go -ErrorAction SilentlyContinue) {
        Write-Host "  Building Gomium from source with Go..." -ForegroundColor Yellow
        $localRoot = $null
        if (Test-Path "go.mod") {
            $first = Get-Content "go.mod" -TotalCount 1
            if ($first -match "^module godeep$") { $localRoot = (Get-Location).Path }
        }
        if ($localRoot) {
            Push-Location $localRoot
            try {
                $env:CGO_ENABLED = "0"
                go build -trimpath -ldflags "-s -w -H windowsgui" -o $ExePath ./cmd/godeep
            } finally {
                Pop-Location
            }
        } else {
            $tmp = Join-Path $env:TEMP "gomium-src-$(Get-Random)"
            git clone --depth 1 "https://github.com/$Repo.git" $tmp | Out-Null
            Push-Location $tmp
            try {
                $env:CGO_ENABLED = "0"
                go build -trimpath -ldflags "-s -w -H windowsgui" -o $ExePath ./cmd/godeep
            } finally {
                Pop-Location
                Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
            }
        }
        Write-Host "  Built -> $ExePath" -ForegroundColor Green
    } else {
        throw "Could not download $Asset and Go is not installed."
    }
}

# 2. Obtain Gomium's own icon.
if (Test-Path "assets/logo/gomium.ico") {
    Copy-Item "assets/logo/gomium.ico" $IconPath -Force
} else {
    try {
        Invoke-WebRequest -Uri "$RawUrl/assets/logo/gomium.ico" -OutFile $IconPath -UseBasicParsing
    } catch {
        $IconPath = $ExePath
    }
}

# 3. Register Gomium as a Windows Web Browser (HKCU — no admin required, matches Chrome).
$progId = "GomiumHTML"
$clsRoot = "HKCU:\Software\Classes\$progId"
New-Item -Path "$clsRoot\DefaultIcon" -Force | Out-Null
New-Item -Path "$clsRoot\shell\open\command" -Force | Out-Null
Set-ItemProperty -Path $clsRoot -Name "(Default)" -Value "Gomium HTML Document"
Set-ItemProperty -Path $clsRoot -Name "AppUserModelId" -Value "GoDeep.Gomium"
Set-ItemProperty -Path "$clsRoot\DefaultIcon" -Name "(Default)" -Value "$IconPath,0"
Set-ItemProperty -Path "$clsRoot\shell\open\command" -Name "(Default)" -Value "`"$ExePath`" `"%1`""

$clientRoot = "HKCU:\Software\Clients\StartMenuInternet\Gomium"
New-Item -Path "$clientRoot\Capabilities\FileAssociations" -Force | Out-Null
New-Item -Path "$clientRoot\Capabilities\Startmenu" -Force | Out-Null
New-Item -Path "$clientRoot\Capabilities\URLAssociations" -Force | Out-Null
New-Item -Path "$clientRoot\DefaultIcon" -Force | Out-Null
New-Item -Path "$clientRoot\shell\open\command" -Force | Out-Null

Set-ItemProperty -Path $clientRoot -Name "(Default)" -Value "Gomium"
Set-ItemProperty -Path "$clientRoot\DefaultIcon" -Name "(Default)" -Value "$IconPath,0"
Set-ItemProperty -Path "$clientRoot\shell\open\command" -Name "(Default)" -Value "`"$ExePath`""
Set-ItemProperty -Path "$clientRoot\Capabilities" -Name "ApplicationDescription" -Value "Gomium — Pure-Go web browser by GoDeep"
Set-ItemProperty -Path "$clientRoot\Capabilities" -Name "ApplicationIcon" -Value "$IconPath,0"
Set-ItemProperty -Path "$clientRoot\Capabilities" -Name "ApplicationName" -Value "Gomium"
Set-ItemProperty -Path "$clientRoot\Capabilities\Startmenu" -Name "StartMenuInternet" -Value "Gomium"
Set-ItemProperty -Path "$clientRoot\Capabilities\URLAssociations" -Name "http" -Value $progId
Set-ItemProperty -Path "$clientRoot\Capabilities\URLAssociations" -Name "https" -Value $progId
Set-ItemProperty -Path "$clientRoot\Capabilities\FileAssociations" -Name ".htm" -Value $progId
Set-ItemProperty -Path "$clientRoot\Capabilities\FileAssociations" -Name ".html" -Value $progId
Set-ItemProperty -Path "$clientRoot\Capabilities\FileAssociations" -Name ".shtml" -Value $progId
Set-ItemProperty -Path "$clientRoot\Capabilities\FileAssociations" -Name ".svg" -Value $progId

$regApps = "HKCU:\Software\RegisteredApplications"
New-Item -Path $regApps -Force | Out-Null
Set-ItemProperty -Path $regApps -Name "Gomium" -Value "Software\Clients\StartMenuInternet\Gomium\Capabilities"

# 4. Create uninstaller script & register in Windows "Installed apps".
@"
`$ErrorActionPreference = "SilentlyContinue"
Get-Process gomium | Where-Object { `$_.Path -eq "$ExePath" } | Stop-Process -Force
Remove-Item -Force (Join-Path ([Environment]::GetFolderPath("Desktop")) "Gomium.lnk")
Remove-Item -Force (Join-Path ([Environment]::GetFolderPath("Programs")) "Gomium.lnk")
Remove-Item -Recurse -Force "HKCU:\Software\Classes\GomiumHTML"
Remove-Item -Recurse -Force "HKCU:\Software\Clients\StartMenuInternet\Gomium"
Remove-ItemProperty -Path "HKCU:\Software\RegisteredApplications" -Name "Gomium"
Remove-Item -Recurse -Force "HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Gomium"
`$uPath = [Environment]::GetEnvironmentVariable("Path", "User")
if (`$uPath) {
    `$kept = (`$uPath -split ";") | Where-Object { `$_ -and `$_ -ne "$InstallDir" }
    [Environment]::SetEnvironmentVariable("Path", (`$kept -join ";"), "User")
}
Remove-Item -Recurse -Force "$InstallDir"
Write-Host "Gomium has been uninstalled." -ForegroundColor Green
"@ | Set-Content -Path $UninstPath -Encoding UTF8

$uninstKey = "HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Gomium"
New-Item -Path $uninstKey -Force | Out-Null
Set-ItemProperty -Path $uninstKey -Name "DisplayName" -Value "Gomium"
Set-ItemProperty -Path $uninstKey -Name "Publisher" -Value "GoDeep"
Set-ItemProperty -Path $uninstKey -Name "DisplayIcon" -Value "$IconPath,0"
Set-ItemProperty -Path $uninstKey -Name "InstallLocation" -Value $InstallDir
Set-ItemProperty -Path $uninstKey -Name "UninstallString" -Value "powershell.exe -NoProfile -ExecutionPolicy Bypass -File `"$UninstPath`""
Set-ItemProperty -Path $uninstKey -Name "NoModify" -Value 1 -Type DWord
Set-ItemProperty -Path $uninstKey -Name "NoRepair" -Value 1 -Type DWord

# 5. Start Menu & Desktop shortcuts.
$ws = New-Object -ComObject WScript.Shell
foreach ($dir in @([Environment]::GetFolderPath("Programs"), [Environment]::GetFolderPath("Desktop"))) {
    if ($dir -and (Test-Path $dir)) {
        $lnk = $ws.CreateShortcut((Join-Path $dir "Gomium.lnk"))
        $lnk.TargetPath       = $ExePath
        $lnk.WorkingDirectory = $InstallDir
        $lnk.Description      = "Gomium Web Browser"
        $lnk.IconLocation     = "$IconPath,0"
        $lnk.Save()
    }
}

# 6. Add %LOCALAPPDATA%\Gomium to User PATH.
$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
if (-not $userPath) { $userPath = "" }
if (($userPath -split ";") -notcontains $InstallDir) {
    $nextPath = if ($userPath) { "$userPath;$InstallDir" } else { $InstallDir }
    [Environment]::SetEnvironmentVariable("Path", $nextPath, "User")
    $env:Path = "$env:Path;$InstallDir"
}

# 7. Optional automatic settings import from Chrome/Edge/Brave/Chromium.
if ($Import) {
    Write-Host "Importing bookmarks, settings, and history from your current browser..." -ForegroundColor Yellow
    & $ExePath --import
}

Write-Host ""
Write-Host "=== Gomium is installed! ===" -ForegroundColor Green
Write-Host "  • Launch from Start Menu, Desktop, or run: gomium"
Write-Host "  • Import Chrome/Edge/Brave settings: open chrome://settings/importData or run: gomium --import"
Write-Host "  • Make default browser: Windows Settings -> Apps -> Default apps -> Gomium"
Write-Host ""

if (-not $NoLaunch) {
    Start-Process -FilePath $ExePath -ArgumentList "chrome://settings/importData"
}
