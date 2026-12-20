#!/usr/bin/env bash
# mount-omarchy-macos.sh: probe and read-only mount the unencrypted Omarchy
# Btrfs partition (/dev/disk0s11, @home) on macOS using godeep's pure-Go
# fs/btrfs + pkg/nfs3 + tools/anylinuxfs stack (no VM, no FUSE, no kext).
#
# Usage:
#   sudo tools/omarchy/mount-omarchy-macos.sh              # probe + mount @home at /tmp/omarchy-home
#   sudo tools/omarchy/mount-omarchy-macos.sh --unmount    # unmount /tmp/omarchy-home
#   sudo DEV=/dev/disk0s11 SUBVOL=@ MNT=/tmp/omarchy-root tools/omarchy/mount-omarchy-macos.sh
set -euo pipefail

if [[ ${EUID:-$(id -u)} -ne 0 ]]; then
  echo "mount-omarchy-macos: run with sudo:" >&2
  echo "  sudo $0 $*" >&2
  exit 1
fi

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
BIN="$REPO_ROOT/bin/godeep"

DEV="${DEV:-/dev/disk0s11}"
SUBVOL="${SUBVOL:-@home}"
MNT="${MNT:-/tmp/omarchy-home}"
STALE_TEST_MNT="/private/var/folders/_t/s05vtj8d72j58h6nqm4p4xjr0000gn/T/TestMacOSMount1566122496/002"

# Clean up the leftover test mount from earlier debugging if still present.
if mount | grep -Fq " on $STALE_TEST_MNT "; then
  echo "== Cleaning up stale NFS test mount"
  /sbin/umount -f "$STALE_TEST_MNT" || true
fi

# Build bin/godeep as the invoking user so the Go build cache stays user-owned.
if [[ ! -x "$BIN" ]]; then
  echo "== Building $BIN"
  if [[ -n "${SUDO_USER:-}" ]]; then
    sudo -u "$SUDO_USER" bash -lc "cd '$REPO_ROOT' && go build -o '$BIN' ./cmd/godeep"
  else
    (cd "$REPO_ROOT" && go build -o "$BIN" ./cmd/godeep)
  fi
fi

if [[ "${1:-}" == "--unmount" || "${1:-}" == "unmount" ]]; then
  echo "== Unmounting $MNT"
  "$BIN" anylinuxfs unmount "$MNT" || /sbin/umount -f "$MNT" || true
  "$BIN" anylinuxfs status
  exit 0
fi

echo "== Probing $DEV"
"$BIN" anylinuxfs probe "$DEV"

echo
echo "== Listing top-level entries of $DEV (subvol=$SUBVOL) directly via pure-Go fs/btrfs"
"$BIN" anylinuxfs ls --subvol "$SUBVOL" "$DEV"

echo
if mount | grep -Fq " on $MNT "; then
  echo "== $MNT is already mounted"
else
  echo "== Mounting $DEV (subvol=$SUBVOL) read-only at $MNT via pure-Go localhost NFSv3"
  mkdir -p "$MNT"
  "$BIN" anylinuxfs mount --subvol "$SUBVOL" --mountpoint "$MNT" "$DEV"
fi

echo
echo "== Active anylinuxfs mounts"
"$BIN" anylinuxfs status

echo
echo "== Contents of $MNT"
ls -la "$MNT"
echo
echo "Done. Read files under $MNT directly (no sudo needed). Unmount later with:"
echo "  sudo $0 --unmount"
