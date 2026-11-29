package wm

import (
	"image"
	"image/color"
	"testing"

	"godeep/kernel/gpu"
)

func TestInspectAndSnapshot(t *testing.T) {
	m, d, ctx := startOmarchy(t)
	a, err := m.NewWindow(ctx, "term1", 200, 150)
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.NewWindow(ctx, "term2", 200, 150)
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.Inspect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.Size != d.Size() || s.Workspace != 1 || !s.Tiling || s.Bar.Empty() {
		t.Fatalf("state = %+v", s)
	}
	if len(s.Windows) != 2 || s.Windows[0].Window != a || s.Windows[1].Window != b {
		t.Fatalf("windows = %+v", s.Windows)
	}
	if !s.Windows[1].Focused || s.Windows[0].Focused {
		t.Fatalf("focus: %+v", s.Windows)
	}
	for _, w := range s.Windows {
		if !w.Visible || w.Frame.Empty() || !w.Content.In(w.Frame) || !w.Frame.In(image.Rectangle{Max: s.Size}) {
			t.Fatalf("window geometry: %+v", w)
		}
	}
	if s.Windows[0].Frame.Overlaps(s.Windows[1].Frame) {
		t.Fatalf("tiled windows overlap: %v %v", s.Windows[0].Frame, s.Windows[1].Frame)
	}

	// a red client shows in the snapshot at the window's content
	red := color.RGBA{0xff, 0, 0, 0xff}
	gpu.Fill(a, a.Bounds(), red)
	if err := a.Present(ctx, a.Bounds()); err != nil {
		t.Fatal(err)
	}
	img, err := m.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Size() != s.Size {
		t.Fatalf("snapshot %v, screen %v", img.Bounds(), s.Size)
	}
	c := s.Windows[0].Content
	if got := img.RGBAAt(c.Min.X+3, c.Min.Y+3); got != red {
		t.Fatalf("content pixel = %v, want red", got)
	}
	if got := img.RGBAAt(2, 2); got != m.Theme().BarBG {
		t.Fatalf("bar pixel = %v, want %v", got, m.Theme().BarBG)
	}
}
