//go:build godeep

package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"time"

	"godeep/assets/dtb"
	"godeep/board/goboot"
	"godeep/pkg/bootslot"
	"godeep/pkg/goboot/adtx"
	"godeep/pkg/goboot/boothealth"
	"godeep/pkg/goboot/chainload"
	"godeep/pkg/goboot/menu"
	"godeep/pkg/goboot/netslot"
	"godeep/pkg/goboot/payload"
)

// runPayloads is payload_run: walk the payloads, then chainload= wins over
// boot= wins over an in-line kernel; with none, stop (m1n1 would start
// its proxy: phase 6).
func runPayloads(pl *platform, base uint64, set *payload.Set) {
	for _, n := range set.Notes {
		say("payload: %s\n", n)
	}
	say("payload: %d device trees, kernel %d bytes, %d config lines, chainload=%q boot=%q\n",
		len(set.DTBs), len(set.Kernel), len(set.Vars), set.Chainload, set.Boot)
	switch {
	case set.Chainload != "":
		if err := chainloadNext(pl, base, set); err != nil {
			say("chainload: %v\n", err)
		}
	case set.Boot != "":
		if err := bootFromDisk(pl, set); err != nil {
			say("boot: %v\n", err)
		}
	case set.Kernel != nil:
		var dtData []byte
		if dt, ok := set.FindDTB(pl.compat()); ok {
			dtData = dt.Data
		} else if builtin, ok := dtb.ForCompat(pl.compat()); ok {
			dtData = builtin
			say("boot: using built-in %s device tree (%d bytes)\n", pl.compat(), len(dtData))
		} else {
			say("boot: no device tree for %s among payloads or built-in\n", pl.compat())
			return
		}
		armWDT := !hasBootArg(set.Chosen, "godeep.nowdt")
		if err := bootKernel(pl, set.Kernel, dtData, set.Initrd, set.Chosen, false, armWDT); err != nil {
			say("boot: %v\n", err)
		}
	}
}

// chainloadNext reads the next stage from the SSD and enters it where this
// stage was loaded (chainload_load, chainload_image).
func chainloadNext(pl *platform, base uint64, set *payload.Set) error {
	spec, err := payload.ParseChainload(set.Chainload)
	if err != nil {
		return err
	}
	d, err := openDisk(pl)
	if err != nil {
		return fmt.Errorf("SSD: %v", err)
	}
	img, err := d.ReadFile(spec.PartUUID, spec.Path)
	d.Close()
	if err != nil {
		return err
	}
	say("chainload: %s: %d bytes\n", spec.Path, len(img))

	mm := pl.tree.Find("/chosen/memory-map")
	sep := adtx.U64s(mm, "SEPFW")
	if len(sep) < 2 {
		return fmt.Errorf("no /chosen/memory-map SEPFW")
	}
	vars := []string{"chosen.asahi,m1n1-stage1-version=goboot-" + commit}
	for _, v := range set.Chosen {
		vars = append(vars, v.Key+"="+v.Value)
	}
	if set.ConfigLost {
		vars = append(vars, "m1n1.config-lost=1")
	}
	adtAt, _ := pl.ba.DevtreePhys()
	in := chainload.In{
		Base: base, PhysBase: pl.ba.PhysBase, MemSize: pl.ba.MemSize,
		InheritedTop: pl.ba.TopOfKernelData, SEPFW: [2]uint64{sep[0], sep[1]},
		Image: img, Vars: vars,
	}
	l, err := chainload.Plan(in,
		[2]uint64{goboot.RAM_START, goboot.RAM_END},
		[2]uint64{adtAt, adtAt + uint64(pl.ba.DevtreeSize)})
	if err != nil {
		return err
	}
	sepBytes := append([]byte(nil), goboot.Phys(sep[0], sep[1])...)
	nba := *pl.ba
	nba.TopOfKernelData = l.HighWater
	buf := make([]byte, l.Total)
	if err := l.Build(buf, in, sepBytes, nba.Encode()); err != nil {
		return err
	}
	// SEPFW moves to the copy (adt_setprop in place: the tree was parsed
	// from iBoot's memory, so the property aliases it).
	v, _ := mm.Prop("SEPFW")
	binary.LittleEndian.PutUint64(v[0:], l.NewSEPFW[0])
	binary.LittleEndian.PutUint64(v[8:], l.NewSEPFW[1])
	say("chainload: image %#x bytes at %#x, firmware block %#x, boot_args %#x, high-water %#x; entering %#x\n",
		l.ImageSize, base, l.FWBase, l.BootArgs, l.HighWater, l.Entry)
	copy(goboot.Phys(base, l.Total), buf)
	goboot.Clean(adtAt, uint64(pl.ba.DevtreeSize)) // the SEPFW edit, for the next stage's uncached reads
	goboot.Jump(l.Entry, l.BootArgs, base, l.Total)
	return nil
}

