// Package kboot turns a kernel's device tree into the one handed to it, as
// m1n1's kboot.c (kboot_prepare_dt) does, for this Mac: /chosen (config
// lines, firmware versions, rng and kaslr seeds, initramfs, keyboard layout,
// the framebuffer with the notch rows hidden), /memory, /smbios, the CPUs
// (spin-table release addresses; cores that didn't start are removed, with
// their AIC affinities), serial number, MAC addresses, Wi-Fi/BT calibration,
// DCP/GPU/SIO/ISP/ACIO/PCIEC/ATC/SEP/PMP/NVRAM handoffs, and memory
// reservations (ADT phram, tree, GoBoot's parked code, spin tables, initramfs,
// MCC carveouts).
//
// Facts holds every input, so Prepare is pure and runs on the host against
// the real j316s tree.
package kboot

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"godeep/kernel/fdt"
)

// Facts is what kboot reads from the ADT, boot_args and GoBoot's state.
type Facts struct {
	PhysBase, MemSize uint64
	VirtBase          uint64
	Video             struct{ Base, Stride, Width, Height, Depth uint64 }
	Notch             bool // /product partially-occluded-display
	ShowNotch         bool // chosen.asahi,show-notch=1
	ConsoleOnFB       bool // Omarchy only: /chosen/stdout-path is the framebuffer

	Serial                         string
	IBoot1, SystemFW, IBoot2, OSFW string // /chosen firmware versions
	Version                        string // asahi,m1n1-stage2-version
	PrebootUUID                    string
	Chosen                         [][2]string // chosen.* config lines: name, value
	RandomSeed                     []byte      // ADT /chosen random-seed
	MACs                           map[string][6]byte
	WifiAntenna                    string // wifi-antenna-sku-info[8:16]
	WifiCal                        []byte
	BTCal, BTCalBF                 []byte // /arm-io/bluetooth bluetooth-taurus-calibration{,-bf}
	Carveouts                      map[string]CarveoutRegion
	VRAM                           CarveoutRegion
	DARTLookup                     DARTLookup
	SIO                            []SIOFacts
	ISP                            ISPFacts
	AVE                            AVEFacts
	GPU                            GPUFacts
	ACIO                           []ACIOFacts
	PCIEC                          []PCIECFacts
	ATC                            []ATCFacts
	APCIE                          *APCIEFacts // nil: no t6000 controller in the ADT
	SMBIOS                         SMBIOSFacts
	HasKblang                      bool
	KblangCode                     uint32
	SEP                            SEPFacts
	PMP                            PMPFacts
	MotionCal                      []MotionCal
	NVRAM                          NVRAMFacts
	ADTPhys, ADTSize               uint64 // physical ADT range for /reserved-memory phram export
	InitrdBase, InitrdSize         uint64
	BootMPIDR                      uint64
	Release                        map[uint64]uint64 // started cores: MPIDR -> cpu-release-addr
	Reserve                        []Range           // memory reservations to add
}

// Notchless is get_notchless_fb: the framebuffer below the notch rows
// (16:10 of the width), unless ShowNotch.
func (f *Facts) Notchless() (base, height uint64) {
	v := f.Video
	base, height = v.Base, v.Height
	if !f.Notch || f.ShowNotch || v.Width == 0 {
		return
	}
	hfrac := v.Height * 16 / v.Width
	nh := v.Width * hfrac / 16
	if nh >= v.Height {
		return
	}
	return v.Base + v.Stride*(v.Height-nh), nh
}

// Result is the prepared tree and what was done.
type Result struct {
	DTB   []byte
	Notes []string
}

