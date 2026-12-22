# godeep's build is cmd/godev, in Go; this Makefile only forwards to it, so
# `make X VAR=value` keeps working: it runs `go run ./cmd/godeep godev X` with VAR
# in the environment. Every target and variable: make help, make vars
# (docs/tooling/BuildTool.md).
#
#   make image                 arm64 Image for Parallels (BOARD=applem1: this Mac)
#   make godeep-native         print + run the exact go build for the Mac OS (board/applem1)
#   make deploy                send that Image to a boot slot: ADDR=… net push, or mounted BOOTGODEEP*, or ESP
#   make native                test, build and deploy on this Mac (DRY=1: dry run)
#   make parallels             boot godeep in the GoDeep VM, then a visual check (LOOK=0 skips it)
#   make check                 list the check-* targets (the VM suite is make check-parallels)
#   make hosted-run            godeep as an ordinary program here (sshd on 127.0.0.1:2222; alias: macapp)
#   make ssh [CMD='ps']        ssh into godeep: the macapp, else the GoDeep VM
#   make everywhere64          godeep-hosted for every 64-bit GOOS/GOARCH, plus both bare-metal images
#   make test                  nofakes, go vet, go test
#   make config                variables kept in godeep.db (godev config set PD_CPUS 4)
#   make clean-appledouble     remove macOS ._* / .DS_Store clutter on BOOTGODEEP* / GODEEPDATA
#   make sync-godeepdata       COPYFILE_DISABLE=1 sync (SRC=... DEST=...) to GODEEPDATA + clean AppleDouble

GODEV := go run ./cmd/godeep godev

# Variables given on make's command line reach godev through the environment.
$(foreach v,$(.VARIABLES),$(if $(filter command line,$(origin $(v))),$(eval export $(v))))

.DEFAULT_GOAL := help
Makefile: ;

# Local macOS volume hygiene targets (run directly rather than forwarding to godev).
LOCAL_TARGETS := clean-appledouble sync-godeepdata

.PHONY: clean-appledouble sync-godeepdata

clean-appledouble:
	@for vol in /Volumes/BOOTGODEEP1 /Volumes/BOOTGODEEP2 /Volumes/GODEEPDATA; do \
		if [ -d "$$vol" ]; then \
			echo "Cleaning AppleDouble files on $$vol ..."; \
			find "$$vol" -name '._*' -delete 2>/dev/null || true; \
			find "$$vol" -name '.DS_Store' -delete 2>/dev/null || true; \
		fi; \
	done

sync-godeepdata:
	@if [ ! -d /Volumes/GODEEPDATA ]; then \
		echo "error: /Volumes/GODEEPDATA is not mounted" >&2; \
		exit 1; \
	fi
	@if [ -n "$(SRC)" ]; then \
		COPYFILE_DISABLE=1 rsync -rt --no-perms --no-owner --no-group --exclude='._*' --exclude='.DS_Store' "$(SRC)" "/Volumes/GODEEPDATA/$(DEST)"; \
	fi
	@$(MAKE) --no-print-directory clean-appledouble

# One godev run for all other goals (make native install: install sees native
# already did it). The goals are phony: kernel/ and tools/ are directories.
GODEV_GOALS := $(filter-out $(LOCAL_TARGETS),$(MAKECMDGOALS))
ifneq ($(GODEV_GOALS),)
.PHONY: $(GODEV_GOALS)
$(firstword $(GODEV_GOALS)):
	@$(GODEV) $(GODEV_GOALS)
$(wordlist 2,$(words $(GODEV_GOALS)),$(GODEV_GOALS)):
	@:
else ifeq ($(MAKECMDGOALS),)
.PHONY: help
help:
	@$(GODEV) help
endif
