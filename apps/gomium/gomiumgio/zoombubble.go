package gomiumgio

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
)

// The bubble with the zoom (chrome/browser/ui/views/location_bar/
// zoom_bubble_view.cc). It comes by itself when a key or the wheel has changed
// the zoom, and then goes again, or by a click on the lens in the address bar,
// and then stays.

const (
	zoomShown     = 1500 * time.Millisecond // kBubbleCloseDelayDefault
	zoomShownLong = 5 * time.Second         // kBubbleCloseDelayLong: once a button in it was used
	zoomW         = unit.Dp(260)
	zoomH         = unit.Dp(52)
)

// zoomBubble is a window's.
type zoomBubble struct {
	tab  *Tab // whose zoom it shows; nil: it isn't open
	url  string
	auto bool // it goes by itself
	long bool
	end  time.Time // when it goes; zero: it isn't counted yet, or the mouse is over it

	out, in, reset widget.Clickable
	tag, over      int
	inside         bool
	icon           image.Rectangle // the lens
	at             map[string]image.Rectangle
	area           image.Rectangle
}

// zoomBy does what a key or the wheel asks for, and shows the zoom.
func (w *Tab) zoomBy(step func()) {
	before := w.ZoomPercent()
	step()
	if now := w.ZoomPercent(); now == before && now == 100 {
		return
	}
	if b := &w.win.zoomed; b.tab == w {
		b.end = time.Time{}
		return
	}
	w.showZoom(true)
}

func (w *Tab) showZoom(auto bool) {
	w.win.shutStar(true)
	w.win.zoomed = zoomBubble{tab: w, url: w.currentURL(), auto: auto}
}

func (w *Window) shutZoom() { w.zoomed.tab = nil }

// zoomIcon draws the lens with its right side at right, and returns where the
// next one may end. It is there while the zoom isn't 100% or the bubble is open.
func (w *Tab) zoomIcon(gtx layout.Context, right, high int) int {
	b, percent := &w.win.zoomed, w.ZoomPercent()
	open := b.tab == w
	if percent == 100 && !open {
		return right
	}
	d := gtx.Dp(24)
	r := image.Rect(right-d, (high-d)/2, right, (high+d)/2)
	if open {
		b.icon = r.Add(w.omni.rect.Min)
	}
	name, bg := "zoom-more", color.NRGBA{}
	if percent < 100 {
		name = "zoom-less"
	}
	if open {
		bg = withAlpha(w.pal.ink, 0x18)
	}
	w.win.iconButton(gtx, &w.zoomBtn, r, name, 20, d/2, bg, w.pal.icon, true)
	w.win.hint(&w.zoomBtn, fmt.Sprintf("Zoom: %d%%", percent))
	return r.Min.X - gtx.Dp(8)
}

// zoomOverlay draws the bubble and does what is clicked in it.
func (w *Tab) zoomOverlay(gtx layout.Context) {
	b := &w.win.zoomed
	if b.tab == nil {
		return
	}
	if b.tab != w || w.currentURL() != b.url {
		w.win.shutZoom()
		return
	}
	for _, c := range []struct {
		c  *widget.Clickable
		do func()
	}{{&b.out, w.ZoomOut}, {&b.in, w.ZoomIn}, {&b.reset, w.ResetZoom}} {
		if c.c.Clicked(gtx) {
			c.do()
			b.long, b.end = true, time.Time{}
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &b.tag, Kinds: pointer.Press | pointer.Move | pointer.Leave})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		in := e.Kind != pointer.Leave && e.Position.Round().In(b.area)
		if in != b.inside {
			b.inside, b.end = in, time.Time{}
		}
		if e.Kind == pointer.Press && !in && !e.Position.Round().In(b.icon) { // the lens closes it by itself
			w.win.shutZoom()
			return
		}
	}
	if b.auto && !b.inside {
		if b.end.IsZero() {
			b.end = gtx.Now.Add(zoomShown)
			if b.long {
				b.end = gtx.Now.Add(zoomShownLong)
			}
		}
		if !gtx.Now.Before(b.end) {
			w.win.shutZoom()
			gtx.Execute(op.InvalidateCmd{}) // the lens may go with it
			return
		}
		gtx.Execute(op.InvalidateCmd{At: b.end})
	}
	func() { // a press beside it closes it, and is still what it is there
		defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &b.tag)
	}()
	b.area = w.bubbleAt(gtx, w.omni.rect.Max.X-gtx.Dp(zoomW), &b.at, zoomW, w.zoomInside)
}

