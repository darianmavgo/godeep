package wm

import (
	"context"
	"image"
	"testing"
	"time"

	"godeep/kernel/input"
)

func macScene(t *testing.T, scale int) *Manager {
	m := modeScene(t, image.Pt(1728*scale, 1117*scale), scale, "bar-macos", func(th *Theme) {
		th.Tiling, th.TitleH, th.CloseButton, th.ButtonsLeft = false, 28*scale, true, true
	})
	m.opt.AppName = func(string) string { return "Terminal" }
	m.barMenus = []BarMenu{{"file", "File"}, {"edit", "Edit"}, {"view", "View"}, {"go", "Go"}, {"window", "Window"}, {"help", "Help"}}
	m.opt.Status = func() BarStatus {
		return BarStatus{Pills: []Pill{{ID: PillWiFi, Label: "Home"}, {ID: PillBattery, Label: "81%"}}}
	}
	return m
}

// put adds a window with its contents drawn at w x h.
func put(m *Manager, title string, r image.Rectangle, floating bool) *Window {
	w := &Window{m: m, title: title, ws: m.ws, at: r.Min, floating: floating, resizeCh: make(chan image.Point, 1)}
	paintAt(w, r.Size())
	m.wins = append(m.wins, w)
	m.setFocus(w)
	return w
}

func paintAt(w *Window, sz image.Point) {
	w.w, w.h = sz.X, sz.Y
	w.shown = make([]byte, 4*sz.X*sz.Y)
	for i := 0; i < len(w.shown); i += 4 {
		w.shown[i], w.shown[i+1], w.shown[i+2], w.shown[i+3] = 0x31, 0x2d, 0x2b, 0xff
	}
}

func fileMenu() Menu {
	return Menu{Title: "File", Anchor: "menu file", Sel: 1, Items: []MenuItem{
		{Label: "New Terminal", Key: "⌘N"}, {Label: "New Files Window", Key: "⌥⌘Space"}, {Rule: true},
		{Label: "Applications", Sub: true}, {Label: "term1 · sh", Check: true}, {Label: "Not now", Off: true}}}
}

func openItems(m *Manager, menu Menu) {
	m.overlayMenu = &menuList{Menu: menu}
	m.overlayTitle, m.overlayAnchor = menu.Title, menu.Anchor
}

func TestMacScene(t *testing.T) {
	for scale := 1; scale <= 2; scale++ {
		m := macScene(t, scale)
		put(m, "term1 · sh", image.Rect(120, 120, 900, 620), true)
		put(m, "Settings", image.Rect(500, 300, 1400, 900), true)
		name := "mac"
		if scale == 2 {
			name = "mac-2x"
		}
		shot(t, m, name)
		openItems(m, fileMenu())
		shot(t, m, name+"-menu")
		box, _, items := m.overlayMenu.place(m)
		from := m.barAnchor("menu file")
		if from.Empty() || box.Min.X != from.Min.X || box.Min.Y < m.barHeight() || len(items) != 6 {
			t.Errorf("scale %d: the menu at %v hangs from %v with %d items", scale, box, from, len(items))
		}
		for _, it := range items {
			want := it.i
			if it.i == 2 || it.i == 5 {
				want = -2
			}
			if got := m.overlayMenu.click(m, rectCenter(it.r)); got != want {
				t.Errorf("a click on item %d gave %d", it.i, got)
			}
		}
		if m.overlayMenu.click(m, image.Pt(5, m.size.Y-5)) != -1 {
			t.Error("a click outside doesn't close it")
		}
	}
}

func TestOmarchyScene(t *testing.T) {
	m := modeScene(t, image.Pt(1728, 1117), 1, "bar-omarchy", func(*Theme) {})
	for range 3 {
		put(m, "term", image.Rect(0, 0, 10, 10), false)
	}
	m.retile()
	for _, w := range m.wins {
		paintAt(w, w.content().Size())
	}
	shot(t, m, "omarchy")
	var items []MenuItem
	for _, l := range []string{"Apps", "Appearance", "Trigger", "Setup", "Update", "Learn", "System"} {
		items = append(items, MenuItem{Label: l, Sub: l != "Update"})
	}
	openItems(m, Menu{Title: "Go", Filter: true, Items: items})
	shot(t, m, "omarchy-menu")
	openItems(m, Menu{Title: "Go", Filter: true, Typed: "wi", Items: items[3:4]})
	shot(t, m, "omarchy-typed")
}

