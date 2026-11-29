# godeep build (Parallels Desktop & Native Apple Silicon)
#
#   make image                 arm64 Image (bin/godeep-arm64.img) for Parallels / m1n1
#   make image BOARD=applem1   Image for this MacBook Pro (bin/godeep-applem1.img), see docs/TargetMyMac.md
#   make native                test, build bin/godeep-applem1.img, install on this Mac (DRY=1: dry run)
#   make parallels             boot godeep in Parallels Desktop (GoDeep VM)
#   make parallelsmax          boot Parallels VM with max cores/RAM + SMP
#   make check-parallelsmax    automated Parallels max-throughput check
#   make keys                  SSH keys for sshd (bin/ssh; built into the image)
#   make ssh                   ssh into godeep (hosted: localhost:$(SSH_PORT))

# Bare-metal Go toolchain (GOOS=godeep GOARCH=arm64):
# https://github.com/darianmavgo/goos-godeep-goarch-arm64
GODEEP_GO_SRC ?= $(CURDIR)/goos-godeep-goarch-arm64
GODEEP_GO     ?= $(if $(wildcard $(CURDIR)/goos-godeep-goarch-arm64/bin/go),$(CURDIR)/goos-godeep-goarch-arm64/bin/go,$(GODEEP_GO_SRC)/bin/go)
ARCH          := arm64

GODEEP_ENV = GOOS=godeep GOARCH=arm64 GOEXPERIMENT=simd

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
ifeq ($(BOARD),applem1)
KERNEL := bin/godeep-applem1.elf
IMAGE  := bin/godeep-applem1.img
else
KERNEL := bin/godeep-$(ARCH).elf
IMAGE  := bin/godeep-$(ARCH).img
endif

.PHONY: wififw efiboot parallels-setup parallels look parallelsmax check-parallelsmax check-parallels ssh-parallels test hosted kernel image native adt goos-godeep-goarch-arm64 clean keys ssh

# ---- SSH keys (development) ----
# bin/ssh keeps them across builds: host_ed25519 is godeep's host key,
# id_ed25519 the client key `make ssh` logs in with. make keys copies the
# host key and the authorized public keys into programs/sshd/keys/
# (gitignored), where go:embed builds them into the image.
# SSH_AUTHORIZED_KEYS=path adds your own key(s) too.
SSH_DIR  := bin/ssh
SSH_OPTS  = -i $(SSH_DIR)/id_ed25519 -p $(SSH_PORT) -o UserKnownHostsFile=$(SSH_DIR)/known_hosts \
	-o StrictHostKeyChecking=accept-new -o IdentitiesOnly=yes -o ConnectTimeout=5
SCP_OPTS  = -q -P $(SSH_PORT) -i $(SSH_DIR)/id_ed25519 -o UserKnownHostsFile=$(SSH_DIR)/known_hosts \
	-o StrictHostKeyChecking=accept-new -o IdentitiesOnly=yes
SSH_AUTHORIZED_KEYS ?=

$(SSH_DIR)/host_ed25519 $(SSH_DIR)/id_ed25519:
	@mkdir -p $(SSH_DIR)
	ssh-keygen -q -t ed25519 -N '' -C godeep-$(notdir $@) -f $@

keys: $(SSH_DIR)/host_ed25519 $(SSH_DIR)/id_ed25519
	@cp $(SSH_DIR)/host_ed25519 programs/sshd/keys/host_ed25519
	@cat $(SSH_DIR)/id_ed25519.pub $(SSH_AUTHORIZED_KEYS) > programs/sshd/keys/authorized_keys.tmp
	@cmp -s programs/sshd/keys/authorized_keys.tmp programs/sshd/keys/authorized_keys 2>/dev/null || \
		mv programs/sshd/keys/authorized_keys.tmp programs/sshd/keys/authorized_keys
	@rm -f programs/sshd/keys/authorized_keys.tmp

# ssh into godeep: `make ssh`, or `make ssh CMD='lsdev net'`.
ssh: $(SSH_DIR)/id_ed25519
	ssh $(SSH_OPTS) root@127.0.0.1 $(CMD)

