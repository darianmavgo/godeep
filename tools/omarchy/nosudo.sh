#!/bin/sh
# sudo tools/omarchy/nosudo.sh
#
# One-time setup so tools/omarchy/native.sh (make native, make slots, ...)
# runs without a password. Run it once with sudo from your own account; it
# changes three things, each shown as it goes:
#
#   /etc/fstab  GODEEPDATA mounted at /mnt/godeepdata owned by you (was
#               root), and godeep's boot partition BOOTGODEEP1 at
#               /mnt/bootgodeep1, not mounted at boot ("noauto"), that you
#               may mount and unmount ("user"). Both "nofail": a missing
#               partition never stops Omarchy booting. The old file is kept
#               as /etc/fstab.before-godeep.
#   /etc/sudoers.d/godeep-native
#               passwordless sudo for exactly two commands: asahi-bless
#               (picks the boot volume; with any arguments), and reading
#               Omarchy's own /boot/efi/m1n1/boot.bin (native.sh builds
#               godeep's from it; the ESP is root-only).
#   /mnt/godeepdata, /mnt/bootgodeep1
#               made if missing; GODEEPDATA remounted with the new owner.
#
# Undo: sudo rm /etc/sudoers.d/godeep-native, then put back
# /etc/fstab.before-godeep and sudo systemctl daemon-reload.
set -eu
die() { echo "nosudo.sh: $*" >&2; exit 1; }

[ "$(id -u)" = 0 ] || die "run it with sudo"
user=${SUDO_USER:-}
[ -n "$user" ] && [ "$user" != root ] || die "run it with sudo from your own account (SUDO_USER is $user)"
uid=$(id -u "$user")
gid=$(id -g "$user")
bless=$(command -v asahi-bless) || die "no asahi-bless"
cat=$(command -v cat)
[ -e /dev/disk/by-label/BOOTGODEEP1 ] || die "no partition labelled BOOTGODEEP1"
[ -e /dev/disk/by-label/GODEEPDATA ] || die "no partition labelled GODEEPDATA"
omarchy=$(findmnt -n -o SOURCE /boot/efi 2>/dev/null || true)
esp=$(readlink -f /dev/disk/by-label/BOOTGODEEP1)
[ "$esp" != "$omarchy" ] || die "BOOTGODEEP1 is Omarchy's boot partition: refusing"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

echo "--- /etc/fstab"
[ -f /etc/fstab.before-godeep ] || cp -p /etc/fstab /etc/fstab.before-godeep
# drop earlier godeep lines (ours or hand-written), keep everything else
grep -v -E '^[^#]*[[:space:]](/mnt/godeepdata|/mnt/bootgodeep1)[[:space:]]' /etc/fstab |
	grep -v '^# godeep (tools/omarchy/nosudo.sh)' >"$work/fstab" || true
cat >>"$work/fstab" <<EOF
# godeep (tools/omarchy/nosudo.sh): its partitions owned by $user, so native.sh needs no sudo
LABEL=GODEEPDATA   /mnt/godeepdata   vfat  nofail,user,uid=$uid,gid=$gid,umask=022  0 0
LABEL=BOOTGODEEP1  /mnt/bootgodeep1  vfat  noauto,nofail,user,sync,uid=$uid,gid=$gid,umask=022  0 0
EOF
findmnt --verify --tab-file "$work/fstab" >/dev/null 2>&1 || {
	findmnt --verify --tab-file "$work/fstab" >&2
	die "the new fstab doesn't verify; /etc/fstab is unchanged"
}
diff -u /etc/fstab "$work/fstab" || true
install -m 644 -o root -g root "$work/fstab" /etc/fstab
mkdir -p /mnt/godeepdata /mnt/bootgodeep1
systemctl daemon-reload

echo "--- GODEEPDATA"
if mountpoint -q /mnt/godeepdata; then
	umount /mnt/godeepdata || die "can't unmount /mnt/godeepdata (in use? close what uses it and rerun)"
fi
mount /mnt/godeepdata || die "can't mount GODEEPDATA from the new fstab (the old one is /etc/fstab.before-godeep)"
su "$user" -s /bin/sh -c 'test -w /mnt/godeepdata' || die "/mnt/godeepdata isn't writable by $user after remounting"
echo "  /mnt/godeepdata: owned by $user"

echo "--- /etc/sudoers.d/godeep-native"
cat >"$work/sudoers" <<EOF
# godeep (tools/omarchy/nosudo.sh): native.sh without a password
$user ALL=(root) NOPASSWD: $bless
$user ALL=(root) NOPASSWD: $cat /boot/efi/m1n1/boot.bin
EOF
visudo -cqf "$work/sudoers" || die "the sudoers rule doesn't parse; nothing installed"
install -m 440 -o root -g root "$work/sudoers" /etc/sudoers.d/godeep-native
cat /etc/sudoers.d/godeep-native
su "$user" -s /bin/sh -c "sudo -n -l $bless >/dev/null 2>&1" ||
	die "the rule is installed but sudo doesn't apply it: does /etc/sudoers have @includedir /etc/sudoers.d?"

echo "done: make native no longer asks for a password"
