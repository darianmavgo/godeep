package nvram

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func emptyNVRAM(banks int) []byte {
	raw := make([]byte, PartitionSize*banks)
	for i := range raw {
		raw[i] = 0xFF
	}
	copy(raw[0:4], storeSignature)
	binary.LittleEndian.PutUint32(raw[4:8], PartitionSize)
	binary.LittleEndian.PutUint32(raw[8:12], 1)
	raw[12] = 0xFE
	raw[13] = 0x5A
	raw[14] = storeVersion
	raw[15] = 0x00
	binary.LittleEndian.PutUint32(raw[16:20], 0x4000)
	binary.LittleEndian.PutUint32(raw[20:24], 0xC000)
	return raw
}

// applyNORSim simulates NOR flash bit-AND semantics (1->0 without erase, 0xFF on erase).
func applyNORSim(raw []byte, p WritePlan) {
	if p.NeedErase {
		for i := range p.Data {
			raw[int(p.Offset)+i] = 0xFF
		}
	}
	for i, b := range p.Data {
		raw[int(p.Offset)+i] &= b
	}
}

func TestParseSetUpdateNoErase(t *testing.T) {
	raw := emptyNVRAM(2)
	s, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	val1 := []byte("EF57347C-0000-AA11-AA11-00306543ECAC:11223344-5566-7788-99AA-BBCCDDEEFF00:AABBCCDD-EEFF-0011-2233-445566778899")
	s.Set(AltBootVolumeKey, val1, VarSystem)
	plan, err := s.PlanWrite()
	if err != nil {
		t.Fatalf("PlanWrite 1: %v", err)
	}
	if plan.NeedErase || plan.Offset != 0 {
		t.Fatalf("plan 1: offset=%#x erase=%v, want 0, false", plan.Offset, plan.NeedErase)
	}
	applyNORSim(raw, plan)

	s2, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse 2: %v", err)
	}
	got, ok := s2.Get(AltBootVolumeKey, VarSystem)
	if !ok || !bytes.Equal(got, val1) {
		t.Fatalf("Get 1 = %q (%v), want %q", got, ok, val1)
	}

	// Updating the variable must invalidate old state (1->0) and append without erase.
	val2 := []byte("EF57347C-0000-AA11-AA11-00306543ECAC:AAAAAAAA-BBBB-CCCC-DDDD-EEEEEEEEEEEE:11111111-2222-3333-4444-555555555555")
	s2.Set(AltBootVolumeKey, val2, VarSystem)
	plan2, err := s2.PlanWrite()
	if err != nil {
		t.Fatalf("PlanWrite 2: %v", err)
	}
	if plan2.NeedErase || plan2.Offset != 0 {
		t.Fatalf("plan 2: offset=%#x erase=%v, want 0, false", plan2.Offset, plan2.NeedErase)
	}
	applyNORSim(raw, plan2)

	s3, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse 3: %v", err)
	}
	got2, ok := s3.Get(AltBootVolumeKey, VarSystem)
	if !ok || !bytes.Equal(got2, val2) {
		t.Fatalf("Get 2 = %q (%v), want %q", got2, ok, val2)
	}
}

func TestRolloverNextBank(t *testing.T) {
	raw := emptyNVRAM(2)
	copy(raw[PartitionSize:PartitionSize+7], "garbage")
	s, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	s.Set("sys-big", bytes.Repeat([]byte("A"), 8192), VarSystem)
	s.Set("com-big", bytes.Repeat([]byte("B"), 24576), VarCommon)
	p1, err := s.PlanWrite()
	if err != nil {
		t.Fatalf("PlanWrite 1: %v", err)
	}
	if p1.NeedErase || p1.Offset != 0 {
		t.Fatalf("p1 = %+v", p1)
	}
	applyNORSim(raw, p1)

	s2, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse 2: %v", err)
	}
	// Updating both exceeds 64 KiB -> must roll over to bank 1 with erase and gen 2.
	wantSys := bytes.Repeat([]byte("C"), 9000)
	wantCom := bytes.Repeat([]byte("D"), 25000)
	s2.Set("sys-big", wantSys, VarSystem)
	s2.Set("com-big", wantCom, VarCommon)
	p2, err := s2.PlanWrite()
	if err != nil {
		t.Fatalf("PlanWrite 2: %v", err)
	}
	if !p2.NeedErase || p2.Offset != PartitionSize {
		t.Fatalf("p2: offset=%#x erase=%v, want %#x, true", p2.Offset, p2.NeedErase, PartitionSize)
	}
	applyNORSim(raw, p2)

	s3, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse 3: %v", err)
	}
	idx, gen := s3.ActiveBank()
	if idx != 1 || gen != 2 {
		t.Fatalf("ActiveBank = (%d, %d), want (1, 2)", idx, gen)
	}
	if got, ok := s3.Get("sys-big", VarSystem); !ok || !bytes.Equal(got, wantSys) {
		t.Fatalf("sys-big mismatch (ok=%v len=%d)", ok, len(got))
	}
	if got, ok := s3.Get("com-big", VarCommon); !ok || !bytes.Equal(got, wantCom) {
		t.Fatalf("com-big mismatch (ok=%v len=%d)", ok, len(got))
	}
}

func TestFormatBootVolume(t *testing.T) {
	// APFS type GUID 7C3457EF-0000-11AA-AA11-00306543ECAC swaps to EF57347C-0000-AA11-AA11-00306543ECAC.
	swapped, err := SwapGPTGUID("7C3457EF-0000-11AA-AA11-00306543ECAC")
	if err != nil {
		t.Fatalf("SwapGPTGUID: %v", err)
	}
	if swapped != apfsGPTTypeRawBE {
		t.Fatalf("SwapGPTGUID(APFS) = %s, want %s", swapped, apfsGPTTypeRawBE)
	}
	got, err := FormatBootVolume("01020304-0506-0708-090A-0B0C0D0E0F10", "AABBCCDD-EEFF-0011-2233-445566778899")
	if err != nil {
		t.Fatalf("FormatBootVolume: %v", err)
	}
	want := "EF57347C-0000-AA11-AA11-00306543ECAC:04030201-0605-0807-090A-0B0C0D0E0F10:AABBCCDD-EEFF-0011-2233-445566778899"
	if got != want {
		t.Fatalf("FormatBootVolume = %s, want %s", got, want)
	}
}
