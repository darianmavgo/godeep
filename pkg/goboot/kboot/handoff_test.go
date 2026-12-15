package kboot

import (
	"encoding/binary"
	"image"
	"math"
	"testing"

	"godeep/drivers/apple/acio"
	"godeep/drivers/apple/agx"
	"godeep/drivers/apple/dcp"
	"godeep/drivers/apple/isp"
	"godeep/drivers/apple/sio"
	"godeep/kernel/adt"
	"godeep/kernel/fdt"
)

func TestFirmwareLookupAndCompat(t *testing.T) {
	fw := LookupFirmware("iBoot-8422.141.2")
	if !fw.Known() || fw.Name != "13.5" || len(fw.Num) != 3 || fw.Num[0] != 13 || fw.Num[1] != 5 || fw.Num[2] != 0 {
		t.Fatalf("13.5 = %+v", fw)
	}
	if c := fw.GPUCompat(); c.Name != "13.5" {
		t.Fatalf("GPUCompat = %+v", c)
	}
	fw136 := LookupFirmware("iBoot-8422.141.2.700.1")
	if fw136.DCPCompat().Name != "13.5" || fw136.ISPCompat().Name != "13.5" || fw136.GPUCompat().Name != "13.5" {
		t.Fatalf("13.6.1 compat mismatch: dcp=%+v isp=%+v gpu=%+v", fw136.DCPCompat(), fw136.ISPCompat(), fw136.GPUCompat())
	}
	unk := LookupFirmware("iBoot-unknown")
	if unk.Known() || unk.Name != "iBoot-unknown" {
		t.Fatalf("unknown = %+v", unk)
	}
}

func TestTopAllocator(t *testing.T) {
	memSize := uint64(0x1_0000_0000)
	top := &TopAllocator{PhysBase: 0x100_0000_0000, MemSize: &memSize}
	a1 := top.Alloc(0x4000, nil)
	if a1 != 0x100_ffff_c000 || memSize != 0xffff_8000 {
		t.Fatalf("first alloc: addr=%#x memSize=%#x", a1, memSize)
	}
	a2 := top.Alloc(0x8000, nil)
	if a2 != 0x100_ffff_4000 || memSize != 0xffff_0000 {
		t.Fatalf("second alloc: addr=%#x memSize=%#x", a2, memSize)
	}
}

func TestUSB4UUIDAndDROM(t *testing.T) {
	u := USB4RouterUUID(0x0123456789abcdef, 0x6000)
	if u>>48 != 0x05ac || u&0xf != 0 {
		t.Fatalf("router UUID format wrong: %#016x", u)
	}
	// Minimal valid USB4 DROM header (16 bytes: CRC8 + 8-byte UUID + rev + len + CRC32).
	raw := make([]byte, 21)
	raw[13] = 2 // DROM rev 2
	raw[14] = 21
	patched := PatchUSB4DROM(raw, u|2)
	if len(patched) != len(raw) {
		t.Fatalf("patched len = %d", len(patched))
	}
	if binary.LittleEndian.Uint64(patched[1:9]) != (u | 2) {
		t.Fatalf("patched UUID = %#x, want %#x", binary.LittleEndian.Uint64(patched[1:9]), u|2)
	}
	if patched[0] != CRC8(patched[1:9]) {
		t.Fatalf("CRC8 mismatch: got %#x want %#x", patched[0], CRC8(patched[1:9]))
	}
}

func TestBuildSIOFWData(t *testing.T) {
	le := binary.LittleEndian
	makeKeyed := func(key string, payload []byte) []byte {
		b := make([]byte, 4+len(payload))
		le.PutUint32(b[0:], sioFourCC(key))
		copy(b[4:], payload)
		return b
	}
	sioNode := &adt.Node{
		Props: []adt.Prop{
			{Name: "name", Value: append([]byte("sio"), 0)},
			{Name: "asio-ascwrap-tunables", Value: make([]byte, 64)},
			{Name: "map-range", Value: makeKeyed("MISC", make([]byte, 16))},
			{Name: "dmashim", Value: makeKeyed("SSPI", make([]byte, 32))},
			{Name: "device-type", Value: makeKeyed("dSPI", make([]byte, 8))},
		},
	}
	memSize := uint64(0x1000_0000)
	var written int
	top := &TopAllocator{
		PhysBase: 0x100_0000_0000,
		MemSize:  &memSize,
		Write:    func(phys uint64, data []byte) { written += len(data) },
	}
	maps, params, err := BuildSIOFWData(sioNode, top)
	if err != nil {
		t.Fatal(err)
	}
	if len(maps) < 3 || len(params) != 14 {
		t.Fatalf("maps=%d params=%d", len(maps), len(params))
	}
	if maps[0].IOVA != 0x30000 {
		t.Fatalf("first IOVA = %#x, want 0x30000", maps[0].IOVA)
	}
	if written == 0 || memSize >= 0x1000_0000 {
		t.Fatalf("expected top allocator writes: written=%d memSize=%#x", written, memSize)
	}
}

