package gomiumgio

import (
	"image"
	"strings"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/text"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// A line that says what is under the mouse, once that has rested there: a button
// of the window, or what a page gives a title (ui/views/corewm/tooltip_*.cc).
const (
	tipAfter = 500 * time.Millisecond
	tipStays = 10 * time.Second
	tipWidth = 800
	tipMost  = 2048 // characters
	tipRight = 10   // of the mouse
	tipBelow = 15
)

// tip is what a tooltip is of, and what it says.
type tip struct {
	of   any
	says string
}

type tooltips struct {
	mouse image.Point
	in    bool
	next  tip // of this frame
	tip
	since time.Time
	shown bool
	shut  bool // a click or a key has closed it, until the mouse is on something else
	at    image.Point
	area  image.Rectangle // where it is drawn, for tests
}

// hint has c say what it is for.
func (w *Window) hint(c *widget.Clickable, says string) {
	if c.Hovered() {
		w.tips.next = tip{c, says}
	}
}

// close closes the tooltip, for a key or a click.
func (t *tooltips) close() { t.shown, t.shut = false, true }

// layoutTip follows the mouse and draws the tooltip over everything else.
func (w *Window) layoutTip(gtx layout.Context) {
	t := &w.tips
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: t, Kinds: pointer.Move | pointer.Enter | pointer.Leave | pointer.Press | pointer.Drag})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		t.mouse, t.in = e.Position.Round(), e.Kind != pointer.Leave
		if e.Kind == pointer.Press || e.Kind == pointer.Drag {
			t.close()
		}
	}
	func() {
		defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, t)
	}()
	next := t.next
	if tab := w.tab(); next.of == nil && tab.web.mouse.in {
		next = tab.web.tip
	}
	t.next, t.area = tip{}, image.Rectangle{}
	if next.says = strings.TrimSpace(next.says); !t.in || next.says == "" || len(w.menu.items) > 0 {
		next = tip{}
	}
	if next != t.tip {
		t.tip, t.since, t.shown, t.shut = next, gtx.Now, false, false
	}
	if t.says == "" || t.shut {
		return
	}
	if !t.shown {
		if at := t.since.Add(tipAfter); gtx.Now.Before(at) {
			gtx.Execute(op.InvalidateCmd{At: at})
			return
		}
		t.shown, t.since, t.at = true, gtx.Now, t.mouse
	}
	if at := t.since.Add(tipStays); gtx.Now.Before(at) {
		gtx.Execute(op.InvalidateCmd{At: at})
	} else {
		t.close()
		return
	}
	w.drawTip(gtx)
}

func (w *Window) drawTip(gtx layout.Context) {
	t, all := &w.tips, gtx.Constraints.Max
	l := material.Label(w.th, 12, shortened(t.says, tipMost))
	l.Font, l.Color, l.WrapPolicy = prose, withAlpha(w.pal.ink, 0xde), text.WrapHeuristically
	x, top, bottom := gtx.Dp(8), gtx.Dp(4), gtx.Dp(5)
	m := op.Record(gtx.Ops)
	in := gtx
	in.Constraints = layout.Constraints{Max: image.Pt(max(1, min(gtx.Dp(tipWidth), all.X)-2*x), max(1, all.Y))}
	d := l.Layout(in)
	call := m.Stop()
	size := d.Size.Add(image.Pt(2*x, top+bottom))
	at := t.at.Add(image.Pt(gtx.Dp(tipRight), gtx.Dp(tipBelow)))
	at.X = max(0, min(at.X, all.X-size.X))
	if at.Y+size.Y > all.Y {
		at.Y = max(0, t.at.Y-size.Y)
	}
	t.area = image.Rectangle{Min: at, Max: at.Add(size)}
	fillAt(gtx, l.Color, t.area)
	bg := w.pal.strip
	if w.pal.light {
		bg = w.pal.page
	}
	line := max(1, gtx.Dp(1))
	fillAt(gtx, bg, t.area.Inset(line))
	defer op.Offset(at.Add(image.Pt(x, top))).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
}
