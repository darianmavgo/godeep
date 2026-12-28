package gomiumgio

import (
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/cpurender"
	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// rig runs Gio frames of one widget function against a real input.Router,
// on a clock it advances itself.
type rig struct {
	router input.Router
	ops    op.Ops
	now    time.Time
	size   image.Point
	scale  float32
	also   func() // draws the tools' own window too while toolsSay and toolsAt wait
}

func newRig(size image.Point) *rig { return &rig{now: time.Now(), size: size, scale: 1} }

func (r *rig) gtx() layout.Context {
	return layout.Context{
		Ops:         &r.ops,
		Now:         r.now,
		Source:      r.router.Source(),
		Metric:      unit.Metric{PxPerDp: r.scale, PxPerSp: r.scale},
		Constraints: layout.Exact(r.size),
	}
}

func (r *rig) frame(dt time.Duration, fn func(gtx layout.Context)) {
	r.router.WakeupTime() // a window asks after each frame, which clears it
	r.now = r.now.Add(dt)
	r.ops.Reset()
	fn(r.gtx())
	r.router.Frame(&r.ops)
}

func (r *rig) pointer(kind pointer.Kind, x, y float32, buttons pointer.Buttons) {
	r.router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Position: f32.Pt(x, y), Buttons: buttons})
}

// click presses and releases the primary button at (x, y).
func (r *rig) click(x, y float32) {
	r.pointer(pointer.Move, x, y, 0)
	r.pointer(pointer.Press, x, y, pointer.ButtonPrimary)
	r.pointer(pointer.Release, x, y, 0)
}