// bootFromDisk loads boot='s kernel, device tree and initramfs (or, when
// goboot/goboot.conf is present on the boot partition, shows the interactive
// multi-OS boot menu supporting GoDeep + Linux/Omarchy on FAT32 or ext4).
func bootFromDisk(pl *platform, set *payload.Set) error {
	spec, err := payload.ParseBoot(set.Boot)
	if err != nil {
		return err
	}
	d, err := openDisk(pl)
	if err != nil {
		return fmt.Errorf("SSD: %v", err)
	}

	// Default entry from boot= payload.
	chosen := append([]payload.Var(nil), set.Chosen...)
	consoleOnFB := false
	targetPart := spec.PartUUID
	targetKernel := spec.Image
	targetDTB := spec.DTB
	targetInitrd := spec.Initrd

	// One-shot candidate boot (godeep/try_once on GODEEPDATA or BOOTGODEEP1):
	// consume (delete) the file BEFORE entering the candidate kernel so any
	// crash, watchdog reset, or completed selftest reboot automatically returns
	// to the known-good active/stable GoDeep slot — no Omarchy needed.
	tryConsumed := false
	for _, tryHolder := range []string{"GODEEPDATA", netslot.Label1} {
		rawTry, terr := d.ReadFile(tryHolder, netslot.TryOnceRel)
		if terr != nil {
			continue
		}
		trySpec, ok := netslot.ParseTryOnce(rawTry)
		if !ok {
			say("boot: ignoring invalid %s on %s\n", netslot.TryOnceRel, tryHolder)
			continue
		}
		// Reopen writable only when consuming try_once so normal boots stay read-only.
		d.Close()
		wd, werr := openDiskWritable(pl)
		if werr != nil {
			say("boot: try_once writable open failed (%v); skipping\n", werr)
			d, err = openDisk(pl)
			if err != nil {
				return fmt.Errorf("SSD: %v", err)
			}
			break
		}
		d = wd
		if rerr := d.RemoveFile(tryHolder, netslot.TryOnceRel); rerr != nil {
			say("boot: try_once remove failed (%v); skipping to prevent boot loop\n", rerr)
			break
		}
		say("boot: try_once consumed (%s:%s, entry=%q, args=%q) — next reboot returns to normal slot\n",
			trySpec.Part, trySpec.Image, trySpec.Entry, trySpec.BootArgs)
		if trySpec.Entry != "" {
			cfg := buildBootMenuConfig(d, spec.PartUUID, false, "")
			var sel *menu.Entry
			for i := range cfg.Entries {
				e := &cfg.Entries[i]
				if strings.EqualFold(e.ID, trySpec.Entry) || (e.Action != "" && strings.EqualFold(e.Action, trySpec.Entry)) {
					sel = e
					break
				}
			}
			if sel != nil && (strings.EqualFold(sel.Action, "macos") || strings.EqualFold(trySpec.Entry, "macos")) {
				say("boot: try_once entry macos\n")
				if err := bootMacOS(pl, d); err != nil {
					say("menu: %v\n", err)
				}
				d.Close()
				pl.wdt.Reboot(goboot.Bus())
				return nil
			} else if sel != nil && sel.Kernel != "" {
				targetPart = sel.Part
				targetKernel = sel.Kernel
				targetDTB = sel.DTB
				targetInitrd = sel.Initrd
				args := sel.Args
				if strings.EqualFold(sel.ID, "omarchy") {
					// Panel console for this entry only. GoDeep keeps its own.
					consoleOnFB = true
					args = menu.VisibleConsole(args)
				}
				if trySpec.BootArgs != "" {
					if args != "" {
						args += " " + trySpec.BootArgs
					} else {
						args = trySpec.BootArgs
					}
				}
				if args != "" {
					chosen = setChosenVar(chosen, "chosen.bootargs", args)
				}
				tryConsumed = true
			} else {
				say("boot: try_once entry %q not found; falling back to default slot\n", trySpec.Entry)
			}
		} else {
			targetPart = trySpec.Part
			targetKernel = trySpec.Image
			targetDTB = ""
			targetInitrd = ""
			if trySpec.BootArgs != "" {
				chosen = setChosenVar(chosen, "chosen.bootargs", trySpec.BootArgs)
			}
			tryConsumed = true
		}
		break
	}

	active, hasActive := activeNetSlot(d)
	var activePart string
	if !tryConsumed && hasActive {
		var ok bool
		activePart, ok = findSlotPart(d, active)
		if !ok {
			say("boot: active slot %s partition %s not found\n", active, netslot.Label(active))
			hasActive = false
		} else if _, err := d.ReadFile(activePart, netslot.ImageRel); err != nil {
			say("boot: active slot %s missing %s (%v)\n", active, netslot.ImageRel, err)
			hasActive = false
		}
	}

	// Build the interactive boot menu: start from goboot/goboot.conf when
	// present, then append GoDeep slots, discovered Omarchy/BLS entries, and
	// macOS so all three are always offered.
	menuShown := tryConsumed
	if !tryConsumed {
		cfg := buildBootMenuConfig(d, spec.PartUUID, hasActive, active)
		if len(cfg.Entries) > 0 {
			sel := runBootMenu(cfg)
			if sel.Action == "macos" {
				if err := bootMacOS(pl, d); err != nil {
					say("menu: %v\n", err)
					say("menu: rebooting in 5s...\n")
					time.Sleep(5 * time.Second)
				}
				d.Close()
				pl.wdt.Reboot(goboot.Bus())
				return nil
			}
			say("menu: booting %q (%s on %s)\n", sel.Title, sel.Kernel, sel.Part)
			targetPart = sel.Part
			targetKernel = sel.Kernel
			targetDTB = sel.DTB
			targetInitrd = sel.Initrd
			args := sel.Args
			if sel.ID == "omarchy" {
				// Panel console for this entry only. GoDeep keeps its own.
				consoleOnFB = true
				args = menu.VisibleConsole(args)
			}
			if args != "" {
				chosen = setChosenVar(chosen, "chosen.bootargs", args)
			}
			menuShown = true
		}
	}
	// No menu: boot the active GoDeep slot when present.
	if !menuShown && hasActive {
		say("boot: active GoDeep slot %s on %s (%s)\n", active, netslot.Label(active), netslot.ImageRel)
		targetPart = activePart
		targetKernel = netslot.ImageRel
		targetDTB = ""
		targetInitrd = ""
	}

	isGoDeep := isGoDeepTarget(targetKernel, targetInitrd, consoleOnFB)
	noRevert := hasBootArg(chosen, "godeep.norevert")
	armWDT := isGoDeep && !hasBootArg(chosen, "godeep.nowdt")

	// Crash-detection and auto-revert for GoDeep boots (skipped for try_once,
	// Linux/Omarchy, and explicit godeep.norevert).
	var healthRec boothealth.Record
	targetID := boothealth.TargetID(d.PartLabel(targetPart), targetKernel)
	if !tryConsumed && isGoDeep && !noRevert {
		if rawH, herr := d.ReadFile("GODEEPDATA", boothealth.RelPath); herr == nil {
			healthRec = boothealth.Parse(rawH)
		}
		dec := boothealth.Decide(healthRec, targetID, 0)
		if dec.Action == boothealth.ActionFallback {
			say("boot: CRASH DETECTED — %s; reverting to stable\n", dec.Reason)
			if cand, ok := boothealth.PickFallback(targetID, dec.Next.Tried, fallbackCandidates(d)); ok {
				if cand.Loader != "" {
					return activateStableLoader(pl, &d, dec.Next, cand, targetID, dec.Reason)
				}
				say("boot: reverting to fallback %s (%s)\n", cand.Title, cand.ID)
				nextRec := boothealth.RecordFallback(dec.Next, targetID, cand.ID, dec.Reason, false)
				writeBootHealth(pl, &d, nextRec)
				healthRec = nextRec
				targetPart = cand.Part
				targetKernel = cand.Image
				targetDTB = ""
				targetInitrd = ""
				targetID = cand.ID
			} else {
				say("boot: no stable fallback available; retrying %s\n", targetID)
				writeBootHealth(pl, &d, dec.Next)
				healthRec = dec.Next
			}
		} else {
			if dec.Reason != "" {
				say("boot: WARNING — %s\n", dec.Reason)
			}
			writeBootHealth(pl, &d, dec.Next)
			healthRec = dec.Next
		}
	}

	ks, dtbBytes, initrd, dtbLabel, klen, err := loadBootTarget(pl, d, targetPart, targetKernel, targetDTB, targetInitrd)
	if err != nil && isGoDeep && !noRevert {
		say("boot: %s failed to load (%v) — reverting to stable immediately\n", targetKernel, err)
		cands := fallbackCandidates(d)
		tried := append([]string(nil), healthRec.Tried...)
		tried = append(tried, targetID)
		for {
			cand, ok := boothealth.PickFallback(targetID, tried, cands)
			if !ok {
				break
			}
			tried = append(tried, cand.ID)
			if cand.Loader != "" {
				return activateStableLoader(pl, &d, healthRec, cand, targetID, "load error: "+err.Error())
			}
			say("boot: trying fallback %s (%s)\n", cand.Title, cand.ID)
			fks, fdtb, finitrd, fdtbLabel, fklen, ferr := loadBootTarget(pl, d, cand.Part, cand.Image, "", "")
			if ferr != nil {
				say("boot: fallback %s also failed to load (%v)\n", cand.ID, ferr)
				continue
			}
			nextRec := boothealth.RecordFallback(healthRec, targetID, cand.ID, "load error: "+err.Error(), false)
			writeBootHealth(pl, &d, nextRec)
			ks, dtbBytes, initrd, dtbLabel, klen, err = fks, fdtb, finitrd, fdtbLabel, fklen, nil
			targetKernel = cand.Image
			break
		}
	}
	d.Close() // the kernel starts the SSD's firmware itself
	if err != nil {
		return err
	}
	say("boot: %s %d bytes (kernel %d), %s %d bytes, initrd %d bytes\n", targetKernel, klen, len(ks.Kernel), dtbLabel, len(dtbBytes), len(initrd))
	return bootKernel(pl, ks.Kernel, dtbBytes, initrd, chosen, consoleOnFB, armWDT)
}

