package content

import (
	"image"
	"math"
	"slices"
	"strings"
	"time"

	"godeep/board/clock"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
	"github.com/darianmavgo/gomium/web/paint"
)

// scrolling is where the boxes that scroll in a page are scrolled to.
type scrolling struct {
	at    map[*dom.Node][2]float64
	tell  []*dom.Node // those whose "scroll" event is due
	count int         // of times that one of them was scrolled
	asked *[2]float64 // where a script wants the window
	jumps []*dom.Node // what scripts have scrolled since the last "scroll" events
	led   tasks       // what led to those, while somebody wants to know
	ends  []scrollEnd // the "scrollend" events that are to come
	glide []*glide    // what scripts scroll smoothly

	glides int      // of times that a script asked for it
	over   [][2]any // the arguments of the __glided that are to come

	snaps   map[*dom.Node]*snapping // the document is for the window
	resnaps bool                    // it is being found out what snaps
	chosen  map[*dom.Node]bool      // what a script or the user has scrolled
	snapped []snapEvent             // that are due
	nudged  *dom.Node               // what the user scrolls in steps
	nudge   [2]float64              // the last of them

	// What the wheel moves, until it has been still for a moment. nil is the
	// window.
	wheel   *dom.Node
	wheelAt time.Time
	goal    [2]float64 // where wheel is going
	going   bool
}

// scrollEnd is when the scrolling of a box, or of the document, is over unless
// it goes on.
type scrollEnd struct {
	of   *dom.Node
	at   time.Time
	hand bool // the user scrolls it
}

// scrollRest is how long what the user scrolls must be still before it has ended.
const scrollRest = 150 * time.Millisecond

// wheelRest is how long the wheel must be still before it can move something
// else than what it moved last.
const wheelRest = 250 * time.Millisecond

// scrollBoxes puts what is in the boxes of a new layout where it was.
func (p *Page) scrollBoxes(root *layout.Box) {
	for n := range p.scroll.at {
		up := n
		for up != nil && up != p.Doc {
			up = up.Up()
		}
		if up == nil {
			delete(p.scroll.at, n)
		}
	}
	layout.ScrollTo(root, p.scroll.at)
}

// scrollBox scrolls the box of n and reports whether it moved.
func (p *Page) scrollBox(n *dom.Node, x, y float64) bool {
	b := p.boxIndex().Box(n)
	if b == nil || math.IsNaN(x) || math.IsNaN(y) || !b.ScrollTo(x, y) {
		return false
	}
	if p.scroll.at == nil {
		p.scroll.at = map[*dom.Node][2]float64{}
	}
	if b.Scrolled == [2]float64{} {
		delete(p.scroll.at, n)
	} else {
		p.scroll.at[n] = b.Scrolled
	}
	p.boxes = nil // it has where they were
	p.scroll.count++
	for _, m := range p.scroll.tell {
		if m == n {
			return true
		}
	}
	p.scroll.tell = append(p.scroll.tell, n)
	return true
}

// ScrollElement scrolls what is in n so that x, y of it is at its top left.
func (p *Page) ScrollElement(n *dom.Node, x, y float64) {
	p.scroll.going = p.scroll.going && p.scroll.wheel != n
	p.StopGlide(n)
	p.chosenBy(n)
	if p.scrollBox(n, x, y) {
		p.scroll.jumps = append(p.scroll.jumps, n)
		p.scroll.led.note(p, n, "scroll")
		p.frameDirty = true
	}
}

// atStart reports whether what is in n is certain not to be scrolled, without a layout.
func (p *Page) atStart(n *dom.Node) bool {
	_, moved := p.scroll.at[n]
	return !moved && !p.maySnap() && !strings.Contains(n.Attr["style"], "scroll-")
}

// StaysAtStart scrolls what is in n to its start, if it is certain to be there, and
// reports whether it is.
func (p *Page) StaysAtStart(n *dom.Node) bool {
	if !p.atStart(n) || p.glideOf(n) != nil {
		return false
	}
	p.chosenBy(n)
	return true
}

// ScrollOffset is how far what is in n is scrolled.
func (p *Page) ScrollOffset(n *dom.Node) (x, y float64) {
	if p.atStart(n) {
		return 0, 0
	}
	b := p.boxIndex().Box(n) // it may have less in it now, or be hidden
	if b == nil {
		return 0, 0
	}
	return b.Scrolled[0], b.Scrolled[1]
}

