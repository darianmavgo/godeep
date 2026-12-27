package layout

import (
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// CSS Anchor Positioning: elements out of the flow that go by the place and
// the size of others, as menus and tooltips do.

// tie is how an element is placed by its anchor. All of it is in the box that
// the element is placed in, turned around if flip says so.
type tie struct {
	area   bool       // it is placed in a position-area, not the whole box
	how    [2]string  // start, center, end, stretch, or anchor for over its middle; "" if that isn't said
	middle [2]float64 // of the anchor, from the corner of the area
	at     [2]float64 // the corner of the area
	size   [2]float64 // of the area
	whole  [2]float64 // the size of the box
	flip   [2]bool
	fits   bool  // there was room for it
	place  int32 // see Box.Place
}

// align is where something size long goes between from and to.
func (t *tie) align(axis int, from, to, size float64) float64 {
	at := from
	switch t.how[axis] {
	case "center":
		at = (from + to - size) / 2
	case "end":
		at = to - size
	case "anchor":
		at = t.middle[axis] - size/2
	}
	if at >= from-0.02 && at+size <= to+0.02 {
		return at
	}
	// What is too long for its place stays in the box, if it can.
	if size <= to-from {
		return max(from, min(at, to-size))
	}
	least, most := min(from, -t.at[axis]), max(to, t.whole[axis]-t.at[axis])
	return max(least, min(at, most-size))
}

// turned is the place dx, dy from x, y the right way around.
func (t *tie) turned(x, y, dx, dy, w, h float64, m *[4]float64) (_, _, _, _ float64) {
	x, y, dx, dy = x-t.at[0], y-t.at[1], dx+t.at[0], dy+t.at[1]
	if t.flip[0] {
		dx = t.whole[0] - dx - w
		m[1], m[3] = m[3], m[1]
	}
	if t.flip[1] {
		dy = t.whole[1] - dy - h
		m[0], m[2] = m[2], m[0]
	}
	return x, y, dx, dy
}

// tied reports whether st places what is out of the flow by an anchor, or
// somewhere between its insets.
func tied(st *css.Style) bool {
	if a := st.Anchor; a != nil && (a.Area != "" || a.CenterX || a.CenterY || a.Try != nil) {
		return true
	}
	for _, l := range [...]*css.Length{&st.Left, &st.Right, &st.Top, &st.Bottom, &st.Width, &st.Height, &st.MinWidth, &st.MaxWidth, &st.MinHeight, &st.MaxHeight,
		&st.Margin[0], &st.Margin[1], &st.Margin[2], &st.Margin[3]} {
		if l.Unit == css.UnitAnchor {
			return true
		}
	}
	auto := func(l css.Length) bool { return l.Unit == css.UnitAuto }
	return !auto(st.Left) && !auto(st.Right) && selfWord(st.JustifySelf) != "" || !auto(st.Top) && !auto(st.Bottom) && selfWord(st.AlignSelf) != ""
}

// selfWord is where justify-self or align-self puts something, "" if they
// leave that open.
func selfWord(v string) string {
	switch strings.TrimPrefix(css.Across(v, false, false), "safe ") {
	case "flex-start":
		return "start"
	case "center":
		return "center"
	case "flex-end":
		return "end"
	}
	return ""
}

// anchored is where an anchor is on the page.
type anchored struct {
	x0, y0, x1, y1 float64
	ok, pinned     bool
	node           *dom.Node
}

// anchorOf finds the anchor of a name for c, among what has been laid out in
// the box that c is placed in.
func (e *engine) anchorOf(c *absChild, name string) (a anchored) {
	if name == "none" || c.in == nil {
		return a
	}
	var scope *dom.Node
	is := func(n *dom.Node) bool { return n == c.node.Opener }
	if name != "" {
		scope = e.anchorScope(c.node, name)
		is = func(n *dom.Node) bool {
			st := e.styles[n]
			return st != nil && st.Anchor != nil && slices.Contains(st.Anchor.Names, name) && e.anchorScope(n, name) == scope
		}
	} else if c.node.Opener == nil {
		return a
	}
	e.lookIn(c, c.in, false, is, &a)
	return a
}

func (e *engine) anchorScope(n *dom.Node, name string) *dom.Node {
	for ; n != nil; n = n.Up() {
		if st := e.styles[n]; st != nil && st.Anchor != nil && (slices.Contains(st.Anchor.Scope, name) || slices.Contains(st.Anchor.Scope, "all")) {
			return n
		}
	}
	return nil
}

// lookIn puts the last anchor in b that is one into a.
func (e *engine) lookIn(c *absChild, b *Box, pinned bool, is func(*dom.Node) bool, a *anchored) {
	b.open()
	if b == nil || b.Node == c.node && !b.Anon {
		return
	}
	pinned = pinned || b.Pinned
	if b != c.in && b.Node != nil && !b.Anon && b.Style != nil {
		if outOfFlow(b.Style) && b.from == nil {
			return // it isn't laid out yet
		}
		if is(b.Node) {
			*a = anchored{b.X, b.Y, b.X + b.W, b.Y + b.H, true, pinned, b.Node}
		}
	}
	var last *dom.Node // an inline element that is one
	for i := range b.Lines {
		ln := &b.Lines[i]
		for j := range ln.Runs {
			r := &ln.Runs[j]
			if r.Box != nil {
				e.lookIn(c, r.Box, pinned, is, a)
			}
			for n := r.Node; n != nil && n != b.Node; n = n.Parent {
				if r.Box != nil && n == r.Box.Node || n.Type != dom.TypeElement || !is(n) {
					continue
				}
				face := e.styleFace(e.style(n))
				at := anchored{r.X, ln.Baseline - face.Ascent, r.X + r.W, ln.Baseline + face.Descent, true, pinned, n}
				if n == last {
					at.x0, at.y0, at.x1, at.y1 = min(a.x0, at.x0), min(a.y0, at.y0), max(a.x1, at.x1), max(a.y1, at.y1)
				}
				*a, last = at, n
				break
			}
		}
	}
	for _, k := range b.Children {
		e.lookIn(c, k, pinned, is, a)
	}
}

// placeTied places c, which goes by an anchor, in the box at x, y: where it
// says first, or if there is no room at the first of the other places that has.
func (e *engine) placeTied(c *absChild, st *css.Style, x, y, w, h float64) {
	e.tied = true
	if how := css.Across(st.JustifySelf, c.in != nil && c.in.Style != nil && c.in.Style.RTL, st.RTL); selfWord(st.JustifySelf) != "" && how != st.JustifySelf {
		cp := *st
		cp.JustifySelf = how
		st = &cp
	}
	known := map[string]anchored{}
	find := func(name string) anchored {
		a, ok := known[name]
		if !ok {
			a = e.anchorOf(c, name)
			a.x0, a.x1, a.y0, a.y1 = a.x0-x, a.x1-x, a.y0-y, a.y1-y
			known[name] = a
		}
		return a
	}
	mark := len(e.pending)
	place := int32(0)
	try := func(one css.Try) bool {
		e.pending = e.pending[:mark]
		t, as := tieOf(st, one, w, h, find)
		t.place = place
		e.placeBy(c, as, x+t.at[0], y+t.at[1], t.size[0], t.size[1], t)
		return t.fits
	}
	var tries []css.Try
	if st.Anchor != nil {
		tries = st.Anchor.Try
	}
	if at := c.node.PlacedAt(); at >= 0 { // the developer tools say so
		one := css.Try{}
		if at > 0 && at <= len(tries) && !tries[at-1].Gone {
			one, place = tries[at-1], int32(at)
		}
		try(one)
		return
	}
	if try(css.Try{}) || len(tries) == 0 {
		return
	}
	for i, one := range tries {
		if place = int32(i + 1); !one.Gone && try(one) {
			return
		}
	}
	place = 0
	try(css.Try{})
}

// tieOf works out how something with the style st goes by its anchor in a box
// of a size, if it is placed as one says. The style that it returns has numbers
// for what st asks of anchors.
func tieOf(st *css.Style, one css.Try, w, h float64, find func(string) anchored) (*tie, *css.Style) {
	whole := [2]float64{w, h}
	t := &tie{whole: whole, size: whole, flip: [2]bool{one.FlipX, one.FlipY}}
	cp := *st.Trying(one)
	// sides are those of an anchor along and down.
	sides := func(name string) (s [2][2]float64, ok bool) {
		a := find(name)
		s = [2][2]float64{{a.x0, a.x1}, {a.y0, a.y1}}
		for i := range s {
			if t.flip[i] {
				s[i] = [2]float64{whole[i] - s[i][1], whole[i] - s[i][0]}
			}
		}
		return s, a.ok
	}
	own := cp.Anchor.Default()
	if cp.Anchor != nil && own == "none" && (cp.Anchor.CenterX || cp.Anchor.CenterY) && cp.Anchor.To == "" {
		own = ""
	}
	by, found := sides(own)
	self := [2]string{cp.JustifySelf, cp.AlignSelf}
	if cp.Anchor != nil && cp.Anchor.Area != "" && found {
		t.area = true
		x, y, _ := css.AreaSpans(cp.Anchor.Area)
		for i, span := range [2]string{x, y} {
			least, most := min(0, by[i][0]), max(whole[i], by[i][1])
			from, to := least, most
			switch span {
			case "start":
				to, t.how[i] = by[i][0], "end"
			case "center":
				from, to, t.how[i] = by[i][0], by[i][1], "center"
			case "end":
				from, t.how[i] = by[i][1], "start"
			case "span-start":
				to, t.how[i] = by[i][1], "end"
			case "span-end":
				from, t.how[i] = by[i][0], "start"
			case "all":
				t.how[i] = "anchor"
			}
			t.at[i], t.size[i] = from, to-from
		}
	}
	first := [2]bool{cp.Left.Unit != css.UnitAuto, cp.Top.Unit != css.UnitAuto}
	second := [2]bool{cp.Right.Unit != css.UnitAuto, cp.Bottom.Unit != css.UnitAuto}
	for i := range self {
		if t.area && first[i] != second[i] { // it goes to the side that has an inset
			if t.how[i] = "end"; first[i] {
				t.how[i] = "start"
			}
		}
		if word := selfWord(self[i]); word != "" && (t.area || first[i] && second[i]) {
			t.how[i] = word
		} else if t.area && self[i] == "stretch" {
			t.how[i] = "stretch"
		}
		if a := cp.Anchor; found && a != nil && (i == 0 && a.CenterX || i == 1 && a.CenterY) {
			t.how[i] = "anchor"
		}
		t.middle[i] = (by[i][0]+by[i][1])/2 - t.at[i]
	}

	untie := func(l *css.Length, axis int, inset, end bool) {
		if l.Unit != css.UnitAnchor {
			return
		}
		at := func(name, what string) (float64, bool) {
			if name == "" {
				name = own
			}
			s, ok := sides(name)
			if !ok || !inset {
				return 0, false
			}
			side, part := s[axis], 0.0
			switch what {
			case "start", "self-start":
			case "left":
				ok = axis == 0
			case "top":
				ok = axis == 1
			case "right":
				ok, part = axis == 0, 1
			case "bottom":
				ok, part = axis == 1, 1
			case "end", "self-end":
				part = 1
			case "center":
				part = 0.5
			case "inside", "outside":
				if end == (what == "inside") {
					part = 1
				}
			default:
				p, isPart := strings.CutSuffix(what, "%")
				v, err := strconv.ParseFloat(p, 64)
				ok, part = isPart && err == nil, v/100
			}
			v := side[0] + (side[1]-side[0])*part - t.at[axis]
			if end {
				v = t.size[axis] - v
			}
			return v, ok
		}
		size := func(name, what string) (float64, bool) {
			if name == "" {
				name = own
			}
			s, ok := sides(name)
			on := axis
			switch what {
			case "":
			case "width", "inline", "self-inline":
				on = 0
			case "height", "block", "self-block":
				on = 1
			default:
				ok = false
			}
			return s[on][1] - s[on][0], ok
		}
		v, ok := l.Untie(at, size)
		if !ok {
			v = css.Length{}
		}
		*l = v
	}
	untie(&cp.Left, 0, true, false)
	untie(&cp.Right, 0, true, true)
	untie(&cp.Top, 1, true, false)
	untie(&cp.Bottom, 1, true, true)
	for i, l := range [...]*css.Length{&cp.Width, &cp.Height, &cp.MinWidth, &cp.MinHeight, &cp.MaxWidth, &cp.MaxHeight, &cp.Margin[3], &cp.Margin[0], &cp.Margin[1], &cp.Margin[2]} {
		if l.Unit == css.UnitAnchor {
			if untie(l, i%2, false, false); i < 6 {
				l.Floor = true
			} else if l.Unit == css.UnitAuto {
				*l = css.Length{Unit: css.UnitPx}
			}
		}
	}
	return t, &cp
}

// AnchorFor is the element that n, which is placed out of the flow, goes by: that with this
// name, or its default one if name is nil. styles are those it was laid out with.
func AnchorFor(styles map[*dom.Node]*css.Style, n *dom.Node, name *string) *dom.Node {
	st := styles[n]
	if st == nil || !outOfFlow(st) {
		return nil
	}
	want := ""
	if name != nil {
		want = *name
	} else if want = st.Anchor.Default(); want == "none" {
		if a := st.Anchor; a == nil || a.To != "" || !a.CenterX && !a.CenterY {
			return nil
		}
		want = ""
	}
	in := n.Above() // the box that n is placed in
	for ; in != nil; in = in.Above() {
		if s := styles[in]; s != nil && (holdsFixed(s) || st.Position == "absolute" && holdsAbsolute(s)) {
			break
		}
	}
	e := &engine{styles: styles}
	is := func(o *dom.Node) bool { return o == n.Opener }
	if want != "" {
		scope := e.anchorScope(n, want)
		is = func(o *dom.Node) bool {
			s := styles[o]
			return s.Anchor != nil && slices.Contains(s.Anchor.Names, want) && e.anchorScope(o, want) == scope
		}
	}
	top := in
	if top == nil {
		top = n.Root()
		for top.ShadowHost != nil {
			top = top.ShadowHost.Root()
		}
	}
	var found *dom.Node
	after := false // n has been passed: what is out of the flow is laid out later than n
	var walk func(o *dom.Node)
	walk = func(o *dom.Node) {
		if o == n {
			after = true
			return
		}
		if o.Type == dom.TypeElement {
			s := styles[o]
			if s == nil || s.Display == "none" || o != in && after && outOfFlow(s) {
				return
			}
			if o != in && s.Display != "contents" && is(o) {
				found = o
			}
		}
		if o.ShadowRoot != nil {
			for _, c := range o.ShadowRoot.Children {
				walk(c)
			}
		}
		for _, c := range o.Children {
			walk(c)
		}
	}
	walk(top)
	return found
}