test:
	go vet ./...
	go test ./...

hosted: keys
	go build -o bin/godeep-hosted ./cmd/godeep-hosted
	./bin/godeep-hosted

kernel: keys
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

# This Mac's Wi-Fi firmware (BCM4387), copied from macOS into
# drivers/broadcom/brcmfmac/fw/ (gitignored). Run under macOS on the Mac.
wififw:
	tools/wififw.sh

# The Mac itself: host tests, build bin/godeep-applem1.img, then install it on the godeep boot partition so m1n1
# boots it directly. The install asks you to type "godeep" and for your
# sudo password, so run it in a terminal. DRY=1 shows the install steps
# without changing anything.
.PHONY: native install

native:
	@$(MAKE) -s test
	@$(MAKE) -s image BOARD=applem1
	@echo "built bin/godeep-applem1.img"
	BOOTARGS="$(BOOTARGS)" tools/godeep-partition.sh install --yes $(if $(DRY),--dry-run)

install:
ifeq ($(filter native,$(MAKECMDGOALS)),)
	@test -f bin/godeep-applem1.img || $(MAKE) -s image BOARD=applem1
	@BOOTARGS="$(BOOTARGS)" tools/godeep-partition.sh install --yes $(if $(DRY),--dry-run)
else
	@:
endif

# Build (or rebuild) the GOOS=godeep GOARCH=arm64 toolchain in $(GODEEP_GO_SRC)
# (about a minute).
goos-godeep-goarch-arm64:
	@test -d "$(GODEEP_GO_SRC)/src" || { echo "$(GODEEP_GO_SRC)/src not found: clone https://github.com/darianmavgo/goos-godeep-goarch-arm64 to goos-godeep-goarch-arm64"; exit 1; }
	cd "$(GODEEP_GO_SRC)/src" && ./make.bash >/dev/null
	@echo "$(GODEEP_GO_SRC)/bin/go: GOOS=godeep GOARCH=arm64 toolchain ready"

# Parallels Desktop (docs/Parallels.md): the same arm64 Image, loaded by
# tools/efiboot (a UEFI app: clang --target=aarch64-windows + lld-link,
# `brew install lld`) with a device tree from tools/efiboot/mkdtb. PD_VM is
# an arm64 VM ("Other" OS, 4 GB: RAM must be 0x40000000-0x13fffffff);
# parallels-setup gives it bin/parallels/boot.hdd (a plain FAT disk) first in
# the boot order and its first serial port on bin/parallels/serial.sock.
PD_VM   ?= GoDeep
PD_CPUS ?= 4
PD_MEM  ?= 4096
# PD_MODE: the display mode efiboot sets (\godeep.mode on the boot disk):
# max, or WxH (closest GOP mode); empty: the firmware's (1024x768).
PD_MODE ?= max
# PD_HIRES: Parallels' high-resolution (Retina) video mode, on or off.
PD_HIRES ?= on
# PD_VIEW: Parallels startup view mode (fullscreen, window, coherence, headless, same).
PD_VIEW ?= fullscreen
# PD_EXTRA_SET: optional extra flags passed to `prlctl set` (e.g. Parallels Pro flags).
PD_EXTRA_SET ?=
# BOOTARGS go into the tree's /chosen/bootargs (mkdtb -bootargs), the
# same words make native gives m1n1: godeep.native, godeep.smp,
# godeep.nodesktop, godeep.nonet.
HOST_CPUS   := $(shell sysctl -n hw.ncpu 2>/dev/null || echo 4)
HOST_MEM_MB := $(shell sysctl -n hw.memsize 2>/dev/null | awk '{printf "%d", $$1/1048576}'; true)
HOST_MEM_MB := $(if $(HOST_MEM_MB),$(HOST_MEM_MB),4096)
PD_DISK  = bin/parallels/boot.hdd
EFI_CC   = clang --target=aarch64-windows -ffreestanding -fno-stack-protector -fno-builtin -mgeneral-regs-only -O2 -Wall

