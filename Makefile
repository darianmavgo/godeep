# godeep build (Parallels Desktop & Native Apple Silicon)
#
#   make image                 arm64 Image (bin/godeep-arm64/godeep-virt.img) for Parallels
#   make image BOARD=applem1   Image for this MacBook Pro (bin/godeep-arm64/godeep-applem1.img), see docs/mac/TargetMyMac.md
#   make native                test, build bin/godeep-arm64/godeep-applem1.img, install on this Mac (DRY=1: dry run).
#                              Risky drivers (agx/dcp/pcie/acio/isp/ane) stay off; opt in with
#                              BOOTARGS='godeep.agx …' or `enable agx` after boot.
#   make native               …goes in the latest boot slot; STABLE=1: the stable slot (docs/mac/DevStation.md)
#   make slots | slot SLOT=stable|latest | promote   list, switch, latest -> stable (from Omarchy)
#   make push                  from the dev station: build, push to the Mac over USB-C, reboot it into it
#   make native SAFE=1         safe mode (godeep.safe): only the screen, keyboard, USB-C networking,
#                              Wi-Fi and the watchdog; `enable` lists what's off (board/applem1/safemode.go)
#   make parallels             boot godeep in Parallels (GoDeep VM) at its max, then a visual check
#   make parallelsmax          that boot, then open the Parallels window fullscreen
#   make check                 boot the GoDeep VM and run every Parallels functionality test
#   make keys                  SSH keys for sshd (bin/ssh; built into the image)
#   make macapp                run godeep as an ordinary macOS program (sshd on localhost:$(SSH_PORT)); builds bin/darwin-arm64/GoDeep.app
#   make everywhere64          godeep-hosted for every 64-bit GOOS/GOARCH Go supports, plus both bare-metal images
#   make logo                  regenerate every logo/icon from godeep_logo.png
#   make ssh                   ssh into godeep: the macapp if running, else the GoDeep VM

# Bare-metal Go toolchain (GOOS=godeep GOARCH=arm64):
# https://github.com/darianmavgo/goos-godeep-goarch-arm64
GODEEP_GO_SRC ?= $(CURDIR)/goos-godeep-goarch-arm64
GODEEP_GO     ?= $(if $(wildcard $(CURDIR)/goos-godeep-goarch-arm64/bin/go),$(CURDIR)/goos-godeep-goarch-arm64/bin/go,$(GODEEP_GO_SRC)/bin/go)
ARCH          := arm64

# preemptibleloops: a preemption check on every loop back-edge, so stop-the-world
# and the 10 ms timeslice reach a CPU-bound goroutine on another core without
# an interrupt (the Mac has none yet: godeep.Retake from its idle loop).
GODEEP_ENV = GOROOT=$(abspath $(dir $(GODEEP_GO))..) GOOS=godeep GOARCH=arm64 GOEXPERIMENT=simd,preemptibleloops # GOROOT: mise (Omarchy) exports the host Go's

# bin/ has one folder per target, named GOOS-GOARCH: bin/darwin-arm64/
# (this Mac: godeep-hosted, GoDeep.app, gofar), bin/linux-amd64/, ...,
# bin/godeep-arm64/ (the bare-metal kernels, one ELF + Image per board).
# bin/parallels, bin/ssh and bin/dist hold state and release files, not builds.
HOST_OS   := $(shell go env GOOS)
HOST_ARCH := $(shell go env GOARCH)
HOST_BIN  := bin/$(HOST_OS)-$(HOST_ARCH)

BOARD ?= virt
ifeq ($(BOARD),applem1)
# board/applem1: RAM at DRAM base (1 TB) + 4 GB, kernel 1 MB in (mem.go,
# entry_arm64.s IMAGE_BASE = TEXT_START - 0x1000)
TEXT_START  := 0x10100100000
RAM_BASE    := 0x10100000000
GODEEP_TAGS ?= applem1
else
# board/virt (Parallels). TEXT_START = RAM base (0x40000000) + 0x10000
TEXT_START  := 0x40010000
RAM_BASE    := 0x40000000
GODEEP_TAGS ?=
endif

SSH_PORT    ?= 2222
HTTP_PORT   ?= 8080

