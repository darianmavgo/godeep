package gomiumgio

import (
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	"gioui.org/cpurender"
	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/layout"
)

// The small window with a page's video: it plays on when its tab is behind
// another, and its buttons do what Chromium's do.
func TestPictureInPicture(t *testing.T) {
	film, err := os.ReadFile("../../../pkg/web/content/testdata/pictures-av1.webm")
	if err != nil {
		t.Fatal(err)
	}
	page := writeHTML(t, "film.html", `<!doctype html><title>film</title><body style="margin:0">
		<video id=v muted loop style="width:480px;height:270px" src="data:video/webm;base64,`+base64.StdEncoding.EncodeToString(film)+`"></video>
		<script>v.play(); document.onclick = () => v.requestPictureInPicture().then(() => document.title = "small", (e) => document.title = e.message);
		v.onleavepictureinpicture = () => document.title = "left " + v.paused</script>`)
	other := writeHTML(t, "other.html", `<!doctype html><title>other</title>`)
	w := open(t, page)
	win := w.win
	var fl *Floating
	raised := 0
	win.opt.OpenFloat = func(f *Floating) { fl = f }
	w.opt.OpenFloat = win.opt.OpenFloat
	win.opt.Raise = func() { raised++ }
	w.reload()
	r := newRig(image.Pt(1000, 700))
	step := func() { r.frame(16*time.Millisecond, win.Frame); time.Sleep(3 * time.Millisecond) }
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(); {
			if time.Now().After(end) {
				t.Fatalf("%s: never; the title is %q", what, w.title())
			}
			step()
		}
	}
	eval := func(s string) string {
		v, err := w.WebPage().EvalConsole(s)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Trim(v, `"`)
	}
	until("playing", func() bool { return !w.loading && w.web.has() && eval(`v.currentTime > 0`) == "true" })
	enter := func() {
		t.Helper()
		r.click(700, 600)
		until("the small window", func() bool { return w.title() == "small" })
	}
	enter()
	if fl == nil {
		t.Fatal("no window")
	}

	wide, high := fl.Size()
	small := newRig(image.Pt(int(wide), int(high)))
	img := image.NewRGBA(image.Rectangle{Max: small.size})
	var cr cpurender.Renderer
	draw := func() {
		small.frame(16*time.Millisecond, func(gtx layout.Context) { fl.Frame(gtx) })
		cr.Render(img, &small.ops)
	}
	win.openTab(other, true)
	until("the other tab", func() bool { return win.tab() != w && win.tab().title() == "other" })
	seen := map[*image.NRGBA]bool{}
	for end := time.Now().Add(10 * time.Second); len(seen) < 10 && time.Now().Before(end); {
		step()
		draw()
		seen[fl.f.Picture()] = true
	}
	if len(seen) < 10 {
		t.Errorf("%d pictures behind another tab", len(seen))
	}

	// The buttons are there while the pointer is.
	x, y := float32(wide), float32(high)
	if a, _ := small.router.ActionAt(f32.Pt(x/2, 60)); a != system.ActionMove {
		t.Errorf("the picture moves the window: %v", a)
	}
	click := func(px, py float32) {
		small.pointer(pointer.Move, px, py, 0)
		draw()
		draw()
		if a, _ := small.router.ActionAt(f32.Pt(px, py)); a != 0 {
			t.Errorf("a button at %v,%v moves the window", px, py)
		}
		small.click(px, py)
		draw()
	}
	small.pointer(pointer.Move, x/2, 60, 0)
	draw()
	draw()
	if dir := os.Getenv("FLOAT_SHOT"); dir != "" {
		f, _ := os.Create(dir)
		_ = png.Encode(f, img)
		_ = f.Close()
	}
	mid := (34 + y - 64) / 2
	click(x/2, mid)
	until("paused", func() bool { return eval(`v.paused`) == "true" })
	click(x/2, mid)
	until("playing again", func() bool { return eval(`v.paused`) == "false" })
	small.pointer(pointer.Leave, x/2, mid, 0)
	draw()
	draw()
	if a, _ := small.router.ActionAt(f32.Pt(x/2, mid)); a != system.ActionMove {
		t.Errorf("the controls stay when the pointer has gone")
	}

	// Back to the tab: it is shown, and plays on.
	click(x-4-24-12, 17)
	if !fl.Gone() {
		t.Error("the window stays")
	}
	until("back", func() bool { return win.tab() == w && w.title() == "left false" })
	if raised != 1 {
		t.Errorf("raised %d times", raised)
	}
	// Closed: it is paused.
	enter()
	small.pointer(pointer.Move, x/2, 60, 0)
	draw()
	click(x-4-12, 17)
	until("closed", func() bool { return w.title() == "left true" })
	if win.tab().web.page.Floating() {
		t.Error("it still floats")
	}
}

// While the window is minimized its pages go on, as hidden ones.
func TestMinimizedWindow(t *testing.T) {
	page := writeHTML(t, "timer.html", `<!doctype html><title>shown</title><script>let n = 0; setInterval(() => { if (document.hidden) document.title = "hidden " + ++n }, 100)</script>`)
	w := open(t, page)
	r := newRig(image.Pt(800, 600))
	r.frame(16*time.Millisecond, w.win.Frame)
	for end := time.Now().Add(10 * time.Second); w.title() != "hidden 2" && time.Now().Before(end); time.Sleep(3 * time.Millisecond) {
		r.frame(500*time.Millisecond, w.win.Unseen)
	}
	if w.title() != "hidden 2" {
		t.Errorf("title %q", w.title())
	}
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(3 * time.Millisecond) {
		r.frame(16*time.Millisecond, w.win.Frame)
		if w.takeBack(0) && !w.web.page.Hidden() {
			return
		}
	}
	t.Error("still hidden in a window that is shown")
}