func loadBootTarget(pl *platform, d *disk, targetPart, targetKernel, targetDTB, targetInitrd string) (ks *payload.Set, dtbBytes, initrd []byte, dtbLabel string, klen int, err error) {
	k, err := d.ReadFile(targetPart, targetKernel)
	dtbLabel = "built-in:" + pl.compat()
	if err == nil && targetDTB != "" {
		if b, derr := d.ReadFile(targetPart, targetDTB); derr == nil {
			dtbBytes = b
			dtbLabel = targetDTB
		} else if builtin, ok := dtb.ForCompat(pl.compat()); ok {
			say("boot: %s (%v); using built-in %s device tree\n", targetDTB, derr, pl.compat())
			dtbBytes = builtin
		} else {
			err = derr
		}
	} else if err == nil {
		if builtin, ok := dtb.ForCompat(pl.compat()); ok {
			dtbBytes = builtin
		} else {
			err = fmt.Errorf("no built-in device tree for %s", pl.compat())
		}
	}
	if err == nil && targetInitrd != "" {
		initrd, err = d.ReadFile(targetPart, targetInitrd)
	}
	if err != nil {
		return nil, nil, nil, dtbLabel, 0, err
	}
	klen = len(k)
	ks, err = payload.Walk(k)
	k = nil // release compressed buffer once unpacked
	if err != nil {
		return nil, nil, nil, dtbLabel, klen, fmt.Errorf("%s: %v", targetKernel, err)
	}
	if ks.Kernel == nil {
		return nil, nil, nil, dtbLabel, klen, fmt.Errorf("%s holds no arm64 Image", targetKernel)
	}
	return ks, dtbBytes, initrd, dtbLabel, klen, nil
}

