package css

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/dom"
)

// Container queries (CSS Containment 3): rules that depend on the room in an
// element around the one they style, which only a layout knows. What the last
// layout found is in the records of the containers. After each one the page
// calls Fit, which marks what has to be styled again, and lays out once more.

// containerQuery is the prelude of an @container.
type containerQuery struct {
	name   string
	cond   *mediaCond // nil if there is only a name
	bad    bool       // no container is asked
	sized  bool       // it asks for the room in it
	tall   bool       // for its height too
	styles bool       // for custom properties
	or     []containerQuery
}

func parseContainerQuery(s string) containerQuery {
	parts := mediaParts(stripComments(s))
	q := oneContainerQuery(trimCSS(parts[0]))
	for _, p := range parts[1:] {
		q.or = append(q.or, oneContainerQuery(trimCSS(p)))
	}
	return q
}

func oneContainerQuery(s string) containerQuery {
	q := containerQuery{}
	if q.name, s = containerNameIn(s); s == "" {
		q.bad = q.name == ""
		return q
	}
	r := &mediaReader{s: s, within: true}
	c := r.condition(true)
	if q.bad = c == nil || r.s != "" || c.strange(&Screen{W: 1, H: 1, Ratio: 1, Within: true}); !q.bad {
		q.cond = c
		q.sized, q.tall, q.styles = c.about()
	}
	return q
}

// containerNameIn takes the name at the start of a query, if it has one.
func containerNameIn(s string) (name, rest string) {
	name, rest = syntaxWord(s)
	if name == "" || rest != "" && rest[0] == '(' {
		return "", s
	}
	switch strings.ToLower(name) {
	case "none", "and", "or", "not", "default":
		return "", s
	}
	if parseWide(name) != notWide {
		return "", s
	}
	return name, trimCSS(rest)
}

// knownContainer reports whether Chromium keeps an @container with prelude s.
func knownContainer(s string) bool {
	for _, p := range mediaParts(stripComments(s)) {
		name, rest := containerNameIn(trimCSS(p))
		if rest == "" && name != "" {
			continue
		}
		r := &mediaReader{s: rest, within: true}
		if c := r.condition(true); c == nil || r.s != "" {
			return false
		}
	}
	return true
}

// ContainerText is the condition of an @container rule as scripts read it, and
// the name and the query of each of its parts.
func ContainerText(s string) (text string, asks [][2]string) {
	for i, p := range mediaParts(stripComments(s)) {
		name, p := containerNameIn(trimCSS(p))
		r := &mediaReader{s: p, within: true}
		if c := r.condition(true); c != nil && r.s == "" {
			p = c.String()
		}
		asks = append(asks, [2]string{name, p})
		if name != "" {
			p = strings.TrimSpace(escapeName(name) + " " + p)
		}
		if i > 0 {
			text += ", "
		}
		text += p
	}
	return text, asks
}

// HoldsSize reports whether elements shown as display can have a size that
// doesn't depend on what is in them, which size containers need.
func HoldsSize(display string) bool {
	switch display {
	case "inline", "contents", "none", "table", "inline-table", "table-cell", "table-row", "table-row-group", "table-header-group",
		"table-footer-group", "table-column", "table-column-group", "ruby", "ruby-text":
		return false
	}
	return true
}

// room is what is inside an element that is a container.
type room struct {
	w, h  float64
	known bool // there was a layout, with a box for it
	units bool // a length below it is in parts of it
}

type answer struct {
	q   *containerQuery
	yes bool
}

// holds reports whether q does for n, whose record is rec.
func (q *containerQuery) holds(n *dom.Node, rec *record) bool {
	if q.cond == nil {
		return true
	}
	on := Screen{Ratio: 1, Within: true, within: rec.about(n)}
	if q.sized {
		if on.roomless = rec.room == nil || !rec.room.known; !on.roomless {
			on.W, on.H = rec.room.w, rec.room.h
		}
	}
	return q.cond.on(&on) == yes
}

// container finds the element whose room a unit is about, from n on upwards.
func container(n *dom.Node, name string, tall bool) *room {
	_, rec := containerFor(n, &containerQuery{name: name, sized: true, tall: tall})
	if rec == nil {
		return nil
	}
	return rec.room
}

