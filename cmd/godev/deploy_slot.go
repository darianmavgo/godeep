package godev

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"godeep/pkg/goboot/netload"
	"godeep/pkg/goboot/netslot"
	"godeep/pkg/gooutside"
)

// deployMode chooses how `make deploy` sends the applem1 Image to a boot slot.
//
//	esp   — existing GoBoot loader packaging (native.sh / godeep-partition.sh)
//	net   — godeep goboot push to BOOTGODEEP1|2 (ADDR=host:5650)
//	local — gzip + copy Image.gz onto a mounted BOOTGODEEP{1,2} volume
//	auto  — ADDR → net; else a visible slot mount → local; else esp
const (
	deployModeAuto  = "auto"
	deployModeNet   = "net"
	deployModeLocal = "local"
	deployModeESP   = "esp"
)

func resolveDeployMode(r *Run) string {
	mode := strings.ToLower(strings.TrimSpace(r.V("MODE")))
	switch mode {
	case "", deployModeAuto:
		if r.V("ADDR") != "" {
			return deployModeNet
		}
		if _, ok := findSlotMounts(r); ok {
			return deployModeLocal
		}
		return deployModeESP
	case "net", "push", "network", "goboot-push":
		return deployModeNet
	case "local", "copy", "mount":
		return deployModeLocal
	case "esp", "native", "partition", "loader":
		return deployModeESP
	default:
		return mode // caller errors
	}
}

// slotDeployDryRun is true unless the operator confirms a write.
// Slot net/local deploys are dry-run by default (CONFIRM=1 or DRY=0 to write).
// ESP/native packaging keeps the older DRY=1 opt-in preview.
func slotDeployDryRun(r *Run) bool {
	if r.On("CONFIRM") {
		return false
	}
	if _, from := r.vars.lookup(r, "DRY"); from != "default" {
		return r.On("DRY") // DRY=1 preview; DRY=0 write
	}
	return true // DRY unset: dry-run
}

// selectAfterPush matches goboot push -select (default on). SELECT=0 skips it.
func selectAfterPush(r *Run) bool {
	if v := r.V("SELECT"); v != "" {
		return v != "0"
	}
	return true
}

// findSlotMounts returns mount roots for BOOTGODEEP1 and BOOTGODEEP2 when present.
// An empty directory is a mount point with nothing mounted on it (nosudo.sh
// makes /mnt/bootgodeep1), not a slot, unless BOOTGODEEPn_MNT names it.
func findSlotMounts(r *Run) (map[netslot.Slot]string, bool) {
	out := map[netslot.Slot]string{}
	candidates := func(label string, slot netslot.Slot) []string {
		var paths []string
		if v := r.V("BOOTGODEEP" + string(slot) + "_MNT"); v != "" {
			paths = append(paths, v)
		}
		switch runtime.GOOS {
		case "darwin":
			paths = append(paths, "/Volumes/"+label)
		default:
			paths = append(paths,
				"/mnt/"+label,
				"/mnt/"+strings.ToLower(label),
				"/media/"+label,
				"/run/media/"+os.Getenv("USER")+"/"+label,
			)
		}
		return paths
	}
	for _, s := range netslot.All() {
		for _, p := range candidates(netslot.Label(s), s) {
			ents, err := os.ReadDir(p)
			if err == nil && (len(ents) > 0 || p == r.V("BOOTGODEEP"+string(s)+"_MNT")) {
				out[s] = p
				break
			}
		}
	}
	return out, len(out) > 0
}

func parseDeploySlot(r *Run) (netslot.Slot, error) {
	s := r.V("SLOT")
	if s == "" {
		return "", nil // empty = inactive
	}
	slot, ok := netslot.Parse(s)
	if !ok {
		return "", fmt.Errorf("deploy: SLOT=%q want 1|2 (BOOTGODEEP1|BOOTGODEEP2), or empty for inactive", s)
	}
	return slot, nil
}