// CanScroll reports whether n has a layout box that is a scroll container
// (overflow other than visible/clip).
func (p *Page) CanScroll(n *dom.Node) bool {
	b := p.boxIndex().Box(n)
	return b != nil && b.Scrolls()
}

// ScrollWindow is ScrollTo for a script: the window follows.
func (p *Page) ScrollWindow(x, y float64) {
	p.StopGlide(nil)
	p.chosenBy(p.Doc)
	p.ScrollTo(x, y)
	p.scroll.jumps = append(p.scroll.jumps, p.Doc)
	p.scroll.led.note(p, p.Doc, "scroll")
	p.scroll.asked = &[2]float64{p.scrollX, p.scrollY}
}

// ScrollAsked is where a script has scrolled the window to since the last call.
func (p *Page) ScrollAsked() (x, y float64, ok bool) {
	if p == nil || p.scroll.asked == nil {
		return 0, 0, false
	}
	at := *p.scroll.asked
	p.scroll.asked = nil
	return at[0] + p.spot.x, at[1] + p.spot.y, true
}

// tellScrolled sends the "scroll" events that are due, and the "scrollend"
// events of what is still. It returns how long until the next of those, 0 for
// none.
func (p *Page) tellScrolled(now time.Time) time.Duration {
	if p.styler != nil && p.styler.Snaps() && (p.stylesDirty || p.boxDirty || p.lastBox == nil) {
		p.ensureBox() // what it was snapped to may have moved
	}
	wait := p.stepGlides(now)
	if w := p.tellLook(now); w > 0 {
		wait = minWait(wait, w)
	}
	if w := p.stepFling(now); w > 0 {
		wait = minWait(wait, w)
	}
	s := &p.scroll
	tell, jumps := s.tell, s.jumps
	s.tell, s.jumps = nil, nil
	if at := [2]float64{p.scrollX, p.scrollY}; at != p.tickScrolled {
		p.tickScrolled = at
		p.seen.closed = true
		tell = append([]*dom.Node{p.Doc}, tell...)
		if !slices.Contains(jumps, p.Doc) {
			p.chosenBy(p.Doc)
		}
	}
	for _, n := range tell {
		end := scrollEnd{of: n, at: now}
		if p.glideOf(n) != nil {
			end.at = now.Add(time.Hour) // when it is there
		} else if !slices.Contains(jumps, n) {
			end.at, end.hand = now.Add(scrollRest), true
			if sn := s.snaps[n]; sn != nil {
				if at, _, ok := p.scrolledTo(n); ok {
					_, target, _ := p.restOf(sn, p.handWay(n, at))
					p.tellSnapping(n, sn, target)
				}
			}
		}
		s.ends = append(slices.DeleteFunc(s.ends, func(e scrollEnd) bool { return e.of == n }), end)
	}
	for _, n := range tell {
		s.led.run(p, n, func() { p.tellScroller(n, "scroll") })
	}
	if len(tell) > 0 && p.Runtime != nil {
		_, _ = p.Runtime.Call("__scheduleObserverCheck")
	}
	var over []scrollEnd
	s.ends = slices.DeleteFunc(s.ends, func(e scrollEnd) bool {
		if left := e.at.Sub(now); left > 0 {
			wait = minWait(wait, left)
			return false
		}
		if f := p.press.finger; f != nil && f.scrolls || p.fling != nil { // it may go on
			wait = minWait(wait, 16*time.Millisecond)
			return false
		}
		over = append(over, e)
		return true
	})
	over = slices.DeleteFunc(over, func(e scrollEnd) bool {
		if e.hand && p.letGo(e.of) {
			wait = minWait(wait, 16*time.Millisecond)
			return true
		}
		if sn := s.snaps[e.of]; sn != nil {
			p.tellSnapped(e.of, sn)
			if sn.late {
				p.snapAgain(e.of, sn)
				wait = minWait(wait, 16*time.Millisecond)
			}
		}
		return false
	})
	p.sendSnapEvents()
	for _, e := range over {
		p.tellScroller(e.of, "scrollend")
	}
	return wait
}

// tellScroller sends the event kind to n, a box or the document.
func (p *Page) tellScroller(n *dom.Node, kind string) {
	if p.Runtime != nil {
		_, _ = p.Runtime.Call("__dispatchEventByID", p.JSDOM.ID(n), kind, n == p.Doc)
	}
}

