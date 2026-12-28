package gomiumgio

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"time"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/darianmavgo/gomium/web/content"
)

// Floating is the small window with a video of a page, picture in picture. It
// looks as Chromium's does (chrome/browser/ui/views/overlay). Its goroutine is
// not that of the browser's window.
type Floating struct {
	f    *content.Float
	th   *material.Theme
	wake chan struct{}

	// Light is that the host mixes colors as light, and not their values.
	Light bool
	// Minimize, if it is set, puts the window away for a while.
	Minimize func()
	// Uses, if it is set, is told where the window takes the pointer itself, in
	// pixels, when that changes: the rest moves it.
	Uses func([]image.Rectangle)
	back func() // shows the page

	uses, used []image.Rectangle // in this frame, and what Uses knows

	img   *image.NRGBA // what shown was made from
	shown paint.ImageOp

	small, home, shut, play, less, more widget.Clickable
	hover                               bool
	movedAt                             time.Time
	at                                  f32.Point

	bar     int  // a tag: the time line
	drag    bool // it is held, at the part to of the whole
	to      float64
	resumes bool // it played before that
}

// Sizes in dp and times of video_overlay_window_views.cc.
const (
	floatTop       = 34
	floatBottom    = 64
	floatScrim     = 160
	floatSmall     = 24
	floatPlay      = 48
	floatAction    = 28
	floatHide      = 2500 * time.Millisecond
	floatSeek      = 10
	floatBarInset  = 8 // of the line in its room
	floatBarMargin = 12
)

func newFloating(th *material.Theme, f *content.Float, back func()) *Floating {
	w := &Floating{f: f, th: th, wake: make(chan struct{}, 1), back: back}
	f.Watch(func() {
		select {
		case w.wake <- struct{}{}:
		default:
		}
	})
	return w
}

// Size is how large the window begins. MinSize and MaxSize are how small and large it gets, in dp.
func (w *Floating) Size() (width, height unit.Dp) { return unit.Dp(w.f.Size.X), unit.Dp(w.f.Size.Y) }
func (w *Floating) MinSize() (width, height unit.Dp) {
	return content.FloatMinW, content.FloatMinH
}

func (w *Floating) MaxSize() (width, height unit.Dp) { return unit.Dp(w.f.Most.X), unit.Dp(w.f.Most.Y) }

// Shape is the size of the video, whose shape the window keeps.
func (w *Floating) Shape() image.Point { return w.f.Video }

// Title is the window's name for the system.
func (w *Floating) Title() string { return "Picture in picture" }

// Wake gets a value when the window is to be drawn again.
func (w *Floating) Wake() <-chan struct{} { return w.wake }

// Gone reports whether the window is to close: the page is done with it.
func (w *Floating) Gone() bool { return w.f.Closed() }

// Closed is that the window has closed, by whomever.
func (w *Floating) Closed() {
	if !w.f.Closed() {
		w.f.Close()
	}
}

// dimmed is black that covers as much as alpha does where the values of colors
// are mixed, as in Chromium.
func (w *Floating) dimmed(alpha uint8) color.NRGBA {
	if w.Light {
		alpha = uint8(math.Round(255 * (1 - math.Pow(1-float64(alpha)/255, 2.2))))
	}
	return color.NRGBA{A: alpha}
}

