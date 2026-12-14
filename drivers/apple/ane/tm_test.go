package ane

import "testing"

// The numbers below are Aurora's ane_tm_enable sequence written out, so
// this test does not recompute them the way enableWrites does.

func TestEnableWrites(t *testing.T) {
	got := enableWrites(0x0000_2000)
	want := []regWrite{
		{0x2000c, 0x0000_3000},
		{0x21010, 0x1},
		{0x21158, 0x2},
		{0x212a0, 0x3},
		{0x213e8, 0x4},
		{0x21530, 0x5},
		{0x21678, 0x6},
		{0x217c0, 0x1e},
		{0x21908, 0x1f},
		{0x20068, 0x0400_0000},
		{0x20070, 0x6},
	}
	if len(got) != len(want) {
		t.Fatalf("len %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("write %d: engine+%#x <- %#x, want engine+%#x <- %#x",
				i, got[i].off, got[i].val, want[i].off, want[i].val)
		}
		if got[i].off < tmBase || got[i].off+4 > engineWindow {
			t.Errorf("write %d at %#x is outside the task manager", i, got[i].off)
		}
	}
}

func TestEnableWritesKeepsReadbackBits(t *testing.T) {
	// Bit 12 already set stays set. Extra bits in the readback stay too.
	got := enableWrites(0x00ff_30ff)
	if got[0].off != 0x2000c || got[0].val != 0x00ff_30ff {
		t.Fatalf("TM_TQ_EN: engine+%#x <- %#x", got[0].off, got[0].val)
	}
	// Bit 13 without bit 12 gains bit 12 and loses nothing.
	got = enableWrites(0x0000_20ff)
	if got[0].val != 0x0000_30ff {
		t.Fatalf("TM_TQ_EN readback %#x became %#x", uint32(0x0000_20ff), got[0].val)
	}
}

func TestPostEnableReads(t *testing.T) {
	got := postEnableReads()
	want := []regRead{
		{"TM_TQ_EN", 0x2000c},
		{"TM_STATUS", 0x20054},
		{"TM_ERROR1", 0x20058},
		{"TM_ERROR2", 0x2005c},
		{"TM_ERROR3", 0x20060},
	}
	if len(got) != len(want) {
		t.Fatalf("len %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("read %d: %s at %#x, want %s at %#x",
				i, got[i].name, got[i].off, want[i].name, want[i].off)
		}
		if got[i].off < tmBase || got[i].off+4 > engineWindow {
			t.Errorf("read %s at %#x is outside the task manager", got[i].name, got[i].off)
		}
	}
}
