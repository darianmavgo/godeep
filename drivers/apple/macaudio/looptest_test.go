package macaudio

import (
	"encoding/binary"
	"testing"

	"godeep/assets/dtb"
	"godeep/kernel/fdt"
)

func TestMatchLoop(t *testing.T) {
	for _, lag := range []int{0, 37, -5} {
		got := make([]uint32, loopFrames)
		for i := range got {
			if j := i - lag; j >= 0 && j < loopFrames {
				got[i] = pattern(j) & 0xffffff00
			}
		}
		l, eq, n := matchLoop(got)
		if want := loopFrames - max(lag, -lag); l != lag || eq != n || n != want {
			t.Errorf("lag %d: %d, %d of %d", lag, l, eq, n)
		}
		got[100] ^= 1 << 20
		if _, eq, n := matchLoop(got); eq != n-1 {
			t.Errorf("a wrong sample: %d of %d", eq, n)
		}
	}
	if _, eq, n := matchLoop(make([]uint32, loopFrames)); eq != 0 || n != 0 {
		t.Errorf("silence matched: %d of %d", eq, n)
	}
}

func TestStereoPeriod(t *testing.T) {
	n := 0
	m := NewStereo(func() (float64, float64, bool) { n++; return 1, -0.5, n <= PeriodFrames })
	b := make([]byte, PeriodFrames*8)
	total, done := 0, false
	for !done {
		var k int
		k, done = WritePeriod(b, m)
		if total == 2*len(b)-len(b) && (binary.LittleEndian.Uint32(b[len(b)/2:]) != 0x7fffffff || int32(binary.LittleEndian.Uint32(b[len(b)/2+4:])) != -1<<30) {
			t.Errorf("% x", b[len(b)/2:len(b)/2+8])
		}
		total += k
	}
	if want := (2*SilenceFrames + PeriodFrames) * 8; total != want {
		t.Errorf("%d bytes, want %d", total, want)
	}
}

func TestJackJ316s(t *testing.T) {
	root, err := fdt.Parse(dtb.J316s)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ConfigFromFDT(root)
	if err != nil {
		t.Fatal(err)
	}
	l := c.Jack
	if l == nil || c.Codec != "codec@4b" || l.FE != 0 || len(l.Ports) != 1 || l.Ports[0] != 2 ||
		l.TXChannel != 0 || l.RXChannel != 3 || l.NCOChannel != 0 || l.BCLK() != 3072000 {
		t.Errorf("codec %q, link %+v", c.Codec, l)
	}
	if c.TXChannel != 4 || c.RXChannel != 7 || c.NCOChannel != 1 || c.BCLK() != 12288000 {
		t.Errorf("speakers %+v", c.Link)
	}
}