bin/parallels/BOOTAA64.EFI: tools/efiboot/efiboot.c tools/efiboot/efi.h
	@mkdir -p bin/parallels
	$(EFI_CC) -c tools/efiboot/efiboot.c -o bin/parallels/efiboot.obj
	lld-link /subsystem:efi_application /entry:efi_main /nodefaultlib /machine:arm64 /out:$@ bin/parallels/efiboot.obj >/dev/null

efiboot: bin/parallels/BOOTAA64.EFI

parallels-setup:
	@mkdir -p bin/parallels
	@test -d $(PD_DISK) || { prl_disk_tool create --hdd $(PD_DISK) --size 64M >/dev/null && \
	  mformat -i "$$(ls $(PD_DISK)/*.hds)" -F -v GODEEPBOOT :: && mmd -i "$$(ls $(PD_DISK)/*.hds)" ::/EFI ::/EFI/BOOT; }
	-prlctl stop $(PD_VM) --kill >/dev/null 2>&1
	prlctl set $(PD_VM) --cpus $(PD_CPUS) --memsize 4096 --on-window-close keep-running
	@prlctl list -i $(PD_VM) | grep -q "$(CURDIR)/$(PD_DISK)" || prlctl set $(PD_VM) --device-add hdd --image $(CURDIR)/$(PD_DISK)
	@prlctl list -i $(PD_VM) | grep -q "serial0 " || prlctl set $(PD_VM) --device-add serial --socket $(CURDIR)/bin/parallels/serial.sock --socket-mode server
	prlctl set $(PD_VM) --device-set serial0 --socket $(CURDIR)/bin/parallels/serial.sock --socket-mode server
	prlctl set $(PD_VM) --device-bootorder "$$(prlctl list -i $(PD_VM) | awk -v d='$(CURDIR)/$(PD_DISK)' 'index($$0, d) {print $$1}')"

# Build, copy onto the boot disk, (re)start the VM. Serial console: connect
# to bin/parallels/serial.sock (e.g. `nc -U bin/parallels/serial.sock`).
parallels: image efiboot
	go run ./tools/efiboot/mkdtb -cpus $(PD_CPUS) -mem $(PD_MEM) -bootargs "$(BOOTARGS)" -o bin/parallels/parallels.dtb
	@# a suspended VM ignores stop, and start would resume the old kernel
	-@prlctl list -a | grep -q "suspended.* $(PD_VM)$$" && prlctl resume $(PD_VM) >/dev/null 2>&1; true
	-prlctl stop $(PD_VM) --kill >/dev/null 2>&1
	@# the VM's cores and RAM must match the tree's (CPU_ON / /memory)
	prlctl set $(PD_VM) --cpus $(PD_CPUS) --memsize $(PD_MEM) --high-resolution $(PD_HIRES) --startup-view $(PD_VIEW) $(PD_EXTRA_SET) >/dev/null
	mcopy -o -i "$$(ls $(PD_DISK)/*.hds)" bin/parallels/BOOTAA64.EFI ::/EFI/BOOT/BOOTAA64.EFI
	mcopy -o -i "$$(ls $(PD_DISK)/*.hds)" $(IMAGE) ::/godeep.img
	mcopy -o -i "$$(ls $(PD_DISK)/*.hds)" bin/parallels/parallels.dtb ::/parallels.dtb
	@if [ -n "$(PD_MODE)" ]; then printf '%s' "$(PD_MODE)" > bin/parallels/godeep.mode && \
	  mcopy -o -i "$$(ls $(PD_DISK)/*.hds)" bin/parallels/godeep.mode ::/godeep.mode; \
	else mdel -i "$$(ls $(PD_DISK)/*.hds)" ::/godeep.mode 2>/dev/null; true; fi
	prlctl start $(PD_VM)