// ScrollerAt is the element that a wheel over a point of the document scrolls
// by dx, dy: the innermost that isn't at its end, or that keeps scrolling to itself. It is nil for the window.
func (p *Page) ScrollerAt(docX, docY, dx, dy float64) *dom.Node {
	return p.scrollerFrom(p.HitTest(docX, docY), dx, dy)
}

func (p *Page) scrollerFrom(n *dom.Node, dx, dy float64) *dom.Node {
	for ; n != nil; n = n.Up() {
		b := p.boxIndex().Box(n)
		_, byX, byY := b.Scrollable()
		if !byX && !byY {
			continue
		}
		lo, hi := b.ScrollLimits()
		at := b.Scrolled
		if byY && (dy > 0 && at[1] < hi[1]-0.5 || dy < 0 && at[1] > lo[1]+0.5) ||
			byX && (dx > 0 && at[0] < hi[0]-0.5 || dx < 0 && at[0] > lo[0]+0.5) {
			return n
		}
		if b.Style.KeepScroll && (hi[0]-lo[0] > 0.5 || hi[1]-lo[1] > 0.5) {
			return n
		}
	}
	return nil
}

// Wheel scrolls the box under a point of the document by dx, dy, or starts to
// if smooth is set: StepWheel does the rest. took is false if the window is to
// scroll. What moved is in part.
func (p *Page) Wheel(docX, docY, dx, dy float64, smooth bool, now time.Time) (part image.Rectangle, took bool) {
	if p.wheelPlayer(docX, docY, dy) {
		return part, true
	}
	s := &p.scroll
	if now.Sub(s.wheelAt) > wheelRest || s.wheel != nil && p.boxIndex().Box(s.wheel) == nil {
		s.wheel, s.going = p.ScrollerAt(docX, docY, dx, dy), false
	}
	s.wheelAt = now
	if s.wheel == nil {
		if n, moved := p.scrollFrame(docX, docY, dx, dy); moved {
			p.frameDirty = true
			x, y, w, h, _ := p.Rect(n)
			return image.Rect(int(x+p.scrollX)-1, int(y+p.scrollY)-1, int(x+p.scrollX+w)+2, int(y+p.scrollY+h)+2), true
		}
	}
	if s.wheel == nil {
		return part, false
	}
	return p.push(dx, dy, smooth), true
}

// push scrolls what the wheel moves on by dx, dy.
func (p *Page) push(dx, dy float64, smooth bool) (part image.Rectangle) {
	s := &p.scroll
	p.StopGlide(s.wheel)
	p.chosenBy(s.wheel)
	b := p.boxIndex().Box(s.wheel)
	_, byX, byY := b.Scrollable()
	if !s.going {
		s.goal = b.Scrolled
	}
	lo, hi := b.ScrollLimits()
	if byX {
		s.goal[0] = max(lo[0], min(hi[0], s.goal[0]+dx))
	}
	if byY {
		s.goal[1] = max(lo[1], min(hi[1], s.goal[1]+dy))
	}
	if s.going = true; smooth {
		p.Nudged(s.wheel, dx, dy)
	} else if s.nudged == s.wheel {
		s.nudged = nil // a trackpad says itself where it ends
	}
	part, _ = p.StepWheel(map[bool]float64{true: 0.35, false: 1}[smooth])
	return part
}

// ScrollFrom scrolls the innermost box around n that can still go that way by
// dy, but not by more than most of what it shows unless whole is set. took is
// false if the window is to scroll.
func (p *Page) ScrollFrom(n *dom.Node, dy float64, whole bool) (part image.Rectangle, took bool) {
	if n = p.scrollerFrom(n, 0, dy); n == nil {
		return part, false
	}
	s := &p.scroll
	if s.wheel != n {
		s.wheel, s.going = n, false
	}
	s.wheelAt = time.Time{}
	if b := p.boxIndex().Box(n); !whole {
		most := max(20, b.H*0.85)
		dy = max(-most, min(most, dy))
	}
	return p.push(0, dy, true), true
}