func ensureDiskWritable(pl *platform, dp **disk) error {
	if (*dp).writable {
		return nil
	}
	(*dp).Close()
	wd, err := openDiskWritable(pl)
	if err != nil {
		// Reopen read-only so callers can still boot.
		if rd, rerr := openDisk(pl); rerr == nil {
			*dp = rd
		}
		return err
	}
	*dp = wd
	return nil
}

func writeBootHealth(pl *platform, dp **disk, rec boothealth.Record) {
	if err := ensureDiskWritable(pl, dp); err != nil {
		say("boot: boot_health writable open failed (%v); continuing\n", err)
		return
	}
	if err := (*dp).WriteFile("GODEEPDATA", boothealth.RelPath, boothealth.Format(rec)); err != nil {
		say("boot: write %s failed (%v); continuing\n", boothealth.RelPath, err)
	}
}

func fallbackCandidates(d *disk) []boothealth.Candidate {
	var out []boothealth.Candidate
	addImage := func(part, rel, title string) {
		if d.FileExists(part, rel) {
			out = append(out, boothealth.Candidate{
				ID:    boothealth.TargetID(part, rel),
				Part:  part,
				Image: rel,
				Title: title,
			})
		}
	}
	// 1. Most recently confirmed healthy GoDeep kernel (auto-saved by boothealthd).
	addImage("GODEEPDATA", boothealth.LastGoodImage, "GoDeep (last good)")
	// 2. Manually-blessed known-good kernel on GODEEPDATA if present.
	addImage("GODEEPDATA", boothealth.KnownGoodImage, "GoDeep (known good)")
	// 3. Explicit stable kernel on GODEEPDATA if present.
	addImage("GODEEPDATA", boothealth.StableImage, "GoDeep (stable)")
	// 3. Explicit stable stage-2 loader (BOOTGODEEP1:/godeep/stable.bin).
	if stableBin, err := d.ReadFile(netslot.Label1, boothealth.StableLoader); err == nil && len(stableBin) > 0 {
		curBin, _ := d.ReadFile(netslot.Label1, boothealth.ActiveLoader)
		if !bytes.Equal(curBin, stableBin) {
			out = append(out, boothealth.Candidate{
				ID:     boothealth.TargetID(netslot.Label1, boothealth.StableLoader),
				Part:   netslot.Label1,
				Loader: boothealth.StableLoader,
				Title:  "GoDeep (stable.bin)",
			})
		}
	}
	// 4. A/B ring slots on GODEEPDATA.
	addImage("GODEEPDATA", bootslot.SlotImage(bootslot.SlotA), "GoDeep (slot-a)")
	addImage("GODEEPDATA", bootslot.SlotImage(bootslot.SlotB), "GoDeep (slot-b)")
	return out
}

