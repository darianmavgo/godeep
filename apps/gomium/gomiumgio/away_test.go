package gomiumgio

import (
	"image"
	"testing"
	"time"

	"gioui.org/cpurender"
	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
)

// While a script runs, the window goes on: it scrolls the last picture and
// keeps clicks and keys for the page.
func TestWindowGoesOnWhileAScriptRuns(t *testing.T) {
	waitLikeTheWindow(t)
	page := writeHTML(t, "busy.html", `<!doctype html><title>before</title><body style="margin:0">
		<input id=in style="display:block;margin:0;width:200px;height:30px">
		<div id=d style="height:100px;background:#eee" onclick="this.textContent='clicked'"></div><div style="height:3000px"></div>
		<script>window.busy=()=>setTimeout(()=>{const t=Date.now();while(Date.now()-t<600);document.title="after"},0)</script>`)
	w := open(t, page)
	r := newRig(image.Pt(800, 600))
	run := func() time.Duration {
		t0 := time.Now()
		r.frame(16*time.Millisecond, w.webView)
		return time.Since(t0)
	}
	run()
	run()
	r.router.Source().Execute(key.FocusCmd{Tag: &w.web.viewTag})
	click := func(x, y float32) {
		r.router.Queue(
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(x, y)},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(x, y)})
	}
	click(20, 15)
	run()
	if _, err := w.WebPage().EvalConsole(`busy()`); err != nil {
		t.Fatal(err)
	}
	for i := 0; w.web.away == nil && i < 20; i++ {
		run()
	}
	if w.web.away == nil {
		t.Fatal("the script didn't run apart from the window")
	}
	if got := w.title(); got != "before" {
		t.Errorf("the title is %q while the script runs", got)
	}
	r.router.Queue(key.EditEvent{Text: "typed"})
	click(20, 80)
	run()
	r.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(300, 300), Scroll: f32.Pt(0, 20)})
	if took := run(); took > 200*time.Millisecond {
		t.Errorf("a frame took %v", took)
	}
	if w.web.away == nil {
		t.Fatal("the page came back before the script's end")
	}
	if w.web.scrollY != 20 {
		t.Errorf("scrolled to %v while the script ran, not 20", w.web.scrollY)
	}
	if !w.takeBack(-1) {
		t.Fatal("the page didn't come back")
	}
	for i := 0; i < 100 && (i == 0 || w.web.away != nil || len(w.web.held) > 0); i++ {
		run()
		w.takeBack(-1)
	}
	eval := func(expr string) string {
		v, err := w.WebPage().EvalConsole(expr)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if got := w.title(); got != "after" {
		t.Errorf("the title is %q after the script", got)
	}
	if got := eval(`document.getElementById("d").textContent`); got != `clicked` && got != `"clicked"` {
		t.Errorf("the click came to %s", got)
	}
	if got := eval(`document.getElementById("in").value`); got != `typed` && got != `"typed"` {
		t.Errorf("the keys came to %s", got)
	}
	if got := eval(`scrollY`); got != "20" {
		t.Errorf("the page is scrolled to %s, not 20", got)
	}
}

// A tab can close, or go to another page, while the page's script runs.
func TestLeavingAPageWhileItsScriptRuns(t *testing.T) {
	waitLikeTheWindow(t)
	page := writeHTML(t, "busy.html", `<!doctype html><title>x</title><script>window.busy=()=>setTimeout(()=>{const t=Date.now();while(Date.now()-t<300);},0)</script><p>text`)
	w := open(t, page)
	r := newRig(image.Pt(400, 300))
	r.frame(16*time.Millisecond, w.webView)
	if _, err := w.WebPage().EvalConsole(`busy()`); err != nil {
		t.Fatal(err)
	}
	for i := 0; w.web.away == nil && i < 20; i++ {
		r.frame(16*time.Millisecond, w.webView)
	}
	a := w.web.away
	if a == nil {
		t.Fatal("the script didn't run apart from the window")
	}
	w.web.reset()
	if w.web.has() {
		t.Error("the tab still has the page")
	}
	select {
	case <-a.done:
	case <-time.After(10 * time.Second):
		t.Fatal("the script never ended")
	}
	if a.state.Load() != awayLeft {
		t.Error("the page wasn't closed")
	}
}

// A click's own script can be long too. Meanwhile what comes into view is
// there, without the bar that stays in place.
func TestWindowGoesOnWhileAClickRuns(t *testing.T) {
	waitLikeTheWindow(t)
	page := writeHTML(t, "click.html", `<!doctype html><title>x</title><body style="margin:0">
		<div style="position:fixed;top:0;left:0;width:100%;height:20px;background:#00f"></div>
		<div id=d style="height:600px;background:#eee" onclick="const t=Date.now();while(Date.now()-t<600);this.textContent='done'"></div>
		<div style="height:100px;background:#0f0"></div><div style="height:3000px;background:#f00"></div>`)
	w := open(t, page)
	r := newRig(image.Pt(800, 600))
	for i := 0; i < 40; i++ {
		r.frame(16*time.Millisecond, w.webView)
	}
	r.router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(300, 300)},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(300, 300)})
	t0 := time.Now()
	r.frame(16*time.Millisecond, w.webView)
	if took := time.Since(t0); took > 300*time.Millisecond {
		t.Errorf("the frame with the click took %v", took)
	}
	if w.web.away == nil {
		t.Fatal("the click's script didn't run apart from the window")
	}
	w.scrollWebBy(200)
	r.frame(16*time.Millisecond, w.webView)
	if w.web.away == nil {
		t.Fatal("the script ended too soon for this test")
	}
	img := image.NewRGBA(image.Rectangle{Max: r.size})
	var cr cpurender.Renderer
	cr.Render(img, &r.ops)
	if c := img.RGBAAt(300, 450); c.G != 0xff || c.R != 0 {
		t.Errorf("the box that came into view is %v, not green", c)
	}
	if c := img.RGBAAt(300, 550); c.R != 0xff || c.G != 0 {
		t.Errorf("the box that came into view after it is %v, not red", c)
	}
	w.scrollWebBy(-100)
	if !w.takeBack(-1) {
		t.Fatal("the page didn't come back")
	}
	r.frame(16*time.Millisecond, w.webView)
	if v, _ := w.WebPage().EvalConsole(`document.getElementById("d").textContent`); v != "done" && v != `"done"` {
		t.Errorf("the click came to %s", v)
	}
	w.web.reset()
	if w.web.margin.img != nil {
		t.Error("the margin outlives the page")
	}
}
