//go:build godeep

package main

import (
	"encoding/binary"
	"fmt"

	"godeep/assets/dtb"
	"godeep/board/goboot"
	"godeep/pkg/goboot/adtx"
	"godeep/pkg/goboot/chainload"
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
		if err := bootKernel(pl, set.Kernel, dtData, set.Initrd, set.Chosen); err != nil {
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

// bootFromDisk loads boot='s kernel, device tree and initramfs (aurora's
// boot_storage_load) and boots them.
func bootFromDisk(pl *platform, set *payload.Set) error {
	spec, err := payload.ParseBoot(set.Boot)
	if err != nil {
		return err
	}
	d, err := openDisk(pl)
	if err != nil {
		return fmt.Errorf("SSD: %v", err)
	}
	k, err := d.ReadFile(spec.PartUUID, spec.Image)
	var dtbBytes, initrd []byte
	dtbLabel := "built-in:" + pl.compat()
	if err == nil && spec.DTB != "" {
		if b, derr := d.ReadFile(spec.PartUUID, spec.DTB); derr == nil {
			dtbBytes = b
			dtbLabel = spec.DTB
		} else if builtin, ok := dtb.ForCompat(pl.compat()); ok {
			say("boot: %s (%v); using built-in %s device tree\n", spec.DTB, derr, pl.compat())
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
	if err == nil && spec.Initrd != "" {
		initrd, err = d.ReadFile(spec.PartUUID, spec.Initrd)
	}
	d.Close() // the kernel starts the SSD's firmware itself
	if err != nil {
		return err
	}
	klen := len(k)
	ks, err := payload.Walk(k)
	k = nil // release compressed buffer once unpacked
	if err != nil {
		return fmt.Errorf("%s: %v", spec.Image, err)
	}
	if ks.Kernel == nil {
		return fmt.Errorf("%s holds no arm64 Image", spec.Image)
	}
	say("boot: %s %d bytes (kernel %d), %s %d bytes\n", spec.Image, klen, len(ks.Kernel), dtbLabel, len(dtbBytes))
	return bootKernel(pl, ks.Kernel, dtbBytes, initrd, set.Chosen)
}
