package content

import (
	"image"
	"math"
	"time"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
	"godeep/pkg/web/paint"
)

// How often what moves is drawn. If that takes long there is as much time for
// the rest, and what moves out of sight is only looked at now and then.
const (
	motionFrame  = 16 * time.Millisecond
	slowestFrame = 100 * time.Millisecond
	motionAside  = 200 * time.Millisecond
)

// TakeMoved returns the parts of the document, in CSS pixels, in which
// something has moved since the last call: they must be painted again
// (PaintPart). What Tick reports as dirty isn't among it.
func (p *Page) TakeMoved() []image.Rectangle {
	if p == nil {
		return nil
	}
	out := p.motions.parts
	p.motions.parts = nil
	return out
}

// MovedIn tells the page how long it took to draw what TakeMoved returned.
func (p *Page) MovedIn(d time.Duration) {
	m := &p.motions
	m.cost = (m.cost + d) / 2
}

func (m *motions) gap() time.Duration { return min(slowestFrame, max(motionFrame, 2*m.cost)) }

// inMotion finds the elements that move now, and how long nothing else must be
// done for the page's motions. A wait of 0 has no end.
func (p *Page) inMotion() (nodes []*dom.Node, wait time.Duration) {
	m := &p.motions
	if !m.shown || len(m.run) == 0 {
		return nil, 0
	}
	now := p.Runtime.Now()
	since := now - m.last
	for n, runs := range m.of {
		moves, ends := false, false
		for _, run := range runs {
			at := run.at(now)
			switch {
			case run.paused || at >= run.takes || svgPart(n):
			case at < 0:
				wait = minWait(wait, -at)
			default:
				moves = true
				ends = ends || run.takes != math.MaxInt64
			}
		}
		if !moves || !p.rendered(n) {
			continue
		}
		// A transition can bring it into view, but one that goes on for ever
		// is most often a hidden sign that something loads.
		if !ends && !p.inSight(n) && since < motionAside {
			wait = minWait(wait, motionAside-since)
			continue
		}
		nodes = append(nodes, n)
	}
	if len(nodes) > 0 {
		wait = minWait(wait, max(time.Millisecond, m.gap()-since))
	}
	return nodes, wait
}

// stepMotions moves on what moves, if it is time to. Only the boxes that do
// are touched, unless they push others.
func (p *Page) stepMotions() {
	m := &p.motions
	nodes, _ := p.inMotion()
	now := p.Runtime.Now()
	if len(nodes) == 0 || now-m.last < m.gap()-3*time.Millisecond {
		return
	}
	m.last = now
	for _, n := range nodes {
		p.styler.Tick(n)
	}
	if p.stylesDirty || p.boxDirty || p.lastBox == nil {
		p.stylesDirty = true // all of it is looked at soon
		return
	}
	begun := time.Now()
	was := make([]image.Rectangle, len(nodes))
	whole := false
	for i, n := range nodes {
		var ok bool
		was[i], ok = p.reach(n)
		whole = whole || !ok
	}
	if p.viewportW > 0 && p.viewportH > 0 {
		css.SetViewport(p.viewportW, p.viewportH)
	}
	res := p.styler.Update(p.Doc)
	p.Styles = p.styler.Styles
	if p.startMotions(res.Moves) {
		p.stylesDirty = true
	}
	p.attachStyleImages(res.Changed)
	if res.Layout {
		p.frameDirty, p.boxDirty = true, true
		m.cost = (m.cost + time.Since(begun)) / 2
		return
	}
	for _, n := range nodes {
		if b := p.boxes.Box(n); b != nil {
			rebindBoxStyles(b, p.Styles)
		} else {
			rebindBoxStyles(p.lastBox, p.Styles)
		}
	}
	p.retransform(res.Turned)
	if whole {
		p.frameDirty = true
		return
	}
	view := image.Rect(0, int(p.scrollY)-1, int(math.Ceil(p.viewportW)), int(math.Ceil(p.scrollY+p.viewportH))+1)
	for i, n := range nodes {
		is, _ := p.reach(n)
		if is = is.Union(was[i]).Intersect(view); !is.Empty() {
			m.moved(is)
		}
	}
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

// retransform moves the boxes whose transform is another one.
func (p *Page) retransform(moves []css.Move) {
	if len(moves) == 0 || p.lastBox == nil {
		return
	}
	ix := p.oldIndex()
	restack := false
	for _, mv := range moves {
		restack = restack || (mv.Old.Opacity < 1) != (mv.New.Opacity < 1)
		if mv.Old.Transform == mv.New.Transform && mv.Old.TransformOrigin == mv.New.TransformOrigin {
			continue
		}
		if b := ix.Box(mv.Node); b != nil {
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
		p.boxes, p.boxesOf, p.boxesMoved = layout.NewIndex(p.lastBox), p.lastBox, false
	}
	return p.boxes
}

// reach is the part of the document that n is drawn in. ok is false if it
// isn't known.
func (p *Page) reach(n *dom.Node) (r image.Rectangle, ok bool) {
	if p.lastBox == nil {
		return r, false
	}
	ix := p.oldIndex()
	b := ix.Box(n)
	if b == nil {
		return r, false
	}
	x0, y0, x1, y1, seen := paint.Reach(b)
	if !seen {
		x0, y0, x1, y1 = b.X, b.Y, b.X+b.W, b.Y+b.H
	}
	x, y, w, h := ix.Turned(n.Up(), x0, y0, x1-x0, y1-y0)
	y += ix.ShownAt(n, p.view())
	const far = 1 << 24
	lim := func(v float64) int { return int(min(far, max(-far, v))) }
	return image.Rect(lim(math.Floor(x))-1, lim(math.Floor(y))-1, lim(math.Ceil(x+w))+1, lim(math.Ceil(y+h))+1), true
}

// inSight reports whether n, which is rendered, can be seen in the window.
func (p *Page) inSight(n *dom.Node) bool {
	if st := p.Styles[n]; st == nil || st.Visibility == "hidden" || st.Visibility == "collapse" {
		return false
	}
	for up := n.Up(); up != nil; up = up.Up() {
		if st := p.Styles[up]; st != nil && st.Opacity <= 0 {
			return false
		}
	}
	r, ok := p.reach(n)
	return !ok || r.Overlaps(image.Rect(0, int(p.scrollY), int(p.viewportW), int(p.scrollY+p.viewportH)))
}