// containerFor finds the element that q is about, from n on upwards.
func containerFor(n *dom.Node, q *containerQuery) (*dom.Node, *record) {
	for ; n != nil; n = n.Above() {
		rec, _ := n.StyleRec.(*record)
		if rec == nil {
			continue
		}
		st := rec.now()
		if st == nil || q.sized && (st.ContainerType == "" || q.tall && st.ContainerType != "size") {
			continue
		}
		if q.name == "" || slices.Contains(strings.Fields(st.ContainerName), q.name) {
			if q.sized && rec.room == nil {
				rec.room = &room{}
			}
			return n, rec
		}
	}
	return nil, nil
}

// now is the style of the element that rec is of, also while its
// pseudo-elements get theirs.
func (rec *record) now() *Style {
	if rec.ahead != nil {
		return rec.ahead()
	}
	return rec.style
}

// contained reports whether all these queries hold for what is in n.
func contained(qs []containerQuery, n *dom.Node) bool {
	all := true
	for i := range qs {
		q := &qs[i]
		yes := q.ask(n)
		for j := range q.or {
			yes = q.or[j].ask(n) || yes
		}
		all = all && yes
	}
	return all
}

// ask answers q for what is in n, and has the container remember that.
func (q *containerQuery) ask(n *dom.Node) bool {
	if q.bad {
		return false
	}
	of, rec := containerFor(n, q)
	if rec == nil {
		return false
	}
	yes := q.holds(of, rec)
	if !slices.ContainsFunc(rec.asked, func(a answer) bool { return a.q == q }) {
		rec.asked = append(rec.asked, answer{q, yes})
	}
	return yes
}

// outdated reports whether what rec answered isn't so any more.
func (rec *record) outdated(n *dom.Node) bool {
	return slices.ContainsFunc(rec.asked, func(a answer) bool { return a.q.holds(n, rec) != a.yes })
}

// inRoom reports whether v has a length in parts of a container (cqw).
func inRoom(v string) bool {
	for i := strings.Index(v, "cq"); i > 0; {
		if c := v[i-1]; (c >= '0' && c <= '9' || c == '.') && containerUnit(v[i:]) != "" {
			return true
		}
		j := strings.Index(v[i+2:], "cq")
		if j < 0 {
			break
		}
		i += 2 + j
	}
	return false
}

func containerUnit(s string) string {
	for _, u := range [...]string{"cqmin", "cqmax", "cqw", "cqh", "cqi", "cqb"} {
		if strings.HasPrefix(s, u) && (len(s) == len(u) || !isIdent(s[len(u)])) {
			return u
		}
	}
	return ""
}