// StepWheel moves what the wheel moves on by a part of the way that is left.
func (p *Page) StepWheel(by float64) (part image.Rectangle, going bool) {
	s := &p.scroll
	if p == nil || !s.going {
		return part, false
	}
	b := p.boxIndex().Box(s.wheel)
	if b == nil {
		s.going = false
		return part, false
	}
	dx, dy := s.goal[0]-b.Scrolled[0], s.goal[1]-b.Scrolled[1]
	if math.Abs(dx) < 0.5 && math.Abs(dy) < 0.5 {
		by = 1
	}
	s.going = by < 1
	if p.scrollBox(s.wheel, b.Scrolled[0]+dx*by, b.Scrolled[1]+dy*by) {
		if x, y, w, h, ok := p.Rect(s.wheel); ok {
			x, y = x+p.scrollX, y+p.scrollY
			part = image.Rect(int(math.Floor(x)), int(math.Floor(y)), int(math.Ceil(x+w)), int(math.Ceil(y+h)))
		}
	}
	return part, s.going
}

// PaintPart paints again what is in part, in CSS pixels of the document, of a
// dst that RenderViewport painted.
func (p *Page) PaintPart(dst *image.NRGBA, scale float64, part image.Rectangle) (painted image.Rectangle) {
	if p.lastBox == nil || part.Empty() {
		return painted
	}
	end, start := p.traceFrame(), clock.Now()
	if p.eyes() {
		paint.PaintView(dst, p.lastBox, scale, p.viewRect(dst.Rect, scale))
		p.see(dst, scale)
		end(dst, scale, start)
		p.flashPaints()
		return dst.Rect
	}
	px := func(v int) int { return int(math.Round(float64(v) * scale)) }
	painted = image.Rect(px(part.Min.X)-1, px(part.Min.Y)-1, px(part.Max.X)+1, px(part.Max.Y)+1).Intersect(dst.Rect)
	if !painted.Empty() && p.oldIndex().Backdrops {
		painted = paint.Blurred(p.lastBox, scale, p.viewRect(dst.Rect, scale), painted)
	}
	paint.PaintPartOf(dst, p.lastBox, scale, painted, p.viewRect(dst.Rect, scale))
	end(dst, scale, start)
	p.flashPaints()
	return painted
}

// ScrollBar is the scroll bar of a box in the page, in CSS pixels of the
// window: where its thumb is, and what it is of.
type ScrollBar struct {
	Of         *dom.Node
	X, Top, H  float64 // the right end of the bar, and the track
	Thumb      float64 // the top of the thumb
	ThumbH     float64
	At, Range  float64
	X0, Y0, Y1 float64 // the left, top and bottom of the box
}

// ScrollBarOf is the scroll bar of n, if it scrolls down.
func (p *Page) ScrollBarOf(n *dom.Node) (bar ScrollBar, ok bool) {
	if p == nil || n == nil || p.emu.Emulation != nil && p.emu.NoBars {
		return bar, false
	}
	b := p.boxIndex().Box(n)
	_, _, byY := b.Scrollable()
	if !byY {
		return bar, false
	}
	lo, hi := b.ScrollLimits()
	my := hi[1] - lo[1]
	x, y, w, h, _ := p.Rect(n)
	top, tall := y+b.BorderW[0], h-b.BorderW[0]-b.BorderW[2]
	if my <= 0 || tall < 30 {
		return bar, false
	}
	bar = ScrollBar{Of: n, X: x + w - b.BorderW[1] + b.Bar[1], Top: top, H: tall, At: b.Scrolled[1] - lo[1], Range: my, X0: x, Y0: y, Y1: y + h}
	bar.ThumbH = max(20, tall*tall/(tall+my))
	bar.Thumb = top + (tall-bar.ThumbH)*bar.At/my
	return bar, true
}

// ScrollBarAt is the scroll bar of the innermost box that scrolls down under a
// point of the document.
func (p *Page) ScrollBarAt(docX, docY float64) (bar ScrollBar, ok bool) {
	for n := p.HitTest(docX, docY); n != nil; n = n.Up() {
		if bar, ok = p.ScrollBarOf(n); ok {
			return bar, true
		}
	}
	return bar, false
}

// DragScrollBar puts the top of the thumb of n's scroll bar at top.
func (p *Page) DragScrollBar(n *dom.Node, top float64) (part image.Rectangle) {
	bar, ok := p.ScrollBarOf(n)
	if !ok || bar.H <= bar.ThumbH {
		return part
	}
	s := &p.scroll
	s.wheel, s.going = n, true
	b := p.boxIndex().Box(n)
	lo, _ := b.ScrollLimits()
	s.goal = [2]float64{b.Scrolled[0], lo[1] + bar.Range*max(0, min(1, (top-bar.Top)/(bar.H-bar.ThumbH)))}
	part, _ = p.StepWheel(1)
	return part
}