func (w *Tab) zoomInside(gtx layout.Context, width int, at map[string]image.Rectangle) int {
	b := &w.win.zoomed
	high, dp := gtx.Dp(zoomH), func(v float32) int { return int(math.Round(float64(v * gtx.Metric.PxPerDp))) }
	percent, steps := w.ZoomPercent(), w.win.zoomSteps()
	w.win.labelMid(gtx, fmt.Sprintf("%d%%", percent), 13, w.pal.ink, image.Rect(dp(17), 0, dp(100), high))

	sign := func(c *widget.Clickable, name, says string, mid float32, long float32, cross, on bool) {
		r := image.Rect(dp(mid-12), dp(14), dp(mid-12)+dp(24), dp(14)+dp(24))
		at[name] = r
		defer op.Offset(r.Min).Push(gtx.Ops).Pop()
		gtx := gtx
		gtx.Constraints = layout.Exact(r.Size())
		if !on {
			gtx = gtx.Disabled()
		}
		c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			ink := w.pal.dim
			if !on {
				ink = withAlpha(ink, 0x61)
			} else if c.Hovered() {
				rrect(gtx, r.Size(), r.Dx()/2, w.win.shade(0x14))
			}
			l, thick := dp(long), max(1, dp(1.6))
			bar := func(size image.Point) {
				defer op.Offset(r.Size().Sub(size).Div(2)).Push(gtx.Ops).Pop()
				rrect(gtx, size, 0, ink)
			}
			bar(image.Pt(l, thick))
			if cross { // in two halves, for a color that lets something through
				half := (l - thick) / 2
				for _, y := range []int{(r.Dy() - l) / 2, (r.Dy()-thick)/2 + thick} {
					st := op.Offset(image.Pt((r.Dx()-thick)/2, y)).Push(gtx.Ops)
					rrect(gtx, image.Pt(thick, half), 0, ink)
					st.Pop()
				}
			}
			return layout.Dimensions{Size: r.Size()}
		})
		w.win.hint(c, says)
	}
	sign(&b.out, "out", "Make text smaller", 121.2, 10.4, false, w.Zoom() > steps[0]+0.001)
	sign(&b.in, "in", "Make text larger", 155.2, 11.2, true, w.Zoom() < steps[len(steps)-1]-0.001)

	r := image.Rect(dp(179.2), dp(7.2), width-dp(16.8), dp(44.8))
	at["reset"] = r
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(r.Size())
	ink, line := w.pal.accent, rgb(0x047db7)
	if w.pal.light {
		line = rgb(0xa8c7fa)
	}
	on := percent != 100
	if !on {
		gtx = gtx.Disabled()
		ink, line = withAlpha(w.pal.ink, 0x61), withAlpha(w.pal.ink, 0x1f)
	}
	b.reset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bg, _ := w.bubbleColors()
		if on && b.reset.Hovered() {
			bg = over(bg, ink, 0x14)
		}
		rrect(gtx, r.Size(), r.Dy()/2, line)
		in := op.Offset(image.Pt(1, 1)).Push(gtx.Ops)
		rrect(gtx, r.Size().Sub(image.Pt(2, 2)), r.Dy()/2-1, bg)
		in.Pop()
		wide := w.win.weighedWidth(gtx, "Reset", 13, font.Medium)
		w.win.labelMidIn(gtx, medium, "Reset", 13, ink, image.Rect((r.Dx()-wide)/2, 0, r.Dx(), r.Dy()))
		return layout.Dimensions{Size: r.Size()}
	})
	w.win.hint(&b.reset, "Reset to default zoom level")
	return high
}

// wheelZoom zooms by a turn of the wheel with Ctrl held, a step for each notch
// (WebContentsImpl::HandleWheelEvent), and says if it was one. On a Mac the
// wheel scrolls then too.
func (w *Tab) wheelZoom(t wheelTurn) bool {
	if !t.held.Ctrl || onMac {
		return false
	}
	ws := &w.web
	ws.zoomRest += t.notches
	for ; ws.zoomRest <= -0.5; ws.zoomRest++ {
		w.zoomBy(w.ZoomIn)
	}
	for ; ws.zoomRest >= 0.5; ws.zoomRest-- {
		w.zoomBy(w.ZoomOut)
	}
	return true
}
