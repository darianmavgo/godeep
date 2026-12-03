<#
.SYNOPSIS
  Check and connect from Windows 11 to godeep on a MacBook Pro over USB-C (CDC-NCM + qlink).

.DESCRIPTION
  1. Verifies the Mac's USB CDC-NCM gadget (VID_1209&PID_0002 / UsbNcm Host Device) is present and started.
  2. Waits for the UsbNcm network adapter to be Up with an APIPA (169.254.x.y) IPv4 address.
  3. Builds bin\qlink.exe and bin\godeep-hosted.exe if missing (or with -Rebuild).
  4. Tests the live QUIC link to 169.254.15.15:5640 using qlink.exe.
  5. With -Shell, launches bin\godeep-hosted.exe interactively (`target sh ...`, `target push -reboot`).

.EXAMPLE
  powershell -ExecutionPolicy Bypass -File tools\usb-connect-windows.ps1
  powershell -ExecutionPolicy Bypass -File tools\usb-connect-windows.ps1 -Shell
  powershell -ExecutionPolicy Bypass -File tools\usb-connect-windows.ps1 -Cmd "lsdev"
#>
param(
    [string]$Target      = "usb",
    [string]$Cmd         = "uptime; ifconfig; lsdev usbgadget",
    [int]$WaitSeconds    = 10,
    [switch]$Rebuild,
    [switch]$Shell
)

$ErrorActionPreference = "Stop"
$RepoRoot = Split-Path -Parent $PSScriptRoot

function Step($m) { Write-Host ""; Write-Host "== $m ==" -ForegroundColor Cyan }
function Ok($m)   { Write-Host "OK  $m" -ForegroundColor Green }
function Warn($m) { Write-Host "!   $m" -ForegroundColor Yellow }
function Fail($m) { Write-Host "ERR $m" -ForegroundColor Red }

# ---------- 1. USB CDC-NCM device check ----------
Step "USB CDC-NCM gadget (VID_1209&PID_0002)"
$usbDevs = @(Get-PnpDevice -PresentOnly -ErrorAction SilentlyContinue | Where-Object {
    $_.InstanceId -match 'VID_1209&PID_0002' -or $_.FriendlyName -match 'UsbNcm|godeep USB Ethernet'
})
if ($usbDevs.Count -eq 0) {
    $badUsb = @(Get-PnpDevice -PresentOnly -ErrorAction SilentlyContinue | Where-Object {
        $_.Class -eq "USB" -and $_.Status -ne "OK"
    })
    if ($badUsb.Count -gt 0) {
        foreach ($b in $badUsb) {
            Fail "$($b.FriendlyName) [$($b.Class)] -> $($b.Status): $($b.Problem) ($($b.InstanceId))"
        }
        Warn "USB enumeration failed on this port. Unplug the USB-C cable for 2 seconds, then replug it."
        exit 1
    }
    Fail "No godeep USB-C gadget (VID_1209&PID_0002 / UsbNcm) detected."
    Warn "Make sure the Mac is booted into godeep and the USB-C data cable is plugged in (left-rear port)."
    exit 1
}

$ncmError = $false
foreach ($d in $usbDevs) {
    $prob = Get-PnpDeviceProperty -InstanceId $d.InstanceId -KeyName DEVPKEY_Device_ProblemStatus -ErrorAction SilentlyContinue
    $code = if ($prob -and $prob.Data) { " (ProblemStatus 0x$("{0:X8}" -f [uint32]$prob.Data))" } else { "" }
    if ($d.Status -eq "OK") {
        Ok "$($d.FriendlyName) [$($d.Class)] -> $($d.Status) ($($d.InstanceId))"
    } else {
        Fail "$($d.FriendlyName) [$($d.Class)] -> $($d.Status): $($d.Problem)$code ($($d.InstanceId))"
        $ncmError = $true
    }
}
if ($ncmError) {
    Warn "UsbNcm Host Device did not start cleanly. Check 'lsdev usbgadget' on the Mac and replug the cable."
    exit 1
}

