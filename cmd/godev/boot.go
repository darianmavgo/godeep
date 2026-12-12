package godev

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"
)

// Rebooting this Mac into the godeep already installed, from macOS or
// Omarchy. The next boot only is godeep (DEFAULT=godeep: every boot), so
// godeep's own reboot returns to the default volume.
//
//   macOS:   bless the stub's System volume (the Asahi installer named it
//            godeep). Apple Silicon asks for a local owner's password.
//            arch -arm64, so a Rosetta terminal doesn't run the Intel bless
//            (that one looks for a Preboot boot.efi and fails). If System
//            Events won't restart, shutdown -r now does.
//   Omarchy: tools/omarchy/bootgodeep.sh (asahi-bless --next, systemctl reboot)

func init() {
	add("boot", "reboot this Mac into godeep, next boot only (DEFAULT=godeep: every boot; NOREBOOT=1: only set it; NOW=1: no countdown; DRY)", func(r *Run, _ []string) error {
		return bootGodeep(r)
	})
}

func bootGodeep(r *Run) error {
	switch runtime.GOOS {
	case "linux":
		args := []string{"tools/omarchy/bootgodeep.sh"}
		if r.On("NOREBOOT") || r.On("DRY") {
			args = append(args, "-n")
		}
		if r.On("NOW") {
			args = append(args, "-y")
		}
		if r.V("DEFAULT") == "godeep" {
			args = append(args, "-d")
		}
		if r.On("DRY") {
			fmt.Println("would run: sh " + strings.Join(args, " "))
			return nil
		}
		return r.Cmd(nil, "sh", args...)
	case "darwin":
	default:
		return fmt.Errorf("boot: only from macOS or Omarchy on the Mac, not %s", runtime.GOOS)
	}

	nextOnly := true
	switch r.V("DEFAULT") {
	case "godeep":
		nextOnly = false
	case "", "omarchy":
	default:
		return fmt.Errorf("DEFAULT=%s: godeep (or empty: next boot only)", r.V("DEFAULT"))
	}
	mnt, dev, err := mountGodeepVolume(r)
	if err != nil {
		return err
	}
	byMount := blessArgv(true, mnt, nextOnly)
	byDevice := blessArgv(false, "/dev/"+dev, nextOnly)
	if r.On("DRY") {
		fmt.Println("would run: sudo " + strings.Join(byMount, " "))
		fmt.Println("  (if that fails: sudo " + strings.Join(byDevice, " ") + ")")
		if !r.On("NOREBOOT") {
			fmt.Println("would restart the Mac")
		}
		return nil
	}
	fmt.Printf("blessing %s (%s) as %s\n", mnt, dev, map[bool]string{true: "the next boot only", false: "the default boot"}[nextOnly])
	fmt.Println("bless asks for sudo, then a local owner's name and password (Apple Silicon boot policy)")
	if err := r.Cmd(nil, "sudo", byMount...); err != nil {
		fmt.Printf("bless --mount failed (%v); trying the device node\n", err)
		if err2 := r.Cmd(nil, "sudo", byDevice...); err2 != nil {
			return fmt.Errorf("bless failed (%w): pick godeep in the boot picker instead (hold the power button)", err2)
		}
	}
	if def, err := r.Output("bless", "--getBoot"); err == nil {
		fmt.Printf("default boot device: %s\n", strings.TrimSpace(def))
	}
	if r.On("NOREBOOT") {
		fmt.Println("not restarting (NOREBOOT=1): restart when ready")
		return nil
	}
	if !r.On("NOW") {
		fmt.Println("restarting into godeep in 5 s (Ctrl-C to stay)")
		select {
		case <-time.After(5 * time.Second):
		case <-r.ctx.Done():
			return r.ctx.Err()
		}
	}
	return restartMac(r)
}

