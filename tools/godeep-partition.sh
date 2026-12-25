#!/bin/bash
# godeep-partition: install godeep next to Macintosh HD and Omarchy.
#
#   tools/godeep-partition.sh            install (shrink macOS if needed, then
#                                        create the "godeep" boot entry; the
#                                        Asahi installer's menus are answered
#                                        for you)
#   tools/godeep-partition.sh finish     after the reboot: add GODEEPDATA, build
#                                        (if needed) and make m1n1 boot
#                                        bin/godeep-arm64/godeep-applem1.img directly, in
#                                        place of U-Boot (rerun to update godeep)
#   tools/godeep-partition.sh install    only (re)install the godeep image
#   --uboot                              keep U-Boot: it autoboots godeep via
#                                        extlinux.conf (but on a Mac with Omarchy
#                                        it may boot Omarchy instead)
#   --no-autoboot                        keep U-Boot and let it stop at its
#                                        prompt (boot godeep by hand)
#   tools/godeep-partition.sh icon       only set the boot picker icon (the
#                                        godeep logo, assets/logo/godeep.icns;
#                                        install and finish do it too)
#   tools/godeep-partition.sh status     show where things stand (read-only)
#   tools/godeep-partition.sh slot2      create BOOTGODEEP2 (2nd GoDeep boot slot,
#                                        ~same size as BOOTGODEEP1); dry-run safe
#   tools/godeep-partition.sh undo       remove godeep and give the space back
#   --dry-run                            show every command, change nothing
#   GODEEP_GB=20 tools/godeep-partition.sh   use 20 GB instead of 12
#
# What it does is documented step by step in docs/mac/PartitioningMac.md.
# Every change asks for confirmation; nothing touches Omarchy or recoveryOS.

set -euo pipefail

GODEEP_GB="${GODEEP_GB:-12}"
DRY=0
YES=0
AUTOBOOT=1
DIRECT=1 # m1n1 boots godeep itself (m1n1/boot.bin's U-Boot payload replaced)
CMD="setup"
for a in "$@"; do
	case "$a" in
	--dry-run) DRY=1 ;;
	--yes | -y) YES=1 ;;
	--uboot) DIRECT=0 ;;
	--no-autoboot) DIRECT=0; AUTOBOOT=0 ;;
	setup | status | undo | install | icon | slot2) CMD="$a" ;;
	finish | data) CMD=finish ;;
	-h | --help) sed -n '2,28p' "$0"; exit 0 ;;
	*) echo "unknown argument: $a (try --help)"; exit 2 ;;
	esac
done

bold=$'\033[1m'; red=$'\033[31m'; grn=$'\033[32m'; ylw=$'\033[33m'; off=$'\033[0m'
say()  { printf '%s\n' "$*"; }
ok()   { printf '%s✓%s %s\n' "$grn" "$off" "$*"; }
warn() { printf '%s!%s %s\n' "$ylw" "$off" "$*"; }
die()  { printf '%s✗ %s%s\n' "$red" "$*" "$off" >&2; exit 1; }
step() { printf '\n%s== %s ==%s\n' "$bold" "$*" "$off"; }

run() { # run a command that changes the disk (or show it in --dry-run)
	printf '  %s$ %s%s\n' "$bold" "$*" "$off"
	if [ "$DRY" = 1 ]; then say "  (dry run: not executed)"; return 0; fi
	"$@"
}

confirm() { # confirm "question" -> requires typing "godeep" (unless --yes)
	if [ "$DRY" = 1 ]; then say "  (dry run: would ask: $1)"; return 0; fi
	if [ "$YES" = 1 ]; then return 0; fi
	printf '\n%s%s%s\n  Type %sgodeep%s to continue, anything else to stop: ' "$bold" "$1" "$off" "$bold" "$off"
	read -r answer </dev/tty
	[ "$answer" = "godeep" ] || die "stopped; nothing was changed by this step"
}

pause() {
	[ "$DRY" = 1 ] && return 0
	printf '\n%s' "$1"; read -r _ </dev/tty
}

plist() { plutil -extract "$1" raw - 2>/dev/null; }
gb() { awk -v b="$1" 'BEGIN { printf "%.1f GB", b / 1e9 }'; }

# ---------- facts about this Mac ----------

[ "$(uname -s)" = Darwin ] || die "run this on macOS"
[ "$(uname -m)" = arm64 ] || die "this is for Apple Silicon Macs"

CONTAINER=$(diskutil info -plist / | plist APFSContainerReference) || die "can't find the macOS container"
STORE=$(diskutil info -plist / | plist APFSPhysicalStores.0.APFSPhysicalStore) || die "can't find the macOS partition"
DISK=${STORE%s*}
REPO=$(cd "$(dirname "$0")/.." && pwd)
# The Mac build (BOARD=applem1), not bin/godeep-arm64/godeep-virt.img (that one is the VM image).
IMAGE="$REPO/bin/godeep-arm64/godeep-applem1.img"