// deploySlotNet pushes the applem1 Image through GoBoot netload.
func deploySlotNet(r *Run) error {
	addr := r.V("ADDR")
	if addr == "" {
		return fmt.Errorf("deploy MODE=net: set ADDR=host:%d (GoBoot netload; PR 11 brings Wi-Fi up on the Mac)", netslot.DefaultPort)
	}
	img := r.imagePath("applem1")
	if _, err := os.Stat(r.Path(img)); err != nil {
		return fmt.Errorf("deploy: missing %s (make godeep-native first)", img)
	}
	slot, err := parseDeploySlot(r)
	if err != nil {
		return err
	}
	dry := slotDeployDryRun(r)
	sel := selectAfterPush(r)
	slotNote := "inactive"
	if slot != "" {
		slotNote = string(slot) + " (" + netslot.Label(slot) + ")"
	}
	fmt.Printf("deploy net: ADDR=%s SLOT=%s SELECT=%v REBOOT=%v image=%s\n",
		addr, slotNote, sel, r.On("REBOOT"), img)
	if dry {
		fmt.Println("deploy net: dry-run (CONFIRM=1 or DRY=0 to push)")
		args := []string{"run", "./cmd/godeep", "goboot", "push", "-addr", addr}
		if slot != "" {
			args = append(args, "-slot", string(slot))
		}
		if !sel {
			args = append(args, "-select=false")
		}
		args = append(args, img)
		if r.On("REBOOT") {
			args = append(args, "-boot")
		}
		fmt.Fprintln(os.Stderr, commandLine(nil, "go", args))
		return nil
	}
	args := []string{"run", "./cmd/godeep", "goboot", "push", "-addr", addr}
	if slot != "" {
		args = append(args, "-slot", string(slot))
	}
	if !sel {
		args = append(args, "-select=false")
	}
	args = append(args, img)
	if r.On("REBOOT") {
		args = append(args, "-boot")
	}
	return r.Go(nil, args...)
}

// deploySlotLocal gzips the applem1 Image and copies it to a mounted slot.
func deploySlotLocal(r *Run) error {
	mounts, ok := findSlotMounts(r)
	if !ok {
		return fmt.Errorf("deploy MODE=local: mount BOOTGODEEP1 and/or BOOTGODEEP2 (or set BOOTGODEEP1_MNT / BOOTGODEEP2_MNT)")
	}
	imgPath := r.Path(r.imagePath("applem1"))
	raw, err := os.ReadFile(imgPath)
	if err != nil {
		return fmt.Errorf("deploy: read image: %w (make godeep-native first)", err)
	}
	gz, rawSize, err := gooutside.GzipImage(raw)
	if err != nil {
		return err
	}
	want, err := parseDeploySlot(r)
	if err != nil {
		return err
	}
	active := netslot.Slot1
	if root1, ok := mounts[netslot.Slot1]; ok {
		if b, err := os.ReadFile(filepath.Join(root1, netslot.ActiveRel)); err == nil {
			if s, ok := netslot.ParseActive(b); ok {
				active = s
			}
		}
	}
	target := want
	if target == "" {
		target = netload.InactiveSlot(active)
	}
	root, ok := mounts[target]
	if !ok {
		return fmt.Errorf("deploy local: slot %s (%s) is not mounted (have %v)", target, netslot.Label(target), mountKeys(mounts))
	}
	sel := selectAfterPush(r)
	sum := sha256.Sum256(gz)
	host, _ := os.Hostname()
	info := netload.InfoText(target, rawSize, len(gz), sum, time.Now(), host)
	imgOut := filepath.Join(root, netslot.ImageRel)
	infoOut := filepath.Join(root, netslot.InfoRel)
	activeOut := ""
	if sel {
		root1, ok := mounts[netslot.Slot1]
		if !ok {
			return fmt.Errorf("deploy local: SELECT needs BOOTGODEEP1 mounted to write %s", netslot.ActiveRel)
		}
		activeOut = filepath.Join(root1, netslot.ActiveRel)
	}
	fmt.Printf("deploy local: %s → %s (%s)\n", r.imagePath("applem1"), imgOut, netslot.Label(target))
	if sel {
		fmt.Printf("deploy local: select slot %s → %s\n", target, activeOut)
	}
	if slotDeployDryRun(r) {
		fmt.Printf("deploy local: would write Image.gz (%d bytes, sha256 %x) and info.txt\n", len(gz), sum)
		fmt.Println("deploy local: dry-run (CONFIRM=1 or DRY=0 to write)")
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(imgOut), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(imgOut, gz, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(infoOut, []byte(info), 0o644); err != nil {
		return err
	}
	if activeOut != "" {
		if err := os.MkdirAll(filepath.Dir(activeOut), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(activeOut, []byte(netslot.FormatActive(target)), 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("deploy local: wrote slot %s (%s): Image.gz %d bytes\n", target, netslot.Label(target), len(gz))
	if r.On("REBOOT") {
		fmt.Println("deploy local: REBOOT=1 is ignored for local copy (reboot the Mac yourself, or use ADDR=… REBOOT=1)")
	}
	return nil
}

func mountKeys(m map[netslot.Slot]string) []string {
	var out []string
	for s, p := range m {
		out = append(out, string(s)+"="+p)
	}
	return out
}