# ---------- 2. Network adapter & APIPA IPv4 ----------
Step "UsbNcm network adapter & 169.254.x.y address"
$netPnpIds = @($usbDevs | Where-Object { $_.Class -eq "Net" } | Select-Object -ExpandProperty InstanceId)
$deadline = (Get-Date).AddSeconds($WaitSeconds)
$nic = $null
$ip  = $null
$waited = $false
while ($true) {
    $nic = Get-NetAdapter -ErrorAction SilentlyContinue | Where-Object {
        ($netPnpIds -contains $_.PnPDeviceID) -or ($_.InterfaceDescription -match 'UsbNcm|godeep USB Ethernet')
    } | Select-Object -First 1

    if ($nic -and $nic.Status -eq "Up") {
        $ip = Get-NetIPAddress -InterfaceIndex $nic.ifIndex -AddressFamily IPv4 -ErrorAction SilentlyContinue |
            Where-Object { $_.IPAddress -notlike "127.*" } |
            Select-Object -First 1
        if ($ip) { break }
    }

    if ((Get-Date) -ge $deadline) { break }
    if (-not $waited) {
        Warn "Waiting up to ${WaitSeconds}s for UsbNcm link + Windows 169.254.x.y APIPA address..."
        $waited = $true
    }
    Start-Sleep -Seconds 2
}

if (-not $nic) {
    Fail "No UsbNcm network adapter found."
    exit 1
}
if ($nic.Status -ne "Up") {
    Fail "$($nic.Name) ($($nic.InterfaceDescription)) is $($nic.Status) (LinkSpeed: $($nic.LinkSpeed))."
    exit 1
}
Ok "$($nic.Name) ($($nic.InterfaceDescription)): $($nic.Status), $($nic.LinkSpeed), MAC $($nic.MacAddress)"

if (-not $ip) {
    Fail "$($nic.Name) has no IPv4 address yet (Windows APIPA can take ~60s; rerun or assign 169.254.15.16/16)."
    exit 1
}
Ok "Windows IP: $($ip.IPAddress)/$($ip.PrefixLength)  <->  Mac target: 169.254.15.15:5640"

# ---------- 3. Ensure Windows binaries exist ----------
Step "Windows binaries (bin\qlink.exe, bin\godeep-hosted.exe)"
$qlinkExe  = Join-Path $RepoRoot "bin\qlink.exe"
$hostedExe = Join-Path $RepoRoot "bin\godeep-hosted.exe"

Push-Location $RepoRoot
try {
    if ($Rebuild -or -not (Test-Path $qlinkExe)) {
        Write-Host "Building bin\qlink.exe..."
        & go build -o $qlinkExe ./tools/qlink
        if ($LASTEXITCODE -ne 0) { throw "go build ./tools/qlink failed" }
    }
    if ($Rebuild -or -not (Test-Path $hostedExe)) {
        Write-Host "Building bin\godeep-hosted.exe..."
        & go build -o $hostedExe ./cmd/godeep-hosted
        if ($LASTEXITCODE -ne 0) { throw "go build ./cmd/godeep-hosted failed" }
    }
    Ok "Ready: $qlinkExe"
    Ok "Ready: $hostedExe"

    # ---------- 4. Live QUIC test ----------
    Step "Testing qlink ($Target -> 169.254.15.15:5640)"
    $prev = $ErrorActionPreference
    $ErrorActionPreference = "Continue"
    try {
        & $qlinkExe $Target exec $Cmd
        $rc = $LASTEXITCODE
    } finally {
        $ErrorActionPreference = $prev
    }
    if ($rc -ne 0) {
        Fail "qlink exec failed (exit $rc). On the Mac, check 'ifconfig' (should show 169.254.15.15/16) and 'dmesg | grep qlinkd'."
        exit $rc
    }
    Ok "Connected to godeep on MacBook Pro over USB-C!"

    Write-Host ""
    Write-Host "Useful commands:" -ForegroundColor Cyan
    Write-Host "  .\bin\godeep-hosted.exe                   # dev station shell (target sh ..., target logs, target push -reboot)"
    Write-Host "  .\bin\qlink.exe usb exec `"lsdev`"          # run a single command"
    Write-Host "  .\bin\qlink.exe usb view                  # live screen viewer at http://127.0.0.1:5644"

    if ($Shell) {
        Step "Starting godeep-hosted.exe"
        & $hostedExe
    }
} finally {
    Pop-Location
}
