package sh

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"godeep/assets/dtb"
	"godeep/assets/logo"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/pkg/bootslot"
	"godeep/pkg/goboot/boothealth"
	"godeep/pkg/goboot/pack"
	"godeep/pkg/gooutside"
)

func init() {
	builtins["slot"] = builtin{
		"slot [status | target | install IMAGE | switch a|b|latest|stable]: manage the A/B boot slot ring",
		slotCmd,
	}
}

const slotUsage = `usage: slot                          show running slot, target slot, and installed slots
       slot status                   same as slot
       slot target                   print the target slot name (opposite running slot)
       slot install IMAGE            install kernel Image (or Image.gz) into the target slot and activate boot.bin
       slot switch a|b|latest|stable switch BOOTGODEEP1:/m1n1/boot.bin to the named slot`

func slotCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	switch sub {
	case "status":
		return slotStatusCmd(ctx, env)
	case "target":
		target := bootslot.Next(bootslot.Slot(env.BootSlot))
		fmt.Fprintln(env.out(), target)
		return nil
	case "install":
		if len(args) != 1 {
			return errors.New("usage: slot install IMAGE")
		}
		return slotInstallCmd(ctx, env, args[0])
	case "switch":
		if len(args) != 1 {
			return errors.New("usage: slot switch a|b|latest|stable")
		}
		return slotSwitchCmd(ctx, env, args[0])
	default:
		return errors.New(slotUsage)
	}
}

func slotStatusCmd(ctx context.Context, env Env) error {
	out := env.out()
	running := bootslot.Slot(env.BootSlot)
	target := bootslot.Next(running)
	runLabel := string(running)
	if runLabel == "" {
		runLabel = "legacy/latest"
	}
	fmt.Fprintf(out, "running: %s\n", runLabel)
	fmt.Fprintf(out, "target:  slot-%s\n", target)

	if bootVol, err := env.FS.Open(ctx, "BOOTGODEEP1"); err == nil {
		activeName := detectActiveLoader(ctx, bootVol)
		fmt.Fprintf(out, "active:  %s\n", activeName)
	} else {
		fmt.Fprintln(out, "active:  (BOOTGODEEP1 not mounted)")
	}

	if dataVol, err := env.FS.Open(ctx, "GODEEPDATA"); err == nil {
		for _, label := range []string{"slot-a", "slot-b", "latest"} {
			infoPath := "godeep/" + label + "/info.txt"
			b, err := readVFSFile(ctx, dataVol, infoPath)
			if err != nil {
				fmt.Fprintf(out, "%-7s  (empty)\n", label+":")
				continue
			}
			line := strings.ReplaceAll(strings.TrimSpace(string(b)), "\n", " | ")
			fmt.Fprintf(out, "%-7s  %s\n", label+":", line)
		}
		if b, err := readVFSFile(ctx, dataVol, boothealth.LastGoodCommit); err == nil {
			fmt.Fprintf(out, "lastgood: commit %s\n", strings.TrimSpace(string(b)))
		}
		if b, err := readVFSFile(ctx, dataVol, boothealth.RelPath); err == nil {
			rec := boothealth.Parse(b)
			fmt.Fprintf(out, "health:  state=%s target=%s attempts=%d/%d", rec.State, rec.Target, rec.Attempts, rec.MaxAttempts)
			if rec.LastCommit != "" {
				fmt.Fprintf(out, " last_commit=%s", rec.LastCommit)
			}
			fmt.Fprintln(out)
			if rec.RevertedTo != "" {
				fmt.Fprintf(out, "revert:  %s -> %s (%s)\n", rec.RevertedFrom, rec.RevertedTo, rec.Reason)
			}
		}
	}
	return nil
}

func detectActiveLoader(ctx context.Context, bootVol vfs.Volume) string {
	cur, err := readVFSFile(ctx, bootVol, "m1n1/boot.bin")
	if err != nil {
		return "(missing m1n1/boot.bin)"
	}
	for _, cand := range []struct {
		name string
		path string
	}{
		{"slot-a", bootslot.SlotLoader(bootslot.SlotA)},
		{"slot-b", bootslot.SlotLoader(bootslot.SlotB)},
		{"latest", "godeep/latest.bin"},
		{"stable", "godeep/stable.bin"},
	} {
		b, err := readVFSFile(ctx, bootVol, cand.path)
		if err == nil && bytes.Equal(cur, b) {
			return cand.name
		}
	}
	if spec, _, ok := pack.FindBootSpec(cur); ok {
		return "custom (" + spec + ")"
	}
	return "unknown"
}