func writeHTML(t *testing.T, name, html string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(html), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// ---- Bug 1: the scrollbar

func TestScrollThumbGeometry(t *testing.T) {
	for range 50 {
		// Top, middle and bottom of a 3000 px document in a 600 px view.
		y, h := scrollThumb(3, 594, 24, 600, 3000, 0, 2400)
		if y != 3 || h != 118 {
			t.Fatalf("top: thumb %d+%d, want 3+118", y, h)
		}
		y, _ = scrollThumb(3, 594, 24, 600, 3000, 2400, 2400)
		if y != 3+594-118 {
			t.Fatalf("bottom: thumb at %d, want %d", y, 3+594-118)
		}
		// The thumb never gets smaller than minThumb nor bigger than the track.
		if _, h := scrollThumb(0, 500, 24, 100, 1e6, 0, 1e6); h != 24 {
			t.Fatalf("min thumb %d, want 24", h)
		}
		if _, h := scrollThumb(0, 500, 24, 900, 600, 0, 1); h != 500 {
			t.Fatalf("max thumb %d, want 500", h)
		}
		// scrollForThumb inverts scrollThumb, clamped at both ends.
		for _, s := range []float64{0, 600, 1200, 2400} {
			y, h := scrollThumb(3, 594, 24, 600, 3000, s, 2400)
			if got := scrollForThumb(float64(y), 3, 594, h, 2400); math.Abs(got-s) > 2400.0/476 {
				t.Fatalf("scrollForThumb(thumbY(%v)) = %v", s, got)
			}
		}
		if got := scrollForThumb(-50, 3, 594, 118, 2400); got != 0 {
			t.Fatalf("above the track: %v, want 0", got)
		}
		if got := scrollForThumb(1e4, 3, 594, 118, 2400); got != 2400 {
			t.Fatalf("below the track: %v, want 2400", got)
		}
	}
}

func TestScrollExtentIncludesOverflowAndMargin(t *testing.T) {
	page := writeHTML(t, "overflow.html", `<!doctype html><html><head><title>Overflow</title></head>
		<body style="margin:0 0 40px 0">
		<div style="height:200px"><div style="height:3000px">overflowing child</div></div>
		</body></html>`)
	w := open(t, page)
	w.PaintWebViewport(image.Pt(800, 600), 1)
	if w.web.docH < 3000 {
		t.Fatalf("docH = %.0f, want >= 3000 (the overflowing child)", w.web.docH)
	}
	if w.web.scrollMx < 2400 {
		t.Fatalf("scrollMx = %.0f, want >= 2400", w.web.scrollMx)
	}
}

func TestScrollbarDragAndTrackClick(t *testing.T) {
	page := writeHTML(t, "tall.html", `<!doctype html><html><head><title>Tall</title></head>
		<body style="margin:0;background:#181a1f;color:#eef1f6">
		<div style="height:4000px">Tall retail page</div></body></html>`)
	w := open(t, page)
	r := newRig(image.Pt(800, 600))
	run := func() { r.frame(16*time.Millisecond, w.webView) }
	run()
	run()
	if w.web.scrollMx < 3000 {
		t.Fatalf("scrollMx = %.0f, want a tall page", w.web.scrollMx)
	}
	g, ok := w.scrollbar(r.gtx(), r.size, w.web.viewH)
	if !ok || g.hit.Dx() != 16 || g.hit.Max.X != 800 {
		t.Fatalf("scrollbar strip %v ok=%v, want 16 px on the right edge", g.hit, ok)
	}
	x := float32(800 - 5)

	// Hover widens the thumb.
	r.pointer(pointer.Move, x, float32(g.thumbY+g.thumbH/2), 0)
	run()
	if !w.web.sbHover {
		t.Fatal("hovering the scrollbar: sbHover = false")
	}

	// Press the thumb 10 px below its top and drag 150 px: the thumb's top
	// follows 1:1, and no page click happens.
	y0 := float32(g.thumbY + 10)
	r.pointer(pointer.Press, x, y0, pointer.ButtonPrimary)
	run()
	if !w.web.sbDrag || w.web.sbGrab != 10 {
		t.Fatalf("press on thumb: drag=%v grab=%v, want true 10", w.web.sbDrag, w.web.sbGrab)
	}
	if w.web.pressed {
		t.Fatal("pressing the scrollbar clicked the page")
	}
	r.pointer(pointer.Move, x, y0+150, pointer.ButtonPrimary) // the router makes it a Drag
	run()
	want := scrollForThumb(float64(g.thumbY+150), g.trackY, g.trackH, g.thumbH, w.web.scrollMx)
	if math.Abs(w.web.scrollY-want) > 1 {
		t.Fatalf("after drag scrollY = %.1f, want %.1f", w.web.scrollY, want)
	}
	if w.web.cacheScrollY != int(math.Round(w.web.scrollY)) {
		t.Fatalf("drag did not repaint this frame: cacheScrollY %d, scrollY %.1f", w.web.cacheScrollY, w.web.scrollY)
	}
	// Dragging past the track's end clamps to the bottom.
	r.pointer(pointer.Move, x, 5000, pointer.ButtonPrimary)
	run()
	if w.web.scrollY != w.web.scrollMx {
		t.Fatalf("drag past the end: scrollY %.1f, want %.1f", w.web.scrollY, w.web.scrollMx)
	}
	r.pointer(pointer.Release, x, 5000, 0)
	run()
	if w.web.sbDrag {
		t.Fatal("release did not end the drag")
	}

	// A click on the track above the thumb glides there.
	g, _ = w.scrollbar(r.gtx(), r.size, w.web.viewH)
	ty := float32(g.trackY + 4) // the track's top: scroll to 0
	r.pointer(pointer.Move, x, ty, 0)
	r.pointer(pointer.Press, x, ty, pointer.ButtonPrimary)
	r.pointer(pointer.Release, x, ty, 0)
	run()
	if w.web.scrollY >= w.web.scrollMx {
		t.Fatalf("track click did not start scrolling: %.1f", w.web.scrollY)
	}
	for range 60 {
		run()
	}
	if w.web.scrollY > 1 {
		t.Fatalf("track click at the top: scrollY %.1f, want 0", w.web.scrollY)
	}

	// Leaving the view drops the hover.
	r.pointer(pointer.Move, 400, 300, 0)
	run()
	if w.web.sbHover {
		t.Fatal("pointer left the strip, sbHover still true")
	}
}

// ---- Bug 2: typing into forms

func TestPrintableKeyText(t *testing.T) {
	for range 50 {
		for _, c := range []struct {
			name key.Name
			mods key.Modifiers
			want string
		}{
			{"A", 0, "a"}, {"A", key.ModShift, "A"}, {"7", 0, "7"}, {"7", key.ModShift, "&"},
			{"/", key.ModShift, "?"}, {key.NameSpace, 0, " "}, {"A", key.ModShortcut, ""},
			{"C", key.ModCtrl, ""}, {key.NameReturn, 0, ""}, {key.NameDeleteBackward, 0, ""},
			{key.NameLeftArrow, 0, ""}, {key.NameF1, 0, ""},
		} {
			if got := printableKeyText(key.Event{Name: c.name, Modifiers: c.mods, State: key.Press}); got != c.want {
				t.Fatalf("printableKeyText(%q, %v) = %q, want %q", c.name, c.mods, got, c.want)
			}
		}
	}
}

func TestWebInputFocusTypingAndCaret(t *testing.T) {
	page := writeHTML(t, "form.html", `<!doctype html><html><head><title>Form</title><style>
		body { margin: 0; background: #181a1f; color: #eef1f6; }
		input { display: block; width: 300px; height: 32px; margin: 40px; }
	</style></head><body><form><input id="field" name="q" type="text"></form></body></html>`)
	w := open(t, page)
	r := newRig(image.Pt(800, 600))
	run := func() { r.frame(16*time.Millisecond, w.webView) }
	run()
	run()
	field := w.web.page.Doc.ByID("field")
	b := findBoxForNode(w.web.box, field)
	if b == nil {
		t.Fatal("no box for #field")
	}
	fx, fy := boxCenter(b)

	// Clicking the field focuses both Gomium's view and the element.
	r.click(float32(fx), float32(fy))
	run()
	if w.web.focused != field {
		t.Fatalf("after click focused = %v, want #field", w.web.focused)
	}
	if !r.router.Source().Focused(&w.web.viewTag) {
		t.Fatal("after click the web view does not have keyboard focus")
	}

	// A key.Event and its EditEvent type once.
	r.router.Queue(key.Event{Name: "H", Modifiers: key.ModShift, State: key.Press})
	r.router.Queue(key.EditEvent{Text: "H"})
	run()
	run()
	if got := field.Get("value"); got != "H" {
		t.Fatalf("key.Event + EditEvent typed %q, want %q", got, "H")
	}
	// Once EditEvents come, bare key.Events never type.
	r.router.Queue(key.Event{Name: "X", State: key.Press})
	run()
	run()
	if got := field.Get("value"); got != "H" {
		t.Fatalf("key.Event after EditEvents typed: %q", got)
	}

	// A platform with key.Events only: the printable ones type after a frame.
	w.web.editSeen = false
	r.router.Queue(key.Event{Name: "I", State: key.Press})
	run()
	run()
	if got := field.Get("value"); got != "Hi" {
		t.Fatalf("key.Event fallback typed %q, want %q", got, "Hi")
	}
	r.router.Queue(key.Event{Name: "1", State: key.Press})
	r.router.Queue(key.Event{Name: "2", State: key.Press})
	run()
	run()
	if got := field.Get("value"); got != "Hi12" {
		t.Fatalf("two key.Events in a frame typed %q, want %q", got, "Hi12")
	}

	// Backspace deletes, and every keystroke marks the viewport dirty.
	r.router.Queue(key.Event{Name: key.NameDeleteBackward, State: key.Press})
	run()
	if got := field.Get("value"); got != "Hi1" {
		t.Fatalf("Backspace left %q, want %q", got, "Hi1")
	}
	w.TypeWebText("!")
	if !w.web.dirtyPaint || !w.web.dirtyLayout || field.Get("value") != "Hi1!" {
		t.Fatalf("TypeWebText: dirtyPaint=%v dirtyLayout=%v value=%q", w.web.dirtyPaint, w.web.dirtyLayout, field.Get("value"))
	}

	// The focused field has the ring that Chromium gives one without an
	// outline of its own. The flash of the click is over by then.
	r.frame(time.Second, w.webView)
	run()
	img := image.NewRGBA(image.Rectangle{Max: r.size})
	var cr cpurender.Renderer
	cr.Render(img, &r.ops)
	ring := docRectToViewport([4]float64{b.X, b.Y, b.W, b.H}, 0, 0, 1, r.size)
	// It is dark, on the edge of the field, in a white one.
	for y, want := range map[int]uint8{ring.Min.Y - 1: 255, ring.Min.Y: 16, ring.Min.Y + 1: 16, ring.Max.Y - 2: 16, ring.Max.Y - 1: 16, ring.Max.Y: 255} {
		if c := img.RGBAAt(ring.Min.X+ring.Dx()/2, y); c != (color.RGBA{want, want, want, 255}) {
			t.Errorf("focus ring: %v at y %d of a field at %v, want gray %d", c, y, ring, want)
		}
	}

	// Escape leaves the focus where it is, as in Chromium.
	r.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	run()
	if w.web.focused == nil {
		t.Fatal("Escape took the focus from the field")
	}
}

// ---- Bug 3: fast resize

func TestFastResizeBlitAndDeferredRelayout(t *testing.T) {
	page := writeHTML(t, "resize.html", `<!doctype html><html><head><title>Resize</title></head>
		<body style="margin:0"><p>Some text that wraps differently at every width of the window.</p>
		<div style="height:2000px"></div></body></html>`)
	w := open(t, page)
	r := newRig(image.Pt(800, 600))
	at := func(dt time.Duration, x int) {
		r.size = image.Pt(x, 600)
		r.frame(dt, w.webView)
	}
	at(16*time.Millisecond, 800)
	if !w.web.cacheValid || w.web.cacheSize.X != 800 {
		t.Fatalf("first paint: valid=%v size=%v", w.web.cacheValid, w.web.cacheSize)
	}
	at(500*time.Millisecond, 800)

	// The first change after a quiet spell lays out at once.
	at(16*time.Millisecond, 820)
	if w.web.cacheSize.X != 820 || math.Abs(w.web.layoutW-820) > 0.5 {
		t.Fatalf("first resize: cache %v layoutW %.0f, want 820", w.web.cacheSize, w.web.layoutW)
	}
	// Changes within resizeSettle blit the cache: no layout, no raster.
	at(16*time.Millisecond, 840)
	at(16*time.Millisecond, 860)
	if w.web.cacheSize.X != 820 || math.Abs(w.web.layoutW-820) > 0.5 {
		t.Fatalf("resize drag: cache %v layoutW %.0f, want the 820 blit", w.web.cacheSize, w.web.layoutW)
	}
	// A crisp repaint is scheduled.
	if wake, ok := r.router.WakeupTime(); !ok || wake.Sub(r.now) <= 0 || wake.Sub(r.now) > resizeSettle {
		t.Fatalf("no deferred repaint: wake=%v ok=%v (now %v)", wake, ok, r.now)
	}
	// Still dragging, but resizeSettle after the last layout: a throttled one.
	at(60*time.Millisecond, 880)
	if w.web.cacheSize.X != 880 {
		t.Fatalf("throttled re-layout: cache %v, want 880", w.web.cacheSize)
	}
	at(16*time.Millisecond, 900)
	if w.web.cacheSize.X != 880 {
		t.Fatalf("blit after the throttled layout: cache %v, want 880", w.web.cacheSize)
	}
	// The resize stops: the scheduled wake-up lays the page out crisp.
	wake, ok := r.router.WakeupTime()
	if !ok || wake.Sub(r.now) <= 0 {
		t.Fatalf("no crisp repaint scheduled: %v %v", wake, ok)
	}
	at(wake.Sub(r.now)-time.Millisecond, 900)
	if w.web.cacheSize.X != 880 {
		t.Fatalf("before the wake-up: cache %v, want the 880 blit", w.web.cacheSize)
	}
	at(time.Millisecond, 900)
	if w.web.cacheSize.X != 900 || math.Abs(w.web.layoutW-900) > 0.5 {
		t.Fatalf("after the resize: cache %v layoutW %.0f, want 900", w.web.cacheSize, w.web.layoutW)
	}
	// A single quick change after a quiet spell, then nothing: crisp
	// resizeSettle after the last change at the latest.
	at(time.Second, 900)
	at(16*time.Millisecond, 920)
	at(16*time.Millisecond, 940)
	if w.web.cacheSize.X != 920 {
		t.Fatalf("blit: cache %v, want 920", w.web.cacheSize)
	}
	at(resizeSettle, 940)
	if w.web.cacheSize.X != 940 {
		t.Fatalf("resizeSettle after the last change: cache %v, want 940", w.web.cacheSize)
	}
}

func TestResizeBlitDecision(t *testing.T) {
	for range 50 {
		var w Tab
		ws := &w.web
		t0 := time.Unix(1000, 0)
		sz := image.Pt(800, 600)
		if w.resizeBlit(t0, sz, 1) {
			t.Fatal("no cache: blit")
		}
		ws.cacheValid, ws.cacheSize, ws.cacheScale = true, sz, 1
		if w.resizeBlit(t0, sz, 1) {
			t.Fatal("same size: blit")
		}
		big := image.Pt(900, 600)
		if w.resizeBlit(t0.Add(time.Second), big, 1) {
			t.Fatal("first resize after a quiet spell: blit")
		}
		if !w.resizeBlit(t0.Add(time.Second+16*time.Millisecond), image.Pt(910, 600), 1) {
			t.Fatal("second resize within resizeSettle: no blit")
		}
		if w.resizeBlit(t0.Add(time.Second+16*time.Millisecond), image.Pt(910, 600), 2) {
			t.Fatal("zoom change: blit")
		}
		if w.resizeBlit(time.Time{}, image.Pt(920, 600), 1) {
			t.Fatal("no clock (headless): blit")
		}
	}
}

// ---- Bug 4: the + button

func TestNewTabPlusButton(t *testing.T) {
	page := writeHTML(t, "one.html", `<!doctype html><title>One</title><p>one</p>`)
	w := open(t, page).win
	r := newRig(image.Pt(1000, 700))
	run := func() { r.frame(16*time.Millisecond, w.Frame) }
	run()
	run()
	if w.Tabs() != 1 {
		t.Fatalf("Tabs() = %d, want 1", w.Tabs())
	}
	plus := w.plusRect
	if plus.Dx() != 28 || plus.Empty() {
		t.Fatalf("plusRect %v, want 28 px wide", plus)
	}

	// Hovering + shows the hand cursor.
	c := plus.Min.Add(plus.Size().Div(2))
	r.pointer(pointer.Move, float32(c.X), float32(c.Y), 0)
	run()
	if got := r.router.Cursor(); got != pointer.CursorPointer {
		t.Fatalf("cursor over + = %v, want CursorPointer", got)
	}

	// Clicking + opens a tab, shows it and focuses its address bar.
	r.click(float32(c.X), float32(c.Y))
	run()
	if w.Tabs() != 2 || w.cur != 1 {
		t.Fatalf("after + Tabs() = %d cur = %d, want 2 1", w.Tabs(), w.cur)
	}
	run()
	if !r.router.Source().Focused(&w.tab().bar) {
		t.Fatal("the new tab's address bar is not focused")
	}

	// A click on the first tab picks it, and opens nothing.
	r.click(40, 20)
	run()
	if w.Tabs() != 2 || w.cur != 0 {
		t.Fatalf("click on tab 1: Tabs() = %d cur = %d, want 2 0", w.Tabs(), w.cur)
	}
	settle(t, w)
}

func TestPlusStaysOnScreenWithManyTabs(t *testing.T) {
	page := writeHTML(t, "one.html", `<!doctype html><title>One</title><p>one</p>`)
	w := open(t, page).win
	for range 20 {
		w.openTab(page, true)
	}
	settle(t, w)
	r := newRig(image.Pt(600, 500))
	run := func() { r.frame(16*time.Millisecond, w.Frame) }
	run()
	run()
	if w.plusRect.Max.X > 600 || w.plusRect.Min.X < 0 {
		t.Fatalf("+ at %v, off a 600 px strip", w.plusRect)
	}
	n := w.Tabs()
	c := w.plusRect.Min.Add(w.plusRect.Size().Div(2))
	r.click(float32(c.X), float32(c.Y))
	run()
	if w.Tabs() != n+1 {
		t.Fatalf("+ with %d tabs: Tabs() = %d, want %d", n, w.Tabs(), n+1)
	}
	settle(t, w)
}

func TestVisibleTabs(t *testing.T) {
	for range 50 {
		for _, c := range []struct{ n, cur, fit, first, last int }{
			{1, 0, 5, 0, 1}, {5, 4, 5, 0, 5}, {10, 0, 4, 0, 4}, {10, 3, 4, 0, 4},
			{10, 4, 4, 1, 5}, {10, 9, 4, 6, 10}, {10, 5, 1, 5, 6},
		} {
			f, l := visibleTabs(c.n, c.cur, c.fit)
			if f != c.first || l != c.last || c.cur < f || c.cur >= l {
				t.Fatalf("visibleTabs(%d, %d, %d) = %d, %d, want %d, %d", c.n, c.cur, c.fit, f, l, c.first, c.last)
			}
		}
	}
}
