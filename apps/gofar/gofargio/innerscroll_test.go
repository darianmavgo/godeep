package gofargio

import (
	"image"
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
		return y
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
}
