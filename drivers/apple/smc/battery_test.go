package smc

import "testing"

func TestBatteryNumbers(t *testing.T) {
	for _, c := range [][3]int{{7062, 8694, 81}, {8800, 8694, 100}, {0, 8694, 0}, {7000, 0, 0}} {
		if got := health(c[0], c[1]); got != c[2] {
			t.Errorf("health(%d, %d) = %d, want %d", c[0], c[1], got, c[2])
		}
	}
	for v, want := range map[int]int{0: 100, 0x150: 80, 0x50: 80, 0x164: 100, 5: 100} {
		if got := fromCHLS(v); got != want {
			t.Errorf("CHLS %#x is %d, want %d", v, got, want)
		}
	}
}

func TestToCHLS(t *testing.T) {
	for p, want := range map[int]int{100: 0, 80: 0x150, 5: 0x10a} {
		if got := toCHLS(p); got != want {
			t.Errorf("%d%%: %#x, want %#x", p, got, want)
		}
		if p >= chlsMin && fromCHLS(toCHLS(p)) != p {
			t.Errorf("%d%% doesn't come back", p)
		}
	}
}

func TestBatteryWatts(t *testing.T) {
	if got := batteryWatts(12000, -1000); got != -12.0 {
		t.Errorf("batteryWatts(12000, -1000) = %v, want -12.0", got)
	}
	if got := batteryWatts(12500, 2000); got != 25.0 {
		t.Errorf("batteryWatts(12500, 2000) = %v, want 25.0", got)
	}
	if got := batteryWatts(0, -1000); got != 0 {
		t.Errorf("batteryWatts(0, -1000) = %v, want 0", got)
	}
}
