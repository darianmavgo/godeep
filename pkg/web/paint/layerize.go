package paint

import (
	"image/color"
	"math"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/layout"
)

// Which chunks get a layer of their own, as paint_artifact_compositor.cc and
// pending_layer.cc decide it.

// part is a layer that isn't finished: chunks that are painted together.
type part struct {
	props
	chunks   []*chunk
	kind     kind
	r        zone // in the space of props.t
	opaque   zone
	text     bool
	onOpaque bool
	draws    bool
	plain    bool // it is only a color
	color    color.NRGBA
	overlaps bool
}

func newPart(c *chunk) *part {
	p := &part{props: c.props, chunks: []*chunk{c}, kind: c.kind, r: c.r, opaque: c.opaque, text: c.text, onOpaque: c.onOpaque, draws: c.drawn()}
	if len(c.items) == 1 && c.items[0].solid && c.items[0].r == c.r {
		p.plain, p.color = true, c.items[0].color
	}
	if limit, ok := p.limit(); ok {
		if p.r = p.r.cut(limit); p.r.empty() {
			p.draws = false
		}
	}
	p.opaque = p.opaque.cut(p.r)
	return p
}

// alone reports whether nothing else can go in the layer.
func (p *part) alone() bool {
	switch p.kind {
	case scrollHit:
		return p.chunks[0].scroll.layered
	case foreign, barChunk:
		return true
	}
	return false
}

// lifted is the nearest that t is in, or t itself, which has a reason to be moved without
// painting again.
func (t *xform) lifted() *xform {
	for ; t.up != nil; t = t.up {
		if t.direct() {
			return t
		}
	}
	return t
}

func (t *xform) direct() bool { return t.why != 0 }

// scrolled is the nearest scroller around t that is moved without painting again.
func (t *xform) scrolled() *xform {
	for ; t != nil; t = t.up {
		if t.scroll != nil && t.scroll.layered {
			return t
		}
	}
	return nil
}

func (t *xform) in(a *xform) bool {
	for ; t != nil; t = t.up {
		if t == a {
			return true
		}
	}
	return false
}

// seen is z, which is in the space of p, in the space of to, as far as the clips between them
// show it. to is around p.
func seen(z zone, p props, to props) zone {
	t := p.t
	for c := p.c; c != to.c && c != nil; c = c.up {
		if t != c.t && t.in(c.t) {
			z = around(t.upTo(c.t), z)
			t = c.t
		}
		z = z.cut(c.r)
	}
	return around(t.upTo(to.t), z)
}

// upcast is the props that a layer of both could have, where all of guest is in home or
// around it.
func upcast(home, guest props) (props, bool) {
	if home.e != guest.e || home.t.lifted() != guest.t.lifted() || home.t.scrolled() != guest.t.scrolled() || home.t.hidden != guest.t.hidden {
		return props{}, false
	}
	at := props{joint(home.t, guest.t), jointClip(home.c, guest.c), home.e}
	// No clip between may be moved apart from the layer.
	for _, c := range [2]*clip{home.c, guest.c} {
		for ; c != at.c; c = c.up {
			if c.t.lifted() != at.t.lifted() || c.t.scrolled() != at.t.scrolled() {
				return props{}, false
			}
		}
	}
	return at, true
}

// merge puts guest in p if that saves a layer.
func (p *part) merge(guest *part) bool {
	if p.alone() || guest.alone() {
		return false
	}
	at, ok := upcast(p.props, guest.props)
	if !ok || !p.covers(guest) {
		return false
	}
	limit, limited := at.limit()
	if limited && limit == p.r && at == p.props && p.opaque == p.r { // nothing of guest shows beside it
		p.onOpaque = true
		p.plain = p.plain && !guest.draws
		p.text, p.draws = p.text || guest.text, p.draws || guest.draws
		p.chunks = append(p.chunks, guest.chunks...)
		return true
	}
	home, other := seen(p.r, p.props, at), seen(guest.r, guest.props, at)
	if limited {
		home, other = home.cut(limit), other.cut(limit)
	}
	all := home.with(other)
	if all.w()*all.h()-home.w()*home.h()-other.w()*other.h() > 10000 {
		return false
	}
	opaque := largest(seen(p.opaque, p.props, at).cut(home), seen(guest.opaque, guest.props, at).cut(other))
	onOpaque := p.onOpaque
	switch {
	case !p.onOpaque && guest.onOpaque:
		onOpaque = opaque.has(home)
	case p.onOpaque && !guest.onOpaque:
		onOpaque = opaque.has(other)
	}
	// Letters that are sharp stay so.
	if !onOpaque && (p.text && p.onOpaque || guest.text && guest.onOpaque) {
		return false
	}
	plain, color := false, p.color
	switch {
	case p.plain && !guest.draws && home == all:
		plain = true
	case guest.plain && other == all && (!p.draws || guest.color.A == 255):
		plain, color = true, guest.color
	case (p.plain || guest.plain) && p.t.lifted() != guest.t.lifted():
		return false
	}
	p.plain, p.color = plain, color
	p.props, p.r, p.opaque = at, all, opaque
	p.text, p.onOpaque, p.draws = p.text || guest.text, onOpaque, p.draws || guest.draws
	p.chunks = append(p.chunks, guest.chunks...)
	return true
}

