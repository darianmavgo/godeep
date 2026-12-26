//go:build godeep

package main

import (
	"encoding/binary"
	"fmt"
	"strings"
	"time"

	"godeep/assets/dtb"
	"godeep/board/goboot"
	"godeep/pkg/goboot/adtx"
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
		if err := bootKernel(pl, set.Kernel, dtData, set.Initrd, set.Chosen, false); err != nil {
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

	k, err := d.ReadFile(targetPart, targetKernel)
	var dtbBytes, initrd []byte
	dtbLabel := "built-in:" + pl.compat()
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
	d.Close() // the kernel starts the SSD's firmware itself
	if err != nil {
		return err
	}
	klen := len(k)
	ks, err := payload.Walk(k)
	k = nil // release compressed buffer once unpacked
	if err != nil {
		return fmt.Errorf("%s: %v", targetKernel, err)
	}
	if ks.Kernel == nil {
		return fmt.Errorf("%s holds no arm64 Image", targetKernel)
	}
	say("boot: %s %d bytes (kernel %d), %s %d bytes, initrd %d bytes\n", targetKernel, klen, len(ks.Kernel), dtbLabel, len(dtbBytes), len(initrd))
	return bootKernel(pl, ks.Kernel, dtbBytes, initrd, chosen, consoleOnFB)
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
	return cfg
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