// Frame draws the window.
func (w *Floating) Frame(gtx layout.Context) layout.Dimensions {
	size := gtx.Constraints.Max
	ratio := float64(gtx.Metric.PxPerDp)
	if ratio <= 0 {
		ratio = 1
	}
	w.f.Resized(image.Pt(int(math.Round(float64(size.X)/ratio)), int(math.Round(float64(size.Y)/ratio))), ratio)
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, color.NRGBA{A: 255})
	w.picture(gtx, size)

	event.Op(gtx.Ops, w)
	move := clip.Rect{Max: size}.Push(gtx.Ops)
	system.ActionInputOp(system.ActionMove).Add(gtx.Ops) // all that isn't a button moves it
	move.Pop()
	for {
		e, ok := gtx.Event(pointer.Filter{Target: w, Kinds: pointer.Enter | pointer.Leave | pointer.Move | pointer.Press})
		if !ok {
			break
		}
		if e, ok := e.(pointer.Event); ok {
			if e.Kind == pointer.Leave {
				w.hover = false
			} else if !w.hover || e.Position != w.at {
				w.hover, w.at, w.movedAt = true, e.Position, gtx.Now
			}
		}
	}
	w.uses = w.uses[:0]
	s := w.f.State()
	w.clicks(gtx, s)
	if left := floatHide - gtx.Now.Sub(w.movedAt); w.drag || w.hover && left > 0 {
		w.controls(gtx, size, s)
		if !w.drag {
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(left)})
		}
	}
	if w.Uses != nil && !slices.Equal(w.uses, w.used) {
		w.used = slices.Clone(w.uses)
		w.Uses(slices.Clone(w.uses))
	}
	return layout.Dimensions{Size: size}
}

// picture draws the video in the middle, as large as it fits.
func (w *Floating) picture(gtx layout.Context, size image.Point) {
	img := w.f.Picture()
	if img == nil || img.Rect.Empty() {
		return
	}
	if img != w.img {
		w.img, w.shown = img, paint.NewImageOp(img)
	}
	v := w.f.Video
	k := min(float32(size.X)/float32(v.X), float32(size.Y)/float32(v.Y))
	wide, high := float32(v.X)*k, float32(v.Y)*k
	off := f32.Pt(float32(math.Round(float64(float32(size.X)-wide)/2)), float32(math.Round(float64(float32(size.Y)-high)/2)))
	at := f32.Affine2D{}.Scale(f32.Point{}, f32.Pt(wide/float32(img.Rect.Dx()), high/float32(img.Rect.Dy()))).Offset(off)
	defer op.Affine(at).Push(gtx.Ops).Pop()
	defer clip.Rect{Max: img.Rect.Size()}.Push(gtx.Ops).Pop()
	w.shown.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

func (w *Floating) clicks(gtx layout.Context, s content.FloatState) {
	if w.small.Clicked(gtx) && w.Minimize != nil {
		w.Minimize()
	}
	if w.home.Clicked(gtx) {
		w.f.Back()
		w.back()
	}
	if w.shut.Clicked(gtx) {
		w.f.Close()
	}
	if w.play.Clicked(gtx) {
		w.f.Play(!s.Playing)
	}
	if w.less.Clicked(gtx) {
		w.f.Seek(max(0, s.At-floatSeek))
	}
	if w.more.Clicked(gtx) {
		w.f.Seek(min(s.Length, s.At+floatSeek))
	}
}

func (w *Floating) controls(gtx layout.Context, size image.Point, s content.FloatState) {
	paint.Fill(gtx.Ops, w.dimmed(0x66))
	high := gtx.Dp(floatScrim)
	scrim := func(r image.Rectangle, from, to color.NRGBA) {
		defer clip.Rect(r).Push(gtx.Ops).Pop()
		paint.LinearGradientOp{Stop1: layout.FPt(r.Min), Stop2: layout.FPt(image.Pt(r.Min.X, r.Max.Y)), Color1: from, Color2: to}.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
	}
	scrim(image.Rect(0, 0, size.X, high), w.dimmed(0xcd), color.NRGBA{})
	scrim(image.Rect(0, size.Y-high, size.X, size.Y), color.NRGBA{}, w.dimmed(0xcd))

	white := rgb(0xffffff)
	// Above: the site, and the window's buttons.
	w.text(gtx, w.f.Origin, 13, white, image.Rect(gtx.Dp(12), gtx.Dp(5), size.X-gtx.Dp(80), gtx.Dp(5+24)))
	for i, b := range []struct {
		c    *widget.Clickable
		icon string
		on   bool
	}{{&w.shut, "floatclose", true}, {&w.home, "backtotab", true}, {&w.small, "floatminimize", w.Minimize != nil}} {
		if b.on {
			x := size.X - gtx.Dp(unit.Dp(4+24*i)) - gtx.Dp(floatSmall)
			w.button(gtx, b.c, image.Rect(x, gtx.Dp(5), x+gtx.Dp(floatSmall), gtx.Dp(5+floatSmall)), b.icon, 16, color.NRGBA{}, white)
		}
	}
	// In the middle: play, and ten seconds back or on.
	mid := image.Pt(size.X/2, (gtx.Dp(floatTop)+size.Y-gtx.Dp(floatBottom))/2)
	around := func(x int, d unit.Dp) image.Rectangle {
		n := gtx.Dp(d)
		return image.Rectangle{Max: image.Pt(n, n)}.Add(image.Pt(x-n/2, mid.Y-n/2))
	}
	if !w.drag {
		icon, back, ink := "floatpause", color.NRGBA{255, 255, 255, 0x33}, white
		switch {
		case s.Ended:
			icon = "floatreplay"
		case !s.Playing:
			icon, back, ink = "floatplay", rgb(0x004a77), rgb(0xc2e7ff)
		}
		w.button(gtx, &w.play, around(mid.X, floatPlay), icon, 24, back, ink)
		if s.Length > 0 {
			away := gtx.Dp(floatPlay/2 + 16 + floatAction/2)
			w.button(gtx, &w.less, around(mid.X-away, floatAction), "back10", 20, color.NRGBA{}, white)
			w.button(gtx, &w.more, around(mid.X+away, floatAction), "forward10", 20, color.NRGBA{}, white)
		}
	}
	// Below: the time line, and the time.
	label := "Live"
	if s.Length > 0 {
		w.timeline(gtx, size, s)
		at := s.At
		if w.drag {
			at = w.to * s.Length
		}
		label = floatTime(at) + " / " + floatTime(s.Length)
	}
	w.text(gtx, label, 12, white, image.Rect(gtx.Dp(16), size.Y-gtx.Dp(26), size.X-gtx.Dp(16), size.Y-gtx.Dp(10)))
}

// floatTime is a time as h:mm:ss or m:ss.
func floatTime(s float64) string {
	n := int(max(0, s))
	if n >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", n/3600, n/60%60, n%60)
	}
	return fmt.Sprintf("%d:%02d", n/60, n%60)
}