GODEEP_LDFLAGS ?= -s -w -T $(TEXT_START) -R 0x1000
# NOGC=1: the kernel never runs the garbage collector (debug.SetGCPercent(-1)
# before anything else; cmd/godeep). The heap only grows: until the board's
# RAM runs out, then the runtime dies with "out of memory".
ifneq ($(NOGC),)
GODEEP_LDFLAGS += -X main.noGC=1
endif
KERNEL_BIN := bin/godeep-$(ARCH)
KERNEL     := $(KERNEL_BIN)/godeep-$(BOARD).elf
IMAGE      := $(KERNEL_BIN)/godeep-$(BOARD).img

.PHONY: wififw efiboot parallels-setup parallels check check-parallels check-omarchy check-native ssh-parallels test macapp everywhere64 logo kernel image native adt goos-godeep-goarch-arm64 clean keys ssh gofar gofar-all hot-gofar

# ---- SSH keys (development) ----
# bin/ssh keeps them across builds: host_ed25519 is godeep's host key,
# id_ed25519 the client key `make ssh` logs in with. make keys copies the
# host key and the authorized public keys into apps/sshd/keys/
# (gitignored), where go:embed builds them into the image.
# SSH_AUTHORIZED_KEYS=path adds your own key(s) too.
SSH_DIR  := bin/ssh
SSH_OPTS  = -i $(SSH_DIR)/id_ed25519 -p $(SSH_PORT) -o UserKnownHostsFile=$(SSH_DIR)/known_hosts \
	-o StrictHostKeyChecking=accept-new -o IdentitiesOnly=yes -o ConnectTimeout=5
SCP_OPTS  = -q -P $(SSH_PORT) -i $(SSH_DIR)/id_ed25519 -o UserKnownHostsFile=$(SSH_DIR)/known_hosts \
	-o StrictHostKeyChecking=accept-new -o IdentitiesOnly=yes
# bin/ssh/authorized_keys.extra (tools/lan-ssh.sh adds to it) is always included.
SSH_AUTHORIZED_KEYS ?=

$(SSH_DIR)/host_ed25519 $(SSH_DIR)/id_ed25519:
	@mkdir -p $(SSH_DIR)
	ssh-keygen -q -t ed25519 -N '' -C godeep-$(notdir $@) -f $@

keys: $(SSH_DIR)/host_ed25519 $(SSH_DIR)/id_ed25519
	@cp $(SSH_DIR)/host_ed25519 apps/sshd/keys/host_ed25519
	@cat $(SSH_DIR)/id_ed25519.pub $(wildcard $(SSH_DIR)/authorized_keys.extra) $(SSH_AUTHORIZED_KEYS) > apps/sshd/keys/authorized_keys.tmp
	@cmp -s apps/sshd/keys/authorized_keys.tmp apps/sshd/keys/authorized_keys 2>/dev/null || \
		mv apps/sshd/keys/authorized_keys.tmp apps/sshd/keys/authorized_keys
	@rm -f apps/sshd/keys/authorized_keys.tmp

# ssh into godeep: `make ssh`, or `make ssh CMD='lsdev net'`.
# make ssh opens an interactive shell, like plain ssh; make ssh CMD='ps' runs one command.
ssh ssh-parallels: CMD =

# make ssh: the macapp build on 127.0.0.1:$(SSH_PORT) if it is listening,
# else the GoDeep VM in Parallels (same as make ssh-parallels).
ssh: $(SSH_DIR)/id_ed25519
	@if nc -z -G 1 127.0.0.1 $(SSH_PORT) 2>/dev/null; then \
	  ssh $(if $(CMD),,-t) $(SSH_OPTS) root@127.0.0.1 $(CMD); \
	elif prlctl list $(PD_VM) 2>/dev/null | grep -q running; then \
	  ip=$(PD_IP); test -n "$$ip" || { echo "make ssh: $(PD_VM) is running but has no DHCP lease yet"; exit 1; }; \
	  $(PD_SSH) $(if $(CMD),,-t) root@$$ip $(CMD); \
	else echo "make ssh: nothing to connect to: run make macapp or make parallels"; exit 1; fi

test:
	go run ./tools/nofakes # no fake hardware (CLAUDE.md); fails the build
	go vet ./...
	go test ./...

