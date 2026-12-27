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
	for _, sub := range []string{"TM_TQ_EN=0x3000", "idle", "DART=attached", "task manager + submission ready"} {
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

func TestRequestValidate(t *testing.T) {
	valid := Request{QID: 0, NID: 7, TDCount: 1, TDSize: 256, BTSPIOVA: 0x1000_4000}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	for name, r := range map[string]Request{
		"neg qid":     {QID: -1, TDCount: 1, TDSize: 4, BTSPIOVA: 0x1000},
		"high qid":    {QID: tqCount, TDCount: 1, TDSize: 4, BTSPIOVA: 0x1000},
		"zero count":  {QID: 0, TDCount: 0, TDSize: 4, BTSPIOVA: 0x1000},
		"tiny tdsize": {QID: 0, TDCount: 1, TDSize: 2, BTSPIOVA: 0x1000},
		"odd tdsize":  {QID: 0, TDCount: 1, TDSize: 6, BTSPIOVA: 0x1000},
		"zero btsp":   {QID: 0, TDCount: 1, TDSize: 16, BTSPIOVA: 0},
	} {
		if err := r.Validate(); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}
}

func TestEnqueueAndPushWrites(t *testing.T) {
	for q := 0; q < tqCount; q++ {
		req := Request{QID: q, NID: 0x1a, TDCount: 3, TDSize: 0x100, BTSPIOVA: 0x1234_0000}
		for i := range req.BAR {
			req.BAR[i] = uint32(0x1000_0000 + i*0x4000)
		}
		eq, err := enqueueWrites(req)
		if err != nil {
			t.Fatalf("q%d enqueue: %v", q, err)
		}
		if len(eq) != 1+TileCount+3 {
			t.Fatalf("q%d enqueue len %d, want %d", q, len(eq), 1+TileCount+3)
		}
		for i, w := range eq {
			if w.off < tqBase || w.off+4 > engineWindow {
				t.Errorf("q%d write %d at %#x outside TQ window", q, i, w.off)
			}
		}
		base := uint64(tqBase + q*tqStride)
		if eq[0] != (regWrite{base + 0x000, 1}) {
			t.Errorf("q%d TQ_STATUS: %+v", q, eq[0])
		}
		if eq[1] != (regWrite{base + 0x020, 0x1000_0000}) {
			t.Errorf("q%d BAR0: %+v", q, eq[1])
		}
		if eq[TileCount] != (regWrite{base + 0x09c, uint32(0x1000_0000 + 31*0x4000)}) {
			t.Errorf("q%d BAR31: %+v", q, eq[TileCount])
		}
		wantSize := ((uint32(0x100) >> 2) - 1) << 16
		if eq[TileCount+1] != (regWrite{base + 0x130, wantSize}) {
			t.Errorf("q%d TQ_SIZE1: %+v", q, eq[TileCount+1])
		}
		if eq[TileCount+2] != (regWrite{base + 0x134, 0x1234_0000}) {
			t.Errorf("q%d TQ_ADDR1: %+v", q, eq[TileCount+2])
		}
		if eq[TileCount+3] != (regWrite{base + 0x0a0, (0x1a << 8) | 1}) {
			t.Errorf("q%d TQ_NID1: %+v", q, eq[TileCount+3])
		}

		pw := pushWrites(q, 0x1234_0000, wantSize, 3)
		wantPW := []regWrite{
			{0x20000, 0x1234_0000},
			{0x20004, wantSize | 3},
			{0x20008, tqPriority[q] | uint32(q<<8)},
		}
		if len(pw) != len(wantPW) {
			t.Fatalf("q%d push len %d", q, len(pw))
		}
		for i := range wantPW {
			if pw[i] != wantPW[i] {
				t.Errorf("q%d push[%d]: %+v want %+v", q, i, pw[i], wantPW[i])
			}
		}
	}
}

func TestMatchCompletionAndAbortCleanup(t *testing.T) {
	if !matchCompletionEvent(0x0507_0002, 7, 3) {
		t.Error("expected match for nid=7 tdCount=3")
	}
	if matchCompletionEvent(0x0507_0003, 7, 3) || matchCompletionEvent(0x0506_0002, 7, 3) || matchCompletionEvent(0x0507_0000, 7, 0) {
		t.Error("unexpected match for mismatched event")
	}
	cw := abortCleanupWrites(2, 0x1a01, 0x0b01)
	base := uint64(tqBase + 2*tqStride)
	want := []regWrite{
		{base + 0x0a0, 0x1a00},
		{base + 0x12c, 0x0b00},
		{base + 0x000, 0},
		{base + 0x010, tqPriority[2]},
	}
	if len(cw) != len(want) {
		t.Fatalf("cleanup len %d", len(cw))
	}
	for i := range want {
		if cw[i] != want[i] {
			t.Errorf("cleanup[%d]: %+v want %+v", i, cw[i], want[i])
		}
	}
}