func (w *Floating) timeline(gtx layout.Context, size image.Point, s content.FloatState) {
	r := image.Rect(gtx.Dp(floatBarMargin), size.Y-gtx.Dp(floatBottom-4), size.X-gtx.Dp(floatBarMargin), size.Y-gtx.Dp(floatBottom-4-26))
	w.uses = append(w.uses, r)
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	defer clip.Rect{Max: r.Size()}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &w.bar)
	pointer.CursorPointer.Add(gtx.Ops)
	inset := float32(gtx.Dp(floatBarInset))
	wide := float32(r.Dx()) - 2*inset
	for {
		e, ok := gtx.Event(pointer.Filter{Target: &w.bar, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		e1, ok := e.(pointer.Event)
		if !ok {
			continue
		}
		if e1.Kind == pointer.Press || w.drag && e1.Kind != pointer.Cancel {
			w.to = float64(min(1, max(0, (e1.Position.X-inset)/wide)))
		}
		switch e1.Kind {
		case pointer.Press: // while it is held the video stands still
			w.drag, w.resumes = true, s.Playing
			if s.Playing {
				w.f.Play(false)
			}
			w.f.Seek(w.to * s.Length)
		case pointer.Drag:
			if w.drag {
				w.f.Seek(w.to * s.Length)
			}
		default:
			if w.drag {
				if e1.Kind == pointer.Release {
					w.f.Seek(w.to * s.Length)
				}
				if w.resumes {
					w.f.Play(true)
				}
			}
			w.drag = false
		}
	}
	part := s.At / s.Length
	if w.drag {
		part = w.to
	}
	dp := float32(gtx.Metric.PxPerDp)
	if dp <= 0 {
		dp = 1
	}
	x, mid := inset+wide*float32(min(1, max(0, part))), float32(r.Dy())/2
	bar := func(from, to, high float32, c color.NRGBA) {
		if to <= from {
			return
		}
		var p clip.Path
		p.Begin(gtx.Ops)
		roundBox(&p, from, mid-high/2, to, mid+high/2, min(high, to-from)/2)
		paint.FillShape(gtx.Ops, c, clip.Outline{Path: p.End()}.Op())
	}
	thick := 2 * dp
	if w.drag {
		thick = 4 * dp
	}
	done, rest := rgb(0xa8c7fa), color.NRGBA{0xe3, 0xe3, 0xe3, 0x61}
	bar(inset, x-6*dp, thick, done)
	bar(x-2*dp, x+2*dp, 16*dp, done)
	bar(x+6*dp, inset+wide, thick, rest)
}

func (w *Floating) button(gtx layout.Context, c *widget.Clickable, r image.Rectangle, icon string, px unit.Dp, back, ink color.NRGBA) {
	w.uses = append(w.uses, r)
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(r.Size())
	c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if back.A > 0 {
			rrect(gtx, r.Size(), r.Dx()/2, back)
		}
		if c.Hovered() {
			rrect(gtx, r.Size(), r.Dx()/2, color.NRGBA{255, 255, 255, 0x1a})
		}
		pointer.CursorPointer.Add(gtx.Ops)
		drawIcon(gtx, icon, r.Size().Div(2), gtx.Dp(px), ink)
		return layout.Dimensions{Size: r.Size()}
	})
}

