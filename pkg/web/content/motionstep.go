package content

import (
	"image"
	"image/color"
	"math"
	"slices"
	"time"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
	"github.com/darianmavgo/gomium/web/paint"
)

// How often what moves is drawn. If that takes long there is as much time for
// the rest, and what moves out of sight is only looked at now and then.
const (
	motionFrame  = 16 * time.Millisecond
	slowestFrame = 250 * time.Millisecond
	motionAside  = 200 * time.Millisecond

	// A picture that takes longer to draw than this isn't drawn while what is
	// in it moves, only at the end: that would hold up all else.
	slowPicture = 25 * time.Millisecond
)

// TakeMoved returns the parts of the document, in CSS pixels, in which
// something has moved since the last call: they must be painted again
// (PaintPart). What Tick reports as dirty isn't among it.
func (p *Page) TakeMoved() []image.Rectangle {
	if p == nil {
		return nil
	}
	out := p.motions.parts
	if p.motions.parts = nil; len(out) > 0 {
		p.drawings++
	}
	return out
}

// MovedArea returns the total area in CSS pixels squared queued in motions.parts
// without consuming it.
func (p *Page) MovedArea() int {
	if p == nil {
		return 0
	}
	area := 0
	for _, r := range p.motions.parts {
		area += r.Dx() * r.Dy()
	}
	return area
}

// MovedIn tells the page how long it took to draw what TakeMoved returned.
func (p *Page) MovedIn(d time.Duration) {
	m := &p.motions
	m.cost = (m.cost + m.step + d) / 2
}

func (m *motions) gap() time.Duration { return min(slowestFrame, max(motionFrame, 2*m.cost)) }

// inMotion finds the elements that move now, and how long nothing else must be
// done for the page's motions. A wait of 0 has no end.
func (p *Page) inMotion() (movers []mover, wait time.Duration) {
	m := &p.motions
	if !m.shown || len(m.run) == 0 {
		return nil, 0
	}
	now := p.motionNow()
	since := p.Runtime.TaskNow() - m.last
	later := func(d float64) {
		if d, ok := p.motionWait(time.Duration(d)); ok {
			wait = minWait(wait, max(time.Millisecond, d))
		}
	}
	for who, runs := range m.of {
		moves, ends := false, false
		for _, run := range runs {
			at, rate := run.at(now), run.rate
			switch {
			case run.paused || p.MotionRate() == 0 || rate > 0 && at >= run.takes || rate < 0 && at < 0:
			case at >= run.takes:
				later(float64(at-run.takes) / -rate)
			case at < 0:
				if rate > 0 {
					later(float64(-at) / rate)
				}
			default:
				moves = true
				ends = ends || run.takes != math.MaxInt64
			}
		}
		if svgPart(who.n) && p.svgCache[pictureOf(who.n)].slow {
			continue
		}
		if !p.rendered(who) {
			p.forget(who, p.Runtime.TaskNow())
			continue
		}
		if !moves {
			continue
		}
		// A transition can bring it into view, but one that goes on for ever
		// is most often a hidden sign that something loads.
		if !ends && !p.inSight(who) && since < motionAside {
			wait = minWait(wait, motionAside-since)
			continue
		}
		movers = append(movers, who)
	}
	if len(movers) > 0 {
		wait = minWait(wait, max(time.Millisecond, m.gap()-since))
	}
	return movers, wait
}

// forget drops the animations that scripts started of an element that has been
// out of the page for a while.
func (p *Page) forget(who mover, now time.Duration) {
	for _, run := range slices.Clone(p.motions.of[who]) {
		if s := run.script; s != nil {
			switch {
			case isConnected(who.n):
				s.lost = 0
			case s.lost == 0:
				s.lost = max(1, now)
			case now-s.lost > 10*time.Second:
				p.dropMotion(run.key)
			}
		}
	}
}

