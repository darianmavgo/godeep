package pcie

import (
	"encoding/binary"
	"testing"
)

func TestParseLocalTunables(t *testing.T) {
	var raw []byte
	put := func(off, size uint32, mask, val uint64) {
		var b [24]byte
		binary.LittleEndian.PutUint32(b[0:], off)
		binary.LittleEndian.PutUint32(b[4:], size)
		binary.LittleEndian.PutUint64(b[8:], mask)
		binary.LittleEndian.PutUint64(b[16:], val)
		raw = append(raw, b[:]...)
	}
	put(0x10, 4, 0xff, 0x12)
	put(0x20, 8, 0xffff_ffff_0000_0000, 0xabc)
	got, err := parseLocalTunables(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Off != 0x10 || got[0].Size != 4 || got[0].Mask != 0xff || got[0].Value != 0x12 {
		t.Fatalf("record 0: %+v", got[0])
	}
	if got[1].Size != 8 || got[1].Mask != 0xffff_ffff_0000_0000 || got[1].Value != 0xabc {
		t.Fatalf("record 1: %+v", got[1])
	}
	if _, err := parseLocalTunables(raw[:10]); err == nil {
		t.Fatal("short blob accepted")
	}
	bad := append([]byte(nil), raw[:24]...)
	binary.LittleEndian.PutUint32(bad[4:], 3)
	if _, err := parseLocalTunables(bad); err == nil {
		t.Fatal("size 3 accepted")
	}
}

func TestRMWMatchesM1N1(t *testing.T) {
	// maskN ORs value in full. Bits of value outside the mask stay set.
	if got := rmw(0, 0x0f, 0x30); got != 0x30 {
		t.Fatalf("rmw = %#x, want 0x30", got)
	}
	if got := rmw(0xff, 0x0f, 0x12); got != 0xf2 {
		t.Fatalf("rmw = %#x, want 0xf2", got)
	}
}

func TestFuseFieldT6000(t *testing.T) {
	// pcie_fuse_bits_t6000 row {0x0048, 0x522c, 26, 16, 5}: five bits at
	// source bit 26 land at destination bit 16.
	src := uint32(0x1a) << 26
	clear, set := fuseField(src, 26, 16, 5)
	if clear != 0x1f<<16 || set != 0x1a<<16 {
		t.Fatalf("clear %#x set %#x", clear, set)
	}
	// The following row takes bits 29:30 of the same register to bit 9.
	// 0x1a << 26 has both of those bits set, so the field is 0b11.
	clear, set = fuseField(src, 29, 9, 2)
	if clear != 0x3<<9 || set != 0x3<<9 {
		t.Fatalf("second field clear %#x set %#x", clear, set)
	}
	if len(t6000Fuses) != 11 {
		t.Fatalf("%d fuse rows, m1n1 has 11", len(t6000Fuses))
	}
}

func TestBringupRejectsMissingPLL(t *testing.T) {
	b := &T6000{PHY: 1, PHYIP: 2, Fuse: 3}
	if err := b.validate(); err == nil {
		t.Fatal("missing pll and auspma accepted")
	}
	rec := func() []byte {
		var raw [24]byte
		binary.LittleEndian.PutUint32(raw[4:], 4)
		return append([]byte(nil), raw[:]...)
	}
	b.PLL, b.AUSPMA = rec(), rec()
	if err := b.validate(); err != nil {
		t.Fatal(err)
	}
	b.PLL = []byte{1, 2, 3}
	if err := b.validate(); err == nil {
		t.Fatal("truncated pll accepted")
	}
}