layout() { diskutil list "$DISK"; }
has() { layout | grep -q "$1"; }
# godeep's boot partition: BOOTGODEEP1 since 2026-12-03, "EFI - GODEE…" as the Asahi installer names it
godeep_esp() { layout | awk 'toupper($0) ~ /EFI - GODEE|BOOTGODEEP1/ { print $NF }'; }
godeep_esp2() { layout | awk 'toupper($0) ~ /BOOTGODEEP2/ { print $NF }'; }
esp_size_bytes() { # size of BOOTGODEEP1 in bytes (fallback 500 MiB)
	local esp=$1 b
	b=$(diskutil info -plist "$esp" 2>/dev/null | plist TotalSize || true)
	if [ -n "$b" ] && [ "$b" -gt 0 ] 2>/dev/null; then
		printf '%d' "$b"
	else
		printf '%d' $((500 * 1024 * 1024))
	fi
}
godeep_container() { # container whose volume is named "godeep"
	diskutil apfs list | awk '
		/APFS Container Reference:/ { c = $NF }
		/Name: +godeep \(/ { print c; exit }'
}
free_bytes() { # largest free-space gap on the disk (bytes, approx from diskutil)
	layout | awk '/\(free space\)/ {
		for (i = 1; i <= NF; i++) if ($i ~ /^[0-9.]+$/ && $(i+1) ~ /^(KB|MB|GB|TB)$/) {
			m = ($(i+1) == "KB") ? 1e3 : ($(i+1) == "MB") ? 1e6 : ($(i+1) == "GB") ? 1e9 : 1e12
			v = $i * m; if (v > max) max = v
		}
	} END { printf "%d", max + 0 }'
}
others_snapshot() { # every partition line except the macOS one, sizes included
	layout | grep -E '^ +[0-9]+:' | grep -v "$STORE\$" || true
}

show_status() {
	step "Disk layout ($DISK)"
	layout | sed 's/^/  /'
	say ""
	say "  macOS container:      $CONTAINER on $STORE"
	if has "EFI - OMARC"; then ok "Omarchy found (EFI - OMARC)"; else warn "no Omarchy ESP found"; fi
	local c esp
	c=$(godeep_container || true); esp=$(godeep_esp || true)
	if [ -n "$c" ]; then ok "godeep boot entry: stub container $c, ESP ${esp:-?}"; else say "  godeep boot entry:    not installed"; fi
	if has GODEEPDATA; then ok "GODEEPDATA partition present"; else say "  GODEEPDATA:           not created"; fi
	local esp2
	esp2=$(godeep_esp2 || true)
	if [ -n "$esp2" ]; then ok "BOOTGODEEP2 (GoDeep boot slot 2): $esp2"; else say "  BOOTGODEEP2:          not created (slot2)"; fi
	local f; f=$(free_bytes)
	if [ "$f" -gt 0 ]; then say "  free space on disk:   $(gb "$f")"; fi
}

# ---------- setup: shrink macOS, then the Asahi installer ----------