# Milestone: everything godeep can do inside Parallels Pro, as far as the host
# safely allows: every host core but two, ~62% of host RAM (10 GB on 16 GB Mac,
# dynamically sized via /memory with 512 MB JIT pool), faster-vm + PMU virt,
# largest display mode, Retina video, SMP and network on.
PD_MAX_CPUS := $(shell n=$$(( $(HOST_CPUS) - 2 )); [ $$n -lt 1 ] && n=1; echo $$n)
PD_MAX_MEM  := $(shell m=$$(( ($(HOST_MEM_MB) * 62 / 100) / 1024 * 1024 )); [ $$m -lt 4096 ] && m=4096; echo $$m)
parallelsmax:
	@$(MAKE) -s parallels PD_CPUS=$(PD_MAX_CPUS) PD_MEM=$(PD_MAX_MEM) PD_MODE=max PD_HIRES=on PD_EXTRA_SET="--faster-vm on --pmu-virt on" BOOTARGS="$(BOOTARGS)"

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
	$(PD_SSH) root@$(PD_IP) $(CMD)

# Boot on Parallels and check every core runs: GOMAXPROCS, all cores
# started, and a CPU-bound program on PD_CPUS goroutines uses more than
# (PD_CPUS - 0.5) host cores; then the network: a DHCP lease, and ssh from
# this Mac to the VM's address.
check-parallels: parallels
	go run ./tools/pdcheck -vm $(PD_VM) -sock bin/parallels/serial.sock \
	  -step 'cat proc:/version=>GOMAXPROCS=$(PD_CPUS)' -step 'lsdev cpus=>$(PD_CPUS) cores' \
	  -step 'load:burn $(PD_CPUS) 10=>$(shell echo "$(PD_CPUS) - 0.5" | bc)' -step 'uptime=>up' \
	  -step 'ifconfig=>dhcp from' \
	  -step 'enable=>smp' -step 'desktop -n 1 -t 30 &=>desktop (%' -step 'ps=>term1'
	@sleep 2; prlctl capture $(PD_VM) --file bin/parallels/desktop.png >/dev/null && echo "check-parallels: desktop screenshot: bin/parallels/desktop.png"
	@for i in 1 2 3 4 5 6 7 8 9 10; do \
	  out=$$($(PD_SSH) -o ConnectTimeout=3 root@$(PD_IP) cat proc:/version 2>&1) && break; sleep 2; done; \
	  echo "$$out" | grep -q "GOMAXPROCS=$(PD_CPUS)" && echo "check-parallels: OK: ssh root@$(PD_IP)" || \
	  { echo "check-parallels: FAIL: ssh root@$(PD_IP): $$out"; exit 1; }

# Visual feedback: play a scenario on the Parallels desktop, capture each
# step (prlctl capture + the guest's own frame and scene), check for obvious
# visual bugs; report in bin/parallels/look/latest/report.md.
# make look [SCENARIO=desktop|smoke] [BOOT=1] [APPROVE=1]
SCENARIO ?= desktop
look:
	$(if $(BOOT),$(MAKE) parallels &&) go run ./tools/pdlook -vm $(PD_VM) -scenario tools/pdlook/scenarios/$(SCENARIO).look $(if $(APPROVE),-approve)

# parallelsmax, checked: all of its cores busy, the display mode, network,
# CPU pprof, and desktop.
check-parallelsmax: parallelsmax
	go run ./tools/pdcheck -vm $(PD_VM) -sock bin/parallels/serial.sock -timeout 120s \
	  -step 'cat proc:/version=>GOMAXPROCS=$(PD_MAX_CPUS)' -step 'lsdev cpus=>$(PD_MAX_CPUS) cores' \
	  -step 'load:burn $(PD_MAX_CPUS) 10=>$(shell echo "$(PD_MAX_CPUS) - 0.5" | bc)' \
	  -step 'burn -tight $(PD_MAX_CPUS) 2=>Miter/s' \
	  -step 'pprof profile 2 > ram:/cpu.pb.gz=>' -step 'ls ram:=>cpu.pb.gz' \
	  -step 'lsdev fbcon=>px' -step 'ifconfig=>dhcp from' \
	  -step 'mem=>heap in use' \
	  -step 'desktop -n 2 -t 30 &=>desktop (%' -step 'ps=>term2'
	@sleep 2; prlctl capture $(PD_VM) --file bin/parallels/max.png >/dev/null && echo "check-parallelsmax: screenshot: bin/parallels/max.png"

clean:
	rm -rf bin