# macapp: godeep as an ordinary macOS program (board/hosted), sshd on 127.0.0.1:$(SSH_PORT).
# It also builds $(HOST_BIN)/GoDeep.app (the godeep logo as its icon; opening it runs
# godeep in a Terminal window), then runs godeep here in this terminal.
MACAPP = $(HOST_BIN)/GoDeep.app
macapp: keys
	go build -o $(HOST_BIN)/godeep-hosted ./cmd/godeep-hosted
	@rm -rf $(MACAPP) && mkdir -p $(MACAPP)/Contents/MacOS $(MACAPP)/Contents/Resources
	@cp tools/macapp/Info.plist $(MACAPP)/Contents/Info.plist
	@cp tools/macapp/GoDeep $(HOST_BIN)/godeep-hosted $(MACAPP)/Contents/MacOS/
	@cp assets/logo/godeep.icns $(MACAPP)/Contents/Resources/godeep.icns
	@touch $(MACAPP)
	@echo "$(MACAPP): built (drag it to /Applications or the Dock)"
	./$(HOST_BIN)/godeep-hosted

# logo: every logo asset from godeep_logo.png (tools/mklogo): assets/logo/,
# the desktop bar's kernel/wm/logo.png, the website's docs/ icons, logrecv's favicon.
logo:
	go run ./tools/mklogo

gofar:
	CGO_ENABLED=0 go build -o $(HOST_BIN)/gofar ./cmd/gofar

hot-gofar:
	air -c .air.gofar.toml

gofar-all:
	CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -o bin/darwin-arm64/gofar      ./cmd/gofar
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o bin/windows-amd64/gofar.exe ./cmd/gofar
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -o bin/windows-arm64/gofar.exe ./cmd/gofar
	CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -o bin/linux-amd64/gofar       ./cmd/gofar
	CGO_ENABLED=0 GOOS=linux   GOARCH=arm64 go build -o bin/linux-arm64/gofar       ./cmd/gofar

# ---- everywhere64: godeep on every 64-bit platform ----
# godeep-hosted for every 64-bit GOOS/GOARCH this Go supports (go tool dist
# list), each in bin/GOOS-GOARCH/ (.exe on Windows, .wasm for wasm), then
# the bare-metal images for both boards in bin/godeep-arm64/. Targets whose
# linking needs cgo (android/amd64, ios/*) build only when CGO_ENABLED=1
# and a CC for them is set (Android NDK / Xcode's iOS SDK), else they're
# skipped with a note. js/wasm runs under Node with wasm_exec.js;
# wasip1/wasm under a WASI runtime (wasmtime, wazero).
ARCHES64     := amd64|arm64|loong64|mips64|mips64le|ppc64|ppc64le|riscv64|s390x|wasm
EVERYWHERE64 := $(subst /,-,$(shell go tool dist list | grep -E '/($(ARCHES64))$$'))
NEEDS_CGO    := android-amd64 ios-amd64 ios-arm64

everywhere64: keys
	@$(MAKE) -s -j$(shell sysctl -n hw.ncpu 2>/dev/null || nproc) $(addprefix everywhere64-,$(EVERYWHERE64))
	@$(MAKE) -s image BOARD=virt
	@$(MAKE) -s image BOARD=applem1
	@echo "everywhere64: built"
	@cd bin && ls -1 */godeep-hosted* godeep-$(ARCH)/*.img 2>/dev/null | sed 's/^/  bin\//'

everywhere64-%:
	@os=$(word 1,$(subst -, ,$*)); arch=$(word 2,$(subst -, ,$*)); \
	ext=""; [ $$os = windows ] && ext=.exe; [ $$arch = wasm ] && ext=.wasm; \
	out=bin/$*/godeep-hosted$$ext; \
	if [ -n "$(filter $*,$(NEEDS_CGO))" ] && [ "$$CGO_ENABLED" != 1 ]; then \
	  echo "  skip $$os/$$arch: links only with cgo (set CGO_ENABLED=1 and CC for it)"; exit 0; fi; \
	GOOS=$$os GOARCH=$$arch CGO_ENABLED=$${CGO_ENABLED:-0} go build -trimpath -o $$out ./cmd/godeep-hosted && \
	echo "  $$out"