setup() {
	say "${bold}godeep partition setup${off}  (${GODEEP_GB} GB for godeep; GODEEP_GB=… to change)"
	[ "$DRY" = 1 ] && warn "dry run: nothing will be changed"

	step "1/4 Checks"
	if [ -n "$(godeep_container || true)" ]; then
		ok "the godeep boot entry already exists"
		say "  Next: tools/godeep-partition.sh finish   (adds GODEEPDATA, copies godeep), or: status"
		exit 0
	fi
	pmset -g batt | grep -q "AC Power" && ok "on AC power" || die "plug in the power adapter first"
	has "EFI - OMARC" && ok "Omarchy is present and will not be touched" || warn "no Omarchy found; continuing (godeep doesn't need it)"
	fdesetup status | grep -q "On" && ok "FileVault on (fine: you're logged in, the disk is unlocked)" || ok "FileVault off"
	if tmutil listlocalsnapshots / 2>/dev/null | grep -q "com.apple.TimeMachine"; then
		warn "Time Machine local snapshots exist; they can block shrinking."
		say "  If step 2 fails, run: tmutil thinlocalsnapshots / 999999999999 4"
	else
		ok "no Time Machine local snapshots"
	fi
	local last
	last=$(tmutil latestbackup 2>/dev/null || true)
	if [ -n "$last" ]; then
		ok "latest Time Machine backup: ${last##*/}"
	else
		warn "no Time Machine backup found. Back up first if you can: this repartitions your only disk."
	fi

	local limits cur minpref want existing_free
	limits=$(diskutil apfs resizeContainer "$CONTAINER" limits -plist)
	cur=$(printf '%s' "$limits" | plist CurrentSize)
	minpref=$(printf '%s' "$limits" | plist MinimumSizePreferred)
	existing_free=$(free_bytes)

	want=$((GODEEP_GB * 1000000000))
	if [ "$existing_free" -ge "$want" ]; then
		ok "there is already $(gb "$existing_free") of free space: no need to shrink macOS"
		SHRINK=0
	else
		SHRINK=1
		NEW=$(((cur - want + existing_free) / 4096 * 4096))
		[ "$NEW" -gt $((minpref + 20000000000)) ] || die "macOS can't shrink that far (minimum $(gb "$minpref") + 20 GB headroom)"
		ok "Macintosh HD: $(gb "$cur") now -> $(gb "$NEW") (minimum it could shrink to: $(gb "$minpref"))"
	fi

	step "2/4 Make room"
	if [ "$SHRINK" = 1 ]; then
		say "  This shrinks the Macintosh HD container by ${GODEEP_GB} GB. Your files are unaffected:"
		say "  the space comes from the container's unused part. The free gap appears right"
		say "  after Macintosh HD, i.e. between macOS and Omarchy."
		local before after
		before=$(others_snapshot)
		confirm "Shrink Macintosh HD by ${GODEEP_GB} GB?"
		run sudo diskutil apfs resizeContainer "$CONTAINER" "${NEW}B"
		if [ "$DRY" = 0 ]; then
			after=$(others_snapshot)
			[ "$before" = "$after" ] && ok "every other partition (Omarchy, recoveryOS, …) is unchanged" ||
				die "other partitions changed unexpectedly; stop and compare 'diskutil list $DISK' with docs/mac/TargetMyMac.md §6.1"
			ok "free space now: $(gb "$(free_bytes)")"
		fi
	else
		ok "skipped"
	fi

	step "3/4 Create the godeep boot entry"
	cat <<EOF
  This uses the Asahi installer (the tool Omarchy used) to create a small boot
  container + boot partition named ${bold}godeep${off} in the free space. Its menus are
  answered for you; it only offers godeep (m1n1 + U-Boot + boot partition), and
  it never touches Macintosh HD or Omarchy.

  You'll be asked for:
    - ${bold}Enter${off} on its welcome screen
    - your ${bold}sudo password${off}, then your ${bold}macOS login password${off} (to approve the boot entry)
    - ${bold}Enter${off} to shut down when it's done

  After it shuts down: wait 25 seconds, ${bold}press and hold${off} the power button until
  "Loading startup options" appears, choose ${bold}godeep${off}, and follow the prompts.
  The installer prints these steps again just before shutting down.
EOF
	pause "  Press Enter to start (Ctrl-C to stop here)… "
	run_installer

	step "4/4 After the reboot"
	say "  Back in macOS, run:  ${bold}tools/godeep-partition.sh finish${off}"
	say "  It adds the GODEEPDATA partition and copies godeep onto the boot partition."
}

# ---------- the Asahi installer, answered for godeep ----------

ASAHI_CDN=https://cdn.asahilinux.org
ASAHI_DATA=https://github.com/AsahiLinux/asahi-installer-data/raw/prod/data/installer_data.json
ASAHI_DATA_ALT=https://alx.sh/installer_data.json

# godeep_auto.py runs the installer's own main.py, but first trims its OS list
# to one "godeep" entry (the UEFI-only boot chain) and answers its menus:
# "install into free space", that OS, and the name godeep. Any other question
# (e.g. passwords) is passed through to you. If the installer comes back to its
# main menu (meaning the install didn't happen), it quits instead of looping.
write_auto_py() {
	cat >"$1" <<'PY'
import json, logging, runpy, sys
import util

data = json.load(open("installer_data.json"))
uefi = [o for o in data["os_list"]
        if o["name"].startswith("UEFI environment only") and not o.get("expert")]
if len(uefi) != 1:
    sys.exit("godeep: this installer version has no single 'UEFI environment only' "
             "option; see docs/mac/TargetMyMac.md §6.5 to do this step by hand")
godeep = dict(uefi[0], name="godeep (m1n1 + U-Boot + boot partition)",
              default_os_name="godeep")
json.dump({"os_list": [godeep]}, open("installer_data.json", "w"), indent=1)

ANSWERS = {"Action": "f", "OS": "1", "OS name": "godeep"}
answered = set()
real_prompt = util.input_prompt

def auto_prompt(*args):
    prompt = "".join(str(a) for a in args)
    key = prompt.split(" (")[0].rstrip(": ").strip()
    if key not in ANSWERS:
        return real_prompt(*args)
    if key in answered:
        if key == "Action":
            util.p_error("godeep: the installer is back at its main menu, so the install "
                         "didn't happen (see the messages above). Quitting.")
            return "q"
        return real_prompt(*args)
    answered.add(key)
    print(f"» {prompt}{ANSWERS[key]}   (answered for godeep)")
    logging.info(f"INPUT (godeep auto): {ANSWERS[key]!r}")
    return ANSWERS[key]

util.input_prompt = auto_prompt
sys.argv[0] = "main.py"
runpy.run_path("main.py", run_name="__main__")
PY
}

