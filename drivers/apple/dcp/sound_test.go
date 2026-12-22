package dcp

import (
	"bytes"
	"testing"
)

func TestFillSound(t *testing.T) {
	src := [][2]float64{{0, 1}, {-1, 2}, {0.5, -0.5}}
	i := 0
	next := func() (float64, float64, bool) {
		if i == len(src) {
			return 0, 0, false
		}
		i++
		return src[i-1][0], src[i-1][1], true
	}
	b := bytes.Repeat([]byte{0xaa}, 16)
	if !fillSound(b, next) {
		t.Fatal("nothing")
	}
	want := []byte{0, 0, 0xff, 0x7f, 0x01, 0x80, 0xff, 0x7f, 0x00, 0x40, 0x00, 0xc0, 0, 0, 0, 0}
	if !bytes.Equal(b, want) {
		t.Errorf("% x, want % x", b, want)
	}
	if fillSound(b, next) {
		t.Error("more after the end")
	}
}

func TestStereo(t *testing.T) {
	fs := []soundFormat{{Rate: 44100, Bits: 16, Channels: []int{2}}, {Rate: 48000, Bits: 24, Channels: []int{2}}, {Rate: 48000, Bits: 16, Channels: []int{1, 2}, Cookie: []byte{7}}}
	if f, err := stereo(fs); err != nil || f.Cookie[0] != 7 {
		t.Errorf("%+v %v", f, err)
	}
	if _, err := stereo(fs[:2]); err == nil {
		t.Error("no such format")
	}
	if _, err := soundFormats([]byte{1, 2, 3}); err == nil {
		t.Error("garbage")
	}
}
