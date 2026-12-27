package iomfb

import "testing"

func TestEDRCeilingAndTarget(t *testing.T) {
	if got := EDRCeiling(0); got != 0 {
		t.Fatalf("EDRCeiling(0) = %d", got)
	}
	if got := EDRCeiling(1 << 16); got != 0 {
		t.Fatalf("EDRCeiling(1.0) = %d", got)
	}
	// 16.0x headroom (0x100000) -> 16000.
	if got := EDRCeiling(16 << 16); got != 16000 {
		t.Fatalf("EDRCeiling(16.0) = %d, want 16000", got)
	}
	// 3.5x headroom (3<<16 + 32768) -> 3500.
	if got := EDRCeiling(3<<16 + 32768); got != 3500 {
		t.Fatalf("EDRCeiling(3.5) = %d, want 3500", got)
	}
	if got := EDRTarget(1000, 200, 4000); got != 4000 {
		t.Fatalf("EDRTarget clamped = %d, want 4000", got)
	}
	if got := EDRTarget(500, 200, 4000); got != 2500 {
		t.Fatalf("EDRTarget = %d, want 2500", got)
	}
	if got := EDRTarget(100, 200, 4000); got != EDRUnity {
		t.Fatalf("EDRTarget below SDR = %d, want %d", got, EDRUnity)
	}
}

func TestEDRNextAndTimed(t *testing.T) {
	// Step up: 1000 * 1047 / 1000 + 1 = 1048.
	if got := EDRNext(1000, 2000, 200, 200); got != 1048 {
		t.Fatalf("step up = %d, want 1048", got)
	}
	// Drop down immediately.
	if got := EDRNext(2000, 1200, 200, 200); got != 1200 {
		t.Fatalf("drop = %d, want 1200", got)
	}
	// Hold panel level when SDR white dims.
	if got := EDRNext(1000, 3000, 400, 200); got != 2000 {
		t.Fatalf("sdr dim hold = %d, want 2000", got)
	}
	// Timed ramp up and down move monotonically toward target.
	up := EDRNextTimed(1000, 4000, 4000, 200, 200, EDRTickUs)
	if up <= 1000 || up >= 4000 {
		t.Fatalf("timed ramp up = %d", up)
	}
	down := EDRNextTimed(2000, 1000, 4000, 200, 200, EDRTickUs)
	if down >= 2000 || down <= 1000 {
		t.Fatalf("timed ramp down = %d", down)
	}
	// Over cap drops immediately.
	if got := EDRNextTimed(3000, 2000, 2500, 200, 200, EDRTickUs); got != 2500 {
		t.Fatalf("over cap = %d, want 2500", got)
	}
}

func TestProMotionAndVRR(t *testing.T) {
	nom120 := uint32(120 << 16)
	frac120 := uint32((120*1000<<16 + 500) / 1001)
	if !IsProMotionRate(nom120) || !IsProMotionRate(frac120) {
		t.Fatal("120 Hz and 119.88 Hz should be ProMotion")
	}
	if IsProMotionRate(60 << 16) {
		t.Fatal("60 Hz must not be ProMotion")
	}
	low, high, ok := RefreshRange(nom120, 0, 0, true)
	if !ok || low != 24<<16 || high != nom120 {
		t.Fatalf("ProMotion default range = %#x..%#x ok=%v", low, high, ok)
	}
	if _, _, ok := RefreshRange(60<<16, 0, 0, true); ok {
		t.Fatal("fixed 60 Hz should not get VRR range")
	}
	if !NeedsDeadline(nom120, false, true, false) || NeedsDeadline(60<<16, false, true, false) {
		t.Fatal("NeedsDeadline mismatch")
	}
	var f VRRFloor
	f.Arm(24<<16, 0, nom120)
	if f.Target(true) != 24<<16 || f.Target(false) != nom120 {
		t.Fatalf("VRRFloor targets: on=%#x off=%#x", f.Target(true), f.Target(false))
	}
	req := AdaptiveSyncReq(24 << 16)
	if len(req) != 40 || le.Uint32(req[0:]) != ParamAdaptiveSync || le.Uint32(req[4:]) != 24<<16 || le.Uint32(req[36:]) != 1 {
		t.Fatalf("AdaptiveSyncReq = % x", req)
	}
}
