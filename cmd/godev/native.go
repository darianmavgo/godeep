package godev

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"godeep/assets/dtb"
	"godeep/assets/logo"
	"godeep/pkg/bootslot"
	"godeep/pkg/goboot/pack"
	"godeep/pkg/gooutside"
)

// The Mac itself (docs/mac/DevStation.md). Installing still goes through
// the OS-bound scripts: tools/omarchy/native.sh on Omarchy (mount,
// asahi-bless) and tools/godeep-partition.sh on macOS (diskutil, bless).

func init() {
	add("native", "host tests, build the Mac's image and GoBoot, install it in the latest boot slot (DRY, SAFE, DEBUG, STABLE, REBOOT, DEFAULT, BOOTARGS, NOGC)", func(r *Run, _ []string) error {
		if err := r.Do("test"); err != nil {
			return err
		}
		if err := buildMacBootImage(r); err != nil {
			return err
		}
		return installNative(r, true)
	})
	add("deploy", "send bin/godeep-arm64/godeep-applem1.img to a boot slot: MODE=auto|net|local|esp (ADDR=host:5650 → goboot push; mounted BOOTGODEEP1|2 → Image.gz copy; else GoBoot ESP pack). Slot net/local are dry-run unless CONFIRM=1 or DRY=0. SLOT=1|2 (empty=inactive), SELECT=0 skips select-after, REBOOT=1. `make goboot deploy` / `make native` still use ESP packaging", func(r *Run, _ []string) error {
		if r.done["native"] {
			return nil // native already deployed it
		}
		// `make goboot deploy` always packs the GoBoot loader into the ESP slot.
		if gobootWantsDeploy(r) {
			return installNative(r, false)
		}
		mode := resolveDeployMode(r)
		switch mode {
		case deployModeNet, deployModeLocal:
			if _, err := os.Stat(r.Path(r.imagePath("applem1"))); err != nil {
				return fmt.Errorf("deploy: missing %s (make godeep-native first)", r.imagePath("applem1"))
			}
			if mode == deployModeNet {
				return deploySlotNet(r)
			}
			return deploySlotLocal(r)
		case deployModeESP:
			if _, err := os.Stat(r.Path(r.imagePath("applem1"))); err != nil {
				if err := buildMacBootImage(r); err != nil {
					return err
				}
			}
			return installNative(r, false)
		default:
			return fmt.Errorf("deploy: MODE=%q want auto|net|local|esp", r.V("MODE"))
		}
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
	add("push", "from the dev station: build, push into the Mac's latest slot over USB-C (TARGET; REBOOT=1 to reboot)", func(r *Run, _ []string) error {
		if err := r.With("BOARD", "applem1").Do("image"); err != nil {
			return err
		}
		args := []string{"run", "./cmd/godeep", "gooutside", r.V("TARGET"), "push", r.imagePath("applem1")}
		if r.On("REBOOT") {
			args = append(args, "-reboot")
		}
		return r.Go(nil, args...)
	})
	add("firmware-wifi", "copy this Mac's Wi-Fi firmware from macOS into drivers/broadcom/brcmfmac/fw/", func(r *Run, _ []string) error {
		return r.Cmd(nil, "tools/wififw.sh")
	})
	alias("wififw", "firmware-wifi")
}

// buildMacBootImage refreshes this Mac's firmware on Omarchy and builds
// bin/godeep-arm64/godeep-applem1.img.
func buildMacBootImage(r *Run) error {
	if runtime.GOOS == "linux" {
		// the firmware the image embeds, fresh from Omarchy's /lib/firmware (gitignored)
		for _, s := range []string{"tools/omarchy/wififw.sh", "tools/omarchy/btfw.sh"} {
			c := r.cmdIn(r.root, "sh", s)
			c.Stderr = os.Stderr
			if err := c.Run(); err != nil {
				return fmt.Errorf("%s: %w", s, err)
			}
		}
		// so is the camera's (drivers/apple/isp/fw/README.md)
		cal, _ := filepath.Glob("/lib/firmware/apple/isp_*.dat")
		for _, f := range cal {
			if b, err := os.ReadFile(f); err == nil && len(b) > 0 {
				if err := os.WriteFile(filepath.Join(r.root, "drivers/apple/isp/fw", filepath.Base(f)), b, 0o644); err != nil {
					return err
				}
			}
		}
		// the light sensor's calibration is optional: not every Linux has it
		if b, err := os.ReadFile("/lib/firmware/apple/aop-als-cal.bin"); err == nil && len(b) > 0 {
			if err := os.WriteFile(filepath.Join(r.root, "drivers/apple/aop/fw/als-cal.bin"), b, 0o644); err != nil {
				return err
			}
		}
	}
	if err := r.With("BOARD", "applem1").Do("image"); err != nil {
		return err
	}
	fmt.Println("built " + r.imagePath("applem1"))
	return nil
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
	} else if s := r.V("SLOT"); s != "" {
		f = append(f, "-k", s)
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
	env, err := gobootEnv(r)
	if err != nil {
		return err
	}
	var words []string
	addw := func(on bool, w string) {
		if on {
			words = append(words, w)
		}
	}
	if runtime.GOOS == "godeep" {
		return installNativeSelfHosted(r, debug)
	}
	if runtime.GOOS == "linux" {
		addw(debug && r.On("DEBUG"), "godeep.debug")
		addw(r.V("BOOTARGS") != "", r.V("BOOTARGS"))
		args := append([]string{"tools/omarchy/native.sh"}, nativeFlags(r)...)
		args = append(args, "-b", strings.Join(words, " "))
		return r.Cmd(append(env, "SKIP_IMAGE_BUILD=1"), "sh", args...)
	}
	addw(r.On("SAFE"), "godeep.safe")
	addw(debug && r.On("DEBUG"), "godeep.debug")
	addw(r.V("BOOTARGS") != "", r.V("BOOTARGS"))
	args := []string{"install", "--yes"}
	if r.On("DRY") {
		args = append(args, "--dry-run")
	}
	if err := r.Cmd(append(env, "BOOTARGS="+strings.Join(words, " ")), "tools/godeep-partition.sh", args...); err != nil {
		return err
	}
	// REBOOT and DEFAULT=godeep, as native.sh does them on Omarchy.
	if r.On("REBOOT") || r.V("DEFAULT") == "godeep" {
		if !r.On("REBOOT") {
			r = r.With("NOREBOOT", "1")
		}
		return bootGodeep(r)
	}
	return nil
}

// gobootEnv builds GoBoot's bare image (bin/goboot/goboot.bin) and passes
// GOBOOT_BIN to the native install scripts so every slot (latest, slot-a,
// slot-b, stable) is packed directly with GoBoot — zero m1n1 dependency.
func gobootEnv(r *Run) ([]string, error) {
	use, err := wantGoBoot(r, runtime.GOOS)
	if err != nil || !use {
		return nil, err
	}
	if err := r.Do("goboot"); err != nil {
		return nil, err
	}
	return []string{"GOBOOT_BIN=" + r.Path("bin/goboot/goboot.bin")}, nil
}

func wantGoBoot(r *Run, goos string) (bool, error) {
	goal := slices.Contains(r.goals, "goboot")
	val, from := r.vars.lookup(r, "GOBOOT")
	explicit := goal || from != "default"
	if val == "0" && !goal {
		return false, errors.New("m1n1 install path has been removed: GoBoot is now the only native loader")
	}
	if goos == "godeep" {
		if explicit {
			return false, errors.New("GoBoot: install it from macOS or Omarchy, not from godeep itself")
		}
		return false, nil
	}
	return true, nil
}

// installNativeSelfHosted runs on GOOS=godeep itself: it builds into the opposite
// ring slot (slot-a <-> slot-b) on /GODEEPDATA and /BOOTGODEEP1 without ever
// touching the currently booted slot or rebooting automatically.
func installNativeSelfHosted(r *Run, debug bool) error {
	const (
		dataRoot = "/GODEEPDATA"
		bootRoot = "/BOOTGODEEP1"
	)
	curBoot, _ := os.ReadFile(filepath.Join(bootRoot, "m1n1/boot.bin"))
	var running bootslot.Slot
	if curBoot != nil {
		if bA, err := os.ReadFile(filepath.Join(bootRoot, bootslot.SlotLoader(bootslot.SlotA))); err == nil && bytes.Equal(curBoot, bA) {
			running = bootslot.SlotA
		} else if bB, err := os.ReadFile(filepath.Join(bootRoot, bootslot.SlotLoader(bootslot.SlotB))); err == nil && bytes.Equal(curBoot, bB) {
			running = bootslot.SlotB
		}
	}
	target := bootslot.Next(running)
	if s := r.V("SLOT"); s != "" {
		if parsed, ok := bootslot.ParseSlot(s); ok {
			target = parsed
		}
	}
	raw, err := os.ReadFile(r.Path(r.imagePath("applem1")))
	if err != nil {
		return fmt.Errorf("native self-host: read image: %w", err)
	}
	gz, rawSize, err := gooutside.GzipImage(raw)
	if err != nil {
		return err
	}
	var base []byte
	var partUUID, prevArgs string
	for _, cand := range []string{"godeep/latest.bin", bootslot.SlotLoader(bootslot.SlotA), bootslot.SlotLoader(bootslot.SlotB), "m1n1/boot.bin"} {
		b, rerr := os.ReadFile(filepath.Join(bootRoot, cand))
		if rerr != nil {
			continue
		}
		if spec, args, ok := pack.FindBootSpec(b); ok {
			if u := pack.PartUUIDFromSpec(spec); u != "" {
				base, partUUID, prevArgs = b, u, args
				break
			}
		}
	}
	if partUUID == "" {
		return errors.New("native self-host: no existing GoBoot boot= loader with GODEEPDATA PARTUUID on /BOOTGODEEP1")
	}
	var dtbBytes []byte
	for _, p := range []string{bootslot.SlotDTB(running), bootslot.SlotDTB(target), "godeep/latest/board.dtb"} {
		if p == "" {
			continue
		}
		if b, rerr := os.ReadFile(filepath.Join(dataRoot, p)); rerr == nil && len(b) >= 40 {
			dtbBytes = b
			break
		}
	}
	if len(dtbBytes) < 40 {
		dtbBytes = dtb.J316s
	}
	bootargs := prevArgs
	if debug && r.On("DEBUG") && !strings.Contains(bootargs, "godeep.debug") {
		bootargs = strings.TrimSpace(bootargs + " godeep.debug")
	}
	if extra := r.V("BOOTARGS"); extra != "" {
		bootargs = strings.TrimSpace(bootargs + " " + extra)
	}
	bootargs = bootslot.WithSlotArg(bootargs, target)
	if err := os.MkdirAll(filepath.Join(dataRoot, bootslot.SlotDir(target)), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dataRoot, bootslot.SlotDTB(target)), dtbBytes, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dataRoot, bootslot.SlotImage(target)), gz, 0o644); err != nil {
		return err
	}
	info := fmt.Sprintf("slot: slot-%s\nbuilt: %s\nbootargs: %s\nimage: %d bytes, Image.gz %d bytes, sha256 %x\n",
		target, time.Now().UTC().Format("2006-01-02 15:04:05"), bootargs, rawSize, len(gz), sha256.Sum256(gz))
	if err := os.WriteFile(filepath.Join(dataRoot, bootslot.SlotInfo(target)), []byte(info), 0o644); err != nil {
		return err
	}
	spec := bootslot.BootSpec(partUUID, target)
	loader, err := pack.Repack(base, pack.Options{
		Logo:     logo.GoBoot,
		BootArgs: bootargs,
		BootSpec: spec,
	})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(bootRoot, "godeep"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(bootRoot, bootslot.SlotLoader(target)), loader, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(bootRoot, "m1n1/boot.bin"), loader, 0o644); err != nil {
		return err
	}
	fmt.Printf("installed slot-%s -> /BOOTGODEEP1/m1n1/boot.bin (boot=%s)\n", target, spec)
	return nil
}
