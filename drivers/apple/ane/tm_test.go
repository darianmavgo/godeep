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

func TestCheckTaskManager(t *testing.T) {
	note, err := checkTaskManager(0x3000, tmIdle, 0, 0, 0, true, "")
	if err != nil {
		t.Fatalf("healthy idle failed: %v (%s)", err, note)
	}
	for _, sub := range []string{"TM_TQ_EN=0x3000", "idle", "DART=attached", "task submission not yet implemented"} {
		if !contains(note, sub) {
			t.Errorf("healthy idle note %q missing %q", note, sub)
		}
	}
	// Real t6000 hardware returns TM_IS_FINE (0x22222222 / 0x22222222 / 0x2222).
	note, err = checkTaskManager(0x3000, tmIdle, tmIsFine, tmIsFine, tmIsFine3, true, "")
	if err != nil || !contains(note, "TM_IS_FINE") {
		t.Fatalf("TM_IS_FINE failed: err=%v note=%q", err, note)
	}
	note, err = checkTaskManager(0x3000, 0, 0, 0, 0, true, "")
	if err != nil || contains(note, "(idle)") {
		t.Fatalf("healthy non-idle: err=%v note=%q", err, note)
	}
	if _, err := checkTaskManager(0x2000, tmIdle, 0, 0, 0, true, ""); err == nil || !contains(err.Error(), "bit 12") {
		t.Errorf("bit 12 clear: got %v", err)
	}
	for i, errs := range [][3]uint32{{1, 0, 0}, {0, 2, 0}, {0, 0, 4}} {
		if _, err := checkTaskManager(0x3000, tmIdle, errs[0], errs[1], errs[2], true, ""); err == nil || !contains(err.Error(), "error latch") {
			t.Errorf("err latch %d (%v): got %v", i+1, errs, err)
		}
	}
	if note, err := checkTaskManager(0x3000, tmIdle, 0, 0, 0, false, ""); err == nil || !contains(err.Error(), "DART not attached") || !contains(note, "DART=none") {
		t.Errorf("no dart: note=%q err=%v", note, err)
	}
	if note, err := checkTaskManager(0x3000, tmIdle, 0, 0, 0, true, "stream 0 page fault"); err == nil || !contains(err.Error(), "stream 0 page fault") || !contains(note, "fault: stream 0 page fault") {
		t.Errorf("dart fault: note=%q err=%v", note, err)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexStr(s, sub) >= 0)
}

func indexStr(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