func slotInstallCmd(ctx context.Context, env Env, imgArg string) error {
	if env.FS == nil {
		return errors.New("slot install: no filesystem")
	}
	dataVol, err := env.FS.Open(ctx, "GODEEPDATA")
	if err != nil {
		return fmt.Errorf("slot install: open GODEEPDATA: %w", err)
	}
	dataW, ok := dataVol.(vfs.Writable)
	if !ok {
		return errors.New("slot install: GODEEPDATA is read-only")
	}
	bootVol, err := env.FS.Open(ctx, "BOOTGODEEP1")
	if err != nil {
		return fmt.Errorf("slot install: open BOOTGODEEP1: %w", err)
	}
	bootW, ok := bootVol.(vfs.Writable)
	if !ok {
		return errors.New("slot install: BOOTGODEEP1 is read-only")
	}

	resolved := resolveShellArgPath(env, imgArg)
	rawImg, err := readVolPath(ctx, env.FS, resolved)
	if err != nil {
		return fmt.Errorf("slot install: read %s: %w", imgArg, err)
	}
	gz, rawSize, err := gooutside.GzipImage(rawImg)
	if err != nil {
		return fmt.Errorf("slot install: %w", err)
	}

	running := bootslot.Slot(env.BootSlot)
	target := bootslot.Next(running)

	// Find existing GoBoot boot.bin + GODEEPDATA PARTUUID.
	base, partUUID, bootargs, err := findRingBase(ctx, bootVol)
	if err != nil {
		return fmt.Errorf("slot install: %w", err)
	}
	dtbBytes := findTargetDTB(ctx, dataVol, running, target)

	mkdirAllVFS(dataW, bootslot.SlotDir(target))
	if err := dataW.WriteFile(bootslot.SlotDTB(target), dtbBytes); err != nil {
		return fmt.Errorf("slot install: write %s: %w", bootslot.SlotDTB(target), err)
	}
	if err := dataW.WriteFile(bootslot.SlotImage(target), gz); err != nil {
		return fmt.Errorf("slot install: write %s: %w", bootslot.SlotImage(target), err)
	}

	newBootargs := bootslot.WithSlotArg(bootargs, target)
	info := fmt.Sprintf("slot: slot-%s\nbuilt: %s\nbootargs: %s\nimage: %d bytes, Image.gz %d bytes, sha256 %x\n",
		target, wallNow(env)().UTC().Format("2006-01-02 15:04:05"), newBootargs, rawSize, len(gz), sha256.Sum256(gz))
	if err := dataW.WriteFile(bootslot.SlotInfo(target), []byte(info)); err != nil {
		return fmt.Errorf("slot install: write %s: %w", bootslot.SlotInfo(target), err)
	}

	spec := bootslot.BootSpec(partUUID, target)
	loader, err := pack.Repack(base, pack.Options{
		Logo:     logo.GoBoot,
		BootArgs: newBootargs,
		BootSpec: spec,
	})
	if err != nil {
		return fmt.Errorf("slot install: build %s: %w", bootslot.SlotLoader(target), err)
	}

	mkdirAllVFS(bootW, "godeep")
	mkdirAllVFS(bootW, "m1n1")
	loaderPath := bootslot.SlotLoader(target)
	if err := bootW.WriteFile(loaderPath, loader); err != nil {
		return fmt.Errorf("slot install: write BOOTGODEEP1:%s: %w", loaderPath, err)
	}
	if err := activateBootLoader(ctx, bootVol, bootW, loaderPath, loader); err != nil {
		return err
	}

	fmt.Fprintf(env.out(), "installed slot-%s (%d KB Image.gz, boot=%s) -> BOOTGODEEP1:/m1n1/boot.bin (no auto-reboot; run 'reboot' when ready)\n",
		target, len(gz)/1024, spec)
	return nil
}

func slotSwitchCmd(ctx context.Context, env Env, name string) error {
	if env.FS == nil {
		return errors.New("slot switch: no filesystem")
	}
	bootVol, err := env.FS.Open(ctx, "BOOTGODEEP1")
	if err != nil {
		return fmt.Errorf("slot switch: open BOOTGODEEP1: %w", err)
	}
	bootW, ok := bootVol.(vfs.Writable)
	if !ok {
		return errors.New("slot switch: BOOTGODEEP1 is read-only")
	}
	var loaderPath string
	if s, ok := bootslot.ParseSlot(name); ok {
		loaderPath = bootslot.SlotLoader(s)
		if dataVol, err := env.FS.Open(ctx, "GODEEPDATA"); err == nil {
			if _, err := readVFSFile(ctx, dataVol, bootslot.SlotImage(s)); err != nil {
				return fmt.Errorf("slot switch: GODEEPDATA:/%s missing: %w", bootslot.SlotImage(s), err)
			}
			if _, err := readVFSFile(ctx, dataVol, bootslot.SlotDTB(s)); err != nil {
				return fmt.Errorf("slot switch: GODEEPDATA:/%s missing: %w", bootslot.SlotDTB(s), err)
			}
		}
	} else {
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "latest", "stable":
			loaderPath = "godeep/" + strings.ToLower(strings.TrimSpace(name)) + ".bin"
		default:
			return fmt.Errorf("slot switch: unknown slot %q (use a, b, latest, or stable)", name)
		}
	}
	loader, err := readVFSFile(ctx, bootVol, loaderPath)
	if err != nil {
		return fmt.Errorf("slot switch: read BOOTGODEEP1:/%s: %w", loaderPath, err)
	}
	if err := activateBootLoader(ctx, bootVol, bootW, loaderPath, loader); err != nil {
		return err
	}
	fmt.Fprintf(env.out(), "switched m1n1/boot.bin to %s (%d bytes)\n", loaderPath, len(loader))
	return nil
}

