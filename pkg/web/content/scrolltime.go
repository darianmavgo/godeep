package content

import (
	"math"
	"time"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// Animations that follow how far something is scrolled (package css,
// Timeline). They have no motion under way: how far each is is looked at when
// something has been scrolled, styled or laid out, once in a frame.

// following is the state of such animations.
type following struct {
	of map[mover][]lineAt // by element, in the order of animation-name

	// When they were looked at last:
	box     *layout.Box
	x, y    float64
	scrolls int
	styled  bool // something was styled since
}

// lineAt is how far an animation is along its timeline, without what the
// animation itself makes of it.
type lineAt struct {
	name string
	on   bool    // the timeline is there and has a length
	far  float64 // 0 at the start of the range and 1 at its end
	last bool    // it is at the very end of the timeline, which counts as before it
}

// lineProgress is progress for such an animation.
func lineProgress(a *css.Animation, at lineAt) (far float64, ok bool) {
	if !at.on || math.IsNaN(at.far) || math.IsInf(a.Count, 1) || a.Count <= 0 {
		return 0, false
	}
	b := *a
	whole := float64(time.Hour)
	if a.Auto {
		b.Duration, b.Delay = time.Duration(whole/a.Count), 0
	} else { // its times are parts of the whole
		k := whole / (float64(max(0, a.Delay)) + float64(a.Duration)*a.Count)
		b.Duration, b.Delay = time.Duration(float64(a.Duration)*k), time.Duration(float64(max(0, a.Delay))*k)
	}
	if at.far >= 1 && at.last {
		b.After = true
	}
	on := time.Duration(at.far*whole) - b.Delay
	switch {
	case at.far < 0:
		on = longAgo
	case at.far >= 1:
		on = never
	}
	far, ok, _ = progress(&b, on, false)
	return far, ok
}

// follow looks at where the animations are that follow scrolling. It reports
// whether some show something else now, which the next styling gives them.
func (p *Page) follow() (moved bool) {
	m := &p.motions
	f := &m.follow
	if len(m.moving) == 0 && len(f.of) == 0 && !m.lined || p.lastBox == nil || p.boxDirty || p.stylesDirty || p.styler == nil {
		return false
	}
	if f.box == p.lastBox && f.x == p.scrollX && f.y == p.scrollY && f.scrolls == p.scroll.count && !f.styled {
		return false
	}
	f.box, f.x, f.y, f.scrolls, f.styled = p.lastBox, p.scrollX, p.scrollY, p.scroll.count, false
	var named map[string][]*dom.Node
	is := map[mover][]lineAt{}
	for who := range m.moving {
		st := p.styler.Base(who.n).Part(who.pseudo)
		if st == nil || st.Motion == nil {
			continue
		}
		all := st.Motion.Animations
		var at []lineAt
		for i := range all {
			a := &all[i]
			if a.Line.Kind == css.LineTime {
				continue
			}
			if a.Line.Kind == css.LineNamed && named == nil {
				named = p.namedLines()
			}
			l := lineAt{name: a.Name}
			if a.Line.Kind != css.LineStill {
				l = p.lineAt(who, st, a, named)
			}
			at = append(at, l)
		}
		if at == nil {
			continue
		}
		is[who] = at
		if !sameLines(at, f.of[who]) {
			p.styler.Tick(who.n)
			moved = true
		}
	}
	for who := range f.of {
		if is[who] == nil {
			p.styler.Tick(who.n)
			moved = true
		}
	}
	f.of = is
	if m.lined && p.followScripts() {
		moved = true
	}
	if moved {
		p.stylesDirty = true
	}
	return moved
}

func sameLines(a, b []lineAt) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		x.far, y.far = max(-1, min(2, x.far)), max(-1, min(2, y.far)) // further out shows the same
		if x.far < 0 && y.far < 0 || x.far > 1 && y.far > 1 {
			x.far = y.far
		}
		if x != y {
			return false
		}
	}
	return true
}

// namedLines are the elements that give a name to a timeline, by name.
func (p *Page) namedLines() map[string][]*dom.Node {
	out := map[string][]*dom.Node{}
	for n, st := range p.Styles {
		if st != nil && st.Lines != nil {
			for _, l := range st.Lines.Own {
				out[l.Name] = append(out[l.Name], n)
			}
		}
	}
	return out
}

// findLine is the element whose timeline name means for n, and that timeline.
func (p *Page) findLine(n *dom.Node, name string, named map[string][]*dom.Node) (*dom.Node, css.Timeline) {
	own := func(n *dom.Node) (css.Timeline, bool) {
		if st := p.Styles[n]; st != nil && st.Lines != nil {
			for i := len(st.Lines.Own) - 1; i >= 0; i-- { // the last one counts
				if l := st.Lines.Own[i]; l.Name == name {
					return l.Timeline, true
				}
			}
		}
		return css.Timeline{}, false
	}
	if len(named[name]) == 0 {
		return nil, css.Timeline{}
	}
	for up := n; up != nil; up = up.Up() {
		if l, ok := own(up); ok {
			return up, l
		}
		st := p.Styles[up]
		if st == nil || st.Lines == nil {
			continue
		}
		for _, s := range st.Lines.Scope {
			if s != name && s != "all" {
				continue
			}
			var is *dom.Node
			for _, c := range named[name] {
				for in := c.Up(); in != nil; in = in.Up() {
					if in == up {
						if is != nil {
							return nil, css.Timeline{} // which one isn't clear
						}
						is = c
						break
					}
				}
			}
			if is == nil {
				return nil, css.Timeline{}
			}
			l, _ := own(is)
			return is, l
		}
	}
	return nil, css.Timeline{}
}

