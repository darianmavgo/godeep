//go:build godeep

package main

import (
	"hash/crc32"

	"godeep/board/goboot"
	"godeep/kernel/adt"
	"godeep/kernel/mmio"
	"godeep/pkg/goboot/adtx"
	"godeep/pkg/goboot/kboot"
	"godeep/pkg/goboot/pmgr"
)

// initHardwareHandoff reads the live hardware state GoBoot needs to hand
// DCP, GPU, SIO, ISP, ACIO, PCIEC, and ATC PHYs over to the kernel:
//   - locks dart-disp0 and installs the live DART page-table walker for DCP
//   - extracts ACIO, PCIEC, and ATC PHY tunables + t6000 efuses
//   - reads GPU core counts and leakage fuses (t6000)
//   - allocates SIO fwdata and ISP heap from top of usable RAM
//   - takes checksums of the video encoder's firmware
//   - programs the address filters (DAPF) of the AOP, PMP, ISP and AVE DARTs
func initHardwareHandoff(pl *platform, f *kboot.Facts) {
	bus := goboot.Bus()
	read32 := func(addr uint64) uint32 { return bus.Read32(addr) }

	top := &kboot.TopAllocator{
		PhysBase: f.PhysBase,
		MemSize:  &f.MemSize,
		Write: func(phys uint64, data []byte) {
			mem := goboot.Phys(phys, uint64(len(data)))
			copy(mem, data)
			goboot.Clean(phys, uint64(len(data)))
		},
	}

	lockDisp0DART(bus, pl.tree)
	f.DARTLookup = func(dartBase uint64, stream uint32, dartType string, paddr, size uint64) (uint64, bool) {
		return searchLiveDART(bus, pl, dartBase, stream, dartType, paddr, size)
	}

	f.ExtractTunablesFromADT(pl.tree, read32)
	powerAPCIE(bus, pl)
	initGPUHandoff(bus, read32, pl, f)
	initSIOHandoff(pl, f, top)
	initISPHandoff(bus, pl, f, top)
	initAVEHandoff(f)
	initSEPManifests(pl, f)
	initDAPF(bus, pl)
}

// initDAPF programs every DART address filter this machine has, as m1n1's
// dapf_init_all does just before it starts the kernel. Like m1n1 it powers the
// block down again afterwards.
func initDAPF(bus mmio.Regs64, pl *platform) {
	for _, e := range kboot.DAPFNodes {
		n := pl.tree.Find(e.Path)
		if n == nil {
			continue
		}
		base, size, err := adtx.Reg(n, "reg", e.Reg)
		if err != nil {
			say("dapf: %s: %v\n", e.Path, err)
			continue
		}
		writes, err := kboot.DAPFWrites(n)
		if err != nil {
			say("dapf: %v\n", err)
			continue
		}
		gated := len(adtx.U32s(n, "clock-gates")) > 0
		if gated {
			if err := pl.pmgr.PowerOnNode(bus, n); err != nil {
				say("dapf: %s: power on failed: %v\n", e.Path, err)
				continue
			}
		}
		if applyDAPF(bus, base, writes) {
			say("dapf: %s: %d registers at %#x (size %#x)\n", e.Path, len(writes), base, size)
		} else {
			say("dapf: %s: write at %#x faulted\n", e.Path, base)
		}
		if gated {
			if err := pl.pmgr.PowerOffNode(bus, n); err != nil {
				say("dapf: %s: power off failed: %v\n", e.Path, err)
			}
		}
	}
}

// applyDAPF does the writes; a fault ends them and reports false, so the
// kernel still boots.
func applyDAPF(bus mmio.Regs64, base uint64, writes []kboot.DAPFWrite) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	for _, w := range writes {
		if w.Wide {
			bus.Write64(base+w.Off, w.Val)
		} else {
			bus.Write32(base+w.Off, uint32(w.Val))
		}
	}
	return true
}

func lockDisp0DART(bus mmio.Regs64, tree *adt.Node) {
	n := tree.Find("/arm-io/dart-disp0")
	if n == nil {
		return
	}
	base, _, err := adtx.Reg(n, "reg", 0)
	if err != nil {
		return
	}
	const (
		dartT8020Config     = 0x60
		dartT8020ConfigLock = 1 << 15
		dartT8110Protect    = 0x200
		dartT8110ProtectTT  = 1 << 0
	)
	switch {
	case adtx.Compatible(n, "dart,t6000"), adtx.Compatible(n, "dart,t8020"):
		v := bus.Read32(base + dartT8020Config)
		if v&dartT8020ConfigLock == 0 {
			bus.Write32(base+dartT8020Config, v|dartT8020ConfigLock)
		}
	case adtx.Compatible(n, "dart,t8110"):
		v := bus.Read32(base + dartT8110Protect)
		if v&dartT8110ProtectTT == 0 {
			bus.Write32(base+dartT8110Protect, v|dartT8110ProtectTT)
		}
	}
}