# Sources for the in-kernel go command's GOROOT (testing and everything it
# imports). Regenerated only when missing; delete it after a toolchain change.
apps/gocmd/goroot.zip:
	go run ./tools/gorootzip -go $(GODEEP_GO) -o $@

kernel: keys apps/gocmd/goroot.zip
	$(GODEEP_ENV) $(GODEEP_GO) build $(if $(GODEEP_TAGS),-tags "$(GODEEP_TAGS)") -trimpath -ldflags "$(GODEEP_LDFLAGS)" -o $(KERNEL) ./cmd/godeep

image: kernel
	go run ./tools/mkimage -ram $(RAM_BASE) -o $(IMAGE) $(KERNEL)

# List this Mac's native Apple Device Tree directly from macOS (IODeviceTree).
# Optional overrides: ADT_DEPTH=3, ADT_NAME=arm-io, ADT_VERBOSE=1.
ADT_DEPTH   ?=
ADT_NAME    ?=
ADT_VERBOSE ?=
adt:
	@ioreg -p IODeviceTree $(if $(ADT_DEPTH),-d $(ADT_DEPTH)) $(if $(ADT_NAME),-n $(ADT_NAME)) $(if $(ADT_VERBOSE),-l)

# Omarchy (Asahi Linux on this Mac) as godeep's reference (docs/mac/UseOmarchy.md).
# omarchy-kit: copy tools/omarchy onto GODEEPDATA, to run from Omarchy
# (sh /mnt/godeepdata/godeep-omarchy/setup.sh). linuxref: after a capture,
# import it (sanitized) into testdata/linuxref/, split its RTKit traces per
# coprocessor, and regenerate docs/mac/LinuxCoverage.md.
GODEEPDATA_MNT ?= /Volumes/GODEEPDATA
.PHONY: omarchy-kit linuxref
omarchy-kit:
	@test -d "$(GODEEPDATA_MNT)" || { echo "omarchy-kit: $(GODEEPDATA_MNT) isn't mounted"; exit 1; }
	mkdir -p "$(GODEEPDATA_MNT)/godeep-omarchy"
	cp tools/omarchy/*.sh "$(GODEEPDATA_MNT)/godeep-omarchy/"
	@echo "omarchy-kit: in Omarchy: sudo sh /mnt/godeepdata/godeep-omarchy/setup.sh --boot-trace (docs/mac/UseOmarchy.md)"

linuxref:
	go run ./tools/linuxref all -from "$(GODEEPDATA_MNT)/omarchy"

# This Mac's Wi-Fi firmware (BCM4387), copied from macOS into
# drivers/broadcom/brcmfmac/fw/ (gitignored). Run under macOS on the Mac.
wififw:
	tools/wififw.sh

# The Mac itself: host tests, build bin/godeep-arm64/godeep-applem1.img, then install it on the godeep boot partition so m1n1
# boots it directly. On Omarchy it needs no password once
# `sudo tools/omarchy/nosudo.sh` has run (fstab mounts for both godeep
# partitions, passwordless sudo for asahi-bless only). DRY=1 shows the
# install steps without changing anything.
.PHONY: native install logrecv debug-dist qlink qlink-hot qlink-view qlink-demo qlink-dist

QLINK_ADDR ?= 10.211.55.4:5640
QLINK_SUB  ?= exec
CMD        ?= ps

qlink:
	go run ./tools/qlink $(QLINK_ADDR) $(QLINK_SUB) $(if $(filter exec,$(QLINK_SUB)),$(CMD))

qlink-view:
	go run ./tools/qlink $(QLINK_ADDR) view

qlink-demo:
	go run ./tools/qlink $(QLINK_ADDR) demo

# Cross-compile static qlink binaries for macOS, Windows (x64/arm64), and Linux.
qlink-dist:
	@mkdir -p bin/dist
	@for target in darwin/arm64 darwin/amd64 windows/amd64 windows/arm64 linux/amd64 linux/arm64; do \
		os=$${target%/*}; arch=$${target#*/}; \
		ext=""; [ "$$os" = "windows" ] && ext=".exe"; \
		out="bin/dist/qlink-$$os-$$arch$$ext"; \
		echo "building $$out"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags "-s -w" -o "$$out" ./tools/qlink || exit 1; \
	done
	@cd bin/dist && shasum -a 256 qlink-* > SHA256SUMS.txt
	@ls -lh bin/dist/qlink-* bin/dist/SHA256SUMS.txt

