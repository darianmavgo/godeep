package godev

import (
	"fmt"
	"os"
)

// GoDeep native (board/applem1) is the OS that boots on Apple Silicon.
// This is not GoBoot (cmd/goboot): it is ./cmd/godeep linked for the Mac board.
//
// Documented recipe (also printed by `make godeep-native`):
//
//	# toolchain (once): make toolchain-godeep
//	GOROOT=$PWD/goos-godeep-goarch-arm64 \
//	GOOS=godeep GOARCH=arm64 GOEXPERIMENT=simd,preemptibleloops \
//	  goos-godeep-goarch-arm64/bin/go build -tags applem1,tamago \
//	  [-overlay /tmp/godeep-overlay-*.json] \
//	  -trimpath \
//	  -ldflags '-s -w -T 0x10100100000 -R 0x1000 -X godeep/kernel.Commit=SHORT -fresh=cmd/go/invoke;cmd/compile/invoke,cmd/asm/invoke,cmd/link/invoke' \
//	  -o bin/godeep-arm64/godeep-applem1.elf ./cmd/godeep
//	go run ./cmd/godeep mkimage -ram 0x10100000000 \
//	  -o bin/godeep-arm64/godeep-applem1.img bin/godeep-arm64/godeep-applem1.elf
//
// Slot deploy (Image.gz on BOOTGODEEP1/2) is `make install`, not this target.

func init() {
	add("godeep-native", "build GoDeep for Apple Silicon (board/applem1): print the exact go build, then run it → bin/godeep-arm64/godeep-applem1.img (NOFW=1 skips embedded Wi-Fi/BT firmware)", func(r *Run, _ []string) error {
		printGodeepNativeRecipe(r)
		return r.With("BOARD", "applem1").Do("image")
	})
}

// printGodeepNativeRecipe writes the stable documented go build for the Mac
// OS image. The live command (real overlay path and commit) is echoed by Cmd
// when the build runs immediately after.
func printGodeepNativeRecipe(r *Run) {
	b := boards["applem1"]
	sha := gitShortCommit(r.root)
	if sha == "" {
		sha = "UNKNOWN"
	}
	goBin := r.V("GODEEP_GO")
	ld := r.V("GODEEP_LDFLAGS")
	if ld == "" {
		ld = "-s -w -T " + b.textStart + " -R 0x1000"
	}
	ld += " -X godeep/kernel.Commit=" + sha + " -fresh=" + goFresh
	if r.On("NOGC") {
		ld += " -X main.noGC=1"
	}
	rr := r.With("BOARD", "applem1")
	tags := "tamago"
	if extra := rr.V("GODEEP_TAGS"); extra != "" {
		tags = extra + ",tamago"
	}
	env := rr.godeepEnv()
	fmt.Fprintln(os.Stderr, `# =============================================================================
# GoDeep native (Apple Silicon / board/applem1) — the OS, not GoBoot
# Output: bin/godeep-arm64/godeep-applem1.elf → .img (arm64 Linux-style Image)
# Toolchain: make toolchain-godeep   Firmware: make firmware-wifi / firmware-bt
#            or NOFW=1 to build without embedded Wi-Fi/Bluetooth firmware
# Deploy:    make install ADDR=host:5650   (or local mounts; see make help install)
# =============================================================================
# Exact go build (optional -overlay /tmp/godeep-overlay-*.json is generated each run):`)
	fmt.Fprintln(os.Stderr, commandLine(env, goBin, []string{
		"build", "-tags", tags,
		"-trimpath", "-ldflags", ld,
		"-o", r.kernelPath("applem1"), "./cmd/godeep",
	}))
	fmt.Fprintln(os.Stderr, "# Package as Image:")
	fmt.Fprintln(os.Stderr, commandLine(nil, "go", []string{
		"run", "./cmd/godeep", "mkimage",
		"-ram", b.ramBase,
		"-o", r.imagePath("applem1"),
		r.kernelPath("applem1"),
	}))
	fmt.Fprintln(os.Stderr, "# Running that build now (live command lines follow):")
}
