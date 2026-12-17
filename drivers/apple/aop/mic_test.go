package aop

import (
	"math"
	"testing"
)

// Sizes and places of fields as the packed structures in aop_audio.rs have
// them (its static_asserts).
func TestMicMessages(t *testing.T) {
	a := attachDevice("pdm0")
	if len(a) != 48 || le.Uint32(a[8:]) != callAttach || le.Uint64(a[32:]) != 0x2c || le.Uint32(a[40:]) != 0x70646d30 {
		t.Errorf("attach: %d bytes: % x", len(a), a)
	}
	d := decimator()
	if len(d) != 16+120*4 || d[4] != 15 || d[5] != 5 || d[6] != 2 || le.Uint32(d[8:]) != 0x542c47 || le.Uint32(d[16:]) != 0x388 {
		t.Errorf("decimator: %d bytes: % x", len(d), d[:24])
	}
	p := pdmConfig()
	if len(p) != 34+len(d)+32+70 || le.Uint32(p[34:]) != 15 || le.Uint32(p[34+len(d)+4:]) != 20 || le.Uint32(p[34+len(d)+28:]) != 50 {
		t.Errorf("PDM configuration: %d bytes", len(p))
	}
	s := powerSetting(3, "pwrd", 1)
	if len(s) != 48 || le.Uint32(s[4:]) != 3 || le.Uint32(s[20:]) != 0x70777264 || le.Uint32(s[24:]) != 1 {
		t.Errorf("power: %d bytes: % x", len(s), s)
	}
	m := setDeviceProp("hpai", propPower, s)
	if len(m) != 52+48 || le.Uint32(m[32:]) != 48+0x30 || le.Uint32(m[40:]) != 0x68706169 || le.Uint32(m[44:]) != 202 || le.Uint32(m[48:]) != 48 {
		t.Errorf("property: %d bytes: % x", len(m), m[:52])
	}
}

// tunedTone is the peak of a tone on a constant part, in its second half,
// after a tuner that got it in blocks as the DMA gives them.
func tunedTone(hz, amp float64, gain float32, muted bool) (peak float64) {
	tu := newTuner()
	const blocks = 100
	for b := range blocks {
		s := make([]float32, 0, micPeriodFrames*MicChannels)
		for i := range micPeriodFrames {
			v := float32(0.01 + amp*math.Sin(2*math.Pi*hz*float64(b*micPeriodFrames+i)/MicRate))
			s = append(s, v, 0, v)
		}
		tu.apply(s, gain, muted)
		for i, v := range s {
			if i%MicChannels == 1 && v != 0 {
				return math.NaN() // channels mix
			}
			if b >= blocks/2 {
				peak = max(peak, math.Abs(float64(v)))
			}
		}
	}
	return peak
}

func TestTuner(t *testing.T) {
	for _, c := range []struct {
		name     string
		hz, amp  float64
		gain     float32
		muted    bool
		min, max float64
	}{
		{"speech", 1000, 0.001, 1, false, 0.97 * 0.001 * MicBoost, 1.01 * 0.001 * MicBoost},
		{"twice the level", 1000, 0.001, 2, false, 0.97 * 0.002 * MicBoost, 1.01 * 0.002 * MicBoost},
		{"rumble", 12, 0.001, 1, false, 0, 0.02 * 0.001 * MicBoost},
		{"constant part alone", 1000, 0, 1, false, 0, 1e-4},
		{"too loud", 1000, 0.2, 1, false, 1, 1},
		{"level 0", 1000, 0.1, 0, false, 0, 0},
		{"muted", 1000, 0.1, 1, true, 0, 0},
	} {
		if p := tunedTone(c.hz, c.amp, c.gain, c.muted); !(p >= c.min && p <= c.max) {
			t.Errorf("%s: peak %g, want %g to %g", c.name, p, c.min, c.max)
		}
	}
	tu := newTuner()
	tu.apply([]float32{float32(math.NaN()), float32(math.Inf(1)), 0}, 1, false)
	s := []float32{0.001, 0.001, 0.001}
	tu.apply(s, 1, false)
	for _, v := range s {
		if v != v || v == 0 {
			t.Errorf("after a bad sample: %v", s)
		}
	}
}

func TestLevels(t *testing.T) {
	var l levels
	s := make([]float32, 0, 3*480)
	for i := range 480 {
		s = append(s, 0.25, float32(math.Sin(float64(i)*2*math.Pi/48)), 0)
	}
	l.add(s)
	r := l.rms()
	if l.n != 480 || l.bad != 0 || r[0] > 1e-9 || math.Abs(r[1]-math.Sqrt2/2) > 1e-3 || r[2] != 0 {
		t.Errorf("levels %+v, rms %v", l, r)
	}
	l.add([]float32{float32(math.NaN()), 9, 0})
	if l.bad != 2 {
		t.Errorf("%d bad samples, want 2", l.bad)
	}
}
