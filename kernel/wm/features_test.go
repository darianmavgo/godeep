package wm

import (
	"context"
	"image"
	"testing"

	"godeep/kernel/input"
)

// logic is a compositor drawing into its own scene buffer: the rules about
// windows, screens and what takes input, without a display.
func logic(t *testing.T, size, mon image.Point) *Manager {
	t.Helper()
	m := NewWith(nil, Options{Theme: Theme{Tiling: true, BorderW: 2, GapsIn: 6, GapsOut: 8, Scale: 1, ShowBar: true, TopBarH: 28}})
	m.size = size
	if mon != (image.Point{}) {
		m.mon = &monitor{size: mon}
		m.otherWS = 2
	}
	m.newScene()
	m.caTree, m.comp = nil, nil // flush draws, and presents to the scene itself
	m.ptr = image.Pt(5, 100)
	return m
}

func (m *Manager) add(title string, ws, w, h int, float bool) *Window {
	win := &Window{m: m, title: title, w: w, h: h, ws: ws, floating: float, shown: make([]byte, 4*w*h), pix: make([]byte, 4*w*h),
		events: make(chan input.Event, 64), closeReq: make(chan struct{}, 1), resizeCh: make(chan image.Point, 1), drops: make(chan Drop, 1)}
	m.wins = append(m.wins, win)
	if ws == m.ws || ws == m.otherWS {
		m.setFocus(win)
	}
	m.retile()
	return win
}

func (m *Manager) leftButton(down bool) { m.handle(input.Event{Kind: input.Button, Down: down}) }

func TestTwoScreens(t *testing.T) {
	m := logic(t, image.Pt(800, 600), image.Pt(640, 480))
	if got := m.all(); got != image.Rect(0, 0, 1440, 600) {
		t.Fatalf("scene %v", got)
	}
	a := m.add("a", 1, 100, 100, false)
	b := m.add("b", 2, 100, 100, false)
	if !a.slot.In(image.Rect(0, 28, 800, 600)) || !b.slot.In(m.mon.rect) || b.slot.Min.Y != 8 {
		t.Fatalf("slots %v %v", a.slot, b.slot)
	}
	if m.ws != 2 || !m.onMon || m.otherWS != 1 {
		t.Fatalf("focus on the monitor: ws %d other %d onMon %v", m.ws, m.otherWS, m.onMon)
	}
	// The active screen changes its workspace, the other keeps its own.
	m.switchWorkspace(3)
	if b.visible() || !a.visible() || m.otherWS != 1 {
		t.Error("switching moved the other screen")
	}
	// A workspace on the other screen: go there instead of taking it.
	m.switchWorkspace(1)
	if m.onMon || m.ws != 1 || m.otherWS != 3 || m.focus != a {
		t.Errorf("ws %d other %d onMon %v", m.ws, m.otherWS, m.onMon)
	}
	// Dragging a window across gives it that screen's workspace.
	a.floating, a.slot, a.at = true, image.Rectangle{}, image.Pt(1000, 100)
	m.droppedOn(a)
	if a.ws != 3 || !m.onMon {
		t.Errorf("dragged across: ws %d onMon %v", a.ws, m.onMon)
	}
	for _, c := range []struct{ in, want image.Point }{
		{image.Pt(-5, 700), image.Pt(0, 599)}, {image.Pt(900, 700), image.Pt(900, 479)}, {image.Pt(5000, -1), image.Pt(1439, 0)},
	} {
		if got := m.onScreen(c.in); got != c.want {
			t.Errorf("onScreen %v = %v, want %v", c.in, got, c.want)
		}
	}
	m.damage = m.all()
	m.flush()
}

func TestGridLayout(t *testing.T) {
	area := image.Rect(10, 20, 1010, 620)
	for n := 0; n < 14; n++ {
		var sizes []image.Point
		for i := range n {
			sizes = append(sizes, image.Pt(300+i*97, 900-i*50))
		}
		got := gridLayout(sizes, area, 20)
		for i, r := range got {
			if r.Empty() || !r.In(area) || r.Dx() > sizes[i].X {
				t.Fatalf("n=%d: %d is %v", n, i, r)
			}
			a, b := float64(r.Dx())/float64(r.Dy()), float64(sizes[i].X)/float64(sizes[i].Y)
			if a/b > 1.05 || b/a > 1.05 {
				t.Errorf("n=%d: %d changed shape: %v of %v", n, i, r, sizes[i])
			}
			for _, o := range got[:i] {
				if o.Overlaps(r) {
					t.Fatalf("n=%d: %v over %v", n, r, o)
				}
			}
		}
	}
}

func TestOverview(t *testing.T) {
	m := logic(t, image.Pt(800, 600), image.Point{})
	a, b := m.add("a", 1, 300, 200, false), m.add("b", 1, 300, 200, false)
	other := m.add("c", 4, 300, 200, false)
	_ = other
	open := func() {
		m.over = overview{on: true, dragIdx: -1}
		m.modal.Store(true)
		m.layoutOverview()
		m.damage = m.all()
		m.flush()
	}
	open()
	if len(m.over.cells) != 2 || len(m.over.strip) != 2 || m.over.addWS == 0 || m.over.addBtn.Empty() { // 1, 4 and "+" free space button
		t.Fatalf("%d windows, %d workspaces, addWS=%d", len(m.over.cells), len(m.over.strip), m.over.addWS)
	}
	m.ptr = rectCenter(m.over.cells[0].r)
	m.leftButton(true)
	m.leftButton(false)
	if m.over.on || m.modal.Load() || m.focus != a {
		t.Errorf("a click goes to the window: on %v focus %v", m.over.on, m.focus.title)
	}
	open()
	m.handle(input.Event{Kind: input.KeyDown, Code: 0x4f})
	m.handle(input.Event{Kind: input.KeyDown, Code: 0x28})
	if m.over.on || m.focus != b && m.focus != a {
		t.Error("Return goes to the window")
	}
	open()
	for _, c := range m.over.strip {
		if c.ws == 4 {
			m.ptr = rectCenter(c.r)
		}
	}
	m.leftButton(true)
	if m.ws != 4 {
		t.Errorf("the strip: ws %d", m.ws)
	}
	b.hidden = true
	m.switchWorkspace(1)
	open()
	m.overviewEnd(b)
	if b.hidden || m.focus != b {
		t.Error("a minimized window comes back")
	}
}