// Prepare applies the fixups to dtb. The memory the result will be copied
// to goes in f.Reserve, with the rest of GoBoot's reservations.
func Prepare(dtb []byte, f *Facts) (*Result, error) {
	root, err := fdt.Parse(dtb)
	if err != nil {
		return nil, err
	}
	r := &Result{}
	note := func(s string, a ...any) { r.Notes = append(r.Notes, fmt.Sprintf(s, a...)) }
	rsv := MemReserve(dtb)

	ch := root.Find("/chosen")
	if ch == nil {
		return nil, errors.New("kboot: no /chosen in the device tree")
	}
	for _, kv := range f.Chosen {
		ch.Props[kv[0]] = str(kv[1])
	}
	if f.InitrdSize != 0 {
		ch.Props["linux,initrd-start"] = u64be(f.InitrdBase)
		ch.Props["linux,initrd-end"] = u64be(f.InitrdBase + f.InitrdSize)
		rsv = append(rsv, Range{f.InitrdBase, f.InitrdSize})
	}
	if err := setFB(root, f, note); err != nil {
		return nil, err
	}
	for k, v := range map[string]string{
		"asahi,iboot1-version": f.IBoot1, "asahi,system-fw-version": f.SystemFW,
		"asahi,iboot2-version": f.IBoot2, "asahi,os-fw-version": f.OSFW,
		"asahi,m1n1-stage2-version": f.Version,
	} {
		ch.Props[k] = str(v)
	}
	if f.PrebootUUID != "" {
		ch.Props["apfs-preboot-uuid"] = str(f.PrebootUUID)
	}
	// t6000 is cold-boot SEP: m1n1 asks the SEP for a seed there. GoBoot
	// doesn't talk to the SEP, so it uses the ADT seed path (what m1n1 does
	// on M2 and later).
	if len(f.RandomSeed) >= 8 {
		k := binary.LittleEndian.Uint64(f.RandomSeed) ^ f.VirtBase
		ch.Props["kaslr-seed"] = u64be(k)
	}
	if len(f.RandomSeed) > 0 {
		ch.Props["rng-seed"] = append([]byte(nil), f.RandomSeed...)
	}

	if f.Serial != "" {
		root.Props["serial-number"] = str(f.Serial)
	}
	for _, d := range []struct {
		alias, prop string
		swap        bool
	}{{"bluetooth0", "local-bd-address", true}, {"ethernet0", "local-mac-address", false},
		{"ethernet1", "local-mac-address", false}, {"wifi0", "local-mac-address", false}} {
		a, ok := f.MACs[d.alias]
		if !ok {
			continue
		}
		n := alias(root, d.alias)
		if n == nil {
			continue
		}
		if d.swap {
			for i := 0; i < 3; i++ {
				a[i], a[5-i] = a[5-i], a[i]
			}
		}
		n.Props[d.prop] = append([]byte(nil), a[:]...)
	}
	if n := alias(root, "wifi0"); n != nil {
		if f.WifiAntenna != "" {
			n.Props["apple,antenna-sku"] = str(f.WifiAntenna)
		}
		if len(f.WifiCal) > 0 {
			n.Props["brcm,cal-blob"] = append([]byte(nil), f.WifiCal...)
		}
	}
	if n := alias(root, "bluetooth0"); n != nil {
		if len(f.BTCalBF) > 0 {
			n.Props["brcm,taurus-bf-cal-blob"] = append([]byte(nil), f.BTCalBF...)
		}
		if len(f.BTCal) > 0 {
			n.Props["brcm,taurus-cal-blob"] = append([]byte(nil), f.BTCal...)
		}
	}

	if err := setCPUs(root, f, note); err != nil {
		return nil, err
	}
	setACIO(root, f, note)
	setPCIEC(root, f, note)
	setATC(root, f, note)
	setAPCIE(root, f, note)
	if err := setDisplay(root, f, note); err != nil {
		return nil, err
	}
	if err := setGPU(root, f, note); err != nil {
		return nil, err
	}
	if err := setSIO(root, f, note); err != nil {
		return nil, err
	}
	if err := setISP(root, f, note); err != nil {
		return nil, err
	}
	if err := setAVE(root, f, note); err != nil {
		return nil, err
	}
	setSMBIOS(root, f, note)
	setIPD(root, f, note)
	if err := setSEP(root, f, note); err != nil {
		return nil, err
	}
	setPMP(root, f, note)
	setMotionCal(root, f, note)
	setNVRAM(root, f, note)
	if err := setADTPhram(root, f, note); err != nil {
		return nil, err
	}
	rsv = append(rsv, f.Reserve...)
	if err := setMemory(root, f); err != nil {
		return nil, err
	}
	r.DTB = Encode(root, rsv)
	return r, nil
}

func setFB(root *fdt.Node, f *Facts, note func(string, ...any)) error {
	if f.Video.Base == 0 {
		return nil
	}
	fb := root.Find("/chosen/framebuffer")
	if fb == nil {
		for _, c := range root.Find("/chosen").Children {
			if strings.HasPrefix(c.Name, "framebuffer") {
				fb = c
			}
		}
	}
	if fb == nil {
		note("no /chosen/framebuffer node: the kernel gets no framebuffer")
		return nil
	}
	var format string
	switch f.Video.Depth & 0xff {
	case 32:
		format = "x8r8g8b8"
	case 30:
		format = "x2r10g10b10"
	case 16:
		format = "r5g6b5"
	default:
		note("framebuffer depth %d not describable", f.Video.Depth&0xff)
		return nil
	}
	base, h := f.Notchless()
	fb.Props["reg"] = u64be(base, f.Video.Stride*h)
	fb.Name = fmt.Sprintf("framebuffer@%x", base)
	fb.Path = "/chosen/" + fb.Name
	fb.Props["width"] = u32be(uint32(f.Video.Width))
	fb.Props["height"] = u32be(uint32(h))
	fb.Props["stride"] = u32be(uint32(f.Video.Stride))
	fb.Props["format"] = str(format)
	delete(fb.Props, "status")
	if f.ConsoleOnFB {
		// Built-in trees point stdout at serial0. Omarchy boots ask for
		// the panel instead; GoDeep leaves the property alone.
		if ch := root.Find("/chosen"); ch != nil {
			ch.Props["stdout-path"] = str("/chosen/" + fb.Name)
		}
		note("console on %s", fb.Name)
	}
	if nh := f.Video.Height - h; nh != 0 {
		if dcp := alias(root, "dcp"); dcp != nil {
			dcp.Props["apple,notch-height"] = u32be(uint32(nh))
		} else if dcp := root.Find("/soc/dcp"); dcp != nil {
			dcp.Props["apple,notch-height"] = u32be(uint32(nh))
		}
		note("framebuffer: %d notch rows hidden", nh)
	}
	return nil
}

