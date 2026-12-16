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