// A long menu keeps its choice in sight and every item in its box.
func TestLongMenu(t *testing.T) {
	m := deskScene(t, image.Pt(1280, 600), 1)
	items := make([]MenuItem, 60)
	for i := range items {
		items[i].Label = "item"
	}
	for _, anchor := range []string{"", "menu logo"} {
		m.barBox = m.layoutBar()
		l := &menuList{Menu: Menu{Title: "Long", Items: items, Anchor: anchor}}
		for _, sel := range []int{0, 59, 30, 10, 0, -1} {
			l.Sel = sel
			box, _, got := l.place(m)
			seen := sel < 0
			for _, it := range got {
				seen = seen || it.i == sel
				if !it.r.In(box) {
					t.Errorf("item %d at %v is outside %v", it.i, it.r, box)
				}
			}
			if !seen || len(got) < 5 || !box.In(m.screen.Bounds()) {
				t.Errorf("%q, item %d chosen: %d shown in %v, it among them: %v", anchor, sel, len(got), box, seen)
			}
		}
	}
}

func TestTitleButtonsAndSizing(t *testing.T) {
	m := macScene(t, 1)
	w := put(m, "a", image.Rect(300, 300, 900, 700), true)
	for i := range 3 {
		if got := w.leftButtonAt(rectCenter(w.leftButton(i))); got != i {
			t.Errorf("button %d is %d", i, got)
		}
		if !w.leftButton(i).In(w.titleBar()) {
			t.Errorf("button %d at %v is outside the title bar %v", i, w.leftButton(i), w.titleBar())
		}
	}
	if w.closeBox() != w.leftButton(0) {
		t.Error("the first button doesn't close")
	}
	f := w.frame()
	for _, c := range []struct {
		at, to image.Point
		want   image.Rectangle
	}{
		{image.Pt(f.Max.X-1, 500), image.Pt(f.Max.X+99, 540), image.Rect(f.Min.X, f.Min.Y, f.Max.X+100, f.Max.Y)},
		{image.Pt(f.Min.X, 500), image.Pt(f.Min.X-50, 500), image.Rect(f.Min.X-50, f.Min.Y, f.Max.X, f.Max.Y)},
		{image.Pt(f.Max.X-1, f.Max.Y-1), image.Pt(f.Max.X+9, f.Max.Y+19), image.Rect(f.Min.X, f.Min.Y, f.Max.X+10, f.Max.Y+20)},
		{image.Pt(f.Max.X-1, 500), image.Pt(0, 500), image.Rect(f.Min.X, f.Min.Y, f.Min.X+minWinW, f.Max.Y)},
	} {
		w.slot, w.at = image.Rectangle{}, image.Pt(300, 300)
		paintAt(w, image.Pt(600, 400))
		if !m.startSizing(w, c.at) {
			t.Errorf("%v isn't an edge", c.at)
			continue
		}
		m.sizeTo(c.to)
		if w.frame() != c.want {
			t.Errorf("from %v to %v: %v, want %v", c.at, c.to, w.frame(), c.want)
		}
		m.endSizing()
		paintAt(w, <-w.resizeCh) // its client draws at the new size
		w.settle()
		if !w.slot.Empty() || w.frame() != c.want {
			t.Errorf("settled at %v (slot %v), want %v", w.frame(), w.slot, c.want)
		}
	}
	if m.startSizing(w, rectCenter(w.titleBar())) || m.startSizing(w, rectCenter(w.content())) {
		t.Error("the middle of a window is an edge")
	}
}

// Halves and back; full screen and back.
func TestFloatingPlaces(t *testing.T) {
	m := macScene(t, 1)
	w := put(m, "a", image.Rect(300, 300, 900, 700), true)
	was := w.frame()
	draw := func() {
		select {
		case sz := <-w.resizeCh:
			paintAt(w, sz)
			w.settle()
		default:
		}
	}
	m.tileFloating(w, TileLeft)
	draw()
	left := w.frame()
	m.tileFloating(w, TileRight)
	draw()
	if right := w.frame(); left.Overlaps(right) || left.Dx() != right.Dx() || left.Min.Y < m.barHeight() {
		t.Errorf("halves %v and %v", left, right)
	}
	m.tileFloating(w, TileRestore)
	draw()
	if w.frame() != was {
		t.Errorf("back at %v, was %v", w.frame(), was)
	}
	m.toggleFullscreen(w, 2)
	draw()
	if w.content() != m.screen.Bounds() {
		t.Errorf("full screen is %v", w.content())
	}
	m.toggleFullscreen(w, 2)
	draw()
	if w.frame() != was {
		t.Errorf("after full screen at %v, was %v", w.frame(), was)
	}
}