func searchLiveDART(bus mmio.Regs64, pl *platform, dartBase uint64, stream uint32, dartType string, paddr, size uint64) (uint64, bool) {
	var ttbrCount int
	var ttbrOff uint64
	var t8110, t8020 bool
	switch dartType {
	case "t8110":
		ttbrCount, ttbrOff, t8110 = 1, 0x1400, true
	case "t8020":
		ttbrCount, ttbrOff, t8020 = 4, 0x200, true
	default: // t6000
		ttbrCount, ttbrOff = 4, 0x200
	}

	safePhys := func(a uint64) bool {
		if a < goboot.DRAM_BASE || a >= (1<<41) {
			return false
		}
		for _, c := range pl.carveouts {
			if a >= c.Base && a < c.Base+c.Size {
				return false
			}
		}
		return true
	}

	pteAddr := func(pte uint64) uint64 {
		if t8020 {
			return ((pte >> 14) & 0x3ffffff) << 14
		}
		return ((pte >> 10) & 0x3fffffff) << 14
	}

	var l1 [4]uint64
	for t := 0; t < ttbrCount; t++ {
		var off uint64
		if t8110 {
			off = ttbrOff + 4*uint64(stream)
		} else {
			off = ttbrOff + 16*uint64(stream) + 4*uint64(t)
		}
		ttbr := bus.Read32(dartBase + off)
		if t8110 {
			if ttbr&1 == 0 {
				continue
			}
			l1[t] = uint64((ttbr>>2)&0x0fffffff) << 14
		} else {
			if ttbr&(1<<31) == 0 {
				continue
			}
			l1[t] = uint64(ttbr&0x7fffffff) << 12
		}
	}

	translate := func(iova uint64) (uint64, bool) {
		tt := int((iova >> 36) & 3)
		if tt >= ttbrCount || l1[tt] == 0 || !safePhys(l1[tt]) {
			return 0, false
		}
		l1i := (iova >> 25) & 0x7ff
		l1e := bus.Read64(l1[tt] + 8*l1i)
		if l1e&1 == 0 {
			return 0, false
		}
		l2 := pteAddr(l1e)
		if !safePhys(l2) {
			return 0, false
		}
		l2i := (iova >> 14) & 0x7ff
		l2e := bus.Read64(l2 + 8*l2i)
		if l2e&1 == 0 {
			return 0, false
		}
		return pteAddr(l2e) + (iova & 0x3fff), true
	}

	for t := 0; t < ttbrCount; t++ {
		if l1[t] == 0 || !safePhys(l1[t]) {
			continue
		}
		for l1i := uint64(0); l1i < 0x7ff; l1i++ {
			l1e := bus.Read64(l1[t] + 8*l1i)
			if l1e&1 == 0 {
				continue
			}
			l2 := pteAddr(l1e)
			if !safePhys(l2) {
				continue
			}
			for l2i := uint64(0); l2i < 0x7ff; l2i++ {
				l2e := bus.Read64(l2 + 8*l2i)
				if l2e&1 == 0 {
					continue
				}
				if pteAddr(l2e) != paddr {
					continue
				}
				iova := (uint64(t) << 36) | (l1i << 25) | (l2i << 14)
				if size == 0 {
					return iova, true
				}
				if end, ok := translate(iova + size - 1); ok && end == paddr+size-1 {
					return iova, true
				}
			}
		}
	}
	return 0, false
}

// powerAPCIE turns on the t6000 root complex's ADT clock-gates, which is
// m1n1's first step. The kernel applies the tunables after its own power-on,
// so a domain that was off (and therefore reset) is programmed again.
func powerAPCIE(bus mmio.Regs64, pl *platform) {
	n := pl.tree.Find("/arm-io/apcie")
	if n == nil {
		n = pl.tree.Find("/arm-io/apcie0")
	}
	if !adtx.Compatible(n, "apcie,t6000") {
		return
	}
	if err := pl.pmgr.PowerOnNode(bus, n); err != nil {
		say("pcie: pmgr power on failed: %v\n", err)
		return
	}
	say("pcie: t6000 clock-gates on\n")
}