// stepMotions moves on what moves, if it is time to. Only the boxes that do
// are touched, unless they push others.
func (p *Page) stepMotions() {
	m := &p.motions
	movers, _ := p.inMotion()
	now := p.Runtime.TaskNow()
	if len(movers) == 0 || now-m.last < m.gap()-3*time.Millisecond {
		return
	}
	m.last = now
	_, _ = p.Runtime.Call("__scheduleObserverCheck")
	for _, who := range movers {
		p.styler.Tick(who.n)
	}
	if p.stylesDirty || p.boxDirty || p.lastBox == nil {
		p.stylesDirty = true // all of it is looked at soon
		return
	}
	begun := time.Now()
	was := make([]image.Rectangle, len(movers))
	whole := false
	for i, who := range movers {
		var ok bool
		was[i], ok = p.reach(who)
		whole = whole || !ok
	}
	p.styler.SetScreen(p.screen())
	res := p.styler.Update(p.Doc)
	p.Styles = p.styler.Styles
	if p.startMotions(res.Moves) {
		p.stylesDirty = true
	}
	p.attachStyleImages(res.Changed)
	if p.darkens() {
		p.noteDirty("motion:dark")
		p.frameDirty, p.boxDirty = true, true
		return
	}
	if res.Layout {
		around := p.look(&res)
		if !p.layoutAround(&res, around) {
			p.noteDirty("motion:layout")
			p.frameDirty, p.boxDirty = true, true
			m.cost = (m.cost + time.Since(begun)) / 2
			return
		}
		rebindBoxStyles(p.lastBox, p.Styles)
		if !p.repaint(around) {
			whole = true
		}
	}
	for _, who := range movers {
		if svgPart(who.n) {
			continue
		}
		if b := p.oldIndex().Box(who.n); b != nil {
			rebindBoxStyles(b, p.Styles)
		} else {
			rebindBoxStyles(p.lastBox, p.Styles)
		}
	}
	p.retransform(res.Turned)
	p.recolor(res.Recolored)
	dirty := p.frameDirty
	if p.redraw(res.Drawn); !p.boxDirty {
		p.frameDirty = dirty // the parts are enough
	}
	if m.step = time.Since(begun); p.boxDirty {
		m.cost = (m.cost + m.step) / 2
		return
	}
	if whole {
		p.noteDirty("motion:whole")
		p.frameDirty = true
		return
	}
	view := p.windowPart()
	for i, who := range movers {
		is, _ := p.reach(who)
		if is = is.Union(was[i]).Intersect(view); !is.Empty() {
			m.moved(is)
		}
	}
}

// windowPart is what the window shows of the document.
func (p *Page) windowPart() image.Rectangle {
	return image.Rect(int(p.scrollX), int(p.scrollY)-1, int(math.Ceil(p.scrollX+p.viewportW)), int(math.Ceil(p.scrollY+p.viewportH))+1)
}

// redrawn has only n painted again, whose picture is another one. It reports
// false if that isn't enough.
func (p *Page) redrawn(n *dom.Node) bool {
	if !p.motions.shown {
		return false // nobody asks for the parts
	}
	r, ok := p.reachOf(mover{n: n}, true)
	if r = r.Intersect(p.windowPart()); ok && !r.Empty() {
		p.motions.moved(r)
	}
	return ok
}

// moved adds r to the parts, and joins it with those it touches.
func (m *motions) moved(r image.Rectangle) {
	for i := 0; i < len(m.parts); i++ {
		if m.parts[i].Overlaps(r) || len(m.parts) >= 8 {
			r = r.Union(m.parts[i])
			m.parts = append(m.parts[:i], m.parts[i+1:]...)
			i = -1
		}
	}
	m.parts = append(m.parts, r)
}

// recolor gives the text of these elements the color that they have now.
func (p *Page) recolor(moves []css.Move) {
	if len(moves) == 0 {
		return
	}
	of := make(map[mover]color.NRGBA, len(moves))
	for _, mv := range moves {
		of[mover{mv.Node, mv.Pseudo}] = mv.New.Color
	}
	layout.Recolor(p.lastBox, func(n *dom.Node) (color.NRGBA, bool) {
		who := mover{n: n}
		if n.Tag == "::before" || n.Tag == "::after" || n.Tag == "::backdrop" {
			who = mover{n.Parent, n.Tag}
		}
		c, ok := of[who]
		return c, ok
	})
}

