#!/bin/bash
# lan-ssh: let another machine on your LAN (e.g. a Windows PC) ssh into
# godeep running in the Parallels GoDeep VM.
#
#   tools/lan-ssh.sh KEY [--port N] [--no-boot]
#
# KEY is that machine's SSH public key: a .pub file, or the key text itself
# in quotes ("ssh-ed25519 AAAA... you@pc"). On Windows, run
# tools/lan-ssh-windows.ps1 first: it makes the key, copies this exact command
# to the clipboard, and sets up `ssh godeep` on the PC.
#
# It does two things:
#   1. Adds a Parallels port forward on the Shared network: port N on this
#      Mac (default 2022) -> godeep's sshd (GoDeep VM, port 22). The VM's
#      own address (10.211.55.x) is NAT'd behind the Mac and unreachable
#      from other machines.
#   2. Authorizes KEY: saves it in bin/ssh/authorized_keys.extra, which
#      `make keys` builds into every image from now on, then rebuilds and
#      reboots the VM (make parallelsmax) so godeep has it. --no-boot skips
#      the reboot (the key takes effect at the next make parallels).
#
# Rerunning is safe: the key is added once, the forward is replaced.
# Undo: prlsrvctl net set Shared --nat-tcp-del godeep-ssh, and remove the
# line from bin/ssh/authorized_keys.extra.
set -euo pipefail

REPO=$(cd "$(dirname "$0")/.." && pwd)
VM=${PD_VM:-GoDeep}
RULE=godeep-ssh
PORT=2022
BOOT=1
KEY=""

bold=$'\e[1m' grn=$'\e[32m' ylw=$'\e[33m' red=$'\e[31m' off=$'\e[0m'
ok()   { printf '%s✓%s %s\n' "$grn" "$off" "$*"; }
warn() { printf '%s!%s %s\n' "$ylw" "$off" "$*"; }
die()  { printf '%s✗ %s%s\n' "$red" "$*" "$off" >&2; exit 1; }

while [ $# -gt 0 ]; do
	case "$1" in
	--port) PORT=${2:?--port needs a number}; shift 2 ;;
	--port=*) PORT=${1#--port=}; shift ;;
	--no-boot) BOOT=0; shift ;;
	-h | --help) sed -n '2,25p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
	-*) die "unknown option $1 (see --help)" ;;
	*) [ -z "$KEY" ] || die "only one KEY, please (see --help)"; KEY=$1; shift ;;
	esac
done
[ -n "$KEY" ] || die "usage: tools/lan-ssh.sh KEY [--port N] [--no-boot]   (KEY: the other machine's .pub file or key text)"
[[ "$PORT" =~ ^[0-9]+$ ]] && [ "$PORT" -ge 1024 ] && [ "$PORT" -le 65535 ] || die "--port must be 1024-65535"
command -v prlsrvctl >/dev/null || die "prlsrvctl not found: is Parallels Desktop installed?"
prlctl list -a 2>/dev/null | grep -q " $VM\$" || die "no Parallels VM named $VM (set PD_VM=...)"

# ---------- 3. the key ----------
printf '\n%s== Authorize the key ==%s\n' "$bold" "$off"
if [ -f "$KEY" ]; then
	line=$(grep -v '^[[:space:]]*\(#\|$\)' "$KEY" | head -1)
else
	line=$KEY
fi
line=$(printf '%s' "$line" | tr -d '\r') # a key copied from Windows ends in CRLF
case "$line" in
*PRIVATE\ KEY*) die "that's a private key: give the .pub file (the public half) instead" ;;
esac
tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT
printf '%s\n' "$line" >"$tmp"
fp=$(ssh-keygen -l -f "$tmp" 2>/dev/null) || die "not an SSH public key: $line"
body=$(awk '{ print $2 }' "$tmp")

extra="$REPO/bin/ssh/authorized_keys.extra"
mkdir -p "$REPO/bin/ssh"
touch "$extra"
if awk -v b="$body" '$2 == b { found = 1 } END { exit !found }' "$extra"; then
	ok "already authorized: $fp"
else
	printf '%s\n' "$line" >>"$extra"
	ok "authorized: $fp (saved in bin/ssh/authorized_keys.extra)"
fi

# ---------- 1. the port forward ----------
printf '\n%s== Forward Mac port %s to godeep'"'"'s sshd ==%s\n' "$bold" "$PORT" "$off"
if lsof -nP -iTCP:"$PORT" -sTCP:LISTEN 2>/dev/null | grep -qv '^COMMAND.*\|prl_naptd'; then
	lsof -nP -iTCP:"$PORT" -sTCP:LISTEN | sed 's/^/    /'
	die "something on this Mac already listens on port $PORT: pick another with --port"
fi
if prlsrvctl net info Shared 2>/dev/null | grep -q "$RULE"; then
	prlsrvctl net set Shared --nat-tcp-del "$RULE" >/dev/null
fi
prlsrvctl net set Shared --nat-tcp-add "$RULE,$PORT,$VM,22" ||
	die "Parallels refused the port forward (try running this from an admin account)"
ok "Parallels Shared network: Mac port $PORT -> $VM port 22 (rule $RULE)"

fw=/usr/libexec/ApplicationFirewall/socketfilterfw
if [ -x "$fw" ] && "$fw" --getglobalstate 2>/dev/null | grep -qi enabled; then
	warn "the macOS firewall is on: if Windows can't connect, allow incoming"
	warn "connections for Parallels in System Settings > Network > Firewall > Options"
fi

# ---------- build the key into godeep ----------
if [ "$BOOT" = 1 ]; then
	printf '\n%s== Rebuild and reboot godeep with the key (make parallelsmax) ==%s\n' "$bold" "$off"
	make -C "$REPO" parallelsmax
	ok "godeep restarted with the key"
else
	warn "--no-boot: the key works after the next make parallels / parallelsmax"
fi

# ---------- what to type on the other machine ----------
ip=""
for ifc in en0 en1 en2; do
	ip=$(ipconfig getifaddr "$ifc" 2>/dev/null || true)
	[ -n "$ip" ] && break
done
host=$ip
[ -n "$host" ] || host="<this Mac's LAN IP>"
printf '\n%s== On the Windows PC (PowerShell) ==%s\n' "$bold" "$off"
printf '    ssh -p %s root@%s\n\n' "$PORT" "$host"
printf 'Or add this to %%USERPROFILE%%\\.ssh\\config and just type: ssh godeep\n\n'
cat <<CFG
    Host godeep
        HostName $host
        Port $PORT
        User root
CFG
[ -n "$ip" ] || warn "couldn't find this Mac's LAN IP: System Settings > Network shows it"
printf '\nThe Mac must be awake and Parallels running the %s VM.\n' "$VM"