func TestGPUPowerAndFuses(t *testing.T) {
	cores := DecodeGPUCoreCountsT6000(0xffff, 2)
	if cores[0] != 8 || cores[1] != 8 {
		t.Fatalf("cores = %v", cores)
	}
	coreLeak := []float32{200, 210}
	sramLeak := []float32{50, 52}
	AdjustGPULeakage(coreLeak, cores, 8, 0.0825)
	AdjustGPULeakage(sramLeak, cores, 8, 0.2247)
	if math.Abs(float64(coreLeak[0]-200)) > 0.01 {
		t.Fatalf("full-core leak changed: %v", coreLeak)
	}
	core := []GPUPerfState{
		{0, 0}, {389_000_000, 600}, {1_296_000_000, 900},
		{0, 0}, {389_000_000, 600}, {1_296_000_000, 900},
	}
	sram := []GPUPerfState{
		{0, 0}, {389_000_000, 790}, {1_296_000_000, 900},
		{0, 0}, {389_000_000, 790}, {1_296_000_000, 900},
	}
	pwr, err := CalcGPUPowerT6000(3, 2, core, sram, cores, coreLeak, sramLeak)
	if err != nil {
		t.Fatal(err)
	}
	if pwr[0] != 0 || pwr[1] == 0 || pwr[2] <= pwr[1] {
		t.Fatalf("unexpected power curve: %v", pwr)
	}
}

