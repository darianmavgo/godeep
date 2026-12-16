#!/bin/bash
# open-omarchy.sh: a second Omarchy on this Mac with no encryption and no
# passwords, in a new 50 GB partition. It is a copy of the running one.
#
#   sudo tools/omarchy/open-omarchy.sh check     look, change nothing
#   sudo tools/omarchy/open-omarchy.sh install   shrink, partition, copy, add a boot menu entry
#   sudo tools/omarchy/open-omarchy.sh switch    (before its first boot) copy /home again, then boot it by default
#   sudo tools/omarchy/open-omarchy.sh default   (from the new system) boot it by default
#
# The space comes from the end of the encrypted root, shrunk while it runs:
# filesystem, then LUKS mapping, then partition, so stopping between any two
# steps leaves a bootable disk. `install` continues where it stopped. The
# encrypted system stays installed, and stays the default until `default`.
set -euo pipefail
export LC_ALL=C PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/usr/share/omarchy/bin

DISK=/dev/nvme0n1
WANT=$((50 * 1000 ** 3))
MiB=$((1024 ** 2))
PLABEL=omarchy-open FSLABEL=OMARCHY_OPEN OSNAME="Omarchy Open" UKI=omarchyopen
ESP=/boot/efi
T=/run/open-omarchy/new TOP=/run/open-omarchy/top
SNAP=.open-omarchy-copy
DONE=etc/open-omarchy.installed

die() { echo "open-omarchy: $*" >&2; exit 1; }
say() { printf '\n== %s\n' "$*"; }
bytes() { blockdev --getsize64 "$1"; }
gb() { awk -v b="$1" 'BEGIN { printf "%.1f GB", b / 1e9 }'; }
newpart() { lsblk -nrpo NAME,PARTLABEL "$DISK" | awk -v l="$PLABEL" '$2 == l { print $1 }'; }

(( EUID == 0 )) || die "run it with sudo"
OWNER=${SUDO_USER:-}
[[ -n $OWNER || -z ${PKEXEC_UID:-} ]] || OWNER=$(id -nu "$PKEXEC_UID")
[[ -n $OWNER && $OWNER != root ]] || die "run it with sudo or pkexec from your own account"

make_default() {
  local conf=$ESP/limine.conf entry=linux-aurora
  # By name: an index would move whenever a snapshot adds a menu line.
  awk -v os="$OSNAME" -v e="$entry" '/^[[:space:]]*\// { l = $0; sub(/^[[:space:]]*/, "", l)
        if (l ~ /^\/[^\/]/) { sub(/^\/\+?/, "", l); in_os = (l == os) }
        else if (in_os && l == "//" e) found = 1 } END { exit !found }' "$conf" ||
    die "no \"$OSNAME/$entry\" entry in $conf"
  cp "$conf" "$conf.before-default"
  sed -i -E '/^(default_entry|remember_last_entry)[[:space:]]*:/d' "$conf"
  sed -i "1i default_entry: $OSNAME/$entry" "$conf"
  sync -f "$conf"
  echo "\"$OSNAME/$entry\" now boots by default. The old menu is $conf.before-default."
}
if [[ ${1:-} == default ]]; then
  [[ -f /$DONE ]] || die "run this from the new system (pick \"$OSNAME\" in the boot menu)"
  make_default
  exit 0