func (w *Floating) text(gtx layout.Context, s string, size unit.Sp, c color.NRGBA, r image.Rectangle) {
	gtx.Constraints = layout.Constraints{Max: r.Size()}
	l := material.Label(w.th, size, s)
	l.Color, l.MaxLines, l.Font = c, 1, prose
	m := op.Record(gtx.Ops)
	d := l.Layout(gtx)
	call := m.Stop()
	defer op.Offset(image.Pt(r.Min.X, r.Min.Y+(r.Dy()-d.Size.Y)/2)).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
}

// float opens the small window for a video of the tab's page. It runs where the
// page does.
func (w *Tab) float(f *content.Float) bool {
	open := w.opt.OpenFloat
	if open == nil {
		return false
	}
	fl := newFloating(w.th, f, func() { w.win.askShow(w) })
	w.win.profile.floats(f)
	open(fl)
	return true
}

// floats notes the window that is about to open. A browser has only one: that of
// another page goes, and its video plays on where it was.
func (p *Profile) floats(f *content.Float) {
	p.floatMu.Lock()
	last := p.float
	p.float = f
	p.floatMu.Unlock()
	if last != nil && !last.SamePage(f) && !last.Closed() {
		last.Back()
	}
}

// askShow has the window come to the front with the tab t. Any goroutine can ask.
func (w *Window) askShow(t *Tab) {
	w.wanted.Store(t)
	t.poke()
}

func (w *Window) showWanted() {
	t := w.wanted.Swap(nil)
	for i, o := range w.tabs {
		if t != nil && o == t {
			w.setCur(i)
			if w.opt.Raise != nil {
				w.opt.Raise()
			}
		}
	}
}

// Unseen is Frame while the window is minimized: every tab is behind others.
func (w *Window) Unseen(gtx layout.Context) {
	w.frames.Lock()
	defer w.frames.Unlock()
	gtx.Metric.PxPerSp = gtx.Metric.PxPerDp
	w.minimized = true
	defer func() { w.minimized = false }()
	for _, t := range w.tabs {
		t.behind.Store(true)
		t.do(t.receive)
	}
	w.renderers()
	w.sweep(gtx.Now)
	w.serveSoon()
	w.serveScripts()
	w.showWanted()
	w.tidyKept()
	for _, t := range w.tabs {
		t.do(func() { t.unseenTools(gtx) })
		t.do(func() { t.runUnseen(gtx) })
	}
	if at := w.keepTabs(gtx.Now); !at.IsZero() {
		gtx.Execute(op.InvalidateCmd{At: at})
	}
}
