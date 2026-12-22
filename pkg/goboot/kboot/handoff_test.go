package kboot

import (
	"encoding/binary"
	"math"
	"testing"

	"godeep/kernel/adt"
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
