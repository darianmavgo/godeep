package iomfb

import "testing"

func TestBacklightTables(t *testing.T) {
	if len(blPart1) != 127 || len(blPart2) != 64 {
		t.Fatalf("tables %d and %d entries, Asahi's have 127 and 64", len(blPart1), len(blPart2))
	}
	// The tables meet: part 1 ends where part12 starts, part12 ends where
	// part 2 starts.
	if blPart1[len(blPart1)-1] != blPart12[0] || blPart12[1] != blPart2[0] {
		t.Fatal("the tables don't join")
	}
}

func TestNitsToDAC(t *testing.T) {
	if got := NitsToDAC(0); got != 0 {
		t.Errorf("0 nits: %#x, want 0", got)
	}
	if got, want := NitsToDAC(MinNits), uint32(0); got != want {
		t.Errorf("%d nits: %#x, want %#x", MinNits, got, want)
	}
	if got, want := NitsToDAC(maxPart1), 16*blPart1[len(blPart1)-1]; got != want {
		t.Errorf("99 nits: %#x, want %#x", got, want)
	}
	if got, want := NitsToDAC(minPart2), 16*blPart2[0]; got != want {
		t.Errorf("103 nits: %#x, want %#x", got, want)
	}
	if NitsToDAC(10000) != NitsToDAC(MaxNits) {
		t.Error("not clamped at MaxNits")
	}
	// Brighter never gives a smaller value.
	prev := NitsToDAC(MinNits)
	for n := MinNits + 1; n <= MaxNits; n++ {
		d := NitsToDAC(n)
		if d < prev {
			t.Fatalf("%d nits: %#x, below %d nits' %#x", n, d, n-1, prev)
		}
		prev = d
	}
	// 140 nits (what the firmware reported on the Mac) is inside part 2.
	if d := NitsToDAC(140); d <= 16*blPart2[0] || d >= 16*blPart2[len(blPart2)-1] {
		t.Errorf("140 nits: %#x outside part 2", d)
	}
}

func TestSwapSubmitReqMinBrightness(t *testing.T) {
	// Without SetBrightness and with Brightness==0, backlight fields stay zero.
	plain := SwapSubmitReq(Swap{})
	if le.Uint64(plain[swBLUnk:]) != 0 || plain[swBLPower] != 0 {
		t.Fatalf("plain swap unexpectedly set backlight: unk=%d power=%#x", le.Uint64(plain[swBLUnk:]), plain[swBLPower])
	}
	// With SetBrightness=true and Brightness=NitsToDAC(0)==0, backlight fields
	// MUST be encoded so DCP actually drops the backlight to minimum.
	minReq := SwapSubmitReq(Swap{Brightness: NitsToDAC(0), SetBrightness: true})
	if le.Uint64(minReq[swBLUnk:]) != 1 || le.Uint32(minReq[swBLValue:]) != 0 || minReq[swBLPower] != 0x40 {
		t.Fatalf("min brightness swap not encoded: unk=%d val=%#x power=%#x",
			le.Uint64(minReq[swBLUnk:]), le.Uint32(minReq[swBLValue:]), minReq[swBLPower])
	}
}