run_installer() {
	if [ "$DRY" = 1 ]; then
		say "  (dry run: would download the Asahi installer from $ASAHI_CDN and run it"
		say "   with the menus answered: install into free space, godeep, name 'godeep')"
		return 0
	fi
	local w ver
	w=$(mktemp -d /tmp/godeep-install.XXXXXX)
	say "  Downloading the installer into ${w}…"
	ver=$(curl -fsSL "$ASAHI_CDN/installer/latest") || die "can't reach $ASAHI_CDN (are you online?)"
	curl -fsSL -o "$w/installer.tar.gz" "$ASAHI_CDN/installer/installer-$ver.tar.gz" || die "download of installer $ver failed"
	curl -fsSL -o "$w/installer_data.json" "$ASAHI_DATA" ||
		curl -fsSL -o "$w/installer_data.json" "$ASAHI_DATA_ALT" || die "can't download installer_data.json"
	tar xf "$w/installer.tar.gz" -C "$w"
	ok "Asahi installer $ver"
	write_auto_py "$w/godeep_auto.py"
	sed 's/main\.py/godeep_auto.py/' "$w/install.sh" >"$w/godeep-install.sh"
	grep -q godeep_auto.py "$w/godeep-install.sh" || die "installer $ver changed its layout; see docs/mac/TargetMyMac.md §6.5 to do this step by hand"
	# No REPORT/REPORT_TAG: nothing is sent to Asahi's install statistics.
	(cd "$w" && sudo -E env DISTRO=godeep DISTRO_DOCS="docs/mac/TargetMyMac.md §6" \
		REPO_BASE="$ASAHI_CDN" INSTALLER_BASE="$ASAHI_CDN/installer" \
		caffeinate -dis sh ./godeep-install.sh) ||
		die "the installer stopped; its log is $w/installer.log"
	# Reaching here means it quit without shutting down.
	[ -n "$(godeep_container || true)" ] || die "the installer finished without creating godeep; its log is $w/installer.log"
}

# ---------- the boot picker icon ----------

# volume_icon makes the godeep logo the icon of the godeep entry in Startup
# Options (hold the power button). Like the Asahi installer does with its
# logo: .VolumeIcon.icns at the root of the stub's System volume, plus the
# Finder "has custom icon" flag on the volume.
volume_icon() {
	local icon="$REPO/assets/logo/godeep.icns" c sysvol mnt mounted_here=""
	step "Boot picker icon (the godeep logo)"
	[ -f "$icon" ] || { warn "no $icon (run make logo): icon unchanged"; return 0; }
	c=$(godeep_container || true)
	[ -n "$c" ] || { warn "no godeep stub container: icon unchanged"; return 0; }
	sysvol=$(diskutil apfs list "$c" | awk '/APFS Volume Disk \(Role\):.*\(System\)/ { print $(NF-1); exit }')
	[ -n "$sysvol" ] || { warn "no System volume in $c: icon unchanged"; return 0; }
	[ "$(diskutil info -plist "$sysvol" | plist VolumeName)" = godeep ] ||
		{ warn "$sysvol isn't the volume named godeep: icon unchanged"; return 0; }
	mnt=$(diskutil info -plist "$sysvol" | plist MountPoint || true)
	if [ -z "$mnt" ]; then
		run diskutil mount "$sysvol" >/dev/null && mounted_here=1
		mnt=$(diskutil info -plist "$sysvol" | plist MountPoint || true)
	fi
	if [ "$DRY" = 1 ] && [ -z "$mnt" ]; then
		say "  (dry run: would copy $icon to the godeep volume's .VolumeIcon.icns)"
		return 0
	fi
	[ -n "$mnt" ] || { warn "couldn't mount $sysvol: icon unchanged"; return 0; }
	if cmp -s "$icon" "$mnt/.VolumeIcon.icns"; then
		ok "already the godeep logo ($mnt/.VolumeIcon.icns)"
	else
		# macOS mounts the stub's System volume read-only. It isn't sealed,
		# so remount it writable for the copy, then read-only again.
		local ro=""
		if [ "$(diskutil info -plist "$sysvol" | plist WritableVolume)" = false ]; then
			ro=1
			run sudo mount -u -w "$mnt" || { warn "couldn't make $mnt writable: icon unchanged"; return 0; }
		fi
		if run sudo cp "$icon" "$mnt/.VolumeIcon.icns" &&
			run sudo xattr -wx com.apple.FinderInfo \
				0000000000000000040000000000000000000000000000000000000000000000 "$mnt"; then
			ok "the godeep entry in Startup Options now shows the godeep logo"
		else
			warn "couldn't write $mnt/.VolumeIcon.icns: icon unchanged (godeep itself is installed)"
		fi
		[ -n "$ro" ] && { run sudo mount -u -r "$mnt" || true; }
	fi
	[ -n "$mounted_here" ] && run diskutil unmount "$sysvol" >/dev/null
	return 0
}

