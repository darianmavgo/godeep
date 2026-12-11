#!/bin/sh
# bootgodeep.sh [-n] [-y] [-d]
#
# On Omarchy: make the next boot godeep and reboot into it now, with
# whatever godeep is already installed (no build; native.sh -r builds and
# installs first).
#
#   (none)  next boot only is godeep (asahi-bless --next), then reboot
#           after 5 s (Ctrl-C to stay). After godeep, the default boot
#           volume comes back (usually Omarchy).
#   -d      make godeep the default boot too, so godeep's own reboot comes
#           back to godeep (native.sh -D, or the boot picker, undoes it)
#   -y      reboot at once, no 5 s countdown
#   -n      set the next boot but don't reboot
#
# No password once `sudo tools/omarchy/nosudo.sh` has run (it allows
# passwordless asahi-bless).
set -u
here=$(cd "$(dirname "$0")" && pwd)
. "$here/lib.sh"

REBOOT=1 WAIT=5 DEFAULT=0
while getopts nyd o; do
	case $o in
	n) REBOOT=0 ;;
	y) WAIT=0 ;;
	d) DEFAULT=1 ;;
	*) die "usage: bootgodeep.sh [-n] [-y] [-d]" ;;
	esac
done
[ "$(id -u)" != 0 ] || die "run as yourself, not root"
have asahi-bless || die "no asahi-bless"
sudo -n -l /usr/bin/asahi-bless >/dev/null 2>&1 || warn "asahi-bless will ask for your password (sudo tools/omarchy/nosudo.sh stops that)"

# Which godeep slot will boot (if the boot partition can be mounted as us).
mnt=/mnt/bootgodeep1
if grep -q '^[^#]*[[:space:]]/mnt/bootgodeep1[[:space:]]' /etc/fstab && mount "$mnt" 2>/dev/null; then
	[ -f "$mnt/m1n1/boot.bin" ] || { umount "$mnt"; die "godeep's boot partition has no m1n1/boot.bin: install godeep first (native.sh)"; }
	slot="neither slot (an older install)"
	for k in stable latest; do
		[ -f "$mnt/godeep/$k.bin" ] && cmp -s "$mnt/godeep/$k.bin" "$mnt/m1n1/boot.bin" && slot=$k
	done
	say "godeep boots its $slot slot (native.sh -S stable|latest switches)"
	umount "$mnt"
fi

if [ "$DEFAULT" = 1 ]; then
	sudo asahi-bless --set-boot godeep --yes || die "asahi-bless --set-boot godeep failed"
fi
sudo asahi-bless --next --set-boot godeep --yes || die "asahi-bless failed: choose godeep in the boot picker (hold the power button)"
say "next boot: $(sudo asahi-bless --get-boot --next 2>&1); after that: $(sudo asahi-bless --get-boot 2>&1)"

[ "$REBOOT" = 1 ] || { say "not rebooting (-n): reboot when ready"; exit 0; }
sync
if [ "$WAIT" -gt 0 ]; then
	say "rebooting into godeep in $WAIT s (Ctrl-C to stay)"
	sleep "$WAIT"
fi
exec systemctl reboot
