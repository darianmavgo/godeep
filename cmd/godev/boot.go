package godev

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"
)

// Rebooting this Mac into the godeep already installed, from macOS or
// Omarchy. The next boot only is godeep (DEFAULT=godeep: every boot), so
// godeep's own reboot returns to the default volume.
//
//   macOS:   bless --mount /Volumes/godeep --setBoot --nextonly (Apple
//            Silicon: it asks for a local owner's password), then a normal
//            restart (apps may cancel it)
//   Omarchy: tools/omarchy/bootgodeep.sh (asahi-bless --next, systemctl reboot)

// godeepVolume is the macOS mount point of godeep's stub APFS volume (the
// one the Asahi installer made, which the boot picker shows as godeep).
const godeepVolume = "/Volumes/godeep"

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

	vol, err := mountGodeepVolume(r)
	if err != nil {
		return err
	}
	bless := []string{"bless", "--mount", vol, "--setBoot"}
	switch r.V("DEFAULT") {
	case "godeep":
	case "", "omarchy":
		bless = append(bless, "--nextonly")
	default:
		return fmt.Errorf("DEFAULT=%s: godeep (or empty: next boot only)", r.V("DEFAULT"))
	}
	if r.On("DRY") {
		fmt.Println("would run: sudo " + strings.Join(bless, " "))
		if !r.On("NOREBOOT") {
			fmt.Println("would restart the Mac")
		}
		return nil
	}
	fmt.Println("bless asks for sudo, then a local owner's name and password (Apple Silicon boot policy)")
	if err := r.Cmd(nil, "sudo", bless...); err != nil {
		return fmt.Errorf("bless failed (%w): pick godeep in the boot picker instead (hold the power button)", err)
	}
	if def, err := r.Output("bless", "--getBoot"); err == nil {
		fmt.Printf("next boot: godeep; default boot: %s\n", strings.TrimSpace(def))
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
	// A normal restart: apps get to save (one may cancel it, and then the
	// next boot stays set for whenever the Mac restarts).
	return r.Cmd(nil, "osascript", "-e", `tell application "System Events" to restart`)
}

// mountGodeepVolume returns godeep's stub volume's mount point, mounting it
// if macOS hasn't.
func mountGodeepVolume(r *Run) (string, error) {
	if out, err := r.Output("diskutil", "info", godeepVolume); err == nil && strings.Contains(out, "Volume Name:") && volumeName(out) == "godeep" {
		return godeepVolume, nil
	}
	list, err := r.Output("diskutil", "list")
	if err != nil {
		return "", err
	}
	dev := ""
	for _, l := range strings.Split(list, "\n") {
		f := strings.Fields(l)
		// "   2:                APFS Volume godeep                  1.8 MB     disk3s2"
		if len(f) >= 6 && f[1] == "APFS" && f[2] == "Volume" && f[3] == "godeep" && !strings.HasPrefix(f[4], "-") {
			dev = f[len(f)-1]
		}
	}
	if dev == "" {
		return "", errors.New("no APFS volume named godeep: is godeep installed on this Mac? (docs/mac/PartitioningMac.md)")
	}
	if err := r.Cmd(nil, "diskutil", "mount", dev); err != nil {
		return "", err
	}
	if _, err := os.Stat(godeepVolume); err != nil {
		return "", fmt.Errorf("mounted %s but %s isn't there", dev, godeepVolume)
	}
	return godeepVolume, nil
}

// volumeName is diskutil info's "Volume Name:" field.
func volumeName(info string) string {
	for _, l := range strings.Split(info, "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) == "Volume Name" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
