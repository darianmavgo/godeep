package jpeg

import "testing"

func TestLayout(t *testing.T) {
	for _, c := range []struct {
		w, h           int
		is422          bool
		stride, at, sz int
	}{
		{1920, 1080, false, 1920, 1920 * 1080, 1920 * (1080 + 544)},
		{642, 481, false, 656, 656 * 481, 656 * (481 + 248)},
		{1920, 1084, true, 1920, 1920 * 1084, 1920 * (1084 + 1088)},
	} {
		p := testPicture(c.w, c.h, c.is422)
		l, err := p.layout()
		if err != nil || l.stride != c.stride || l.chromaAt != c.at || l.size != c.sz {
			t.Errorf("%dx%d: %+v, %v", c.w, c.h, l, err)
		}
		l.store(make([]byte, l.size), p)
	}
	for _, p := range []*Picture{{Width: 15, Height: 16}, {Width: 17, Height: 16}, {Width: 16, Height: 16}} {
		if _, err := p.layout(); err == nil {
			t.Errorf("%dx%d without planes: no error", p.Width, p.Height)
		}
	}
}

func TestEncodeJob(t *testing.T) {
	l, _ := testPicture(1920, 1080, false).layout()
	j, err := encodeJob(&l, 0x10000000, 0x20000000, 4096, 50)
	if err != nil {
		t.Fatal(err)
	}
	last := map[uint64]uint32{}
	for _, w := range j {
		last[w.off] = w.v
	}
	for off, want := range map[uint64]uint32{
		MCUS_W: 120, MCUS_H: 68, INPUT_PLANE1: 0x10000000 + 1920*1080, INPUT_END: 0x10000000 + 1920*1624 - 1,
		OUTPUT_END: 0x20000fff, TILING: 1, QTBL: 0x100b0a10, QTBL + 0x40: 0x1112182f, IO_FLAGS: 0x32, PLANE1 + 4: 539,
	} {
		if last[off] != want {
			t.Errorf("register %#x = %#x, want %#x", off, last[off], want)
		}
	}
	if e := j[len(j)-1]; e != (write{COMMAND, 1}) {
		t.Errorf("the last write is %+v", e)
	}
	if _, err := encodeJob(&l, 0xfff00000, 0x20000000, 4096, 50); err == nil {
		t.Error("a buffer past 4 GB was taken")
	}
}