func initGPUHandoff(bus mmio.Regs64, read32 func(uint64) uint32, pl *platform, f *kboot.Facts) {
	if !f.GPU.HasADT() {
		return
	}
	sgx := pl.tree.Find("/arm-io/sgx")
	if sgx == nil {
		return
	}
	if err := pl.pmgr.PowerOnNode(bus, sgx); err != nil {
		say("gpu: pmgr power on failed: %v\n", err)
		return
	}
	sgxBase, _, err := adtx.Reg(sgx, "reg", 0)
	if err != nil {
		say("gpu: sgx reg 0: %v\n", err)
		return
	}
	nclusters := int(f.GPU.PerfStateTableCount)
	coreMask := bus.Read32(sgxBase + 0xd01500)
	f.GPU.CoreCount = kboot.DecodeGPUCoreCountsT6000(coreMask, nclusters)
	f.GPU.CoreLeak = kboot.LoadGPUFuses(read32, nclusters, 0x2922bc1b8, 25, 13, 2, 2, false)
	f.GPU.SRAMLeak = kboot.LoadGPUFuses(read32, nclusters, 0x2922bc1cc, 4, 9, 1, 1, false)
	kboot.AdjustGPULeakage(f.GPU.CoreLeak, f.GPU.CoreCount, 8, 0.0825)
	kboot.AdjustGPULeakage(f.GPU.SRAMLeak, f.GPU.CoreCount, 8, 0.2247)
	say("gpu: cores=%v core_leak=%v sram_leak=%v\n", f.GPU.CoreCount, f.GPU.CoreLeak, f.GPU.SRAMLeak)
}

func initSIOHandoff(pl *platform, f *kboot.Facts, top *kboot.TopAllocator) {
	for i := range f.SIO {
		sn := pl.tree.Find("/arm-io/" + f.SIO[i].Alias)
		if sn == nil {
			continue
		}
		data, params, err := kboot.BuildSIOFWData(sn, top)
		if err != nil {
			say("sio: %s fwdata failed: %v\n", f.SIO[i].Alias, err)
			continue
		}
		f.SIO[i].Data = data
		f.SIO[i].Params = params
	}
}

// initAVEHandoff takes the checksums of the video encoder's firmware.
func initAVEHandoff(f *kboot.Facts) {
	for _, s := range f.AVE.Segments {
		sum, ok := checksum(s.Phys, uint64(s.Size))
		if !ok {
			say("ave: reading %s at %#x faulted\n", s.Name, s.Phys)
			f.AVE = kboot.AVEFacts{}
			return
		}
		f.AVE.CRC32 = append(f.AVE.CRC32, sum)
		say("ave: %s %#x bytes at %#x, checksum %08x\n", s.Name, s.Size, s.Phys, sum)
	}
}

// checksum is memory's CRC-32; a fault gives ok false, as in read32Safe.
func checksum(phys, size uint64) (sum uint32, ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	sum = crc32.ChecksumIEEE(goboot.Phys(phys, size))
	goboot.Clean(phys, size) // leaves nothing of it in the caches
	return sum, true
}