// blessArgv is `arch -arm64 /usr/sbin/bless ...`. arch forces the arm64
// slice: under Rosetta, bless takes the Intel path and fails looking for
// an EFI boot.efi that an Asahi stub does not have.
func blessArgv(mount bool, target string, nextOnly bool) []string {
	args := []string{"/usr/bin/arch", "-arm64", "/usr/sbin/bless"}
	if mount {
		args = append(args, "--mount", target)
	} else {
		args = append(args, "--device", target)
	}
	args = append(args, "--setBoot")
	if nextOnly {
		args = append(args, "--nextonly")
	}
	return args
}

// restartMac asks System Events first (apps can save). That fails when
// Automation permission was denied, when this is an ssh session with no
// console, or when an app cancels the restart. shutdown still reboots,
// and the next boot is already set.
func restartMac(r *Run) error {
	err := r.Cmd(nil, "osascript", "-e", `tell application "System Events" to restart`)
	if err == nil {
		return nil
	}
	fmt.Printf("System Events did not restart (%v); using shutdown -r now\n", err)
	return r.Cmd(nil, "sudo", "shutdown", "-r", "now")
}

// mountGodeepVolume returns the mount point and device of the stub's
// System volume (the one bless has to be pointed at), mounting it if needed.
func mountGodeepVolume(r *Run) (mount, dev string, err error) {
	list, err := r.Output("diskutil", "apfs", "list")
	if err != nil {
		return "", "", err
	}
	dev, err = godeepSystemDisk(list)
	if err != nil {
		return "", "", err
	}
	info, err := r.Output("diskutil", "info", dev)
	if err != nil {
		return "", "", err
	}
	mnt := infoField(info, "Mount Point")
	if !strings.HasPrefix(mnt, "/") {
		if err := r.Cmd(nil, "diskutil", "mount", dev); err != nil {
			return "", "", err
		}
		info, err = r.Output("diskutil", "info", dev)
		if err != nil {
			return "", "", err
		}
		mnt = infoField(info, "Mount Point")
	}
	if !strings.HasPrefix(mnt, "/") {
		return "", "", fmt.Errorf("mounted %s but diskutil reports no mount point (%q)", dev, mnt)
	}
	if got := infoField(info, "Volume Name"); got != "" && got != "godeep" {
		return "", "", fmt.Errorf("%s is volume %q, not godeep", dev, got)
	}
	return mnt, dev, nil
}

// godeepSystemDisk is the device of the APFS System volume named godeep in
// `diskutil apfs list` output. The Data volume ("godeep - Data") and other
// OSes' System volumes are not it: bless on those does not boot godeep.
func godeepSystemDisk(list string) (string, error) {
	pending := ""
	for _, l := range strings.Split(list, "\n") {
		if d, ok := apfsSystemDisk(l); ok {
			pending = d
			continue
		}
		if strings.Contains(l, "APFS Volume Disk (Role):") {
			pending = ""
			continue
		}
		if pending == "" {
			continue
		}
		name, ok := apfsVolumeName(l)
		if !ok {
			continue
		}
		if name == "godeep" {
			return pending, nil
		}
		pending = ""
	}
	return "", errors.New("no APFS System volume named godeep: is godeep installed on this Mac? (docs/mac/PartitioningMac.md)")
}

// apfsSystemDisk parses "APFS Volume Disk (Role):   disk5s1 (System)".
func apfsSystemDisk(line string) (string, bool) {
	if !strings.Contains(line, "APFS Volume Disk (Role):") || !strings.Contains(line, "(System)") {
		return "", false
	}
	f := strings.Fields(line)
	for i, s := range f {
		if s == "(System)" && i > 0 {
			return f[i-1], true
		}
	}
	return "", false
}

// apfsVolumeName parses "Name:   godeep (Case-insensitive)".
func apfsVolumeName(line string) (string, bool) {
	k, v, ok := strings.Cut(line, ":")
	if !ok || strings.TrimSpace(k) != "Name" {
		return "", false
	}
	v = strings.TrimSpace(v)
	if i := strings.Index(v, " ("); i >= 0 {
		v = v[:i]
	}
	return v, v != ""
}

// infoField is one "Key: value" line of `diskutil info` text.
func infoField(info, key string) string {
	for _, l := range strings.Split(info, "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) == key {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
