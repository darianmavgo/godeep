package goboot

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"godeep/pkg/goboot/menu"
)

func runMenu(args []string) error {
	fs := flag.NewFlagSet("menu", flag.ExitOnError)
	out := fs.String("o", "/mnt/godeepdata/goboot/goboot.conf", "output goboot.conf path (or - for stdout)")
	def := fs.String("default", "godeep", "default entry ID (godeep or omarchy)")
	timeout := fs.Int("timeout", 5, "auto-boot countdown in seconds (0 = immediate)")
	dataPart := fs.String("data-part", "", "GODEEPDATA partition UUID (auto-detected on Linux)")
	omarchyPart := fs.String("omarchy-part", "", "Omarchy /boot partition UUID (auto-detected on Linux)")
	omarchyKernel := fs.String("omarchy-kernel", "vmlinuz-linux-aurora", "Linux kernel filename on Omarchy /boot")
	omarchyInitrd := fs.String("omarchy-initrd", "initramfs-linux-aurora.img", "Linux initramfs filename on Omarchy /boot")
	omarchyArgs := fs.String("omarchy-args", "", "Linux kernel cmdline (defaults to /proc/cmdline on Linux)")
	fs.Parse(args)

	godeepUUID := *dataPart
	if godeepUUID == "" {
		godeepUUID = detectPartUUID("/dev/disk/by-label/GODEEPDATA")
	}
	if godeepUUID == "" {
		return fmt.Errorf("could not detect GODEEPDATA PARTUUID (pass -data-part)")
	}

	cfg := &menu.Config{
		Timeout: *timeout,
		Default: *def,
		Entries: []menu.Entry{
			{
				ID:     "godeep",
				Title:  "GoDeep OS (latest on GODEEPDATA)",
				Part:   godeepUUID,
				Kernel: "godeep/latest/Image.gz",
			},
		},
	}

	// Prefer real BOOTGODEEP1/BOOTGODEEP2 PARTUUIDs when visible on this host.
	if u1 := detectPartUUID("/dev/disk/by-label/BOOTGODEEP1"); u1 != "" {
		cfg.Entries = append(cfg.Entries, menu.Entry{
			ID: "godeep-slot-1", Title: "GoDeep (slot 1, BOOTGODEEP1)", Part: u1, Kernel: "godeep/Image.gz",
		})
	}
	if u2 := detectPartUUID("/dev/disk/by-label/BOOTGODEEP2"); u2 != "" {
		cfg.Entries = append(cfg.Entries, menu.Entry{
			ID: "godeep-slot-2", Title: "GoDeep (slot 2, BOOTGODEEP2)", Part: u2, Kernel: "godeep/Image.gz",
		})
	}

	omUUID := *omarchyPart
	if omUUID == "" {
		omUUID = detectPartUUID("/dev/disk/by-label/OMARCHY_BOOT")
	}
	if omUUID != "" {
		cmdline := strings.TrimSpace(*omarchyArgs)
		if cmdline == "" {
			if b, err := os.ReadFile("/proc/cmdline"); err == nil {
				cmdline = strings.TrimSpace(string(b))
			}
		}
		cfg.Entries = append(cfg.Entries, menu.Entry{
			ID:     "omarchy",
			Title:  "Omarchy Linux (direct — no U-Boot/GRUB)",
			Part:   omUUID,
			Kernel: *omarchyKernel,
			Initrd: *omarchyInitrd,
			Args:   menu.VisibleConsole(cmdline),
		})
	}

	text := cfg.Format()
	// Verify it parses cleanly back before writing.
	if _, err := menu.Parse([]byte(text)); err != nil {
		return fmt.Errorf("generated config failed validation: %w", err)
	}
	if *out == "-" {
		fmt.Print(text)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(*out, []byte(text), 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %s (%d entries, default=%s, timeout=%ds)\n", *out, len(cfg.Entries), cfg.Default, cfg.Timeout)
	return nil
}

func detectPartUUID(devLink string) string {
	target, err := filepath.EvalSymlinks(devLink)
	if err != nil {
		return ""
	}
	if entries, err := os.ReadDir("/dev/disk/by-partuuid"); err == nil {
		for _, e := range entries {
			if t, err := filepath.EvalSymlinks(filepath.Join("/dev/disk/by-partuuid", e.Name())); err == nil && t == target {
				return strings.ToLower(e.Name())
			}
		}
	}
	if out, err := exec.Command("lsblk", "-dno", "PARTUUID", target).Output(); err == nil {
		return strings.ToLower(strings.TrimSpace(string(out)))
	}
	return ""
}