// Going from one mode's windows to the other's and back.
func TestRearrange(t *testing.T) {
	m := macScene(t, 1)
	a := put(m, "a", image.Rect(300, 300, 900, 700), true)
	b := put(m, "b", image.Rect(400, 400, 900, 700), true)
	p := put(m, "panel", image.Rect(500, 500, 900, 700), true)
	p.panel = true
	tile := func(on bool) {
		m.th.Tiling = on
		m.th.TitleH = 28
		if on {
			m.th.TitleH = 0
		}
		m.rearrange()
		m.retile()
	}
	tile(true)
	if a.floating || b.floating || !p.floating || a.frame().Overlaps(b.frame()) || a.slot.Empty() {
		t.Errorf("tiles %v %v, panel floating %v", a.frame(), b.frame(), p.floating)
	}
	tile(false)
	work := m.workRect(m.ws)
	if !a.floating || !b.floating || a.frame() == b.frame() || !a.frame().In(work) || !b.frame().In(work) {
		t.Errorf("windows %v %v in %v", a.frame(), b.frame(), work)
	}
}

// With a menu of the bar open, pointing at another title opens that one; a
// click on the title of the open one asks for it again (the desktop closes it).
func TestBarMenuHover(t *testing.T) {
	m := macScene(t, 1)
	m.barBox = m.layoutBar()
	var asked []string
	m.opt.BarMenu = func(id string) { asked = append(asked, id) }
	edit := rectCenter(m.barAnchor("menu edit"))
	m.gdlBarHover(edit)
	if len(asked) != 0 {
		t.Fatalf("pointing opened %v with no menu up", asked)
	}
	openItems(m, fileMenu())
	m.gdlBarHover(rectCenter(m.barAnchor("menu file")))
	m.gdlBarHover(edit)
	m.gdlBarHover(edit)
	if len(asked) != 1 || asked[0] != "edit" {
		t.Errorf("asked for %v", asked)
	}
	m.ptr = rectCenter(m.barAnchor("menu file"))
	m.handle(input.Event{Kind: input.Button, Down: true})
	if len(asked) != 2 || asked[1] != "file" {
		t.Errorf("after a click %v", asked)
	}
}

// Omarchy's clock is in the middle where there is no notch.
func TestOmarchyClockCentered(t *testing.T) {
	m := modeScene(t, image.Pt(1728, 1117), 1, "bar-omarchy", func(*Theme) {})
	m.opt.Status = macScene(t, 1).opt.Status
	m.barBox = m.layoutBar()
	if c := rectCenter(m.barAnchor("pill clock")); c.X < 860 || c.X > 868 {
		t.Errorf("the clock's middle is at %d of 1728", c.X)
	}
	if r := m.barAnchor("pill battery"); r.Max.X < 1700 {
		t.Errorf("the battery ends at %d", r.Max.X)
	}
}

func startReqLoop(t *testing.T, m *Manager) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case fn := <-m.req:
				fn()
			case <-ctx.Done():
				return
			}
		}
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return ctx
}

