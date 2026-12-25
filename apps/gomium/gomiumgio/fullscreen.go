package gomiumgio

import (
	"image"
	"image/color"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// fullTold is how long the window says how to leave the full screen.
const fullTold = 4 * time.Second

// fullState is the window while a page has all of it.
type fullState struct {
	tab   *Tab // whose page it is; nil: none
	since time.Time
	size  image.Point // the window's; it changes when someone else ends it
	was   bool        // the window had the full screen before the page asked
	grown bool        // it has got it for the page

	// These stay when the page gives it back.
	on     bool      // the window is to have the full screen
	turned time.Time // when the page or the size last changed
	person bool      // the person asked for it with F11 or in the menu
	told   time.Time // since when it says how to leave that
}

// fullSteady is how long the window's size must stay before a page is told
// that it is there: it can get to the full screen in steps.
const fullSteady = 150 * time.Millisecond

// fullPage reports whether the page wants the whole window. While its scripts
// run elsewhere the last answer stands.
func (w *Tab) fullPage() bool {
	if w.web.away == nil {
		w.web.full = w.web.page.Fullscreen()
	}
	return w.web.full
}

// leaveFull ends it from the window's side.
func (w *Tab) leaveFull() {
	if w.web.away != nil && !w.takeBack(50*time.Millisecond) {
		return // the next frame asks again
	}
	w.web.page.ExitFullscreen()
	w.web.full = false
}

// fullscreen gives the shown page the whole window, and the window the whole
// screen, for as long as the page asks for it. It reports whether it has it.
func (w *Window) fullscreen(gtx layout.Context) bool {
	f := &w.full
	size := gtx.Constraints.Max
	for i, t := range w.tabs { // as in Chromium, another tab ends it
		if i != w.cur && t.web.full {
			t.leaveFull()
		}
	}
	t := w.tab()
	want := t.fullPage()
	screen := w.opt.Fullscreen
	if want && f.tab == t && f.grown && size != f.size && screen != nil && !screen.On() {
		t.leaveFull() // someone ended it with the window's own keys
		want = t.web.full
	}
	if size != f.size || want != (f.tab != nil) {
		f.turned = gtx.Now
	}
	switch {
	case want && f.tab == nil:
		*f = fullState{tab: t, since: gtx.Now, on: true, turned: gtx.Now, person: f.person, told: f.told}
		if screen != nil {
			if f.was = screen.On(); !f.was {
				screen.Set(true)
			}
		}
	case want:
		f.tab = t
	case f.tab != nil:
		if screen != nil && !f.was && screen.On() {
			screen.Set(false)
		}
		*f = fullState{on: f.was, turned: gtx.Now, person: f.person, told: f.told}
	}
	if f.person && screen.On() {
		if f.told.IsZero() {
			f.told = gtx.Now
		}
	} else if !f.told.IsZero() { // it was there, and is no longer
		f.person, f.told = false, time.Time{}
	}
	if want && !f.grown && screen != nil && screen.On() {
		f.grown = true
	}
	f.size = size
	if t.web.away == nil {
		steady := gtx.Now.Sub(f.turned)
		t.web.page.FullSized(steady >= fullSteady && (screen == nil || screen.On() == f.on))
		if steady < fullSteady {
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(fullSteady - steady)})
		}
	}
	return want || !f.told.IsZero()
}

// toggleFull is F11: the page has the whole screen until F11 is pressed again.
func (w *Window) toggleFull() {
	screen := w.opt.Fullscreen
	if screen == nil {
		return
	}
	f := &w.full
	if f.tab != nil && !f.person { // a page has it: that ends
		f.tab.leaveFull()
		return
	}
	f.person = !screen.On()
	f.on = f.person
	if f.tab != nil {
		f.tab.leaveFull()
	}
	screen.Set(f.person)
}

// fullHint says for a while how to get back, over the page.
func (w *Window) fullHint(gtx layout.Context) {
	since, say := w.full.since, "Press Esc to exit full screen"
	if w.full.tab == nil {
		if since, say = w.full.told, "Press F11 to exit full screen"; onMac {
			say = "Press " + keysFor(cmdFullScreen) + " to exit full screen"
		}
	}
	left := fullTold - gtx.Now.Sub(since)
	if left <= 0 {
		return
	}
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(left)})
	m := op.Record(gtx.Ops)
	d := w.label(gtx, say, unit.Sp(16), color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	text := m.Stop()
	padX, padY := gtx.Dp(20), gtx.Dp(12)
	box := image.Pt(d.Size.X+2*padX, d.Size.Y+2*padY)
	defer op.Offset(image.Pt((gtx.Constraints.Max.X-box.X)/2, gtx.Dp(45))).Push(gtx.Ops).Pop()
	defer clip.UniformRRect(image.Rectangle{Max: box}, gtx.Dp(4)).Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, color.NRGBA{A: 0xcc})
	defer op.Offset(image.Pt(padX, padY)).Push(gtx.Ops).Pop()
	text.Add(gtx.Ops)
}
