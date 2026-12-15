#!/bin/sh
# sudo tools/omarchy/autounlock.sh on|off|status
#
# TEMPORARY: lets Omarchy's encrypted root open without the passphrase, so
# the unattended native test loop (godev hwloop) survives a reboot.
#
# While it is on, the disk is NOT protected from anyone who has this Mac:
# the key sits in the initramfs on the unencrypted /boot. Turn it off when
# the loop is done.
#
#   on   adds a second, random LUKS key (asks for your passphrase once),
#        keeps it in /etc/cryptsetup-keys.d/root.key, and adds that file to
#        the initramfs, where systemd-cryptsetup finds it by itself. Your
#        passphrase keeps working, and is asked for if the key fails.
#   off  removes the key from LUKS first (copies of the file are then
#        useless for unlocking), then the file, then rebuilds the initramfs.
set -eu
die() { echo "autounlock.sh: $*" >&2; exit 1; }

name=root
keydir=/etc/cryptsetup-keys.d
key=$keydir/$name.key
conf=/etc/mkinitcpio.conf.d/99-godeep-autounlock.conf
img=/boot/initramfs-linux-aurora.img

cmd=${1:-}
case $cmd in on | off | status) ;; *) die "usage: sudo tools/omarchy/autounlock.sh on|off|status" ;; esac
[ "$(id -u)" = 0 ] || die "run it with sudo"

dev=$(cryptsetup status "$name" | sed -n 's/^ *device: *//p')
[ -n "$dev" ] && cryptsetup isLuks "$dev" || die "can't find the LUKS partition under /dev/mapper/$name"

opens() { [ -f "$key" ] && cryptsetup open --test-passphrase --key-file "$key" "$dev" 2>/dev/null; }
slots() { cryptsetup luksDump "$dev" | grep -cE '^ +[0-9]+: luks2$|^Key Slot [0-9]+: ENABLED'; }
in_image() { lsinitcpio -l "$img" | grep -qx "${key#/}"; }

case $cmd in
status)
	opens && echo "LUKS key: present and opens $dev" || echo "LUKS key: none"
	in_image && echo "initramfs: holds the key (auto-unlock ON)" || echo "initramfs: no key"
	echo "keyslots on $dev: $(slots)"
	;;
on)
	install -d -m 700 "$keydir"
	if ! opens; then
		[ ! -e "$key" ] || die "$key exists but doesn't open $dev: not touching it"
		(umask 077 && head -c 64 /dev/urandom >"$key")
		echo "Adding a second key to $dev. Type your current disk passphrase:"
		# 512 random bits need no slow key stretching
		cryptsetup luksAddKey --pbkdf pbkdf2 --pbkdf-force-iterations 1000 "$dev" "$key" || {
			rm -f "$key"
			die "no key added; nothing changed"
		}
		opens || die "the new key doesn't open $dev; run: sudo $0 off"
	fi
	chmod 400 "$key"
	echo "FILES+=($key) # temporary: tools/omarchy/autounlock.sh off removes it" >"$conf"
	chmod 644 "$conf"
	mkinitcpio -P || die "mkinitcpio failed: run 'sudo $0 off' and check it succeeds BEFORE rebooting"
	in_image || die "the key isn't in $img: run 'sudo $0 off'"
	chmod 600 "$img"
	echo
	echo "auto-unlock is ON. The disk is open to anyone with this Mac until:"
	echo "  sudo tools/omarchy/autounlock.sh off"
	;;
off)
	if opens; then
		[ "$(slots)" -ge 2 ] || die "this is the only key on $dev: refusing to remove it"
		cryptsetup luksRemoveKey "$dev" "$key"
		echo "removed the key from $dev"
	fi
	rm -f "$key" "$conf"
	mkinitcpio -P || die "mkinitcpio failed: fix it before rebooting (the LUKS key is already gone)"
	! in_image || die "$img still holds the (now useless) key file"
	echo "auto-unlock is OFF: the next boot asks for your passphrase"
	;;
esac