// Default terminals open at 1/2 screen, a second terminal or web window fills
// the open half beside it, SetOwnBar keeps the frame flush top and bottom, and
// tiling mode continues to tile normally.
func TestDefaultHalfAndBesidePlacement(t *testing.T) {
	m := macScene(t, 1)
	m.th.GapsOut, m.th.GapsIn = 8, 6
	ctx := startReqLoop(t, m)

	work := m.workRect(m.ws)
	wantLeft := snapRectFor(work, TileLeft, m.th.GapsOut, m.th.GapsIn)
	wantRight := snapRectFor(work, TileRight, m.th.GapsOut, m.th.GapsIn)

	// 1. First terminal opens in the left half.
	term1Ctx, term1Cancel := context.WithCancel(ctx)
	term1, err := m.NewHalfWindowOn(term1Ctx, "term1 · sh", 600, 400, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := term1.frame(); got != wantLeft {
		t.Fatalf("term1 frame = %v, want left half %v", got, wantLeft)
	}
	if term1.frame().Overlaps(wantRight) {
		t.Fatalf("term1 overlaps open right half %v", wantRight)
	}

	// 2. Second terminal opens in the right half without overlapping term1.
	term2Ctx, term2Cancel := context.WithCancel(ctx)
	term2, err := m.NewHalfWindowOn(term2Ctx, "term2 · sh", 600, 400, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := term2.frame(); got != wantRight {
		t.Fatalf("term2 frame = %v, want right half %v", got, wantRight)
	}
	if term1.frame().Overlaps(term2.frame()) {
		t.Fatalf("term1 %v overlaps term2 %v", term1.frame(), term2.frame())
	}

	waitWins := func(want int) {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			var n int
			_ = m.do(ctx, func() { n = len(m.wins) })
			if n == want {
				return
			}
			time.Sleep(time.Millisecond)
		}
		var n int
		_ = m.do(ctx, func() { n = len(m.wins) })
		t.Fatalf("timed out waiting for %d windows, have %d", want, n)
	}

	// 3. Close term2, then open web window via NewWindowBeside -> fills right half.
	term2Cancel()
	waitWins(1)
	webCtx, webCancel := context.WithCancel(ctx)
	web, err := m.NewWindowBeside(webCtx, "Gomium", 1100, 800)
	if err != nil {
		t.Fatal(err)
	}
	if got := web.frame(); got != wantRight {
		t.Fatalf("web beside frame = %v, want right half %v", got, wantRight)
	}

	// 4. SetOwnBar preserves flush outer frame and notifies taller content size.
	wantContent := image.Pt(wantRight.Dx()-2*m.th.BorderW, wantRight.Dy()-2*m.th.BorderW)
	if err := web.SetOwnBar(ctx, image.Rect(0, 0, 0, 36)); err != nil {
		t.Fatal(err)
	}
	if got := web.frame(); got != wantRight || got.Min.Y != term1.frame().Min.Y || got.Max.Y != term1.frame().Max.Y {
		t.Fatalf("after SetOwnBar, web frame = %v, term1 frame = %v, want %v", got, term1.frame(), wantRight)
	}
	select {
	case sz := <-web.Resizes():
		if sz != wantContent {
			t.Fatalf("after SetOwnBar, resize = %v, want %v", sz, wantContent)
		}
	default:
		t.Fatal("expected SetOwnBar to send taller content size on Resizes()")
	}

	// 5. With empty desktop, NewWindowBeside and NewWindow open full work area,
	// and a second app window opens half-screen.
	term1Cancel()
	webCancel()
	waitWins(0)
	wantMacFull := work.Inset(m.th.GapsOut)
	soloCtx, soloCancel := context.WithCancel(ctx)
	solo, err := m.NewWindowBeside(soloCtx, "Gomium", 1100, 800)
	if err != nil {
		t.Fatal(err)
	}
	if got := solo.frame(); got != wantMacFull {
		t.Fatalf("empty desktop NewWindowBeside frame = %v, want full %v", got, wantMacFull)
	}
	second, err := m.NewWindow(ctx, "Settings", 640, 480)
	if err != nil {
		t.Fatal(err)
	}
	if got := second.frame(); got != wantLeft && got != wantRight {
		t.Fatalf("second NewWindow frame = %v, want half (%v or %v)", got, wantLeft, wantRight)
	}
	soloCancel()

	// 6. In tiling mode, NewHalfWindowOn still tiles normally.
	m2 := modeScene(t, image.Pt(1600, 900), 1, "bar-omarchy", func(th *Theme) {
		th.Tiling, th.TitleH, th.GapsOut, th.GapsIn, th.BorderW = true, 0, 8, 6, 2
	})
	ctx2 := startReqLoop(t, m2)
	tw1, err := m2.NewHalfWindowOn(ctx2, "term1 · sh", 600, 400, 0)
	if err != nil {
		t.Fatal(err)
	}
	if tw1.floating {
		t.Fatal("tiling mode NewHalfWindowOn should not float")
	}
	wantFull := m2.workRect(m2.ws).Inset(m2.th.GapsOut)
	if got := tw1.frame(); got != wantFull {
		t.Fatalf("tiling mode single window frame = %v, want %v", got, wantFull)
	}
}
