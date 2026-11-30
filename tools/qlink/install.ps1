#Requires -Version 5.1
<#
.SYNOPSIS
    Installs the godeep qlink QUIC client for Windows (amd64 / arm64) without
    requiring administrator privileges.

.EXAMPLE
    irm https://raw.githubusercontent.com/darianmavgo/godeep/main/tools/qlink/install.ps1 | iex
#>

$ErrorActionPreference = 'Stop'

$Repo = if ($env:QLINK_REPO) { $env:QLINK_REPO } else { 'darianmavgo/godeep' }
$Version = if ($env:QLINK_VERSION) { $env:QLINK_VERSION } else { 'latest' }

$Arch = switch ($env:PROCESSOR_ARCHITECTURE) {
    'ARM64' { 'arm64' }
    'AMD64' { 'amd64' }
    default {
        if ([Environment]::Is64BitOperatingSystem) { 'amd64' }
        else { throw "Unsupported architecture: $env:PROCESSOR_ARCHITECTURE" }
    }
}

$Asset = "qlink-windows-$Arch.exe"
$BaseUrl = if ($Version -eq 'latest') {
    "https://github.com/$Repo/releases/latest/download"
} else {
    "https://github.com/$Repo/releases/download/$Version"
}

$InstallDir = Join-Path $env:LOCALAPPDATA 'Programs\qlink'
$Dest = Join-Path $InstallDir 'qlink.exe'
$TmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("qlink-install-" + [Guid]::NewGuid().ToString('N'))

New-Item -ItemType Directory -Force -Path $InstallDir, $TmpDir | Out-Null

try {
    $BinTmp = Join-Path $TmpDir $Asset
    $SumsTmp = Join-Path $TmpDir 'SHA256SUMS.txt'

    Write-Host "Downloading $Asset from $BaseUrl ..."
    Invoke-WebRequest -UseBasicParsing -Uri "$BaseUrl/$Asset" -OutFile $BinTmp
    Invoke-WebRequest -UseBasicParsing -Uri "$BaseUrl/SHA256SUMS.txt" -OutFile $SumsTmp

    $ExpectedLine = Get-Content $SumsTmp | Where-Object { $_ -match "\s+\*?$([regex]::Escape($Asset))$" } | Select-Object -First 1
    if (-not $ExpectedLine) {
        throw "Could not find checksum for $Asset in SHA256SUMS.txt"
    }
    $ExpectedHash = ($ExpectedLine -split '\s+')[0].ToLowerInvariant()
    $ActualHash = (Get-FileHash -Algorithm SHA256 -Path $BinTmp).Hash.ToLowerInvariant()

    if ($ActualHash -ne $ExpectedHash) {
        throw "SHA-256 mismatch for $Asset! Expected $ExpectedHash, got $ActualHash"
    }
    Write-Host "Verified SHA-256: $ActualHash"

    Move-Item -Force -Path $BinTmp -Destination $Dest
} finally {
    Remove-Item -Recurse -Force -ErrorAction SilentlyContinue $TmpDir
}

# Add %LOCALAPPDATA%\Programs\qlink to the user's PATH if not already present.
$UserPath = [Environment]::GetEnvironmentVariable('Path', 'User')
if (-not $UserPath) { $UserPath = '' }
$Parts = $UserPath -split ';' | Where-Object { $_ -ne '' }
if ($Parts -notcontains $InstallDir) {
    $NewPath = ($Parts + $InstallDir) -join ';'
    [Environment]::SetEnvironmentVariable('Path', $NewPath, 'User')
    $env:Path = "$env:Path;$InstallDir"
    Write-Host "Added $InstallDir to your user PATH."
}

Write-Host ""
Write-Host "qlink installed to $Dest"
Write-Host "Usage: qlink <HOST>:5640 <exec CMD | logs | shot OUT.jpg | view | demo>"