func initISPHandoff(bus mmio.Regs64, pl *platform, f *kboot.Facts, top *kboot.TopAllocator) {
	if len(f.ISP.Segments) == 0 {
		return
	}
	ispNode := pl.tree.Find("/arm-io/isp")
	dartNode := pl.tree.Find("/arm-io/dart-isp")
	if ispNode == nil || dartNode == nil {
		ispNode = pl.tree.Find("/arm-io/isp0")
		dartNode = pl.tree.Find("/arm-io/dart-isp0")
	}
	if ispNode == nil || dartNode == nil {
		return
	}
	if err := pl.pmgr.PowerOnNode(bus, ispNode); err != nil {
		say("isp: pmgr power on failed: %v\n", err)
		return
	}
	defer pl.pmgr.PowerOffNode(bus, ispNode)

	ispBase, ispSize, err := adtx.Reg(ispNode, "reg", 0)
	if err != nil {
		say("isp: reg 0: %v\n", err)
		return
	}
	pmgrBase, _, err := adtx.Reg(ispNode, "reg", 1)
	if err != nil {
		say("isp: reg 1: %v\n", err)
		return
	}
	const (
		ispPMGRT6000  = 0x8
		ispASCVersion = 0x1800000
		ispASCRVBAR   = 0x1050000 // m1n1 ISP_ASC_RVBAR, a 64-bit reset vector
		ispASCStatus  = 0x1400048
		ispVerT6000   = 0xb3091
	)
	if err := pmgr.SetMode(bus, pmgrBase+ispPMGRT6000, pmgr.PSActive); err != nil {
		say("isp: internal pmgr on failed: %v\n", err)
		return
	}
	// m1n1 reads only the version here (read32 at +0x1800000). The reset
	// vector is a different window: a 64-bit load of it aborted this boot
	// (screens/IMG_2500.JPG, FAR 0x385050000 = isp 0x384000000 +
	// ISP_ASC_RVBAR) after this domain was already on. Read the version
	// the way m1n1 does, then the vector as two 32-bit loads, and keep
	// going if that window still faults. The power gate below clears a
	// vector we failed to capture; the property is then left absent.
	ver, verOK := read32Safe(bus, ispBase+ispASCVersion)
	if !verOK {
		say("isp: version %#x faulted; continuing without the ISP\n", ispBase+ispASCVersion)
		pmgr.SetMode(bus, pmgrBase+ispPMGRT6000, pmgr.PSPwrgate)
		return
	}
	if rvOff := uint64(ispASCRVBAR); ispSize == 0 || rvOff+8 <= ispSize {
		if v, ok := read64Split(bus, ispBase+rvOff); ok {
			f.ISP.RVBAR = v
			f.ISP.HaveRVBAR = true
		} else {
			say("isp: rvbar %#x faulted; continuing without it\n", ispBase+rvOff)
		}
	} else {
		say("isp: rvbar %#x outside reg0 size %#x\n", ispASCRVBAR, ispSize)
	}
	if stOff := uint64(ispASCStatus); ispSize == 0 || stOff+4 <= ispSize {
		if v, ok := read32Safe(bus, ispBase+stOff); ok {
			f.ISP.ASCStatus = v
			f.ISP.HaveStatus = true
		} else {
			say("isp: status %#x faulted\n", ispBase+stOff)
		}
	}
	pmgr.SetMode(bus, pmgrBase+ispPMGRT6000, pmgr.PSPwrgate)
	say("isp: version %#x rvbar %#x status %#x\n", ver, f.ISP.RVBAR, f.ISP.ASCStatus)

	if ver != ispVerT6000 {
		say("isp: unexpected version %#x\n", ver)
		return
	}
	fw := kboot.LookupFirmware(f.IBoot2)
	var heapTop uint64
	switch fw.Name {
	case "12.3":
		heapTop = 0xe00000
	case "13.5", "13.6.1":
		heapTop = 0xf00000
	default:
		say("isp: unsupported firmware %q\n", fw.Name)
		return
	}
	last := f.ISP.Segments[len(f.ISP.Segments)-1]
	heapIOVA := last.IOVA + uint64(last.Size)
	if heapTop <= heapIOVA {
		say("isp: bad heap range %#x..%#x\n", heapIOVA, heapTop)
		return
	}
	heapSize := heapTop - heapIOVA
	heapPhys := top.Alloc(heapSize, nil)
	f.ISP.HeapPhys = heapPhys
	f.ISP.HeapIOVA = heapIOVA
	f.ISP.HeapSize = heapSize
	say("isp: heap %#x..%#x (%#x @ %#x)\n", heapIOVA, heapTop, heapSize, heapPhys)
}

// read32Safe reads one register. A synchronous fault becomes a panic in
// this goroutine (arm64.FaultPanics); recover turns it into ok false so
// the handoff can continue.
func read32Safe(bus mmio.Regs, addr uint64) (v uint32, ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	return bus.Read32(addr), true
}

// read64Split reads a 64-bit register as two 32-bit loads. A single
// atomic.LoadUint64 is LDAR, and that access is what faulted the ISP
// reset vector.
func read64Split(bus mmio.Regs, addr uint64) (uint64, bool) {
	lo, ok := read32Safe(bus, addr)
	if !ok {
		return 0, false
	}
	hi, ok := read32Safe(bus, addr+4)
	if !ok {
		return 0, false
	}
	return uint64(lo) | uint64(hi)<<32, true
}

// initSEPManifests copies the SEP local-policy (lpol) and iBoot (ibot)
// manifests from physical memory referenced by /chosen/boot-object-manifests
// (m1n1 dt_set_sep).
func initSEPManifests(pl *platform, f *kboot.Facts) {
	man := pl.tree.Find("/chosen/boot-object-manifests")
	if man == nil {
		return
	}
	const maxManifest = 256 << 10
	readManifest := func(prop string) []byte {
		u := adtx.U64s(man, prop)
		if len(u) < 2 || u[0] == 0 || u[1] == 0 || u[1] > maxManifest {
			return nil
		}
		if u[0] < goboot.DRAM_BASE || u[0]+u[1] < u[0] || u[0]+u[1] > pl.ramEnd {
			return nil
		}
		for _, c := range pl.carveouts {
			if u[0] < c.Base+c.Size && u[0]+u[1] > c.Base {
				return nil
			}
		}
		return append([]byte(nil), goboot.Phys(u[0], u[1])...)
	}
	f.SEP.LocalPolicy = readManifest("lpol")
	f.SEP.IBootManifest = readManifest("ibot")
	if len(f.SEP.LocalPolicy) > 0 || len(f.SEP.IBootManifest) > 0 {
		say("sep: manifests lpol=%d ibot=%d bytes\n", len(f.SEP.LocalPolicy), len(f.SEP.IBootManifest))
	}
}