func activateStableLoader(pl *platform, dp **disk, prev boothealth.Record, cand boothealth.Candidate, failingTarget, reason string) error {
	stableBin, err := (*dp).ReadFile(cand.Part, cand.Loader)
	if err != nil {
		return fmt.Errorf("read %s:%s: %v", cand.Part, cand.Loader, err)
	}
	if err := ensureDiskWritable(pl, dp); err != nil {
		return fmt.Errorf("writable SSD for stable revert: %v", err)
	}
	rec := boothealth.RecordFallback(prev, failingTarget, cand.ID, reason, true)
	if err := (*dp).WriteFile("GODEEPDATA", boothealth.RelPath, boothealth.Format(rec)); err != nil {
		say("boot: write %s failed (%v)\n", boothealth.RelPath, err)
	}
	if err := (*dp).WriteFile(cand.Part, boothealth.ActiveLoader, stableBin); err != nil {
		return fmt.Errorf("write %s:%s: %v", cand.Part, boothealth.ActiveLoader, err)
	}
	verify, verr := (*dp).ReadFile(cand.Part, boothealth.ActiveLoader)
	if verr != nil || !bytes.Equal(verify, stableBin) {
		return fmt.Errorf("verify %s:%s failed after stable revert", cand.Part, boothealth.ActiveLoader)
	}
	say("boot: switched %s:%s -> %s (%d bytes); rebooting into stable...\n",
		cand.Part, boothealth.ActiveLoader, cand.Loader, len(stableBin))
	(*dp).Close()
	pl.wdt.Reboot(goboot.Bus())
	return nil
}