# ---------- finish: GODEEPDATA + the godeep image ----------

finish() {
	local esp f mnt
	esp=$(godeep_esp || true)
	[ -n "$esp" ] || die "no godeep boot partition (BOOTGODEEP1 or EFI - GODEE…) yet: run tools/godeep-partition.sh first and finish the installer"

	step "GODEEPDATA partition"
	if has GODEEPDATA; then
		ok "already exists"
	else
		f=$(free_bytes)
		if [ "$f" -gt 500000000 ]; then
			say "  $(gb "$f") of FAT32 right after the godeep boot partition ($esp)"
			confirm "Create the GODEEPDATA partition?"
			run sudo diskutil addPartition "$esp" FAT32 GODEEPDATA 0
		else
			warn "no free space left for it; skipping (godeep doesn't need it to boot)"
		fi
	fi

	# Optional second GoDeep boot slot (same size as BOOTGODEEP1). Not created
	# automatically: free space after GODEEPDATA is usually gone. Use `slot2`.
	if [ -z "$(godeep_esp2 || true)" ]; then
		say "  BOOTGODEEP2 (slot 2): not present — run: tools/godeep-partition.sh slot2"
	fi

	install_image "$esp"
	volume_icon
	show_status
	boot_help "$esp"
}

# ---------- slot2: second GoDeep boot partition (BOOTGODEEP2) ----------
#
# Layout goal (between macOS and Omarchy):
#   … | godeep stub APFS | BOOTGODEEP1 (~500 MB ESP) | BOOTGODEEP2 (~same) | GODEEPDATA | Omarchy …
#
# Naming note: before this slot existed, GODEEPDATA's GPT *name* was sometimes
# "bootgodeep2" while its FAT label stayed GODEEPDATA. The new boot slot uses
# FAT label BOOTGODEEP2 and GPT name bootgodeep2. Code finds GODEEPDATA by FAT
# label; if you still have the old GPT name on GODEEPDATA, rename it to
# "godeepdata" on Omarchy (sgdisk -c) so it does not collide — see
# docs/mac/PartitioningMac.md §6.6a.
#
# This command never touches Omarchy or macOS containers. It prefers free
# space; shrinking GODEEPDATA is offered only with an explicit confirm.