qlink-hot:
	@export PATH="$$HOME/go/bin:$$PATH"; \
	if command -v air >/dev/null 2>&1; then \
		air -c tools/qlink/.air.toml; \
	else \
		go run ./tools/qlink $(QLINK_ADDR) $(QLINK_SUB) $(if $(filter exec,$(QLINK_SUB)),$(CMD)); \
	fi

# Cross-compile static logrecv + qlink debug binaries for Windows 11, macOS, and Linux.
debug-dist:
	@mkdir -p bin/dist
	@for app in logrecv qlink; do \
		for target in windows/amd64 windows/arm64 darwin/arm64 darwin/amd64 linux/amd64 linux/arm64; do \
			os=$${target%/*}; arch=$${target#*/}; \
			ext=""; [ "$$os" = "windows" ] && ext=".exe"; \
			out="bin/dist/$$app-$$os-$$arch$$ext"; \
			echo "building $$out"; \
			CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags "-s -w" -o "$$out" ./tools/$$app || exit 1; \
		done; \
	done
	@cp tools/install-windows-debug.ps1 bin/dist/install-windows-debug.ps1
	@cd bin/dist && shasum -a 256 logrecv-* qlink-* install-windows-debug.ps1 > SHA256SUMS.txt
	@ls -lh bin/dist/logrecv-* bin/dist/qlink-* bin/dist/SHA256SUMS.txt

logrecv:
	@export PATH="$$HOME/go/bin:$$PATH"; \
	if command -v air >/dev/null 2>&1; then \
		air -c tools/logrecv/.air.toml; \
	else \
		go run ./tools/logrecv; \
	fi

# Boot slots on the Mac (docs/mac/DevStation.md): make native installs in
# the latest slot (STABLE=1: the stable one); DEFAULT=godeep makes godeep
# the default boot (DEFAULT=omarchy undoes it).
NATIVE_FLAGS = $(if $(DRY),-n) $(if $(SAFE),-s) $(if $(REBOOT),-r) $(if $(STABLE),-k stable) \
	$(if $(filter godeep,$(DEFAULT)),-d) $(if $(filter omarchy,$(DEFAULT)),-D)

.PHONY: slots slot promote push
slots:      # list the stable and latest slots
	@sh tools/omarchy/native.sh -l
slot:       # make native-style switch: make slot SLOT=stable|latest [REBOOT=1] [DEFAULT=godeep]
	@test -n "$(SLOT)" || { echo "make slot SLOT=stable|latest"; exit 1; }
	@sh tools/omarchy/native.sh -S $(SLOT) $(NATIVE_FLAGS)
promote:    # the latest slot's kernel becomes the stable slot's
	@sh tools/omarchy/native.sh -P $(if $(DRY),-n)
# From the dev station: build, push into the Mac's latest slot over USB-C
# (qlink, TARGET=usb or HOST:PORT) and reboot it into it.
TARGET ?= usb
push:
	@$(MAKE) -s image BOARD=applem1
	go run ./tools/qlink $(TARGET) push $(KERNEL_BIN)/godeep-applem1.img $(if $(NOREBOOT),,-reboot)

native:
	@$(MAKE) -s test
ifeq ($(shell uname -s),Linux)
	@# the firmware the image embeds, fresh from Omarchy's /lib/firmware (gitignored)
	@sh tools/omarchy/wififw.sh >/dev/null
	@sh tools/omarchy/btfw.sh >/dev/null
endif
	@$(MAKE) -s image BOARD=applem1
	@echo "built $(KERNEL_BIN)/godeep-applem1.img"
ifeq ($(shell uname -s),Linux)
	sh tools/omarchy/native.sh $(NATIVE_FLAGS) -b "$(strip $(if $(DEBUG),godeep.debug) $(BOOTARGS))"
else
	BOOTARGS="$(strip $(if $(SAFE),godeep.safe) $(if $(DEBUG),godeep.debug) $(BOOTARGS))" tools/godeep-partition.sh install --yes $(if $(DRY),--dry-run)
endif

