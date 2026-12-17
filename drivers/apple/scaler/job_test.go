package scaler

import "testing"

func TestConvertJob(t *testing.T) {
	for _, c := range macOS {
		want := map[uint64]uint32{}
		for _, w := range c.regs {
			want[w.off] = w.v
		}
		src, err := newSurface(c.from, 1920, 1080)
		if err != nil {
			t.Fatal(err)
		}
		dst, err := newSurface(c.to, 1920, 1080)
		if err != nil {
			t.Fatal(err)
		}
		m, err := newCSC(c.color, src.f.yuv)
		if err != nil {
			t.Fatal(err)
		}
		src.bus = uint64(want[0x19c])<<32 | uint64(want[0x198])
		dst.bus = uint64(want[0x294])<<32 | uint64(want[0x290])
		j, err := convertJob(&src, &dst, &m, want[TRANSFORM_ID]>>3)
		if err != nil {
			t.Fatal(err)
		}
		got := map[uint64]uint32{}
		for _, w := range j {
			got[w.off] = w.v
		}
		for off, v := range want {
			g, ok := got[off]
			near := func(d int16) bool { return d >= -1 && d <= 1 }
			switch {
			case off >= CSC_COEF && off < CSC_POST && near(int16(g)-int16(v)): // Apple's rounding
			case off == 0x1a0 || off == 0x1a4 || off == 0x298 || off == 0x29c: // the chroma was elsewhere
			case off >= 0x1a8 && off < 0x1d8 && v == 0 && !ok, off >= 0x2a0 && off < 0x2c0 && v == 0 && !ok:
			case !ok:
				t.Errorf("%s: register %#x isn't written, macOS wrote %#x", c.name, off, v)
			case g != v:
				t.Errorf("%s: register %#x = %#x, macOS wrote %#x", c.name, off, g, v)
			}
		}
		if last := j[len(j)-1]; last != (write{START, 1}) {
			t.Errorf("%s: the last write is %+v", c.name, last)
		}
	}
}

func TestSurface(t *testing.T) {
	for _, bad := range [][2]int{{15, 16}, {16, 15}, {17, 16}, {16, 20000}} {
		if _, err := newSurface(NV12, bad[0], bad[1]); err == nil {
			t.Errorf("%v was taken", bad)
		}
	}
	p := testPicture(P010, 642, 482, Color{Matrix: 1})
	s, err := newSurface(P010, 642, 482)
	if err != nil || s.stride != 1408 || s.size != 1408*723 {
		t.Fatalf("%+v, %v", s, err)
	}
	mem := make([]byte, s.size)
	if err := s.copyPicture(mem, p, false); err != nil {
		t.Fatal(err)
	}
	q := newPicture(P010, 642, 482, p.Color)
	if err := s.copyPicture(mem, q, true); err != nil {
		t.Fatal(err)
	}
	if sum(p) != sum(q) {
		t.Error("a picture changed on the way through a surface")
	}
	q.Planes[1] = q.Planes[1][:100]
	if err := s.copyPicture(mem, q, true); err == nil {
		t.Error("a short plane was taken")
	}
}
