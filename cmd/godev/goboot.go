package godev

import (
	"fmt"
	"os"
	"path/filepath"
)

// GoBoot (cmd/goboot, README.md there): m1n1 ported to Go. These targets
// build it and fetch the m1n1 sources it is ported from; none of them
// installs anything (the README's install steps do that by hand).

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
	add("goboot", "bin/goboot/goboot.bin: GoBoot's raw image (GOOS=godeep, board/goboot), for kmutil --raw or as m1n1/boot.bin's loader; not installed", func(r *Run, _ []string) error {
		if err := os.MkdirAll(r.Path("bin/goboot"), 0o755); err != nil {
			return err
		}
		ld := "-s -w -T " + gobootTextStart + " -R 0x1000"
		if sha := gitShortCommit(r.root); sha != "" {
			ld += " -X main.commit=" + sha
		}
		if err := r.Cmd(r.godeepEnv(), r.V("GODEEP_GO"), "build", "-tags", "tamago,goboot", "-trimpath", "-ldflags", ld,
			"-o", "bin/goboot/goboot.elf", "./cmd/goboot"); err != nil {
			return err
		}
		if err := r.Go(nil, "run", "./cmd/godeep", "mkimage", "-ram", gobootRAM, "-o", "bin/goboot/goboot.img", "bin/goboot/goboot.elf"); err != nil {
			return err
		}
		return r.Go(nil, "run", "./cmd/godeep", "goboot", "wrap", "-link", gobootImageBase, "-o", "bin/goboot/goboot.bin", "bin/goboot/goboot.img")
	})

	add("goboot-menu", "write GODEEPDATA:/goboot/goboot.conf with GoDeep + direct Omarchy Linux entries (zero U-Boot/GRUB)", func(r *Run, _ []string) error {
		return r.Go(nil, "run", "./cmd/godeep", "goboot", "menu")
	})

	add("goboot-push", "build applem1 Image and push it into a GoBoot boot slot (SLOT=1|2 or empty=inactive, ADDR=host:5650, REBOOT=1)", func(r *Run, _ []string) error {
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