install:
ifeq ($(filter native,$(MAKECMDGOALS)),)
	@test -f $(KERNEL_BIN)/godeep-applem1.img || $(MAKE) -s image BOARD=applem1
ifeq ($(shell uname -s),Linux)
	@sh tools/omarchy/native.sh $(NATIVE_FLAGS) -b "$(strip $(BOOTARGS))"
else
	@BOOTARGS="$(strip $(if $(SAFE),godeep.safe) $(BOOTARGS))" tools/godeep-partition.sh install --yes $(if $(DRY),--dry-run)
endif
else
	@:
endif

# Build (or rebuild) the GOOS=godeep GOARCH=arm64 toolchain in $(GODEEP_GO_SRC)
# (about a minute).
goos-godeep-goarch-arm64:
	@test -d "$(GODEEP_GO_SRC)/src" || { echo "$(GODEEP_GO_SRC)/src not found: clone https://github.com/darianmavgo/goos-godeep-goarch-arm64 to goos-godeep-goarch-arm64"; exit 1; }
	cd "$(GODEEP_GO_SRC)/src" && ./make.bash >/dev/null
	@echo "$(GODEEP_GO_SRC)/bin/go: GOOS=godeep GOARCH=arm64 toolchain ready"

# Parallels Desktop (docs/parallels/Parallels.md): the same arm64 Image, loaded by
# tools/efiboot (a UEFI app: clang --target=aarch64-windows + lld-link,
# `brew install lld`) with a device tree from tools/efiboot/mkdtb. PD_VM is
# an arm64 VM ("Other" OS, 4 GB: RAM must be 0x40000000-0x13fffffff);
# parallels-setup gives it bin/parallels/boot.hdd (a plain FAT disk) first in
# the boot order and its first serial port on bin/parallels/serial.sock.
PD_VM   ?= GoDeep
# Everything godeep can do inside Parallels Pro, as far as the host safely
# allows: every host core but two, ~62% of host RAM (10 GB on a 16 GB Mac,
# sized via /memory), faster-vm + PMU virt, the largest display mode,
# Retina video, SMP and network on.
HOST_CPUS   := $(shell sysctl -n hw.ncpu 2>/dev/null || echo 4)
HOST_MEM_MB := $(shell sysctl -n hw.memsize 2>/dev/null | awk '{printf "%d", $$1/1048576}'; true)
HOST_MEM_MB := $(if $(HOST_MEM_MB),$(HOST_MEM_MB),4096)
PD_CPUS ?= $(shell n=$$(( $(HOST_CPUS) - 2 )); [ $$n -lt 1 ] && n=1; echo $$n)
PD_MEM  ?= $(shell m=$$(( ($(HOST_MEM_MB) * 62 / 100) / 1024 * 1024 )); [ $$m -lt 4096 ] && m=4096; echo $$m)
# PD_MODE: the display mode efiboot sets (\godeep.mode on the boot disk):
# max, or WxH (closest GOP mode); empty: the firmware's (1024x768).
PD_MODE ?= max
# PD_HIRES: Parallels' high-resolution (Retina) video mode, on or off.
PD_HIRES ?= on
# PD_VIDEO: the video adapter. virtio: a virtio-gpu on PCI (00:0a, 1af4:1050)
# that follows the VM window's size (drivers/virtio/gpu PCIDriver); parallels:
# GOP's 1024x768 framebuffer only.
PD_VIDEO ?= virtio
# PD_VIEW: Parallels startup view mode (fullscreen, window, coherence, headless, same).
PD_VIEW ?= fullscreen
# PD_EXTRA_SET: extra flags passed to `prlctl set` (Parallels Pro flags).
PD_EXTRA_SET ?= --faster-vm on --pmu-virt on
# BOOTARGS go into the tree's /chosen/bootargs (mkdtb -bootargs), the
# same words make native gives m1n1: godeep.native, godeep.smp,
# godeep.nodesktop, godeep.nonet.
PD_DISK  = bin/parallels/boot.hdd
EFI_CC   = clang --target=aarch64-windows -ffreestanding -fno-stack-protector -fno-builtin -mgeneral-regs-only -O2 -Wall