func TestDragAndDrop(t *testing.T) {
	ctx := context.Background()
	m := logic(t, image.Pt(800, 600), image.Point{})
	from, to := m.add("from", 1, 300, 200, true), m.add("to", 1, 300, 200, true)
	from.at, to.at = image.Pt(50, 100), image.Pt(450, 100)
	drag := func() {
		m.movePointer(image.Pt(60, 120))
		m.leftButton(true)
		m.dnd = dndState{on: true, d: Drag{Label: "x", Paths: []string{"/ram/x"}}, from: from}
		m.movePointer(image.Pt(500, 150))
		m.flush()
	}
	drag()
	m.leftButton(false)
	select {
	case d := <-to.Drops():
		if d.At != image.Pt(50, 50) || d.Paths[0] != "/ram/x" || d.From != from {
			t.Errorf("%+v", d)
		}
	default:
		t.Fatal("nothing dropped")
	}
	if m.focus != to || m.dnd.on {
		t.Error("the target takes the focus")
	}
	drag()
	m.handle(input.Event{Kind: input.KeyDown, Code: 0x29})
	if m.dnd.on || len(to.drops) != 0 {
		t.Error("Esc lets go of it nowhere")
	}
	// The button went up before the window asked: no drag.
	m.leftButton(false)
	done := make(chan struct{})
	go func() { _ = from.StartDrag(ctx, Drag{Label: "late"}); close(done) }()
	(<-m.req)()
	<-done
	if m.dnd.on {
		t.Error("a drag without a button")
	}
}

func TestPickRegion(t *testing.T) {
	m := logic(t, image.Pt(800, 600), image.Point{})
	w := m.add("w", 1, 300, 200, true)
	w.at = image.Pt(400, 300)
	start := func(window bool) chan image.Rectangle {
		c := make(chan image.Rectangle, 1)
		m.pick = pickState{on: true, window: window, done: c, last: m.ptr}
		m.modal.Store(true)
		return c
	}
	c := start(false)
	m.movePointer(image.Pt(200, 250))
	m.leftButton(true)
	m.movePointer(image.Pt(100, 150))
	m.handle(input.Event{Kind: input.KeyDown, Code: 0x2c}) // Space moves it
	m.movePointer(image.Pt(110, 170))
	m.handle(input.Event{Kind: input.KeyUp, Code: 0x2c})
	m.flush()
	m.leftButton(false)
	if r := <-c; r != image.Rect(110, 170, 210, 270) || m.modal.Load() {
		t.Errorf("dragged %v", r)
	}
	c = start(true)
	m.movePointer(image.Pt(450, 350))
	m.leftButton(true)
	if r := <-c; r != w.frame() {
		t.Errorf("window %v, want %v", r, w.frame())
	}
	c = start(false)
	m.handle(input.Event{Kind: input.KeyDown, Code: 0x29})
	if r := <-c; !r.Empty() {
		t.Errorf("Esc chose %v", r)
	}
}

func TestToasts(t *testing.T) {
	var clicked int64
	m := logic(t, image.Pt(800, 600), image.Point{})
	m.opt.ToastClick = func(id int64, open bool) { clicked = id }
	m.toasts.list = []Toast{{ID: 7, App: "a", Title: "t", Body: "one two three"}, {ID: 8, Title: "u"}}
	m.layoutToasts()
	if len(m.toasts.boxes) != 2 || m.toasts.boxes[0].Min.Y < 28 || m.toasts.boxes[0].Overlaps(m.toasts.boxes[1]) {
		t.Fatalf("boxes %v", m.toasts.boxes)
	}
	m.damage = m.all()
	m.flush()
	m.ptr = rectCenter(m.toasts.boxes[1])
	m.leftButton(true)
	if clicked != 8 {
		t.Errorf("clicked %d", clicked)
	}
}

func TestWrapText(t *testing.T) {
	width := func(s string) int { return len([]rune(s)) }
	if got := wrapText("aa bb cc dd", 5, 3, width); len(got) != 2 || got[0] != "aa bb" || got[1] != "cc dd" {
		t.Errorf("%q", got)
	}
	got := wrapText("aa bb cc dd ee ff gg", 5, 2, width)
	if len(got) != 2 || width(got[1]) > 5 || got[1] == "cc dd" {
		t.Errorf("cut: %q", got)
	}
	if got := wrapText("", 5, 2, width); len(got) != 0 {
		t.Errorf("%q", got)
	}
}

// TestOverviewNames: the names under the last row stay on the screen.
func TestOverviewNames(t *testing.T) {
	m := logic(t, image.Pt(800, 600), image.Point{})
	for range 2 {
		m.add("w", 1, 900, 1400, true)
	}
	m.layoutOverview()
	if m.lineH() == 0 {
		t.Fatal("a line of text has no height")
	}
	for _, c := range m.over.cells {
		if bottom := c.r.Max.Y + 8*m.th.Scale + m.lineH(); bottom > 600 {
			t.Errorf("window %v: its name ends at %d, below the screen", c.r, bottom)
		}
	}
}