// TestPrepareFullHandoffDrivers verifies that Prepare populates a real j316s
// DTB (stripped of m1n1's runtime properties) so godeep's real FDT parsers for
// DCP, AGX GPU, SIO, ISP, and ACIO all succeed cleanly.
func TestPrepareFullHandoffDrivers(t *testing.T) {
	b := real(t)
	root, err := fdt.Parse(b)
	if err != nil {
		t.Fatal(err)
	}

	// Capture existing valid DROM from j316s-linux.dtb so ACIO's DROM parser
	// validates a real Apple DROM structure patched by PatchUSB4DROM.
	var realDROM []byte
	if cio0 := root.Find("/soc/cio@701ac0000"); cio0 != nil {
		for _, ch := range cio0.Children {
			if ch.Compatible("apple,t8103-usb4-nhi") {
				realDROM = append([]byte(nil), ch.Props["apple,thunderbolt-drom"]...)
				delete(ch.Props, "apple,thunderbolt-drom")
				delete(ch.Props, "apple,tunable-nhi")
			}
		}
		delete(cio0.Props, "apple,tunable-rc")
	}

	// Strip m1n1-filled properties from dcp, disp0, piodma, gpu, sio, isp, and
	// /reserved-memory so Prepare has to rebuild every single one from scratch.
	for _, a := range []string{"dcp", "disp0", "disp0_piodma", "disp0-piodma", "sio"} {
		if n := alias(root, a); n != nil {
			delete(n.Props, "memory-region")
			delete(n.Props, "memory-region-names")
			delete(n.Props, "apple,firmware-version")
			delete(n.Props, "apple,firmware-compat")
			delete(n.Props, "apple,sio-firmware-params")
		}
	}
	gpuNode := alias(root, "gpu")
	if gpuNode == nil {
		t.Fatal("no gpu alias in j316s-linux.dtb")
	}
	delete(gpuNode.Props, "apple,firmware-version")
	delete(gpuNode.Props, "apple,firmware-compat")
	delete(gpuNode.Props, "apple,firmware-abi")
	delete(gpuNode.Props, "apple,core-leak-coef")
	delete(gpuNode.Props, "apple,sram-leak-coef")

	opps := root.ByPhandle(gpuNode.U32s("operating-points-v2")[0])
	nOpps := len(opps.Children)

	rm := root.Find("/reserved-memory")
	// Keep existing GPU/ISP placeholder phandles, reset their regs to 0 as in unpatched board.dtb.
	var keep []*fdt.Node
	for _, c := range rm.Children {
		switch {
		case c.Name == "uat-handoff" || c.Name == "uat-handoff@10" ||
			c.Name == "uat-pagetables" || c.Name == "uat-pagetables@20" ||
			c.Name == "uat-ttbs" || c.Name == "uat-ttbs@30":
			c.Props["reg"] = u64be(0x10, 0)
			c.Props["status"] = str("disabled")
			keep = append(keep, c)
		case c.Name == "hw-cal-a" || c.Name == "hw-cal-b" || c.Name == "globals":
			delete(c.Props, "reg")
			c.Props["status"] = str("disabled")
			keep = append(keep, c)
		case c.Name == "isp-heap" || c.Name == "isp-heap@0":
			c.Props["reg"] = u64be(0, 0)
			delete(c.Props, "iommu-addresses")
			keep = append(keep, c)
		}
	}
	rm.Children = keep

	// Strip non-heap memory-regions from ISP so Prepare adds asc-firmware + isp-heap mapping.
	if ispNode := alias(root, "isp"); ispNode != nil {
		if heap := findReservedMem(rm, "isp-heap"); heap != nil {
			ispNode.Props["memory-region"] = u32be(heap.Phandle())
			ispNode.Props["memory-region-names"] = str("heap")
		}
	}

	stripped := Encode(root, nil)
	f := facts(t, root)
	f.IBoot2 = "iBoot-8422.141.2" // macOS 13.5
	f.OSFW = "13.5"

	// Populate DCP carveouts + VRAM + DART lookup map.
	f.Carveouts = map[string]CarveoutRegion{
		"region-id-50":  {Base: 0x103_e000_0000, Size: 0x40000},
		"region-id-57":  {Base: 0x103_e010_0000, Size: 0x4000},
		"region-id-94":  {Base: 0x103_e020_0000, Size: 0x4000},
		"region-id-95":  {Base: 0x103_e030_0000, Size: 0x4000},
		"region-id-157": {Base: 0x103_e040_0000, Size: 0x4000},
	}
	f.VRAM = CarveoutRegion{Base: 0x103_e2f0_0000, Size: 0x200_0000}
	f.DARTLookup = func(dartBase uint64, stream uint32, dartType string, paddr, size uint64) (uint64, bool) {
		return (paddr - 0x103_e000_0000) + 0x0100_0000, true
	}

	// Populate GPU facts (2 clusters, nOpps states).
	corePS := make([]GPUPerfState, nOpps*2)
	sramPS := make([]GPUPerfState, nOpps*2)
	for c := 0; c < 2; c++ {
		for i := 1; i < nOpps; i++ {
			corePS[c*nOpps+i] = GPUPerfState{Freq: uint32(300_000_000 + i*100_000_000), Volt: uint32(600 + i*40)}
			sramPS[c*nOpps+i] = GPUPerfState{Freq: uint32(300_000_000 + i*100_000_000), Volt: uint32(790 + i*20)}
		}
	}
	f.GPU = GPUFacts{
		PerfStateCount:      uint32(nOpps),
		PerfStateTableCount: 2,
		PerfStates:          corePS,
		PerfStatesSRAM:      sramPS,
		CoreCount:           []uint32{8, 8},
		CoreLeak:            []float32{180, 185},
		SRAMLeak:            []float32{48, 50},
		Handoff:             Range{Base: 0x103_e500_0000, Size: 0x4000},
		PageTables:          Range{Base: 0x103_e510_0000, Size: 0x100_0000},
		TTBs:                Range{Base: 0x103_e610_0000, Size: 0x4000},
	}

	// Populate SIO facts.
	f.SIO = []SIOFacts{{
		Alias: "sio",
		Segments: []Segment{
			{Phys: 0x103_e700_0000, Remap: 0x0, Size: 0x10000, Name: "TEXT"},
		},
		Data: []SIOMapping{
			{Phys: 0x103_d000_0000, IOVA: 0x30000, Size: 0x4000},
		},
		Params: []SIOParam{
			{Key: 0x001e, Value: 0x30},
			{Key: 0x001f, Value: 64},
		},
	}}

	// Populate ISP facts.
	f.ISP = ISPFacts{
		Segments: []Segment{
			{Phys: 0x103_e800_0000, IOVA: 0x0, Size: 0x400000},
		},
		HeapPhys:   0x103_c000_0000,
		HeapIOVA:   0x400000,
		HeapSize:   0xb00000,
		RVBAR:      0x10000c4c000,
		HaveRVBAR:  true,
		ASCStatus:  0x3,
		HaveStatus: true,
	}

	// Populate ACIO facts for cio@701ac0000.
	uuid := USB4RouterUUID(0x1122334455667788, 0x6000)
	f.ACIO = []ACIOFacts{{
		Port:        0,
		RegBase:     0x7_01ac_0000,
		RCTunables:  []Tunable{{Off: 0x4, Mask: 0xff, Val: 0x1}},
		NHITunables: []Tunable{{Off: 0x4000, Mask: 0xff, Val: 0x2}},
		DROM:        PatchUSB4DROM(realDROM, uuid),
	}}

	res, err := Prepare(stripped, f)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	out, err := fdt.Parse(res.DTB)
	if err != nil {
		t.Fatalf("Parse prepared DTB: %v", err)
	}

	// 1. DCP driver FDT parser.
	dcpCfg, err := dcp.ConfigFromFDT(alias(out, "dcp"), image.Pt(3456, 2234))
	if err != nil {
		t.Fatalf("dcp.ConfigFromFDT: %v", err)
	}
	if dcpCfg.Firmware != "13.5.0" || dcpCfg.Compat != "13.5.0" || len(dcpCfg.Fixed) < 6 || dcpCfg.Boot.Phys != f.VRAM.Base || dcpCfg.Boot.Bus == 0 {
		t.Fatalf("dcp cfg incomplete: fw=%q compat=%q fixed=%d boot=%+v", dcpCfg.Firmware, dcpCfg.Compat, len(dcpCfg.Fixed), dcpCfg.Boot)
	}

	// 2. AGX GPU driver FDT parser.
	agxCfg, err := agx.ConfigFromFDT(alias(out, "gpu"))
	if err != nil {
		t.Fatalf("agx.ConfigFromFDT: %v", err)
	}
	if agxCfg.Handoff.Base != f.GPU.Handoff.Base || agxCfg.Firmware != [3]uint32{13, 5, 0} || agxCfg.Compat != [3]uint32{13, 5, 0} {
		t.Fatalf("agx cfg mismatch: handoff=%+v fw=%v compat=%v", agxCfg.Handoff, agxCfg.Firmware, agxCfg.Compat)
	}

	// 3. SIO driver FDT parser.
	sioCfg, err := sio.ConfigFromFDT(alias(out, "sio"))
	if err != nil {
		t.Fatalf("sio.ConfigFromFDT: %v", err)
	}
	if len(sioCfg.Firmware) != 2 || len(sioCfg.Params) != 2 {
		t.Fatalf("sio cfg mismatch: fw=%d params=%d", len(sioCfg.Firmware), len(sioCfg.Params))
	}

	// 4. ISP driver FDT parser.
	if ispNode := alias(out, "isp"); ispNode != nil {
		ispCfg, err := isp.ConfigFromFDT(ispNode)
		if err != nil {
			t.Fatalf("isp.ConfigFromFDT: %v", err)
		}
		if ispCfg.HeapTop != 0xf00000 || len(ispCfg.Fixed) != 2 || !ispCfg.HasRVBAR || ispCfg.RVBAR != 0x10000c4c000 || !ispCfg.HasHandoffStatus || ispCfg.HandoffStatus != 0x3 {
			t.Fatalf("isp cfg mismatch: heapTop=%#x fixed=%d rvbar=%#x has=%v status=%#x hasStatus=%v", ispCfg.HeapTop, len(ispCfg.Fixed), ispCfg.RVBAR, ispCfg.HasRVBAR, ispCfg.HandoffStatus, ispCfg.HasHandoffStatus)
		}
	}

	// 5. ACIO driver FDT parser.
	if cio0 := out.Find("/soc/cio@701ac0000"); cio0 != nil {
		acioCfg, err := acio.ConfigFromFDT(cio0)
		if err != nil {
			t.Fatalf("acio.ConfigFromFDT: %v", err)
		}
		if len(acioCfg.RCTunables) != 1 || len(acioCfg.NHITunables) != 1 || len(acioCfg.DROM) == 0 {
			t.Fatalf("acio cfg mismatch: rc=%d nhi=%d drom=%d", len(acioCfg.RCTunables), len(acioCfg.NHITunables), len(acioCfg.DROM))
		}
	}

	t.Logf("notes: %q", res.Notes)
}
