package audio

import "testing"

func TestVolumeOps(t *testing.T) {
	o := volumeOps(HeadphoneVolume) // -20 dB: 9 bits, two's complement
	if o[1].val != 0xd8 || o[2].val != 1 || o[3].val != 0xd8 || o[4].val != 1 {
		t.Errorf("%+v", o)
	}
	if o := volumeOps(4); o[1].val != 4 || o[2].val != 0 {
		t.Errorf("+2 dB: %+v", o)
	}
}

func TestTip(t *testing.T) {
	for s, want := range map[byte][2]bool{0x0c: {true, true}, 0x0f: {true, true}, 0x03: {false, true}, 0x04: {false, false}, 0x08: {false, false}} {
		if in, ok := tip(s); in != want[0] || ok != want[1] {
			t.Errorf("status %#x: %v %v", s, in, ok)
		}
	}
}

func TestClockOps(t *testing.T) {
	for _, o := range clockOps() {
		if o.reg == csFsync2 && o.val != 0x80 || o.reg == csPLL1 && o.mask == 6 && o.val != 6 {
			t.Errorf("%+v", o)
		}
	}
	for _, o := range append(setupOps(), clockOps()...) {
		if o.val&^o.mask != 0 {
			t.Errorf("register %#x: value %#x outside mask %#x", o.reg, o.val, o.mask)
		}
	}
}