// rootScroller reports whether the window scrolls in place of n.
func rootScroller(n *dom.Node) bool {
	return n == nil || n.Type == dom.TypeDocument || n.Parent != nil && n.Parent.Type == dom.TypeDocument || n.Tag == "body"
}

// lineAt finds how far the animation a of who is.
func (p *Page) lineAt(who mover, st *css.Style, a *css.Animation, named map[string][]*dom.Node) lineAt {
	out := lineAt{name: a.Name}
	of, line := who.n, a.Line
	if line.Kind == css.LineNamed {
		if of, line = p.findLine(who.n, line.Name, named); of == nil {
			return out
		}
	} else if who.pseudo != "" && (line.Kind == css.LineView || line.Of == "self") {
		return out // it has no box that is known here
	}
	if line.Of == "nearest" && who.pseudo != "" { // the element that it is in counts
		line.Of = "around"
	}
	out = p.alongLine(of, line, a.From, a.To, st.FontSize).lineAt
	out.name = a.Name
	return out
}

// way is where a timeline is, in px of what scrolls.
type way struct {
	lineAt
	at     float64   // how far that is scrolled
	a0, a1 float64   // the range
	c0, c1 float64   // the whole timeline
	in     *dom.Node // what scrolls, nil for the window
}

// alongLine finds how far something is on the timeline line of the element of, and in
// the range there from first to second. size is the font's, for the lengths.
func (p *Page) alongLine(of *dom.Node, line css.Timeline, first, second css.RangeEnd, size float64) (out way) {
	ix := p.oldIndex()
	// What scrolls: nil is the window.
	var in *layout.Box
	from := of
	if line.Kind == css.LineView || line.Of == "nearest" {
		from = of.Up()
	}
	switch {
	case line.Kind == css.LineScroll && line.Of == "root":
	case line.Kind == css.LineScroll && line.Of == "self":
		if !rootScroller(of) {
			b := ix.Box(of)
			if ok, _, _ := b.Scrollable(); !ok {
				return out
			}
			in, out.in = b, of
		}
	default:
		for up := from; !rootScroller(up); up = up.Up() {
			b := ix.Box(up)
			if ok, _, _ := b.Scrollable(); ok {
				in, out.in = b, up
				break
			}
		}
	}
	i := 1
	if line.Across {
		i = 0
	}
	var at, room, port, top float64 // of what scrolls; top is where its inside begins
	back := false                   // that is at the right, or at the bottom
	if in != nil {
		x, y := in.ScrollRange()
		at, room = in.Scrolled[i], [2]float64{x, y}[i]
		port = [2]float64{in.W - in.BorderW[1] - in.BorderW[3], in.H - in.BorderW[0] - in.BorderW[2]}[i]
		top = [2]float64{in.X + in.BorderW[3], in.Y + in.BorderW[0]}[i] - at
		if lo, _ := in.ScrollLimits(); lo[i] < 0 {
			at, back = -at, true
		}
	} else {
		w, h := p.lastBox.Extent()
		at, port = [2]float64{p.scrollX, p.scrollY}[i], [2]float64{p.viewportW, p.viewportH}[i]
		room = max(0, [2]float64{w, h}[i]-port)
	}
	px := func(l css.Length, base float64) float64 {
		if l.Unit == css.UnitAuto {
			return 0
		}
		v, _ := css.ResolveViewport(l, size, base, p.viewportW, p.viewportH)
		return v
	}
	phase := func(string) (from, to float64) { return 0, room }
	if line.Kind == css.LineView {
		b := ix.Box(of)
		if b == nil {
			return out
		}
		o, size := [2]float64{b.X, b.Y}[i]-top, [2]float64{b.W, b.H}[i]
		if back {
			o = port - o - size
		}
		near, last := o-port+px(line.Inset[1], port), o-px(line.Inset[0], port) // its start is at the far edge, and at the near one
		phase = func(name string) (from, to float64) {
			c0, c1 := min(near+size, last), max(near+size, last)
			switch name {
			case "contain":
				return c0, c1
			case "entry":
				return near, c0
			case "exit":
				return c1, last + size
			case "entry-crossing":
				return near, near + size
			case "exit-crossing":
				return last, last + size
			}
			return near, last + size
		}
	} else if room <= 0 {
		return out
	}
	end := func(r css.RangeEnd, last bool) float64 {
		from, to := phase(r.Phase)
		if r.At.Unit == css.UnitAuto {
			if last {
				return to
			}
			return from
		}
		return from + px(r.At, to-from)
	}
	a0, a1 := end(first, false), end(second, true)
	const tiny = 1.0 / 128
	switch {
	case at < a0-tiny:
		out.far = -1
	case at >= a1-tiny:
		out.far = 1
	case a1 > a0:
		out.far = max(0, (at-a0)/(a1-a0))
	}
	c0, whole := phase("cover")
	out.at, out.a0, out.a1, out.c0, out.c1 = at, a0, a1, c0, whole
	out.on, out.last = true, out.far >= 1 && at <= a1+tiny && math.Abs(at-whole) < 1
	return out
}