func isGoDeepTarget(kernelPath, initrd string, consoleOnFB bool) bool {
	return !consoleOnFB && initrd == "" && strings.Contains(strings.ToLower(kernelPath), "godeep")
}

func hasBootArg(vars []payload.Var, flag string) bool {
	for _, v := range vars {
		if v.Key != "chosen.bootargs" {
			continue
		}
		for _, w := range strings.Fields(v.Value) {
			if w == flag {
				return true
			}
		}
	}
	return false
}

func buildBootMenuConfig(d *disk, specPartUUID string, hasActive bool, active netslot.Slot) *menu.Config {
	cfg := &menu.Config{Timeout: 3}
	if rawCfg, cerr := d.ReadFile(specPartUUID, "goboot/goboot.conf"); cerr == nil {
		if parsed, perr := menu.Parse(rawCfg); perr != nil {
			say("menu: goboot/goboot.conf: %v (using discovered entries)\n", perr)
		} else {
			cfg = parsed
		}
	}
	seenID := map[string]bool{}
	for _, e := range cfg.Entries {
		seenID[e.ID] = true
	}
	// Offer both GoDeep boot slots when their Image.gz exists.
	for _, slot := range netslot.All() {
		id := "godeep-slot-" + string(slot)
		if seenID[id] {
			continue
		}
		part, ok := findSlotPart(d, slot)
		if !ok {
			continue
		}
		if _, err := d.ReadFile(part, netslot.ImageRel); err != nil {
			continue
		}
		cfg.Entries = append(cfg.Entries, menu.Entry{
			ID:     id,
			Title:  netslot.Title(slot),
			Part:   part,
			Kernel: netslot.ImageRel,
		})
		seenID[id] = true
	}
	// Offer GoDeep stable / last-good fallbacks when present on GODEEPDATA.
	for _, fb := range []struct {
		id, title, img string
	}{
		{"godeep-lastgood", "GoDeep (last good)", boothealth.LastGoodImage},
		{"godeep-stable", "GoDeep (stable)", boothealth.StableImage},
	} {
		if seenID[fb.id] {
			continue
		}
		if d.FileExists("GODEEPDATA", fb.img) {
			cfg.Entries = append(cfg.Entries, menu.Entry{
				ID:     fb.id,
				Title:  fb.title,
				Part:   "GODEEPDATA",
				Kernel: fb.img,
			})
			seenID[fb.id] = true
		}
	}
	// Offer Omarchy / Linux BLS entries discovered on the SSD.
	for _, bls := range d.DiscoverBLS() {
		if !seenID[bls.ID] {
			cfg.Entries = append(cfg.Entries, bls)
			seenID[bls.ID] = true
		}
	}
	// Offer macOS (sets NVRAM alt-boot-volume and reboots directly into macOS).
	if !seenID["macos"] {
		cfg.Entries = append(cfg.Entries, menu.Entry{
			ID:     "macos",
			Title:  "macOS",
			Action: "macos",
		})
		seenID["macos"] = true
	}
	if hasActive {
		cfg.Default = "godeep-slot-" + string(active)
	}
	// Annotate every GoDeep boot option with its commit ID when available.
	for i := range cfg.Entries {
		e := &cfg.Entries[i]
		if !isGoDeepTarget(e.Kernel, e.Initrd, false) {
			continue
		}
		if c := readEntryCommit(d, e.Part, e.Kernel); c != "" {
			e.Title = boothealth.FormatMenuTitle(e.Title, c)
		}
	}
	return cfg
}

func readEntryCommit(d *disk, partID, kernelPath string) string {
	dir := strings.TrimPrefix(kernelPath, "/")
	if idx := strings.LastIndexByte(dir, '/'); idx >= 0 {
		dir = dir[:idx]
	} else {
		dir = ""
	}
	join := func(name string) string {
		if dir == "" {
			return name
		}
		return dir + "/" + name
	}
	for _, name := range []string{"commit", "info.txt"} {
		if b, err := d.ReadFile(partID, join(name)); err == nil {
			if c := boothealth.ParseCommitInfo(b); c != "" {
				return c
			}
		}
	}
	return ""
}

func setChosenVar(vars []payload.Var, key, val string) []payload.Var {
	for i := range vars {
		if vars[i].Key == key {
			vars[i].Value = val
			return vars
		}
	}
	return append(vars, payload.Var{Key: key, Value: val})
}