func isIdent(c byte) bool {
	return c == '-' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// roomToPx puts pixels in place of such lengths in a value for what is in n.
func (on *Screen) roomToPx(v string, n *dom.Node) string {
	if !inRoom(v) {
		return v
	}
	side := func(tall bool) float64 {
		vw, vh := on.Size()
		var r *room
		for at := n; at != nil; at = at.Above() { // one that has no box for its room doesn't count
			var rec *record
			if at, rec = containerFor(at, &containerQuery{sized: true, tall: tall}); rec == nil {
				r = nil
				break
			}
			r = rec.room
			if r.units = true; r.known {
				break
			}
		}
		switch {
		case r != nil && r.known && tall:
			return r.h
		case r != nil && r.known:
			return r.w
		case tall:
			return vh
		}
		return vw
	}
	var b strings.Builder
	for i := 0; i < len(v); {
		c := v[i]
		if !(c >= '0' && c <= '9' || c == '.') || i > 0 && isIdent(v[i-1]) && !(v[i-1] == '-' && (i == 1 || !isIdent(v[i-2]))) {
			b.WriteByte(c)
			i++
			continue
		}
		j := i
		for j < len(v) && (v[j] >= '0' && v[j] <= '9' || v[j] == '.') {
			j++
		}
		u := containerUnit(v[j:])
		f, err := strconv.ParseFloat(v[i:j], 64)
		if u == "" || err != nil {
			b.WriteString(v[i:j])
			i = j
			continue
		}
		of := 0.0
		switch u {
		case "cqw", "cqi":
			of = side(false)
		case "cqh", "cqb":
			of = side(true)
		case "cqmin":
			of = min(side(false), side(true))
		case "cqmax":
			of = max(side(false), side(true))
		}
		b.WriteString(strconv.FormatFloat(f*of/100, 'f', -1, 64))
		b.WriteString("px")
		i = j + len(u)
	}
	return b.String()
}

// contain keeps track of n if it is a container now. It reports whether what
// is in it may be asked for something else than before.
func (s *Styler) contain(n *dom.Node, rec *record, old *Style, all bool) bool {
	st := rec.style
	if all || st != old && rec.outdated(n) {
		if len(rec.asked) > 0 {
			rec.again = s.top().gen
		}
		rec.asked, all = nil, true // all that is in it asks again
	}
	if st.ContainerType != "" && !rec.contains {
		rec.contains = true
		top := s.top()
		top.containers = append(top.containers, n)
	}
	return all || old != nil && (old.ContainerType != st.ContainerType || old.ContainerName != st.ContainerName)
}

// top is the Styler of the document.
func (s *Styler) top() *Styler {
	for s.outer != nil {
		s = s.outer
	}
	return s
}

// asksAgain reports whether an element between slot and host is a container
// whose answers may have changed, for what is shown in the slot.
func (s *Styler) asksAgain(slot, host *dom.Node) bool {
	gen := s.top().gen
	for n := slot; n != nil && n != host; n = n.Above() {
		if rec, _ := n.StyleRec.(*record); rec != nil && rec.again == gen {
			return true
		}
	}
	return false
}

// Containers are the elements that Fit wants the room in.
func (s *Styler) Containers() []*dom.Node { return s.containers }

// InContainer reports whether the styles of what is in n may depend on the room
// in a container.
func (s *Styler) InContainer(n *dom.Node) bool {
	if len(s.containers) == 0 {
		return false
	}
	for ; n != nil; n = n.Parent {
		if n.ShadowRoot != nil {
			return true // n may be shown in a container of the shadow tree
		}
		if rec, _ := n.StyleRec.(*record); rec != nil && rec.contains {
			return true
		}
		if n.ShadowHost != nil {
			return true
		}
	}
	return false
}

// Fit takes the room there is in each container, without its padding, after a
// layout. It reports whether a style depends on what changed: then Update has
// something to do.
func (s *Styler) Fit(in func(n *dom.Node) (w, h float64, ok bool)) (changed bool) {
	live := s.containers[:0]
	for _, n := range s.containers {
		rec, _ := n.StyleRec.(*record)
		if rec == nil || !rec.contains {
			continue
		}
		if rec.style == nil || rec.style.ContainerType == "" {
			rec.contains, rec.room = false, nil
			continue
		}
		live = append(live, n)
		r := rec.room
		if r == nil {
			r = &room{}
			rec.room = r
		}
		w, h, ok := in(n)
		if ok == r.known && math.Abs(w-r.w) < 1.0/64 && math.Abs(h-r.h) < 1.0/64 {
			continue
		}
		first := ok && !r.known
		same := !r.units || ok == r.known && math.Abs(w-r.w) < 1.0/64 && (rec.style.ContainerType != "size" || math.Abs(h-r.h) < 1.0/64)
		r.w, r.h, r.known = w, h, ok
		if same && !rec.outdated(n) {
			continue
		}
		if r.units {
			rec.again = s.top().gen + 1 // of the next Update
		}
		r.units = false
		rec.need = restyleTree
		rec.settle = rec.settle || first
		n.MarkStyle(0)
		changed = true
	}
	clear(s.containers[len(live):])
	s.containers = live
	return changed
}

// matchContained reports whether the queries around a rule hold for n, or for
// a pseudo-element of it.
func matchContained(c *crule, n *dom.Node) bool {
	if c.r.Sel.PseudoElem == "" {
		n = n.Above()
	}
	return contained(c.in, n)
}

// ContainerOf is the element that a container query with this name about something in n
// asks: wide and tall say that it is about sizes that way. It is nil if there is none.
func ContainerOf(n *dom.Node, name string, wide, tall bool) *dom.Node {
	of, _ := containerFor(n, &containerQuery{name: name, sized: wide || tall, tall: tall})
	return of
}
