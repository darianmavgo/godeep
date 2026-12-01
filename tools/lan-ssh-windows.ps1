<#
.SYNOPSIS
  Windows side of tools/lan-ssh.sh: ssh from this PC into godeep running in
  the Parallels GoDeep VM on a Mac on the same LAN.

.DESCRIPTION
  1. Checks for the OpenSSH client (built into Windows 10/11).
  2. Makes this PC's SSH key (%USERPROFILE%\.ssh\id_ed25519) if it has none.
  3. Copies the public key to the clipboard and prints the one command to
     run on the Mac: tools/lan-ssh.sh "<this key>" (it authorizes the key in
     godeep and forwards the Mac's port to the VM).
  4. Adds "Host godeep" to %USERPROFILE%\.ssh\config, so `ssh godeep` works.
  5. Tests the connection (rerun after the Mac side is done).

  Rerunning is safe: the key is kept, the config entry is replaced.

.PARAMETER MacHost
  The Mac's address on the LAN: its IP (tools/lan-ssh.sh prints it), or its
  Bonjour name, e.g. Your-MacBook.local (System Settings > General > Sharing
  shows it), which keeps working when the IP changes.

.PARAMETER Port
  The Mac port forwarded to godeep (tools/lan-ssh.sh --port; default 2022).

.EXAMPLE
  powershell -ExecutionPolicy Bypass -File tools\lan-ssh-windows.ps1 -MacHost 192.168.1.20
#>
param(
    [Parameter(Mandatory = $true)][string]$MacHost,
    [int]$Port = 2022,
    [string]$HostAlias = "godeep"
)
$ErrorActionPreference = "Stop"

function Ok($m)   { Write-Host "OK  $m" -ForegroundColor Green }
function Warn($m) { Write-Host "!   $m" -ForegroundColor Yellow }
function Step($m) { Write-Host ""; Write-Host "== $m ==" -ForegroundColor Cyan }

# ---------- 1. OpenSSH client ----------
Step "OpenSSH client"
if (-not (Get-Command ssh -ErrorAction SilentlyContinue) -or -not (Get-Command ssh-keygen -ErrorAction SilentlyContinue)) {
    Write-Host "ssh isn't installed. In an admin PowerShell, run:" -ForegroundColor Red
    Write-Host "    Add-WindowsCapability -Online -Name OpenSSH.Client~~~~0.0.1.0"
    Write-Host "(or Settings > System > Optional features > OpenSSH Client), then rerun this script."
    exit 1
}
Ok ((Get-Command ssh).Source)

# ---------- 2. this PC's key ----------
Step "This PC's SSH key"
$sshDir = Join-Path $env:USERPROFILE ".ssh"
$key    = Join-Path $sshDir "id_ed25519"
New-Item -ItemType Directory -Force -Path $sshDir | Out-Null
if (Test-Path "$key.pub") {
    Ok "using $key.pub"
} else {
    Write-Host "Making $key (a passphrase is optional: Enter for none)."
    & ssh-keygen -t ed25519 -f $key -C "$env:USERNAME@$env:COMPUTERNAME"
    if ($LASTEXITCODE -ne 0 -or -not (Test-Path "$key.pub")) { throw "ssh-keygen failed" }
    Ok "made $key.pub"
}
$pub = (Get-Content "$key.pub" -Raw).Trim()

# ---------- 3. what to run on the Mac ----------
Step "On the Mac (in the godeep repo), run"
$macCmd = "tools/lan-ssh.sh `"$pub`""
Write-Host ""
Write-Host "    $macCmd" -ForegroundColor White
Write-Host ""
try {
    Set-Clipboard -Value $macCmd
    Ok "copied to the clipboard: paste it into the Mac's terminal (e.g. via Universal Clipboard, a chat, or an email to yourself)"
} catch {
    Warn "couldn't copy to the clipboard: copy the line above by hand"
}

# ---------- 4. ~/.ssh/config ----------
Step "ssh config ($HostAlias)"
$config = Join-Path $sshDir "config"
$begin  = "# >>> $HostAlias (tools/lan-ssh-windows.ps1) >>>"
$end    = "# <<< $HostAlias <<<"
$block  = @(
    $begin,
    "Host $HostAlias",
    "    HostName $MacHost",
    "    Port $Port",
    "    User root",
    "    IdentityFile $key",
    "    IdentitiesOnly yes",
    $end
) -join "`n"
$old = if (Test-Path $config) { [IO.File]::ReadAllText($config) } else { "" }
$pattern = "(?s)" + [regex]::Escape($begin) + ".*?" + [regex]::Escape($end) + "\r?\n?"
if ($old -match $pattern) {
    $new = [regex]::Replace($old, $pattern, $block + "`n")
} else {
    if ($old -match "(?m)^\s*Host\s+$([regex]::Escape($HostAlias))\s*$") {
        Warn "$config already has its own 'Host $HostAlias' entry; the first one wins in ssh, so remove it if 'ssh $HostAlias' goes elsewhere"
    }
    $sep = if ($old -and -not $old.EndsWith("`n")) { "`n" } else { "" }
    $new = $old + $sep + $block + "`n"
}
# OpenSSH can't read a config with a UTF-8 byte order mark: write without one.
[IO.File]::WriteAllText($config, $new, (New-Object System.Text.UTF8Encoding($false)))
Ok "$config -> Host $HostAlias = root@${MacHost}:$Port"

# ---------- 5. test ----------
Step "Test"
$reach = $false
try {
    $c = New-Object System.Net.Sockets.TcpClient
    $reach = $c.ConnectAsync($MacHost, $Port).Wait(3000) -and $c.Connected
    $c.Close()
} catch { $reach = $false }
if (-not $reach) {
    Warn "nothing answers at ${MacHost}:$Port yet. On the Mac: run the command above,"
    Warn "make sure Parallels is running the GoDeep VM, and that the macOS firewall allows Parallels."
    Warn "Then rerun this script, or just: ssh $HostAlias"
    exit 0
}
Ok "${MacHost}:$Port answers"
& ssh -o BatchMode=yes -o ConnectTimeout=5 -o StrictHostKeyChecking=accept-new $HostAlias uptime
if ($LASTEXITCODE -eq 0) {
    Ok "logged in to godeep. From now on:  ssh $HostAlias"
} else {
    Warn "connected, but the login test failed. Either godeep doesn't have this key yet:"
    Warn "run the Mac command above (it rebuilds godeep with the key); or your key has a"
    Warn "passphrase, which this test can't type: just run  ssh $HostAlias"
}