bin/parallels/BOOTAA64.EFI: tools/efiboot/efiboot.c tools/efiboot/efi.h
	@mkdir -p bin/parallels
	$(EFI_CC) -c tools/efiboot/efiboot.c -o bin/parallels/efiboot.obj
	lld-link /subsystem:efi_application /entry:efi_main /nodefaultlib /machine:arm64 /out:$@ bin/parallels/efiboot.obj >/dev/null

efiboot: bin/parallels/BOOTAA64.EFI

# The boot disk (a plain FAT disk the GoDeep VM boots from). A target of its
# own so make parallels recreates it after make clean / rm -rf bin: the VM
# keeps pointing at this path, and mcopy needs it to exist.
$(PD_DISK):
	@mkdir -p bin/parallels
	prl_disk_tool create --hdd $(PD_DISK) --size 64M >/dev/null
	mformat -i "$$(ls $(PD_DISK)/*.hds)" -F -v GODEEPBOOT ::
	mmd -i "$$(ls $(PD_DISK)/*.hds)" ::/EFI ::/EFI/BOOT

parallels-setup: | $(PD_DISK)
	-prlctl stop $(PD_VM) --kill >/dev/null 2>&1
	prlctl set $(PD_VM) --cpus $(PD_CPUS) --memsize 4096 --on-window-close keep-running
	@prlctl list -i $(PD_VM) | grep -q "$(CURDIR)/$(PD_DISK)" || prlctl set $(PD_VM) --device-add hdd --image $(CURDIR)/$(PD_DISK)
	@prlctl list -i $(PD_VM) | grep -q "serial0 " || prlctl set $(PD_VM) --device-add serial --socket $(CURDIR)/bin/parallels/serial.sock --socket-mode server
	prlctl set $(PD_VM) --device-set serial0 --socket $(CURDIR)/bin/parallels/serial.sock --socket-mode server
	prlctl set $(PD_VM) --device-bootorder "$$(prlctl list -i $(PD_VM) | awk -v d='$(CURDIR)/$(PD_DISK)' 'index($$0, d) {print $$1}')"

# Build, copy onto the boot disk, (re)start the VM, then look at it: play
# tools/pdlook/scenarios/$(SCENARIO).look on the desktop, capture each step
# (prlctl capture + the guest's own frame and scene) and check for obvious
# visual bugs; report in bin/parallels/look/latest/report.md (findings don't
# fail the boot). LOOK=0 skips it, APPROVE=1 saves the frames as golden.
# Serial console: bin/parallels/serial.sock (e.g. `nc -U bin/parallels/serial.sock`).
SCENARIO ?= desktop
LOOK     ?= 1
# parallelsmax shows the VM. prlctl start does not open Parallels Desktop,
# so a fullscreen startup view never appears until the app is launched.
.PHONY: parallelsmax parallels-data
parallelsmax: PD_SHOW=1
parallelsmax: LOOK=0
parallelsmax: parallels

# Create and attach a 128 MiB Mac-layout NVMe disk (with GODEEPDATA FAT32) to
# the Parallels GoDeep VM so /Volumes/GODEEPDATA mounts by default.
parallels-data:
	@mkdir -p bin/parallels
	go run ./tools/mkdisk -mac -size 134217728 -o bin/parallels/data.img
	-prlctl stop $(PD_VM) --kill >/dev/null 2>&1
	@if ! prlctl list -i $(PD_VM) | grep -q "nvme:"; then \
		prlctl set $(PD_VM) --distribution linux >/dev/null 2>&1 || true; \
		prlctl set $(PD_VM) --device-add hdd --iface nvme --type plain --size 128; \
	fi
	@NVME_HDD=$$(prlctl list -i $(PD_VM) | awk '/nvme:/ { match($$0, /image='\''[^'\'']+'\''/); print substr($$0, RSTART+7, RLENGTH-8) }'); \
	test -n "$$NVME_HDD" && dd if=bin/parallels/data.img of="$$(ls "$$NVME_HDD"/*.hds)" bs=1m conv=notrunc status=none