func activateBootLoader(ctx context.Context, bootVol vfs.Volume, bootW vfs.Writable, loaderPath string, loader []byte) error {
	if cur, err := readVFSFile(ctx, bootVol, "m1n1/boot.bin"); err == nil {
		if _, _, ok := pack.FindBootSpec(cur); !ok {
			// Preserve an existing kernel-bearing boot.bin as stable.bin if absent.
			if _, err := fs.Stat(volAsFS{bootVol}, "godeep/stable.bin"); err != nil {
				_ = bootW.WriteFile("godeep/stable.bin", cur)
			}
		}
	}
	if err := bootW.WriteFile("m1n1/boot.bin", loader); err != nil {
		return fmt.Errorf("slot: write BOOTGODEEP1:/m1n1/boot.bin: %w", err)
	}
	verify, err := readVFSFile(ctx, bootVol, "m1n1/boot.bin")
	if err != nil || !bytes.Equal(verify, loader) {
		return fmt.Errorf("slot: m1n1/boot.bin verification failed after copying %s", loaderPath)
	}
	return nil
}

func findRingBase(ctx context.Context, bootVol vfs.Volume) (base []byte, partUUID, bootargs string, err error) {
	candidates := []string{
		"godeep/latest.bin",
		bootslot.SlotLoader(bootslot.SlotA),
		bootslot.SlotLoader(bootslot.SlotB),
		"m1n1/boot.bin",
	}
	for _, p := range candidates {
		b, rerr := readVFSFile(ctx, bootVol, p)
		if rerr != nil {
			continue
		}
		if spec, args, ok := pack.FindBootSpec(b); ok {
			if uuid := pack.PartUUIDFromSpec(spec); uuid != "" {
				return b, uuid, args, nil
			}
		}
	}
	return nil, "", "", errors.New("no existing GoBoot boot= loader (godeep/latest.bin or slot-*.bin) with GODEEPDATA PARTUUID on BOOTGODEEP1")
}

func findTargetDTB(ctx context.Context, dataVol vfs.Volume, running, target bootslot.Slot) []byte {
	var paths []string
	if running == bootslot.SlotA || running == bootslot.SlotB {
		paths = append(paths, bootslot.SlotDTB(running))
	}
	paths = append(paths, bootslot.SlotDTB(target), "godeep/latest/board.dtb")
	for _, p := range paths {
		if b, err := readVFSFile(ctx, dataVol, p); err == nil && len(b) >= 40 {
			return b
		}
	}
	return dtb.J316s
}

func readVFSFile(_ context.Context, vol vfs.Volume, path string) ([]byte, error) {
	f, err := vol.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return fs.ReadFile(volAsFS{vol}, path)
}

func readVolPath(ctx context.Context, ns *vfs.NS, p string) ([]byte, error) {
	volName, rel, ok := strings.Cut(p, ":")
	if !ok {
		return nil, fmt.Errorf("need VOLUME:PATH, got %q", p)
	}
	rel = strings.TrimLeft(rel, "/")
	vol, err := ns.Open(ctx, volName)
	if err != nil {
		return nil, err
	}
	return readVFSFile(ctx, vol, rel)
}

type volAsFS struct{ vfs.Volume }

func (v volAsFS) Open(name string) (fs.File, error) { return v.Volume.Open(name) }

func mkdirAllVFS(w vfs.Writable, dir string) {
	dir = strings.Trim(dir, "/")
	if dir == "" {
		return
	}
	parts := strings.Split(dir, "/")
	prefix := ""
	for _, p := range parts {
		if p == "" {
			continue
		}
		if prefix == "" {
			prefix = p
		} else {
			prefix += "/" + p
		}
		_ = w.Mkdir(prefix)
	}
}

var _ = time.Now
