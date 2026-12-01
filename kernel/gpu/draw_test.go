package gpu

import (
	"context"
	"image"
	"image/color"
	"testing"

	"godeep/kernel/proc"
)

var (
	white = color.RGBA{0xff, 0xff, 0xff, 0xff}
	black = color.RGBA{0, 0, 0, 0xff}
)

func TestBlend(t *testing.T) {
	s := newMem(10, 10)
	Fill(s, s.Bounds(), white)
	r := Blend(s, image.Rect(-5, -5, 5, 5), color.NRGBA{0, 0, 0, 0x80})
	if r != image.Rect(0, 0, 5, 5) {
		t.Fatalf("damage %v", r)
	}
	if c := At(s, 2, 2); c.R < 0x7e || c.R > 0x80 {
		t.Errorf("half black over white: %v", c)
	}
	if c := At(s, 7, 7); c != white {
		t.Errorf("outside: %v", c)
	}
}

func TestCircleAntialiased(t *testing.T) {
	s := newMem(40, 40)
	Fill(s, s.Bounds(), black)
	r := Circle(s, 20, 20, 10, color.NRGBA{0xff, 0xff, 0xff, 0xff})
	if !r.In(image.Rect(9, 9, 32, 32)) || r.Empty() {
		t.Fatalf("damage %v", r)
	}
	if c := At(s, 20, 20); c != white {
		t.Errorf("centre %v", c)
	}
	if c := At(s, 2, 2); c != black {
		t.Errorf("corner %v", c)
	}
	// on the edge (x = 30 at y = 20 is exactly the radius): partly covered
	partial := 0
	for y := 9; y < 31; y++ {
		for x := 9; x < 31; x++ {
			if c := At(s, x, y); c.R > 0 && c.R < 0xff {
				partial++
			}
		}
	}
	if partial < 20 {
		t.Errorf("only %d anti-aliased edge pixels", partial)
	}
}

func TestRingHollow(t *testing.T) {
	s := newMem(40, 40)
	Fill(s, s.Bounds(), black)
	Ring(s, 20, 20, 12, 3, color.NRGBA{0xff, 0, 0, 0xff})
	if c := At(s, 20, 20); c != black {
		t.Errorf("centre filled: %v", c)
	}
	if c := At(s, 32, 20); c.R < 0xc0 {
		t.Errorf("ring %v", c)
	}
}

func TestLine(t *testing.T) {
	s := newMem(20, 20)
	Fill(s, s.Bounds(), black)
	Line(s, 2, 10, 18, 10, 2, color.NRGBA{0xff, 0xff, 0xff, 0xff})
	if c := At(s, 10, 9); c != white {
		t.Errorf("on the line %v", c)
	}
	if c := At(s, 10, 13); c != black {
		t.Errorf("off the line %v", c)
	}
	if r := Line(s, 1, 1, 1, 1, 2, color.NRGBA{A: 0xff}); !r.Empty() {
		t.Errorf("zero-length line drew %v", r)
	}
}

func TestRoundRectCorners(t *testing.T) {
	s := newMem(30, 30)
	Fill(s, s.Bounds(), black)
	FillRoundRect(s, image.Rect(5, 5, 25, 25), 6, color.NRGBA{0xff, 0xff, 0xff, 0xff})
	if c := At(s, 15, 15); c != white {
		t.Errorf("inside %v", c)
	}
	if c := At(s, 5, 5); c.R > 0x40 {
		t.Errorf("corner should be cut: %v", c)
	}
	if c := At(s, 15, 5); c != white {
		t.Errorf("top edge %v", c)
	}
}

func TestGradient(t *testing.T) {
	s := newMem(256, 2)
	Gradient(s, s.Bounds(), color.NRGBA{0, 0, 0, 0xff}, color.NRGBA{0xff, 0, 0, 0xff}, false)
	if c := At(s, 0, 0); c.R != 0 {
		t.Errorf("start %v", c)
	}
	if c := At(s, 255, 1); c.R != 0xff {
		t.Errorf("end %v", c)
	}
	if c := At(s, 128, 0); c.R < 126 || c.R > 130 {
		t.Errorf("middle %v", c)
	}
}

func TestCopyRectOverlapping(t *testing.T) {
	s := newMem(4, 6)
	for y := range 6 {
		Fill(s, image.Rect(0, y, 4, y+1), color.RGBA{uint8(y), 0, 0, 0xff})
	}
	// scroll down by 2: rows 0..3 to 2..5
	r := CopyRect(s, image.Rect(0, 0, 4, 4), image.Pt(0, 2))
	if r != image.Rect(0, 2, 4, 6) {
		t.Fatalf("damage %v", r)
	}
	for y, want := range []uint8{0, 1, 0, 1, 2, 3} {
		if c := At(s, 1, y); c.R != want {
			t.Fatalf("down: row %d = %d, want %d", y, c.R, want)
		}
	}
	// scroll up by 1: rows 1..5 to 0..4
	CopyRect(s, image.Rect(0, 1, 4, 6), image.Pt(0, 0))
	for y, want := range []uint8{1, 0, 1, 2, 3, 3} {
		if c := At(s, 1, y); c.R != want {
			t.Fatalf("up: row %d = %d, want %d", y, c.R, want)
		}
	}
	// sideways within a row
	Fill(s, s.Bounds(), black)
	Set(s, 0, 0, white)
	CopyRect(s, image.Rect(0, 0, 3, 1), image.Pt(1, 0))
	if At(s, 1, 0) != white || At(s, 0, 0) != white {
		t.Fatal("sideways copy")
	}
}

func TestBlitClips(t *testing.T) {
	src := newMem(4, 4)
	Fill(src, src.Bounds(), white)
	dst := newMem(6, 6)
	r := Blit(dst, image.Pt(4, 4), src, src.Bounds())
	if r != image.Rect(4, 4, 6, 6) {
		t.Fatalf("damage %v", r)
	}
	if At(dst, 5, 5) != white || At(dst, 3, 3) == white {
		t.Fatal("blit")
	}
	if r := Blit(dst, image.Pt(10, 10), src, src.Bounds()); !r.Empty() {
		t.Fatalf("off-screen blit %v", r)
	}
}

func BenchmarkCircle(b *testing.B) {
	s := newMem(512, 512)
	for b.Loop() {
		Circle(s, 256, 256, 200, color.NRGBA{0x80, 0x40, 0xff, 0xc0})
	}
}

func BenchmarkBlendFullHD(b *testing.B) {
	s := newMem(1920, 1080)
	for b.Loop() {
		Blend(s, s.Bounds(), color.NRGBA{0x80, 0x40, 0xff, 0x80})
	}
}

func TestBands(t *testing.T) {
	tab := proc.NewTable()
	ctx := context.Background()
	got := make(chan error, 1)
	s := newMem(64, 100)
	tab.Spawn(ctx, 0, proc.Spec{Name: "bands", Main: func(ctx context.Context, p *proc.Proc) error {
		got <- Bands(ctx, p, s.Bounds(), func(b image.Rectangle) { Fill(s, b, white) })
		return nil
	}})
	if err := <-got; err != nil {
		t.Fatal(err)
	}
	for y := range 100 {
		if At(s, 63, y) != white {
			t.Fatalf("row %d not drawn", y)
		}
	}
}