parallels: image efiboot | $(PD_DISK)
	go run ./tools/efiboot/mkdtb -cpus $(PD_CPUS) -mem $(PD_MEM) -bootargs "$(BOOTARGS)" -o bin/parallels/parallels.dtb
	@# a suspended VM ignores stop, and start would resume the old kernel
	-@prlctl list -a | grep -q "suspended.* $(PD_VM)$$" && prlctl resume $(PD_VM) >/dev/null 2>&1; true
	-prlctl stop $(PD_VM) --kill >/dev/null 2>&1
	@# the VM's cores and RAM must match the tree's (CPU_ON / /memory)
	prlctl set $(PD_VM) --cpus $(PD_CPUS) --memsize $(PD_MEM) --high-resolution $(PD_HIRES) --video-adapter-type $(PD_VIDEO) --startup-view $(PD_VIEW) $(PD_EXTRA_SET) >/dev/null
	mcopy -o -i "$$(ls $(PD_DISK)/*.hds)" bin/parallels/BOOTAA64.EFI ::/EFI/BOOT/BOOTAA64.EFI
	mcopy -o -i "$$(ls $(PD_DISK)/*.hds)" $(IMAGE) ::/godeep.img
	mcopy -o -i "$$(ls $(PD_DISK)/*.hds)" bin/parallels/parallels.dtb ::/parallels.dtb
	@if [ -n "$(PD_MODE)" ]; then printf '%s' "$(PD_MODE)" > bin/parallels/godeep.mode && \
	  mcopy -o -i "$$(ls $(PD_DISK)/*.hds)" bin/parallels/godeep.mode ::/godeep.mode; \
	else mdel -i "$$(ls $(PD_DISK)/*.hds)" ::/godeep.mode 2>/dev/null; true; fi
	prlctl start $(PD_VM)
	@if [ "$(PD_SHOW)" = 1 ]; then open -a "Parallels Desktop"; fi
	@if [ "$(LOOK)" != 0 ]; then go run ./tools/pdlook -vm $(PD_VM) -scenario tools/pdlook/scenarios/$(SCENARIO).look $(if $(APPROVE),-approve) || \
	  echo "parallels: look found problems: bin/parallels/look/latest/report.md"; fi

hot:
	./tools/air-parallels.sh

clipd:
	go run ./tools/clipd

# The VM's address on Parallels' shared network (10.211.55.x): the newest
# DHCP lease for its MAC. godeep answers ssh there directly, no forwarding.
PD_IP = $$(mac=$$(prlctl list -i $(PD_VM) | sed -n 's/.*net0 .*mac=\([0-9A-Fa-f]*\).*/\1/p' | tr A-F a-f); \
	grep "$$mac" /Library/Preferences/Parallels/parallels_dhcp_leases | tail -1 | cut -d= -f1)
PD_SSH  = ssh $(subst -p $(SSH_PORT),-p 22,$(SSH_OPTS))

# make ssh-parallels [CMD='lsdev net0']
ssh-parallels: $(SSH_DIR)/id_ed25519
	$(PD_SSH) $(if $(CMD),,-t) root@$(PD_IP) $(CMD)

# The Parallels test suite (docs/Testing.md): go test boots the GoDeep VM
# (make parallels LOOK=0 BOOTARGS=godeep.nodesktop) and drives it over the
# serial console and ssh: cores, load, profile, display, network, features,
# the in-guest selftest (one subtest per guest test), a desktop, the
# desktop visual scenario (LOOK=0 skips it), then a godeep.native reboot.
# REUSE=1 uses the running VM. `make check` is the same command.
check: check-parallels
check-parallels:
	go test -tags parallels -v -count=1 -timeout 30m ./tests/parallels/ -args \
	  -look=$(if $(filter 0,$(LOOK)),false,true) $(if $(REUSE),-reuse)

# Omarchy (Asahi Linux on this Mac, a clone of this repo): the capture kit
# and the Linux reference (docs/Testing.md, docs/mac/UseOmarchy.md). Root:
# the kit reads tracefs and debugfs.
check-omarchy:
	sudo -E env "PATH=$$PATH" go test -tags omarchy -v -count=1 -timeout 15m ./tests/omarchy/

# A native godeep boot, checked afterwards from macOS: its selftest report
# and driver failures from godeep/log.txt (GODEEPDATA or a USB stick
# labelled GODEEPDATA), or LOG=path (a saved dmesg, rtkit -o output).
check-native:
	go test -tags native -v -count=1 ./tests/native/ $(if $(LOG),-args -log=$(LOG))

clean:
	rm -rf bin
