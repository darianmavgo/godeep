# godeep's build is cmd/gd, in Go; this Makefile only forwards to it, so
# `make X VAR=value` keeps working: it runs `go run ./cmd/gd X` with VAR
# in the environment. Every target and variable: make help, make vars
# (docs/tooling/BuildTool.md).
#
#   make image                 arm64 Image for Parallels (BOARD=applem1: this Mac)
#   make native                test, build and install on this Mac (DRY=1: dry run)
#   make parallels             boot godeep in the GoDeep VM, then a visual check (LOOK=0 skips it)
#   make check                 the Parallels test suite
#   make macapp                godeep as an ordinary program here (sshd on 127.0.0.1:2222)
#   make ssh [CMD='ps']        ssh into godeep: the macapp, else the GoDeep VM
#   make everywhere64          godeep-hosted for every 64-bit GOOS/GOARCH, plus both bare-metal images
#   make test                  nofakes, go vet, go test
#   make config                variables kept in godeep.db (gd config set PD_CPUS 4)

GD := go run ./cmd/gd

# Variables given on make's command line reach gd through the environment.
$(foreach v,$(.VARIABLES),$(if $(filter command line,$(origin $(v))),$(eval export $(v))))

.DEFAULT_GOAL := help
Makefile: ;

# One gd run for all the goals (make native install: install sees native
# already did it). The goals are phony: kernel/ and tools/ are directories.
ifneq ($(MAKECMDGOALS),)
.PHONY: $(MAKECMDGOALS)
$(firstword $(MAKECMDGOALS)):
	@$(GD) $(MAKECMDGOALS)
$(wordlist 2,$(words $(MAKECMDGOALS)),$(MAKECMDGOALS)):
	@:
else
.PHONY: help
help:
	@$(GD) help
endif