// setCPUs is dt_set_cpus: started cores get their release address, the
// rest are removed (with their phandles from AIC affinities).
func setCPUs(root *fdt.Node, f *Facts, note func(string, ...any)) error {
	cpus := root.Find("/cpus")
	if cpus == nil {
		return errors.New("kboot: no /cpus")
	}
	pruned := map[uint32]bool{}
	for _, c := range append([]*fdt.Node(nil), cpus.Children...) {
		if !strings.HasPrefix(c.Name, "cpu@") {
			continue
		}
		reg := c.Props["reg"]
		var mpidr uint64
		switch len(reg) {
		case 8:
			mpidr = binary.BigEndian.Uint64(reg)
		case 4:
			mpidr = uint64(binary.BigEndian.Uint32(reg))
		default:
			return fmt.Errorf("kboot: %s has no usable reg", c.Path)
		}
		if mpidr == f.BootMPIDR {
			continue
		}
		rel, ok := f.Release[mpidr]
		if !ok {
			pruned[c.Phandle()] = true
			removeChild(cpus, c)
			note("cpu %#x didn't start: removed", mpidr)
			continue
		}
		c.Props["cpu-release-addr"] = u64be(rel)
		c.Props["enable-method"] = str("spin-table")
	}
	if len(pruned) == 0 {
		return nil
	}
	var aic *fdt.Node
	root.Walk(func(n *fdt.Node) {
		if aic == nil && (n.Compatible("apple,aic") || n.Compatible("apple,aic2")) {
			aic = n
		}
	})
	if aic == nil {
		return nil
	}
	for _, c := range aic.Children {
		if c.Name != "affinities" {
			continue
		}
		for _, a := range c.Children {
			old := a.Props["cpus"]
			var keep []byte
			for i := 0; i+4 <= len(old); i += 4 {
				if !pruned[binary.BigEndian.Uint32(old[i:])] {
					keep = append(keep, old[i:i+4]...)
				}
			}
			a.Props["cpus"] = keep
		}
	}
	return nil
}

// setMemory is dt_set_memory: RAM as boot_args gives it, plus mappable
// reserved-memory nodes outside it.
func setMemory(root *fdt.Node, f *Facts) error {
	lo, hi := f.PhysBase, f.PhysBase+f.MemSize
	regs := []uint64{lo, hi - lo}
	if rm := root.Find("/reserved-memory"); rm != nil {
		for _, n := range rm.Children {
			if strings.TrimRight(string(n.Props["status"]), "\x00") == "disabled" {
				continue
			}
			if _, nomap := n.Props["no-map"]; nomap {
				continue
			}
			reg := n.Props["reg"]
			if len(reg) < 16 {
				continue
			}
			s, l := binary.BigEndian.Uint64(reg), binary.BigEndian.Uint64(reg[8:])
			if l == 0 {
				// Unpopulated placeholder (e.g. uat-handoff@10 reg=<0 0x10 0 0>
				// in an unpatched Linux DTB before dt_set_gpu populates it).
				n.Props["status"] = str("disabled")
				continue
			}
			e := s + l
			switch {
			case s < lo && e > lo, s < hi && e > hi:
				return fmt.Errorf("kboot: reserved-memory %s straddles the edge of RAM", n.Name)
			case s >= lo && e <= hi:
				continue
			}
			if (s|l)&0x3fff != 0 {
				return fmt.Errorf("kboot: reserved-memory %s not page aligned", n.Name)
			}
			regs = append(regs, s, l)
		}
	}
	var mem *fdt.Node
	for _, c := range root.Children {
		if c.Name == "memory" || strings.HasPrefix(c.Name, "memory@") {
			mem = c
		}
	}
	if mem == nil {
		return errors.New("kboot: no /memory node")
	}
	mem.Props["reg"] = u64be(regs...)
	return nil
}
