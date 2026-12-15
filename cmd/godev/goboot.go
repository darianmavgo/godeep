package godev

import (
	"fmt"
	"os"
	"path/filepath"
)

// GoBoot (cmd/goboot, README.md there): m1n1 ported to Go. These targets
// build it and fetch the m1n1 sources it is ported from. `make goboot`
// only builds the boot image. `make goboot install` installs it.

// gobootTextStart is GoBoot's TEXT_START (board/goboot mem.go: RAM_START
// + 1 MB); the Image is linked a page lower (entry_arm64.s IMAGE_BASE).
const (
	gobootRAM       = "0x10280000000"
	gobootTextStart = "0x10280100000"
	gobootImageBase = "0x102800ff000"
)

// The m1n1 sources GoBoot is ported from: upstream, and Omarchy's aurora
// fork at the commit that runs on this Mac (docs/mac/DevStation.md), which
// has boot_storage, the AURALOAD header and stage-1 changes.
var gobootRefs = []struct{ dir, url, commit string }{
	{"m1n1", "https://github.com/AsahiLinux/m1n1", ""},
	{"m1n1-aurora", "https://github.com/omacom/m1n1", "bc79acc"},
}

func init() {
	add("goboot", "build the boot image (bin/goboot/goboot.bin and bin/godeep-arm64/godeep-applem1.img) and stop. `make goboot install` installs it in the latest boot slot (REBOOT=1 reboots; DRY=1 previews)", func(r *Run, _ []string) error {
		if err := buildGoBoot(r); err != nil {
			return err
		}
		// native, install and goboot-stage1 depend on the loader only.
		// `make goboot` is the command that builds the image you boot.
		if !gobootStandalone(r) {
			return nil
		}
		if err := buildMacBootImage(r); err != nil {
			return err
		}
		fmt.Println("built bin/goboot/goboot.bin")
		if gobootWantsInstall(r) {
			return nil // the install goal, next in this same run, writes the slot
		}
		fmt.Println("install with: make goboot install")
		return nil
	})

	add("goboot-menu", "write GODEEPDATA:/goboot/goboot.conf with GoDeep + direct Omarchy Linux entries (zero U-Boot/GRUB)", func(r *Run, _ []string) error {
		return r.Go(nil, "run", "./cmd/godeep", "goboot", "menu")
	})

	add("goboot-push", "build applem1 Image and push it into a GoBoot boot slot (SLOT=1|2 or empty=inactive, ADDR=host:5650, REBOOT=1). Prefer `make godeep-native` then `make install ADDR=…` (dry-run unless CONFIRM=1)", func(r *Run, _ []string) error {
		addr := r.V("ADDR")
		if addr == "" {
			return fmt.Errorf("goboot-push: set ADDR=host:%d (GoBoot netload listener)", 5650)
		}
		if err := r.With("BOARD", "applem1").Do("image"); err != nil {
			return err
		}
		args := []string{"run", "./cmd/godeep", "goboot", "push", "-addr", addr}
		if slot := r.V("SLOT"); slot == "1" || slot == "2" || slot == "slot-1" || slot == "slot-2" {
			args = append(args, "-slot", slot)
		}
		if v := r.V("SELECT"); v == "0" {
			args = append(args, "-select=false")
		}
		args = append(args, r.imagePath("applem1"))
		if r.On("REBOOT") {
			args = append(args, "-boot")
		}
		return r.Go(nil, args...)
	})

	add("goboot-ref", "bin/ref/m1n1 and bin/ref/m1n1-aurora: the m1n1 sources GoBoot is ported from (gitignored, never vendored)", func(r *Run, _ []string) error {
		for _, ref := range gobootRefs {
			dir := r.Path(filepath.Join("bin/ref", ref.dir))
			if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
				if err := r.Cmd(nil, "git", "clone", "-q", ref.url, dir); err != nil {
					return err
				}
			} else if err := r.Cmd(nil, "git", "-C", dir, "fetch", "-q"); err != nil {
				return err
			}
			if ref.commit != "" {
				if err := r.Cmd(nil, "git", "-C", dir, "checkout", "-q", ref.commit); err != nil {
					return err
				}
			}
			fmt.Printf("%s: %s %s\n", dir, ref.url, ref.commit)
		}
		return nil
	})
}

// buildGoBoot writes bin/goboot/goboot.bin (and the elf and Image beside it).
func buildGoBoot(r *Run) error {
	if err := os.MkdirAll(r.Path("bin/goboot"), 0o755); err != nil {
		return err
	}
	ld := "-s -w -T " + gobootTextStart + " -R 0x1000"
	if sha := gitShortCommit(r.root); sha != "" {
		ld += " -X main.commit=" + sha
	}
	// tamago excludes tailscale's wrap_injection_errno.go, and the fallback
	// is named *_plan9.go, so GOOS=godeep sees neither. Same overlay as the kernel.
	overlay, cleanup, err := r.tsnetOverlay()
	if err != nil {
		return err
	}
	if cleanup != nil {
		defer cleanup()
	}
	args := []string{"build", "-tags", "tamago,goboot"}
	if overlay != "" {
		args = append(args, "-overlay", overlay)
	}
	args = append(args, "-trimpath", "-ldflags", ld, "-o", "bin/goboot/goboot.elf", "./cmd/goboot")
	if err := r.Cmd(r.godeepEnv(), r.V("GODEEP_GO"), args...); err != nil {
		return err
	}
	if err := r.Go(nil, "run", "./cmd/godeep", "mkimage", "-ram", gobootRAM, "-o", "bin/goboot/goboot.img", "bin/goboot/goboot.elf"); err != nil {
		return err
	}
	return r.Go(nil, "run", "./cmd/godeep", "goboot", "wrap", "-link", gobootImageBase, "-o", "bin/goboot/goboot.bin", "bin/goboot/goboot.img")
}

// gobootStandalone is `make goboot` itself. A dependency (make native,
// make install, make goboot-stage1) only needs the loader. GOBOOT_LOADER=1
// is the same, for native.sh's fallback when it only wants goboot.bin.
func gobootStandalone(r *Run) bool {
	if r.On("GOBOOT_LOADER") {
		return false
	}
	return len(r.goals) > 0 && r.goals[0] == "goboot"
}

// gobootWantsInstall is `make goboot install`: the install target follows
// in the same godev run and writes the slot.
func gobootWantsInstall(r *Run) bool {
	if !gobootStandalone(r) {
		return false
	}
	for _, g := range r.goals[1:] {
		if g == "install" {
			return true
		}
	}
	return false
}
