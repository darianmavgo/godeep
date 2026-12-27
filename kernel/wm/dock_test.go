package wm

import (
	"context"
	"image"
	"testing"
)

func TestLayoutDock(t *testing.T) {
	screen := image.Rect(0, 0, 1280, 720)
	items := []DockItem{
		{App: "Files", Running: true},
		{App: "Terminal", Running: true, Focused: true},
		{App: "Gomium"},
		{App: "Minimized", Hidden: true},
		{App: "Trash", Trash: true},
	}

	for _, side := range []string{"bottom", "left", "right"} {
		cfg := DockConfig{Enabled: true, Side: side, Size: 44}
		box, rects, sep := layoutDock(screen, 28, cfg, items, 1)
		if len(rects) != len(items) {
			t.Fatalf("%s: got %d rects, want %d", side, len(rects), len(items))
		}
		if !box.In(screen) {
			t.Fatalf("%s: box %v outside screen %v", side, box, screen)
		}
		if sep.Empty() {
			t.Fatalf("%s: expected separator before Hidden/Trash items", side)
		}
		for i, r := range rects {
			if !r.In(box) {
				t.Fatalf("%s: item %d %v outside box %v", side, i, r, box)
			}
			for j := i + 1; j < len(rects); j++ {
				if r.Overlaps(rects[j]) {
					t.Fatalf("%s: item %d overlaps %d", side, i, j)
				}
			}
		}
		switch side {
		case "bottom":
			if box.Max.Y > screen.Max.Y || box.Max.Y < screen.Max.Y-16 {
				t.Fatalf("bottom: box %v not anchored to bottom", box)
			}
		case "left":
			if box.Min.X < screen.Min.X || box.Min.X > screen.Min.X+16 {
				t.Fatalf("left: box %v not anchored to left", box)
			}
		case "right":
			if box.Max.X > screen.Max.X || box.Max.X < screen.Max.X-16 {
				t.Fatalf("right: box %v not anchored to right", box)
			}
		}
	}

	// Clamping with 25 items on narrow screen stays inside bounds.
	many := make([]DockItem, 25)
	for i := range many {
		many[i] = DockItem{App: "App"}
	}
	many[24].Trash = true
	narrow := image.Rect(0, 0, 800, 600)
	box, rects, _ := layoutDock(narrow, 28, DockConfig{Enabled: true, Side: "bottom", Size: 48}, many, 1)
	if len(rects) != 25 {
		t.Fatalf("many: got %d rects", len(rects))
	}
	if box.Min.X < narrow.Min.X || box.Max.X > narrow.Max.X {
		t.Fatalf("many: box %v overflows narrow %v", box, narrow)
	}
}

func TestDockInset(t *testing.T) {
	m := &Manager{
		th: &Theme{Scale: 1},
		dock: dockState{
			cfg:   DockConfig{Enabled: true, AutoHide: false, Side: "bottom", Size: 44},
			items: []DockItem{{App: "Files"}},
		},
	}
	work := image.Rect(0, 28, 1280, 720)
	got := m.dockInset(work)
	if got.Max.Y >= work.Max.Y {
		t.Fatalf("bottom dock did not shrink work.Max.Y: got %v", got)
	}
	m.dock.cfg.AutoHide = true
	if g := m.dockInset(work); g != work {
		t.Fatalf("autohide dock must not reserve space: got %v", g)
	}
	m.dock.cfg.AutoHide = false
	m.dock.cfg.Side = "left"
	if g := m.dockInset(work); g.Min.X <= work.Min.X {
		t.Fatalf("left dock did not shrink work.Min.X: got %v", g)
	}
	m.dock.cfg.Side = "right"
	if g := m.dockInset(work); g.Max.X >= work.Max.X {
		t.Fatalf("right dock did not shrink work.Max.X: got %v", g)
	}
}

func TestSetDockNoOpWhenUnchanged(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := New(nil)
	m.size = image.Pt(1280, 720)
	m.screen = newSceneSurface(m.size)
	go func() {
		for {
			select {
			case fn := <-m.req:
				fn()
			case <-ctx.Done():
				return
			}
		}
	}()

	cfg := DockConfig{Enabled: true, Side: "bottom", Size: 44}
	items := []DockItem{
		{App: "Files", Running: true},
		{App: "Gomium", Running: true, Focused: true},
		{App: "Trash", Trash: true},
	}
	if err := m.SetDock(ctx, cfg, items); err != nil {
		t.Fatalf("first SetDock: %v", err)
	}
	// Clear damage from initial setup.
	if err := m.do(ctx, func() { m.damage = image.Rectangle{} }); err != nil {
		t.Fatal(err)
	}
	// Repeating SetDock with identical cfg and items must leave damage empty.
	if err := m.SetDock(ctx, cfg, items); err != nil {
		t.Fatalf("second SetDock: %v", err)
	}
	var dmg image.Rectangle
	if err := m.do(ctx, func() { dmg = m.damage }); err != nil {
		t.Fatal(err)
	}
	if !dmg.Empty() {
		t.Fatalf("unchanged SetDock caused damage %v", dmg)
	}
}