// retransform moves the boxes whose transform is another one.
func (p *Page) retransform(moves []css.Move) {
	if len(moves) == 0 || p.lastBox == nil {
		return
	}
	ix := p.oldIndex()
	restack := false
	for _, mv := range moves {
		restack = restack || !mv.Old.SameLayer(mv.New)
		if mv.Old.Transform == mv.New.Transform && mv.Old.TransformOrigin == mv.New.TransformOrigin {
			continue
		}
		n := mv.Node
		if mv.Pseudo != "" {
			n = ix.Pseudo(n, mv.Pseudo)
		}
		if b := ix.Box(n); b != nil {
			restack = b.Retransform(mv.Old, mv.New) || restack
			p.boxesMoved = true
		}
	}
	if restack {
		layout.Stack(p.lastBox)
		p.boxes = nil
	}
}

// oldIndex is the index of the page's boxes. The places in it of what is in a
// line can be those from before a transform moved them.
func (p *Page) oldIndex() *layout.Index {
	if p.boxes == nil || p.boxesOf != p.lastBox {
		p.boxes, p.boxesOf, p.boxesMoved = p.boxes.Next(p.lastBox), p.lastBox, false
	}
	return p.boxes
}

// reach is the part of the document that who is drawn in. ok is false if it
// isn't known.
func (p *Page) reach(who mover) (r image.Rectangle, ok bool) { return p.reachOf(who, svgPart(who.n)) }

// reachOf is reach, of only the picture that who is if it is in a line and
// picture is set.
func (p *Page) reachOf(who mover, picture bool) (r image.Rectangle, ok bool) {
	if p.lastBox == nil {
		return r, false
	}
	ix, n := p.oldIndex(), who.n
	if svgPart(n) {
		n = pictureOf(n)
	}
	if who.pseudo != "" {
		n = ix.Pseudo(n, who.pseudo)
	}
	if n != nil {
		for up := n.Up(); up != nil && up.Tag != "body" && up.Tag != "html"; up = up.Up() {
			if st := p.Styles[up]; st != nil && len(st.Filters) > 0 && ix.Box(up) != nil {
				n = up
			}
		}
	}
	b := ix.Box(n)
	var x0, y0, x1, y1 float64
	if b != nil {
		var seen bool
		if x0, y0, x1, y1, seen = paint.Reach(b); !seen {
			x0, y0, x1, y1 = b.X, b.Y, b.X+b.W, b.Y+b.H
		}
	} else if p.Replaced[n] != nil && picture { // a picture in a line
		var w, h float64
		if x0, y0, w, h, ok = ix.NodeRect(n); !ok {
			return r, false
		}
		x1, y1 = x0+w, y0+h
	} else {
		return r, false
	}
	x, y, w, h := ix.Turned(n.Up(), x0, y0, x1-x0, y1-y0)
	y += ix.ShownAt(n, p.view())
	const far = 1 << 24
	lim := func(v float64) int { return int(min(far, max(-far, v))) }
	return image.Rect(lim(math.Floor(x))-1, lim(math.Floor(y))-1, lim(math.Ceil(x+w))+1, lim(math.Ceil(y+h))+1), true
}

// pictureOf is the svg element that is the picture n is in.
func pictureOf(n *dom.Node) *dom.Node {
	for n.Parent != nil && (n.Tag != "svg" || n.Parent.NS == "svg") {
		n = n.Parent
	}
	return n
}

// inSight reports whether who, which is rendered, can be seen in the window.
func (p *Page) inSight(who mover) bool {
	if st := p.Styles[who.n].Part(who.pseudo); st == nil || st.Visibility == "hidden" || st.Visibility == "collapse" {
		return false
	}
	up := who.n
	if who.pseudo == "" {
		up = up.Up()
	}
	for ; up != nil; up = up.Up() {
		if st := p.Styles[up]; st != nil && st.Opacity <= 0 {
			return false
		}
	}
	r, ok := p.reach(who)
	return !ok || r.Overlaps(image.Rect(0, int(p.scrollY), int(p.viewportW), int(p.scrollY+p.viewportH)))
}
