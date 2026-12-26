package gomiumgio

import (
	"image"
	"math"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
)

// The wheel moves the box under the mouse, its bar can be dragged, and a
// script's scrolling moves the window. What the window shows is then what it
// would show if it were painted from nothing.
func TestWheelInABox(t *testing.T) {
	waitLikeTheWindow(t)
	rows := ""
	for _, c := range []string{"#f00", "#0f0", "#00f", "#ff0", "#0ff"} {
		rows += `<div style="height:200px;background:` + c + `">` + c + `</div>`
	}
	w := open(t, writeHTML(t, "box.html", `<!doctype html><body style="margin:0">
		<div id=a style="height:200px;width:400px;overflow:auto;border:1px solid">`+rows+`</div>`+rows+rows))
	r := newRig(image.Pt(800, 600))
	run := func(n int) {
		for range n {
			r.frame(16*time.Millisecond, w.webView)
			w.takeBack(-1)
		}
	}
	run(4)
	at := func() float64 {
		_, y := w.WebPage().ScrollOffset(w.WebPage().Doc.ByID("a"))
		return math.Round(y)
	}
	same := func(what string) {
		t.Helper()
		got := append([]byte(nil), w.PaintWebViewport(r.size, 1).Pix...)
		w.web.dirtyPaint = true
		want := w.PaintWebViewport(r.size, 1).Pix
		if string(got) != string(want) {
			t.Errorf("%s: the window doesn't show the page", what)
		}
	}
	wheel := func(x, y, by float32) {
		r.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(x, y), Scroll: f32.Pt(0, by)})
	}
	wheel(100, 100, 120)
	run(2)
	if y := at(); y <= 0 || y >= 120 {
		t.Errorf("the box is at %v soon after the wheel", y)
	}
	run(60)
	if y := at(); y != 120 || w.web.scrollY != 0 {
		t.Errorf("the box is at %v and the page at %v, want 120 and 0", y, w.web.scrollY)
	}
	same("wheel")
	wheel(600, 100, 100)
	run(60)
	if y := at(); y != 120 || w.web.scrollY != 100 {
		t.Errorf("beside the box: it is at %v and the page at %v, want 120 and 100", y, w.web.scrollY)
	}
	if _, err := w.WebPage().EvalConsole(`scrollTo(0, 50)`); err != nil {
		t.Fatal(err)
	}
	run(3)
	if w.web.scrollY != 50 {
		t.Errorf("a script moved the page to %v, want 50", w.web.scrollY)
	}
	w.scrollWebBy(-50)
	run(1)
	bar, ok := w.WebPage().ScrollBarAt(100, 100)
	if !ok {
		t.Fatal("no scroll bar")
	}
	r.pointer(pointer.Press, float32(bar.X-4), float32(bar.Thumb+5), pointer.ButtonPrimary)
	r.pointer(pointer.Move, float32(bar.X-4), 1000, pointer.ButtonPrimary)
	r.pointer(pointer.Release, float32(bar.X-4), 1000, 0)
	run(3)
	if y := at(); y < 799 || y > 801 {
		t.Errorf("dragging the bar down moved the box to %v, want 800", y)
	}
	same("drag")
	r.router.Source().Execute(key.FocusCmd{Tag: &w.web.viewTag})
	r.click(100, 100)
	run(3)
	r.router.Queue(key.Event{Name: key.NamePageUp, State: key.Press})
	run(60)
	if y := at(); y < 620 || y > 640 {
		t.Errorf("Page Up in the box moved it to %v", y)
	}
	press := func(name key.Name) (box, page float64) {
		r.router.Queue(key.Event{Name: name, State: key.Press})
		run(60)
		return at(), w.web.scrollY
	}
	// Keys move the box until it is at its end, and then the page.
	was := at()
	if y, page := press(key.NameDownArrow); y <= was || page != 0 {
		t.Errorf("the arrow moved the box from %v to %v and the page to %v", was, y, page)
	}
	if y, page := press(key.NameEnd); y != 800 || page != 0 {
		t.Errorf("End moved the box to %v and the page to %v, want 800 and 0", y, page)
	}
	if y, page := press(key.NamePageDown); y != 800 || page < 200 {
		t.Errorf("Page Down at the end of the box: it is at %v and the page at %v", y, page)
	}
	w.scrollWebBy(-1e6)
	run(1)
	// So does the wheel, once it has been still.
	wheel(100, 100, -100)
	run(60)
	wheel(100, 100, 300)
	run(60)
	if y := at(); y != 800 || w.web.scrollY != 0 {
		t.Errorf("the wheel moved the box to %v and the page to %v, want 800 and 0", y, w.web.scrollY)
	}
	wheel(100, 100, 100)
	run(60)
	if y := at(); y != 800 || w.web.scrollY != 100 {
		t.Errorf("the wheel at the end of the box: it is at %v and the page at %v, want 800 and 100", y, w.web.scrollY)
	}
}

func TestKeyScrollFromDOMFocus(t *testing.T) {
	waitLikeTheWindow(t)
	w := open(t, writeHTML(t, "focusbox.html", `<!doctype html><body style="margin:0">
		<div id=a style="height:200px;width:400px;overflow:auto">
			<div id=f tabindex=0 style="height:50px">focus</div>
			<div style="height:900px"></div>
		</div>
		<div style="height:1200px"></div>`))
	r := newRig(image.Pt(800, 600))
	run := func(n int) {
		for range n {
			r.frame(16*time.Millisecond, w.win.Frame)
			w.takeBack(-1)
		}
	}
	run(6)
	if err := w.WebPage().Eval(`document.getElementById("f").focus({preventScroll: true})`, "test"); err != nil {
		t.Fatal(err)
	}
	run(6)
	if w.web.inner.keys != nil {
		t.Fatalf("expected inner.keys nil without click, got %v", w.web.inner.keys)
	}
	if w.web.focused == nil || w.web.focused.Get("id") != "f" {
		t.Fatalf("expected focused node f, got %v", w.web.focused)
	}
	r.router.Queue(key.Event{Name: key.NameDownArrow, State: key.Press})
	r.router.Queue(key.Event{Name: key.NameDownArrow, State: key.Release})
	run(60)
	_, boxY := w.WebPage().ScrollOffset(w.WebPage().Doc.ByID("a"))
	if boxY <= 0 {
		t.Errorf("ArrowDown with DOM-focused child did not scroll box (boxY=%v, pageY=%v)", boxY, w.web.scrollY)
	}
	if w.web.scrollY != 0 {
		t.Errorf("ArrowDown leaked to page scroll (boxY=%v, pageY=%v)", boxY, w.web.scrollY)
	}
}
