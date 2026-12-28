package prores

import (
	"slices"
	"testing"

	"github.com/darianmavgo/puremedia/prores"
	"github.com/darianmavgo/puremedia/prores/clips"
)

func TestAdvance(t *testing.T) {
	p := uint32(0)
	for i := 0; i < ringBytes/0x100-1; i++ {
		p = advance(p, 0x100)
	}
	if p != ringBytes-0x100 {
		t.Fatalf("%#x", p)
	}
	if p = advance(p, 0x180); p != ringLap|0x80 {
		t.Errorf("once round: %#x", p)
	}
	if p = advance(advance(p, ringBytes-0x80), 0); p != 0 {
		t.Errorf("twice round: %#x", p)
	}
}

// The picture layout: what store writes, load reads back.
func TestPictureLayout(t *testing.T) {
	for _, clip := range [][]byte{clips.HQ422, clips.P4444} {
		im, err := prores.Decode(clip)
		if err != nil {
			t.Fatal(err)
		}
		p, err := newPicture(im.Width, im.Height, im.Is444)
		if err != nil {
			t.Fatal(err)
		}
		mem := make([]byte, p.bytes())
		p.store(mem, im)
		got := p.load(mem)
		if !slices.Equal(got.Y, im.Y) || !slices.Equal(got.Cb, im.Cb) || !slices.Equal(got.Cr, im.Cr) {
			t.Errorf("%dx%d changed", im.Width, im.Height)
		}
	}
}

func TestCheckFrame(t *testing.T) {
	for _, clip := range [][]byte{clips.HQ422, clips.P4444} {
		if _, err := checkFrame(clip); err != nil {
			t.Error(err)
		}
		bad := slices.Clone(clip)
		bad[8+0x94+8] = 0xff // the first slice's size
		if _, err := checkFrame(bad); err == nil {
			t.Error("a frame with a wrong slice table passed")
		}
	}
}

// macOS's budgets for 1080p, from the Linux driver's measurements.
func TestBudget(t *testing.T) {
	if n, m := budget(HQ, 1920, 1080); n != 917504 || m != 1032192 {
		t.Errorf("HQ 1080p: %d, %d", n, m)
	}
}

func FuzzCheckFrame(f *testing.F) {
	f.Add(clips.HQ422)
	f.Fuzz(func(t *testing.T, b []byte) { checkFrame(b) })
}
