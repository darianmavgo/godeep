//go:build godeep

package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"godeep/board/goboot"
	"godeep/pkg/goboot/boothealth"
	"godeep/pkg/goboot/kboot"
	"godeep/pkg/goboot/payload"
)

const kernelAlign = 2 << 20 // m1n1 KERNEL_ALIGN

// bootKernel is kboot_prepare_dt + kboot_boot: lay the kernel, its device
// tree and initramfs out above iBoot's data, start the secondaries into
// their spin tables, fix the tree up and jump at EL2 with the MMU off and
// x0 = the tree (the arm64 Linux boot protocol, which godeep follows).
func bootKernel(pl *platform, kernel, dtb, initrd []byte, chosen []payload.Var, consoleOnFB, armWDT bool) error {
	if len(kernel) < 64 || string(kernel[0x38:0x3c]) != "ARM\x64" {
		return errors.New("kboot: not an arm64 Image")
	}
	textOff := binary.LittleEndian.Uint64(kernel[8:])
	imageSize := binary.LittleEndian.Uint64(kernel[16:])
	if imageSize < uint64(len(kernel)) {
		imageSize = uint64(len(kernel))
	}
	up := func(v, a uint64) uint64 { return (v + a - 1) &^ (a - 1) }

	// Kernel at a 2 MB boundary (+ text_offset) above iBoot's data, then the
	// tree (room to grow), then the initramfs.
	kbase := up(pl.ba.TopOfKernelData, kernelAlign) + textOff
	dtAt := up(kbase+imageSize, 0x10000)
	dtRoom := up(uint64(len(dtb))+0x80000, 0x4000)
	initAt := dtAt + dtRoom
	end := up(initAt+uint64(len(initrd)), 0x4000)
	if kbase < pl.ba.PhysBase || end > pl.ba.End() || (kbase < goboot.RAM_END && end > goboot.RAM_START) {
		return fmt.Errorf("kboot: %#x-%#x doesn't fit below GoBoot's region in RAM", kbase, end)
	}

	if err := pl.beforeHandoff(); err != nil {
		return err
	}

	f := &kboot.Facts{PhysBase: pl.ba.PhysBase, MemSize: pl.ba.MemSize, VirtBase: pl.ba.VirtBase, ConsoleOnFB: consoleOnFB}
	v := pl.ba.Video
	f.Video.Base, f.Video.Stride, f.Video.Width, f.Video.Height, f.Video.Depth = v.Base, v.Stride, v.Width, v.Height, v.Depth
	f.FromADT(pl.tree)
	if adtPhys, err := pl.ba.DevtreePhys(); err == nil {
		f.ADTPhys, f.ADTSize = adtPhys, uint64(pl.ba.DevtreeSize)
	}
	initHardwareHandoff(pl, f)
	if f.PhysBase+f.MemSize <= goboot.RAM_END {
		return fmt.Errorf("kboot: top_of_memory_alloc collided with GoBoot RAM (%#x <= %#x)", f.PhysBase+f.MemSize, goboot.RAM_END)
	}
	f.Version = "goboot-" + commit
	for _, c := range chosen {
		name := strings.TrimPrefix(c.Key, "chosen.")
		if name == "asahi,show-notch" && c.Value == "1" {
			f.ShowNotch = true
		}
		f.Chosen = append(f.Chosen, [2]string{name, c.Value})
	}
	if len(initrd) > 0 {
		f.InitrdBase, f.InitrdSize = initAt, uint64(len(initrd))
	}
	f.BootMPIDR = goboot.CoreMPIDR(pl.smp.Boot)
	f.Release = map[uint64]uint64{}
	for _, c := range pl.smp.CPUs {
		if c.Running || !pl.started[c.Index] {
			continue
		}
		f.Release[goboot.CoreMPIDR(c.Index)] = goboot.SpinTable(c.Index) + goboot.SpinTarget
	}
	for _, p := range goboot.Parked() {
		f.Reserve = append(f.Reserve, kboot.Range{Base: p[0], Size: p[1] - p[0]})
	}
	for _, c := range pl.carveouts {
		f.Reserve = append(f.Reserve, kboot.Range{Base: c.Base, Size: c.Size})
	}
	f.Reserve = append(f.Reserve, kboot.Range{Base: dtAt, Size: dtRoom})

	r, err := kboot.Prepare(dtb, f)
	if err != nil {
		return err
	}
	for _, n := range r.Notes {
		say("kboot: %s\n", n)
	}
	if uint64(len(r.DTB)) > dtRoom {
		return fmt.Errorf("kboot: tree grew to %d bytes, room for %d", len(r.DTB), dtRoom)
	}
	say("kboot: kernel %#x (%d bytes, image_size %#x), tree %#x (%d bytes), initramfs %#x (%d bytes); entering the kernel\n",
		kbase, len(kernel), imageSize, dtAt, len(r.DTB), initAt, len(initrd))

	mem := goboot.Phys(kbase, end-kbase)
	copy(mem, kernel)
	clear(mem[len(kernel) : dtAt-kbase])
	copy(mem[dtAt-kbase:], r.DTB)
	copy(mem[initAt-kbase:], initrd)
	if armWDT && pl.wdt != nil {
		pl.wdt.Arm(goboot.Bus(), boothealth.BootWatchdogSeconds)
		say("wdt: armed (%ds boot crash guard)\n", boothealth.BootWatchdogSeconds)
	}
	goboot.Jump(kbase, dtAt, kbase, end-kbase)
	return nil
}