// limit is all that is seen of what has the props p.
func (p props) limit() (zone, bool) {
	if p.c != nil && p.c.t == p.t {
		return p.c.r, true
	}
	if s := p.t.scroll; s != nil {
		return zone{0, 0, s.w, s.h}.move(s.port.x0, s.port.y0), true
	}
	return zone{}, false
}

// largest is the largest rectangle that a and b are known to cover together (MaximumCoveredRect).
func largest(a, b zone) zone {
	all := a.with(b)
	if a.empty() || b.empty() || a.has(b) || b.has(a) || a.x0 == b.x0 && a.x1 == b.x1 && a.y0 <= b.y1 && b.y0 <= a.y1 || a.y0 == b.y0 && a.y1 == b.y1 && a.x0 <= b.x1 && b.x0 <= a.x1 {
		return all
	}
	if a.w()*a.h() >= b.w()*b.h() {
		return a
	}
	return b
}

// covers reports whether the scrollers that are painted, and that guest is in, are in p with
// what says where they are.
func (p *part) covers(guest *part) bool {
	for t := guest.t; t != nil; t = t.up {
		if t.scroll == nil || t.scroll.layered || !t.scroll.x && !t.scroll.y || p.t.in(t) {
			continue
		}
		found := false
		for _, l := range [2][]*chunk{p.chunks, guest.chunks} {
			for _, c := range l {
				found = found || c.kind == scrollHit && c.scroll == t.scroll
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// reach is where p can be in the space of to, whatever moves without painting.
// reach goes as far as the clip out, which isn't looked at.
func (p *part) reach(to *xform, out *clip) zone {
	z := p.r
	c := p.c
	for t := p.t; t != to && t != nil; t = t.up {
		for c != nil && c != out && c.t == t {
			z = z.cut(c.r)
			c = c.up
		}
		if t.moving || t.stick != nil && t.why != 0 {
			return everywhere
		}
		z = around(t.m, z)
		if s := t.scroll; s != nil && !z.empty() {
			z = zone{z.x0 - (s.w - s.port.w() - s.at[0]), z.y0 - (s.h - s.port.h() - s.at[1]), z.x1 + s.at[0], z.y1 + s.at[1]}
			if !s.window {
				z = z.cut(s.port)
			}
		}
	}
	for ; c != nil && c != out && c.t == to; c = c.up {
		z = z.cut(c.r)
	}
	return z
}

// over reports whether p may be over q.
func (p *part) over(q *part) bool {
	if p.t == q.t && p.c == q.c {
		return p.r.meets(q.r)
	}
	at := joint(p.t, q.t)
	out := jointClip(p.c, q.c)
	return p.reach(at, out).meets(q.reach(at, out))
}

// layerizer is the state of it.
type layerizer struct {
	chunks []*chunk
	parts  []*part
}

const mergeFar = 1000 // how many layers back something may go

// group puts the chunks from at on that are in the effect e into layers.
func (l *layerizer) group(e *effect, at int) int {
	first := len(l.parts)
	for at < len(l.chunks) {
		c := l.chunks[at]
		fresh := len(l.parts)
		if c.e == e {
			l.parts = append(l.parts, newPart(c))
			at++
		} else {
			sub := c.e
			for sub != nil && sub.up != e {
				sub = sub.up
			}
			if sub == nil { // it is in what is around e
				return at
			}
			at = l.group(sub, at)
			if len(l.parts) != fresh+1 || !l.flatten(e, sub, l.parts[fresh], first) {
				continue
			}
		}
		p := l.parts[fresh]
		if p.alone() {
			continue
		}
		// What is moved by itself begins a layer, unless all that is said of it is that it
		// stays while the page scrolls.
		if t := p.t.lifted(); t.up != nil && t.why&^(WhyFixedPosition|WhyAffectedByOuterViewportBoundsDelta|WhyStickyPosition) != 0 && !l.used(t, fresh) {
			continue
		}
		for k := fresh - 1; k >= first && fresh-k <= mergeFar; k-- {
			if l.parts[k].merge(p) {
				l.parts = l.parts[:fresh]
				break
			}
			if p.over(l.parts[k]) {
				p.overlaps = true
				break
			}
		}
	}
	return at
}

// used reports whether a layer before n is moved by t.
func (l *layerizer) used(t *xform, n int) bool {
	for _, p := range l.parts[:n] {
		if p.t.lifted() == t {
			return true
		}
	}
	return false
}

// flatten paints the effect sub, which has made one layer, in it.
func (l *layerizer) flatten(e, sub *effect, p *part, first int) bool {
	if p.e != sub || p.alone() || sub.why != 0 || sub.back {
		return false
	}
	at := props{sub.t, sub.out, sub}
	up, ok := upcast(props{p.t, p.c, sub}, at)
	if !ok {
		return false
	}
	if before := l.parts[first : len(l.parts)-1]; sub.blend != "" && len(before) > 0 {
		// What it blends with has to be in the same layer.
		if len(before) > 2 || len(before) == 2 && before[0].draws {
			return false
		}
		if last := before[len(before)-1]; last.draws {
			if _, ok := upcast(props{last.t, last.c, e}, props{up.t, up.c, e}); !ok {
				return false
			}
		}
	}
	z := seen(p.r, p.props, props{up.t, up.c, sub})
	for _, f := range sub.filters {
		switch f.Op {
		case "blur":
			z = z.grow(3 * f.V)
		case "drop-shadow":
			z = z.with(z.move(f.Shadow.OffsetX, f.Shadow.OffsetY).grow(3 * f.Shadow.Blur))
		}
	}
	p.r, p.t, p.c, p.e = z, up.t, up.c, e
	p.plain, p.opaque = false, zone{}
	return true
}

// Layer is a piece of a page that is put on the screen by itself.
type Layer struct {
	Key         string    // what it is known by from one picture to the next, with Node
	Node        *dom.Node // whose it is, if anyone's
	W, H        float64
	Screen      css.Matrix4 // from its space to the window
	Draws       bool        // it has something to see
	Pictured    bool        // that can be drawn step by step
	Why         Reasons
	Wheel       [][4]float64 // where only the page knows what a wheel does: x, y, width and height
	Touch       [][4]float64 // where a finger may do something else than scroll
	Stick       *Sticky
	Plain       bool // it is of one color
	Transformed bool // Screen does something

	part *part
	off  [2]float64
}

// Layers are those of the page root, the one furthest back first.
func Layers(root *layout.Box, look *Look) []*Layer {
	if root == nil {
		return nil
	}
	in := props{t: &xform{m: css.Identity4}, e: nil}
	w := &chunker{}
	grow(root, look, in).paint(w)
	return layered(w.chunks)
}

func layered(chunks []*chunk) (all []*Layer) {
	hold(chunks)
	l := &layerizer{chunks: chunks}
	l.group(nil, 0)
	decomposite(l.parts)
	was := props{t: &xform{}}
	for _, p := range l.parts {
		if p.kind == plainChunk && !p.draws && p.r.empty() {
			continue
		}
		dx, dy := 0.0, 0.0
		t, z := p.t, p.r
		for t.gone {
			x, y, _ := moves(t.m)
			dx, dy, t = dx+x, dy+y, t.up
		}
		z = z.move(dx, dy)
		z = z.out()
		c := p.chunks[0]
		y := &Layer{Key: c.key, Node: c.node, W: z.w(), H: z.h(), part: p, off: [2]float64{z.x0, z.y0}, Plain: p.plain, Draws: p.draws || p.kind == barChunk || p.kind == foreign}
		y.Pictured = p.draws && p.kind == plainChunk
		y.Screen = t.onScreen().Mul(css.Move4(z.x0, z.y0, 0))
		y.Transformed = y.Screen != css.Identity4
		if s := t.stick; s != nil {
			y.Stick = s
		}
		for _, c := range p.chunks {
			for _, r := range c.corners {
				q := seen(r, c.props, p.props).move(dx-z.x0, dy-z.y0)
				y.Wheel = append(y.Wheel, [4]float64{q.x0, q.y0, q.w(), q.h()})
				y.Touch = append(y.Touch, [4]float64{q.x0, q.y0, q.w(), q.h()})
			}
		}
		// Why it is one (GetCompositingReasons).
		now := props{t, p.c, p.e}
		switch {
		case p.kind == scrollHit:
			y.Why = WhyOverflowScrolling
		case p.kind == barChunk:
			y.Why = WhyScrollbar
		case p.kind == foreign:
			y.Why = c.why
		default:
			if t.hidden && !was.t.hidden {
				y.Why = WhyBackfaceVisibilityHidden
			}
			if !p.overlaps {
				y.Why |= now.why(was)
			} else if y.Why == 0 {
				y.Why = WhyOverlap
			}
		}
		was = now
		all = append(all, y)
	}
	return all
}

// held is what t is moved with: the nearest scroller, or what has reasons itself.
func (t *xform) held() *xform {
	up, s := t, t
	for ; up != nil && !up.direct(); up = up.up {
	}
	for ; s != nil && s.scroll == nil; s = s.up {
	}
	if s != nil && s.scroll.layered && (up == nil || s.in(up)) {
		return s
	}
	return up
}

func (t *xform) reasons(was *xform) (why Reasons) {
	if t == nil {
		return 0
	}
	if h := t.held(); h != nil && (was == nil || h != was.held()) {
		why = h.why
		if h.scroll != nil {
			why |= WhyOverflowScrolling
		}
	}
	return why
}

func (c *clip) space() *xform {
	if c == nil {
		return nil
	}
	return c.t
}

// why says why p has a layer after one of was.
func (p props) why(was props) (why Reasons) {
	why = p.t.reasons(was.t)
	if p.e != was.e && p.e != nil {
		why |= p.e.why
		if why == 0 {
			var before props
			if was.e != nil {
				before = props{t: was.e.t, c: was.e.out}
			}
			why = p.e.t.reasons(before.t)
			if why == 0 && p.e.out != nil && before.c != nil {
				why = p.e.out.t.reasons(before.c.t)
			}
		}
	}
	if why == 0 {
		why = p.c.space().reasons(was.c.space())
	}
	return why
}

// hold decides which scrollers are moved without painting them again: those whose letters
// stay as sharp (ComputeNeedsCompositedScrolling).
func hold(chunks []*chunk) {
	for k, c := range chunks {
		if c.kind != scrollHit {
			continue
		}
		s := c.scroll
		if s.window && c.t.up == nil {
			s.layered = true
			continue
		}
		if !s.x && !s.y {
			continue
		}
		s.layered = s.prefers
		if k+1 < len(chunks) {
			all := zone{0, 0, s.w, s.h}.move(s.port.x0, s.port.y0)
			for _, next := range chunks[k+1:] {
				if next.t != c.t {
					s.layered = s.layered || next.t.scroll == s && next.c.scroll == s && next.e == c.e && next.opaque.has(all)
					break
				}
			}
		}
	}
}

// decomposite takes the moves that no layer needs for a part of what they are in
// (PaintArtifactCompositor::DecompositeTransforms).
func decomposite(parts []*part) {
	keep := map[*xform]bool{}
	kids := map[*xform][]*xform{}
	known := map[*xform]bool{}
	var note func(t *xform)
	note = func(t *xform) {
		if t == nil || known[t] {
			return
		}
		known[t] = true
		if t.up != nil {
			kids[t.up] = append(kids[t.up], t)
			note(t.up)
		}
	}
	for _, p := range parts {
		note(p.t)
		for c := p.c; c != nil; c = c.up {
			note(c.t)
			keep[c.t] = true
		}
		for e := p.e; e != nil; e = e.up {
			note(e.t)
			keep[e.t] = true
		}
		if p.kind == scrollHit {
			for t := range known {
				if t.scroll == p.chunks[0].scroll {
					keep[t] = true
				}
			}
		}
	}
	var can func(t *xform) bool
	can = func(t *xform) bool {
		all := true
		for _, k := range kids[t] {
			all = can(k) && all
		}
		_, _, only := moves(t.m)
		t.gone = all && only && !keep[t] && t.up != nil && t.scroll == nil && t.stick == nil && t.why&^(Why3DTransform|WhyTrivial3DTransform|Why3DTranslate) == 0 && t.hidden == t.up.hidden && !t.deep && math.Abs(t.m[11]) < 1e-9
		return t.gone
	}
	for t := range known {
		if t.up == nil {
			can(t)
		}
	}
}