slot2() {
	local esp esp2 sz mb f data_id
	esp=$(godeep_esp || true)
	[ -n "$esp" ] || die "no BOOTGODEEP1 yet: run tools/godeep-partition.sh setup/finish first"
	esp2=$(godeep_esp2 || true)
	if [ -n "$esp2" ]; then
		ok "BOOTGODEEP2 already exists: $esp2"
		show_status
		return 0
	fi
	sz=$(esp_size_bytes "$esp")
	mb=$(( (sz + 1024*1024 - 1) / (1024*1024) ))
	[ "$mb" -lt 100 ] && mb=500
	step "Create BOOTGODEEP2 (GoDeep boot slot 2, ${mb} MB to match BOOTGODEEP1)"
	say "  BOOTGODEEP1: $esp ($(gb "$sz"))"
	say "  New partition: FAT32 label BOOTGODEEP2, GPT name bootgodeep2, type EFI/FAT"
	say "  Position: in the godeep gap between macOS and Omarchy (after BOOTGODEEP1)"
	f=$(free_bytes)
	data_id=$(layout | awk '/GODEEPDATA/ { print $NF; exit }')
	if [ "$f" -ge "$sz" ]; then
		say "  free space available: $(gb "$f")"
		confirm "Create BOOTGODEEP2 (${mb} MB FAT32) from free space after $esp?"
		# diskutil sizes: e.g. 500M. addPartition relative to $esp grows after it
		# when free space follows; if GODEEPDATA already fills the gap, this fails
		# and the shrink path below applies.
		run sudo diskutil addPartition "$esp" FAT32 BOOTGODEEP2 "${mb}M"
	elif [ -n "$data_id" ]; then
		warn "no free space ≥ $(gb "$sz"); BOOTGODEEP2 needs room taken back from GODEEPDATA"
		say "  Plan: shrink GODEEPDATA by ${mb} MB, then create BOOTGODEEP2 in the freed gap."
		say "  Back up GODEEPDATA first. This does not touch macOS or Omarchy."
		confirm "Shrink GODEEPDATA and create BOOTGODEEP2 (${mb} MB)?"
		# macOS: resizeVolume leaves free space after the volume on the same disk.
		local cur newb
		cur=$(diskutil info -plist "$data_id" | plist TotalSize || true)
		[ -n "$cur" ] || die "can't read GODEEPDATA size"
		newb=$((cur - sz))
		[ "$newb" -gt $((2 * 1024 * 1024 * 1024)) ] || die "GODEEPDATA would shrink below 2 GB; free space another way"
		run sudo diskutil resizeVolume "$data_id" "${newb}B"
		# After shrink, free space sits after GODEEPDATA; add BOOTGODEEP2 after BOOTGODEEP1
		# only works if free space is contiguous after $esp. If free space is after
		# GODEEPDATA, create relative to GODEEPDATA then note the physical order.
		run sudo diskutil addPartition "$esp" FAT32 BOOTGODEEP2 "${mb}M" || \
			run sudo diskutil addPartition "$data_id" FAT32 BOOTGODEEP2 "${mb}M"
	else
		die "need free space or a GODEEPDATA volume to carve BOOTGODEEP2 from (see PartitioningMac.md §6.6a)"
	fi
	esp2=$(godeep_esp2 || true)
	if [ -n "$esp2" ]; then
		ok "BOOTGODEEP2 created: $esp2"
		say "  Populate with: mount it and write godeep/Image.gz (or make goboot-push once GoBoot netload is up)"
		say "  On Omarchy, set GPT name: sgdisk -c N:bootgodeep2 /dev/nvme0n1  (N = partition number)"
	else
		warn "BOOTGODEEP2 label not visible yet; check diskutil list and FAT label"
	fi
	show_status
}

# ---------- install: the Mac kernel image on godeep's boot partition ----------

image_stale() { # missing, or older than any Go/assembly source that goes into it
	[ ! -f "$IMAGE" ] && return 0
	[ -n "$(find "$REPO/kernel" "$REPO/board/applem1" "$REPO/drivers" "$REPO/programs" \
		"$REPO/cmd/godeep" "$REPO/arch" -newer "$IMAGE" \
		\( -name '*.go' -o -name '*.s' \) 2>/dev/null | head -1)" ]
}

