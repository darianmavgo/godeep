package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
)

// The Mac itself (docs/mac/DevStation.md). Installing still goes through
// the OS-bound scripts: tools/omarchy/native.sh on Omarchy (mount,
// asahi-bless) and tools/godeep-partition.sh on macOS (diskutil, bless).

func init() {
	add("native", "host tests, build the Mac's image, install it in the latest boot slot (DRY, SAFE, DEBUG, STABLE, REBOOT, DEFAULT, BOOTARGS, NOGC)", func(r *Run, _ []string) error {
		if err := r.Do("test"); err != nil {
			return err
		}
		if runtime.GOOS == "linux" {
			// the firmware the image embeds, fresh from Omarchy's /lib/firmware (gitignored)
			for _, s := range []string{"tools/omarchy/wififw.sh", "tools/omarchy/btfw.sh"} {
				c := r.cmdIn(r.root, "sh", s)
				c.Stderr = os.Stderr
				if err := c.Run(); err != nil {
					return fmt.Errorf("%s: %w", s, err)
				}
			}
		}
		if err := r.With("BOARD", "applem1").Do("image"); err != nil {
			return err
		}
		fmt.Println("built " + r.imagePath("applem1"))
		return installNative(r, true)
	})
	add("install", "install the existing Mac image without the tests (godev native install = godev native)", func(r *Run, _ []string) error {
		if r.done["native"] {
			return nil // native installed it
		}
		if _, err := os.Stat(r.Path(r.imagePath("applem1"))); err != nil {
			if err := r.With("BOARD", "applem1").Do("image"); err != nil {
				return err
			}
		}
		return installNative(r, false)
	})
	add("slots", "list the Mac's stable and latest boot slots (from Omarchy)", func(r *Run, _ []string) error {
		return r.Quiet(nil, "sh", "tools/omarchy/native.sh", "-l")
	})
	add("slot", "switch boot slots: SLOT=stable|latest [REBOOT=1] [DEFAULT=godeep]", func(r *Run, _ []string) error {
		slot := r.V("SLOT")
		if slot == "" {
			return errors.New("godev slot SLOT=stable|latest")
		}
		return r.Quiet(nil, "sh", append([]string{"tools/omarchy/native.sh", "-S", slot}, nativeFlags(r)...)...)
	})
	add("promote", "the latest slot's kernel becomes the stable slot's", func(r *Run, _ []string) error {
		args := []string{"tools/omarchy/native.sh", "-P"}
		if r.On("DRY") {
			args = append(args, "-n")
		}
		return r.Quiet(nil, "sh", args...)
	})
	add("push", "from the dev station: build, push into the Mac's latest slot over USB-C (TARGET), reboot it (NOREBOOT=1: don't)", func(r *Run, _ []string) error {
		if err := r.With("BOARD", "applem1").Do("image"); err != nil {
			return err
		}
		args := []string{"run", "./cmd/godeep-hosted", "gooutside", r.V("TARGET"), "push", r.imagePath("applem1")}
		if !r.On("NOREBOOT") {
			args = append(args, "-reboot")
		}
		return r.Go(nil, args...)
	})
	add("wififw", "copy this Mac's Wi-Fi firmware from macOS into drivers/broadcom/brcmfmac/fw/", func(r *Run, _ []string) error {
		return r.Cmd(nil, "tools/wififw.sh")
	})
}

// nativeFlags are native.sh's flags from the variables.
func nativeFlags(r *Run) []string {
	var f []string
	if r.On("DRY") {
		f = append(f, "-n")
	}
	if r.On("SAFE") {
		f = append(f, "-s")
	}
	if r.On("REBOOT") {
		f = append(f, "-r")
	}
	if r.On("STABLE") {
		f = append(f, "-k", "stable")
	}
	switch r.V("DEFAULT") {
	case "godeep":
		f = append(f, "-d")
	case "omarchy":
		f = append(f, "-D")
	}
	return f
}

// installNative puts the applem1 image on the Mac's boot partition:
// native.sh on Omarchy, godeep-partition.sh on macOS. debug: native's
// DEBUG=1 adds godeep.debug.
func installNative(r *Run, debug bool) error {
	var words []string
	addw := func(on bool, w string) {
		if on {
			words = append(words, w)
		}
	}
	if runtime.GOOS == "linux" {
		addw(debug && r.On("DEBUG"), "godeep.debug")
		addw(r.V("BOOTARGS") != "", r.V("BOOTARGS"))
		args := append([]string{"tools/omarchy/native.sh"}, nativeFlags(r)...)
		args = append(args, "-b", strings.Join(words, " "))
		return r.Cmd(nil, "sh", args...)
	}
	addw(r.On("SAFE"), "godeep.safe")
	addw(debug && r.On("DEBUG"), "godeep.debug")
	addw(r.V("BOOTARGS") != "", r.V("BOOTARGS"))
	args := []string{"install", "--yes"}
	if r.On("DRY") {
		args = append(args, "--dry-run")
	}
	return r.Cmd([]string{"BOOTARGS=" + strings.Join(words, " ")}, "tools/godeep-partition.sh", args...)
}