fi
if [[ ${1:-} == switch ]]; then
  [[ ! -f /$DONE ]] || die "this is the new system"
  NEW=$(newpart)
  [[ -n $NEW && -z $(lsblk -nro MOUNTPOINT "$NEW") ]] || die "no unmounted partition \"$PLABEL\""
  MAP=$(findmnt -nvo SOURCE /)
  mkdir -p "$T" "$TOP"
  trap 'umount "$T" 2>/dev/null || true
        [[ ! -d $TOP/$SNAP-home ]] || btrfs subvolume delete "$TOP/$SNAP-home" >/dev/null || true
        umount "$TOP" 2>/dev/null || true' EXIT
  # Its own journal means it has booted: /home there may hold newer work.
  mount -o ro,subvol=@log "$NEW" "$T"
  [[ -z $(ls -A "$T/journal" 2>/dev/null) ]] || die "the new system has been booted; its /home is not overwritten"
  umount "$T"
  mount -o ro,subvol=@ "$NEW" "$T"
  [[ -f $T/$DONE ]] || die "the new system's installation didn't finish"
  umount "$T"
  mount -o noatime,compress=zstd:1,subvol=@home "$NEW" "$T"
  mount -o subvolid=5 "$MAP" "$TOP"
  [[ ! -d $TOP/$SNAP-home ]] || btrfs subvolume delete "$TOP/$SNAP-home" >/dev/null
  btrfs subvolume snapshot -r /home "$TOP/$SNAP-home" >/dev/null
  rsync -aHAXS --numeric-ids --delete --stats --exclude='/*/.cache/go-build' --exclude='/*/.cache/google-chrome' \
    --exclude='/*/.cache/chromium' "$TOP/$SNAP-home/" "$T/" | grep -E 'files transferred|deleted|Total transferred'
  sync -f "$T"
  make_default
  exit 0
fi
[[ ${1:-} == check || ${1:-} == install ]] || die "usage: check | install | switch | default"

say "Checks (nothing is changed)"
for c in btrfs cryptsetup sfdisk partx rsync mkfs.btrfs bootctl uuidgen visudo limine-mkinitcpio; do
  command -v "$c" >/dev/null || die "$c is missing"
done
MAP=$(findmnt -no SOURCE / | sed 's/\[.*//')
[[ $(lsblk -dnro TYPE "$MAP") == crypt ]] || die "/ ($MAP) is not the encrypted root"
OLD=$(lsblk -nsrpo NAME,FSTYPE "$MAP" | awk '$2 == "crypto_LUKS" { print $1 }')
[[ $OLD == "$DISK"p* ]] || die "the encrypted root is on $OLD, not $DISK"
ESPDEV=$(findmnt -no SOURCE --mountpoint "$ESP") || die "$ESP is not mounted"
[[ -f $ESP/limine.conf ]] || die "no $ESP/limine.conf"
olduki=$(ls "$ESP"/EFI/Linux/omarchy_linux-aurora.efi) || die "the current boot image is missing"
need=$(( $(stat -c %s "$olduki") * 5 / 4 + 8 * MiB ))
free=$(( $(stat -f -c '%a * %S' "$ESP") ))
(( free > need )) || [[ -f $ESP/EFI/Linux/${UKI}_linux-aurora.efi ]] ||
  die "the EFI partition has $(gb "$free") free; a second boot image needs $(gb "$need")"
ac=$(cat /sys/class/power_supply/*-ac/online 2>/dev/null || echo 0)
charge=$(cat /sys/class/power_supply/*-battery/capacity 2>/dev/null || echo 0)
[[ $ac == 1 ]] || (( charge >= 50 )) || die "the battery is at $charge%; plug in the power adapter first"

NEW=$(newpart)
if [[ -z $NEW ]]; then
  name=${OLD##*/}
  S=$(( $(cat /sys/class/block/"$name"/start) * 512 ))
  P=$(bytes "$OLD") M=$(bytes "$MAP")
  HDR=$(( $(cryptsetup status "$MAP" | awk '$1 == "offset:" { print $2 }') * 512 ))
  # A run that stopped after shrinking the mapping has M < P - HDR.
  (( HDR > 0 && M + HDR <= P )) || die "unexpected LUKS layout: partition $P, mapping $M, data at $HDR"
  NEWSTART=$(( (S + P - WANT) / MiB * MiB ))
  NP=$(( NEWSTART - S )) NM=$(( NEWSTART - S - HDR )) NF=$(( NEWSTART - S - HDR - 256 * MiB ))
  used=$(btrfs filesystem usage -b / | awk '$1 == "Used:" { print $2; exit }')
  (( used + 15 * 1000 ** 3 < NF )) || die "the encrypted system holds $(gb "$used"); that doesn't fit in $(gb "$NF")"
  (( NP % 4096 == 0 && NM % 4096 == 0 )) || die "sizes are not multiples of 4096"
  # Resizing the mapping needs a key: find out now, not after the shrink.
  [[ -t 0 ]] || { [[ -f /crypto_keyfile.bin ]] &&
    cryptsetup open --test-passphrase --key-file /crypto_keyfile.bin "$OLD"; } ||
    die "no key file opens $OLD; run this in a terminal, where it can ask for the passphrase"
  echo "encrypted partition $OLD: $(gb "$P") -> $(gb "$NP") (holds $(gb "$used"))"
  echo "new partition:            $(gb $(( S + P - NEWSTART ))) at its end, not encrypted"