install_image() {
	local esp=$1 part mnt was_mounted
	[ "$esp" != "$(layout | awk '/EFI - OMARC/ { print $NF }')" ] || die "refusing: $esp is Omarchy's boot partition"
	part=${esp##*s} # GPT entry number = U-Boot's partition number (nvme 0:N)

	step "Build the Mac image (bin/godeep-arm64/godeep-applem1.img)"
	if image_stale; then
		say "  missing or older than the sources: building it (make image BOARD=applem1)"
		if [ "$DRY" = 1 ]; then
			say "  (dry run: not built)"
		else
			make -C "$REPO" -s image BOARD=applem1 || die "build failed: see CLAUDE.md for the godeep toolchain"
		fi
	fi
	if [ -f "$IMAGE" ]; then
		ok "$(basename "$IMAGE"): $(($(stat -f %z "$IMAGE") / 1024)) KB, built $(stat -f %Sm "$IMAGE")"
	fi

	step "Copy godeep onto its boot partition ($esp)"
	# m1n1/boot.bin is rebuilt on the host before anything is mounted, so a
	# failure here changes nothing. go runs as you, never under sudo.
	local tool="" newboot=""
	if [ "$DIRECT" = 1 ] && [ "$DRY" = 0 ]; then
		tool=$(mktemp -d /tmp/godeep-m1n1boot.XXXXXX)
		# tools/m1n1boot is a godeep subcommand (cmd/godeep), not a program of its own
		(cd "$REPO" && go build -o "$tool/godeep" ./cmd/godeep) || die "can't build godeep (for godeep m1n1boot)"
	fi
	was_mounted=$(diskutil info -plist "$esp" | plist MountPoint || true)
	# EFI partitions need root to mount on current macOS. With
	# tools/godeep-esp.sh set up, a helper mounts it owned by you, with no
	# password, and the copies below need no sudo either.
	local esphelper=/usr/local/libexec/godeep-esp
	if [ "$DRY" = 0 ] && [ -x "$esphelper" ] && sudo -n "$esphelper" mount >/dev/null 2>&1; then
		: # mounted (or already was) without a password
	elif [ -n "$was_mounted" ]; then
		esphelper=""
	else
		esphelper=""
		run sudo diskutil mount "$esp"
	fi
	mnt=$(diskutil info -plist "$esp" | plist MountPoint || true)
	if [ "$DRY" = 1 ]; then
		say "  (dry run: would copy $IMAGE to ${mnt:-<boot partition>}/godeep.img"
		if [ "$DIRECT" = 1 ]; then
			say "   and pack GoBoot -> godeep into m1n1/boot.bin)"
		elif [ "$AUTOBOOT" = 1 ]; then
			say "   and write extlinux/extlinux.conf so U-Boot boots it automatically)"
		fi
		return 0
	fi
	[ -n "$mnt" ] || die "couldn't mount $esp"
	local S="" # write as root if the mount isn't ours
	[ -w "$mnt" ] || S=sudo
	put() { $S tee "$1" >/dev/null; } # put FILE < content

	local boot="$mnt/m1n1/boot.bin" saved="$mnt/m1n1/boot.bin.uboot"
	if [ "$DIRECT" = 1 ]; then
		newboot="$tool/boot.bin"
		if [ -z "${GOBOOT_BIN:-}" ] || [ ! -f "$GOBOOT_BIN" ]; then
			# GOBOOT_LOADER=1: goboot.bin only. The kernel image is $IMAGE.
			make -C "$REPO" -s goboot GOBOOT_LOADER=1 || die "GoBoot build failed (toolchain: make goos-godeep-goarch-arm64)"
			GOBOOT_BIN="$REPO/bin/goboot/goboot.bin"
		fi
		what=$("$tool/godeep" goboot pack -goboot "$GOBOOT_BIN" -kernel "$IMAGE" -bootargs "${BOOTARGS:-}" -o "$newboot") || die "couldn't pack GoBoot boot.bin"
		say "  $what"
		confirm "Install GoBoot -> godeep on the godeep boot partition?"
	elif [ "$AUTOBOOT" = 1 ]; then
		confirm "Copy godeep.img to the godeep boot partition and make U-Boot boot it automatically?"
	else
		confirm "Copy godeep.img to the godeep boot partition?"
	fi
	if [ "$DIRECT" = 1 ]; then
		# GoBoot embeds the compressed kernel directly in m1n1/boot.bin, so
		# legacy uncompressed godeep.img / godeep.img.prev (230+ MB) are unused
		# and would exhaust the 500 MB EFI partition.
		[ -f "$mnt/godeep.img.prev" ] && run $S rm -f "$mnt/godeep.img.prev"
		[ -f "$mnt/godeep.img" ] && run $S rm -f "$mnt/godeep.img"
		run $S mkdir -p "$mnt/m1n1"
		# Only rotate boot.bin -> boot.bin.prev if boot.bin is larger than 1 MB
		# (avoids overwriting a good backup with a truncated failed copy).
		local rotated=""
		if [ -f "$boot" ] && [ "$(stat -f %z "$boot" 2>/dev/null || echo 0)" -gt 1048576 ]; then
			run $S mv -f "$boot" "$mnt/m1n1/boot.bin.prev"
			rotated=1
		else
			[ -f "$boot" ] && run $S rm -f "$boot"
		fi
		# If the ESP lacks space for newboot alongside boot.bin.prev, drop boot.bin.prev first.
		local need_kb avail_kb
		need_kb=$(( ($(stat -f %z "$newboot" 2>/dev/null || echo 0) + 1023) / 1024 ))
		avail_kb=$(df -k "$mnt" | awk 'NR==2 { print $4 }')
		if [ -n "$avail_kb" ] && [ "$avail_kb" -lt "$need_kb" ] && [ -f "$mnt/m1n1/boot.bin.prev" ]; then
			warn "ESP has ${avail_kb} KB free (need ${need_kb} KB); removing m1n1/boot.bin.prev to make room"
			run $S rm -f "$mnt/m1n1/boot.bin.prev"
			rotated=""
		fi
		if ! COPYFILE_DISABLE=1 run $S cp "$newboot" "$boot"; then
			$S rm -f "$boot"
			if [ -n "$rotated" ] && [ -f "$mnt/m1n1/boot.bin.prev" ]; then
				$S mv -f "$mnt/m1n1/boot.bin.prev" "$boot"
			fi
			die "failed to copy boot.bin to $mnt (out of space?)"
		fi
		# Strip any macOS AppleDouble clutter from the FAT32 boot volume.
		$S rm -f "$mnt"/._* "$mnt/m1n1"/._* 2>/dev/null || true
		ok "m1n1/boot.bin: GoBoot → godeep (previous copy: m1n1/boot.bin.prev)"
	else
		[ -f "$mnt/godeep.img" ] && run $S mv -f "$mnt/godeep.img" "$mnt/godeep.img.prev"
		COPYFILE_DISABLE=1 run $S cp "$IMAGE" "$mnt/godeep.img"
		ok "godeep.img is on the godeep boot partition (the previous one, if any, is godeep.img.prev)"
		if [ -f "$saved" ]; then
			run $S cp "$saved" "$boot"
			run $S rm "$saved"
			ok "m1n1/boot.bin: U-Boot restored"
		fi
	fi
	[ -n "$tool" ] && rm -rf "$tool"

	# The fallback, always written: boot by hand from U-Boot's prompt (--uboot / --no-autoboot).
	put "$mnt/GODEEP-BOOT.txt" <<TXT
To use U-Boot instead of m1n1 → godeep: tools/godeep-partition.sh install --no-autoboot
Then boot godeep by hand: press a key during U-Boot's countdown, then type:

load nvme 0:$part \${kernel_addr_r} godeep.img
booti \${kernel_addr_r} - \${fdtcontroladdr}

If nvme 0:$part is wrong, "part list nvme 0" lists the partitions (the godeep
one is the 500 MB EFI partition between the macOS container and GODEEPDATA).
TXT

	if [ "$DIRECT" = 1 ]; then
		: # U-Boot doesn't run; its extlinux.conf is left as it is
	elif [ "$AUTOBOOT" = 1 ]; then
		# U-Boot's standard boot scans the boot partition for
		# extlinux/extlinux.conf and boots arm64 Images with booti. With no
		# FDT line it passes the device tree it got from m1n1 (framebuffer
		# included). Ours is marked "# godeep" so it can be updated safely.
		if [ -f "$mnt/extlinux/extlinux.conf" ] && ! grep -q '^# godeep' "$mnt/extlinux/extlinux.conf"; then
			warn "an extlinux.conf that isn't godeep's exists; left alone (boot by hand, GODEEP-BOOT.txt)"
		else
			$S mkdir -p "$mnt/extlinux"
			put "$mnt/extlinux/extlinux.conf" <<CONF
# godeep (written by tools/godeep-partition.sh)
# U-Boot boots this automatically from the godeep boot entry.
# Delete this file to make U-Boot stop at its prompt instead.
TIMEOUT 30
DEFAULT godeep
LABEL godeep
    MENU LABEL godeep (Go kernel)
    KERNEL /godeep.img
CONF
			ok "autoboot: extlinux/extlinux.conf"
		fi
	elif [ -f "$mnt/extlinux/extlinux.conf" ] && grep -q '^# godeep' "$mnt/extlinux/extlinux.conf"; then
		run $S rm "$mnt/extlinux/extlinux.conf"
		ok "autoboot off: removed godeep's extlinux.conf"
	fi
	sync
	if [ -n "$was_mounted" ]; then
		:
	elif [ -n "$esphelper" ]; then
		run sudo -n "$esphelper" unmount
	else
		run sudo diskutil unmount "$esp"
	fi
}

boot_help() {
	say ""
	ok "Done. Shut down, hold the power button for startup options, and choose ${bold}godeep${off}."
}

# ---------- undo ----------

undo() {
	local c esp esp2 data_id
	c=$(godeep_container || true); esp=$(godeep_esp || true); esp2=$(godeep_esp2 || true)
	data_id=$(layout | awk '/GODEEPDATA/ { print $NF }')
	[ -n "$c$esp$esp2$data_id" ] || { ok "nothing of godeep's to remove"; exit 0; }
	step "Remove godeep"
	say "  stub: ${c:-none}  BOOTGODEEP1: ${esp:-none}  BOOTGODEEP2: ${esp2:-none}  GODEEPDATA: ${data_id:-none}"
	[ -n "$c" ] && [ "$c" = "$(diskutil apfs list | awk '/APFS Container Reference:/ {c=$NF} /Name: +Omarchy \(/ {print c; exit}')" ] &&
		die "refusing: $c is Omarchy's container"
	confirm "Delete these godeep partitions and give the space back to Macintosh HD?"
	[ -n "$c" ] && run sudo diskutil apfs deleteContainer "$c"
	[ -n "$esp2" ] && run sudo diskutil eraseVolume free none "$esp2"
	[ -n "$esp" ] && run sudo diskutil eraseVolume free none "$esp"
	[ -n "$data_id" ] && run sudo diskutil eraseVolume free none "$data_id"
	run sudo diskutil apfs resizeContainer "$CONTAINER" 0
	show_status
}

case "$CMD" in
setup) setup ;;
finish) finish ;;
slot2) slot2 ;;
install)
	esp=$(godeep_esp || true)
	[ -n "$esp" ] || die "no godeep boot partition (BOOTGODEEP1 or EFI - GODEE…) yet: run tools/godeep-partition.sh first"
	install_image "$esp"
	volume_icon
	boot_help "$esp"
	;;
icon) volume_icon ;;
status) show_status ;;
undo) undo ;;
esac