else
  [[ -z $(lsblk -nro MOUNTPOINT "$NEW") ]] || die "$NEW is mounted"
  echo "the new partition exists: $NEW ($(gb "$(bytes "$NEW")"))"
fi
echo "EFI partition $ESPDEV: $(gb "$free") free, $(gb "$need") needed"
[[ $1 == check ]] && { echo "all checks passed"; exit 0; }

# No reboot or sleep underneath it.
if [[ -z ${OPEN_OMARCHY_INHIBITED:-} ]]; then
  exec env OPEN_OMARCHY_INHIBITED=1 SUDO_USER="$OWNER" systemd-inhibit --what=shutdown:sleep:idle:handle-lid-switch \
    --who=open-omarchy --why="installing the second Omarchy" "$(readlink -f "$0")" install
fi
log=$(getent passwd "$OWNER" | cut -d: -f6)/open-omarchy.log
exec > >(tee -a "$log") 2>&1
date

if [[ -z $NEW ]]; then
  say "Backing up the partition table and the boot menu"
  B=/var/lib/open-omarchy; mkdir -p "$B"
  sfdisk -d "$DISK" >"$B/gpt.sfdisk"
  dd if="$DISK" of="$B/gpt-first.bin" bs=4096 count=64 status=none
  dd if="$DISK" of="$B/gpt-last.bin" bs=4096 skip=$(( $(bytes "$DISK") / 4096 - 64 )) status=none
  cp "$ESP/limine.conf" "$B/limine.conf"
  ! mountpoint -q /mnt/godeepdata || { mkdir -p /mnt/godeepdata/open-omarchy && cp "$B"/* /mnt/godeepdata/open-omarchy/; }
  sync

  say "Shrinking the encrypted filesystem (the slow step)"
  btrfs filesystem resize "$NF" /
  fs=$(btrfs filesystem show --raw / | awk '$1 == "devid" { print $4 }')
  (( fs <= NF )) || die "the filesystem is still $fs bytes; nothing else was changed"
  sync

  say "Shrinking the LUKS mapping"
  if [[ ! -f /crypto_keyfile.bin ]] ||
     ! cryptsetup resize "${MAP##*/}" --size $(( NM / 512 )) --key-file /crypto_keyfile.bin; then
    echo "Your disk passphrase is needed for this step."
    cryptsetup resize "${MAP##*/}" --size $(( NM / 512 ))
  fi
  (( $(bytes "$MAP") == NM )) || die "the mapping is $(bytes "$MAP") bytes, expected $NM; the partition was not changed"

  say "Changing the partition table"
  num=${OLD#"$DISK"p}
  echo "size=$(( NP / 4096 ))" | sfdisk --no-reread --no-tell-kernel --wipe never -N "$num" "$DISK"
  echo "start=$(( NEWSTART / 4096 )), size=$(( (S + P - NEWSTART) / 4096 )), type=L, name=$PLABEL" |
    sfdisk --no-reread --no-tell-kernel --wipe never --append "$DISK"
  sync
  partx -u --nr "$num" "$DISK"
  partx -a --nr "$(sfdisk -d "$DISK" | sed -n "s/^${DISK//\//\\/}p\([0-9]*\) .*name=\"$PLABEL\".*/\1/p")" "$DISK"
  udevadm settle
  (( $(bytes "$OLD") == NP )) || die "the kernel sees $OLD as $(bytes "$OLD") bytes, expected $NP; don't reboot, show Claude $log"
  btrfs filesystem resize max /
  NEW=$(newpart)
  [[ -n $NEW ]] || die "the new partition did not appear; show Claude $log"
fi

say "Formatting $NEW"
mkdir -p "$T" "$TOP"
cleanup() {
  umount -R "$T" 2>/dev/null || true
  if mountpoint -q "$TOP"; then
    for s in root home log; do
      [[ ! -d $TOP/$SNAP-$s ]] || btrfs subvolume delete "$TOP/$SNAP-$s" >/dev/null || true
    done
    umount "$TOP" || true
  fi
}
trap cleanup EXIT
if [[ $(blkid -s LABEL -o value "$NEW") == "$FSLABEL" ]]; then
  mount -o ro,subvol=@ "$NEW" "$T" 2>/dev/null && {
    [[ ! -f $T/$DONE ]] || die "the new system is already installed on $NEW; not overwriting it"
    umount "$T"
  }
fi
mkfs.btrfs -q -f -L "$FSLABEL" "$NEW"
udevadm settle
UUID=$(blkid -p -s UUID -o value "$NEW")
OPTS=noatime,compress=zstd:1
mount -o "$OPTS" "$NEW" "$T"
for s in @ @home @log @pkg; do btrfs subvolume create "$T/$s" >/dev/null; done
umount "$T"
mount -o "$OPTS,subvol=@" "$NEW" "$T"
mkdir -p "$T"/{home,var/log,var/cache/pacman/pkg,boot/efi,proc,sys,dev,run,tmp}
mount -o "$OPTS,subvol=@home" "$NEW" "$T/home"
mount -o "$OPTS,subvol=@log" "$NEW" "$T/var/log"
mount -o "$OPTS,subvol=@pkg" "$NEW" "$T/var/cache/pacman/pkg"

say "Copying the system (a few minutes)"
mount -o subvolid=5 "$MAP" "$TOP"
for s in root home log; do
  [[ ! -d $TOP/$SNAP-$s ]] || btrfs subvolume delete "$TOP/$SNAP-$s" >/dev/null
done
btrfs subvolume snapshot -r / "$TOP/$SNAP-root" >/dev/null
btrfs subvolume snapshot -r /home "$TOP/$SNAP-home" >/dev/null
btrfs subvolume snapshot -r /var/log "$TOP/$SNAP-log" >/dev/null
copy() { rsync -aHAXS --numeric-ids "$@"; }
# The key that opens the encrypted disk must not land on an open one.
copy --exclude=/crypto_keyfile.bin --exclude='/.crypto_keyfile*' --exclude='/.snapshots/*' \
  --exclude='/tmp/*' --exclude='/var/tmp/*' --exclude='/var/lib/open-omarchy' \
  --exclude=/var/lib/omarchy/passwordless-login \
  --exclude=/etc/mkinitcpio.conf.d/99-omarchy-passwordless-login.conf \
  --exclude=/etc/limine-entry-tool.d/omarchy-passwordless-login.conf \
  --exclude='/etc/systemd/system/*omarchy-passwordless-login-expire.service' \
  --exclude='/etc/systemd/system/*/omarchy-passwordless-login-expire.service' \
  "$TOP/$SNAP-root/" "$T/"
copy --exclude='/*/.cache/go-build' --exclude='/*/.cache/google-chrome' --exclude='/*/.cache/chromium' \
  "$TOP/$SNAP-home/" "$T/home/"
copy --exclude='/journal/*' "$TOP/$SNAP-log/" "$T/var/log/"
copy --exclude=/efi --exclude=/lost+found /boot/ "$T/boot/"
[[ ! -e $T/crypto_keyfile.bin ]] || die "the disk key was copied; stopping"

say "Making it its own system, without encryption or passwords"
[[ -d $T/.snapshots ]] && rmdir "$T/.snapshots"
btrfs subvolume create "$T/.snapshots" >/dev/null; chmod 750 "$T/.snapshots"
oldfs=$(findmnt -no UUID /)
sed -i -E -e "s/UUID=$oldfs/UUID=$UUID/" -e '/^[^#]\S*\s+\/boot\s/d' "$T/etc/fstab"
[[ ! -f $T/etc/crypttab ]] || sed -i -E '/^[[:space:]]*root[[:space:]]/d' "$T/etc/crypttab"
uuidgen | tr -d - >"$T/etc/machine-id"; chmod 444 "$T/etc/machine-id"
sed -i -E '/^GRUB_CMDLINE/s/ ?(rd\.)?luks\.[a-z]+=[^ "]*//g' "$T/etc/default/grub"
sed -i -E -e "s/^TARGET_OS_NAME=.*/TARGET_OS_NAME=\"$OSNAME\"/" \
  -e "s/^CUSTOM_UKI_NAME=.*/CUSTOM_UKI_NAME=\"$UKI\"/" "$T/etc/default/limine"
grep -q "^TARGET_OS_NAME=\"$OSNAME\"" "$T/etc/default/limine" && grep -q "^CUSTOM_UKI_NAME=\"$UKI\"" "$T/etc/default/limine" ||
  die "$T/etc/default/limine has no name to change"
# The small EFI partition has no room for two systems' snapshot boot images.
systemctl --root="$T" disable limine-snapper-sync.service >/dev/null 2>&1 || true
echo "$OWNER ALL=(ALL:ALL) NOPASSWD: ALL" >"$T/etc/sudoers.d/99-open-omarchy"
chmod 440 "$T/etc/sudoers.d/99-open-omarchy"
visudo -cqf "$T/etc/sudoers.d/99-open-omarchy" || die "the sudo rule is not valid"
cat >"$T/etc/polkit-1/rules.d/00-open-omarchy.rules" <<RULE
// open-omarchy.sh: no password dialogs for the owner at this machine.
polkit.addRule(function(action, subject) {
  if (subject.user == "$OWNER" && subject.local && subject.active) return polkit.Result.YES;
});
RULE
chmod 644 "$T/etc/polkit-1/rules.d/00-open-omarchy.rules"
sed -E '/^[[:space:]]*(#|$)/d' "$T/etc/fstab"

say "Building its boot image and menu entry"
cp "$ESP/limine.conf" "$ESP/limine.conf.before-open"
oldsum=$(b2sum <"$olduki")
mount "$ESPDEV" "$T/boot/efi"
mount -t proc proc "$T/proc"
mount --rbind /sys "$T/sys"; mount --make-rslave "$T/sys"
mount --rbind /dev "$T/dev"; mount --make-rslave "$T/dev"
mount -t tmpfs tmpfs "$T/run"; mkdir -p "$T/run/udev" "$T/run/lock"; mount --bind /run/udev "$T/run/udev"
restore() { cp "$ESP/limine.conf.before-open" "$ESP/limine.conf"; rm -f "$ESP/EFI/Linux/${UKI}"_*.efi; sync; die "$*; the boot menu was put back as it was"; }
chroot "$T" /usr/bin/limine-mkinitcpio || restore "building the boot image failed"
newuki=$ESP/EFI/Linux/${UKI}_linux-aurora.efi
[[ -s $newuki ]] || restore "no boot image was made"
cmd=$(bootctl kernel-inspect "$newuki" | sed -n 's/^ *Cmdline: //p')
[[ $cmd == *"root=UUID=$UUID"* && $cmd != *luks* ]] || restore "the boot image's command line is wrong: $cmd"
[[ $(b2sum <"$olduki") == "$oldsum" ]] || restore "the encrypted system's boot image changed"
grep -q 'EFI/Linux/omarchy_linux-aurora.efi' "$ESP/limine.conf" || restore "the encrypted system's menu entry is gone"
grep -q "EFI/Linux/${UKI}_linux-aurora.efi" "$ESP/limine.conf" || restore "the new menu entry is missing"
# Time to pick: the menu otherwise shows for a second, or not at all.
sed -i -E -e 's/^timeout[[:space:]]*:.*/timeout: 15/' -e 's/^quiet[[:space:]]*:.*/quiet: no/' "$ESP/limine.conf"
date >"$T/$DONE"
sync
grep -nE '^(timeout|quiet|default_entry|remember_last_entry)|^ */' "$ESP/limine.conf"
df -h "$T" | tail -1

say "Done"
echo "Reboot and pick \"$OSNAME\" in the boot menu. The encrypted Omarchy is still there."
echo "Once the new one is up: sudo tools/omarchy/open-omarchy.sh default"
