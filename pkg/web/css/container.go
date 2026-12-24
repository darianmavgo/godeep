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
	name, cond string
	tall       bool // it asks for a height too
}

func parseContainerQuery(s string) containerQuery {
	s = strings.TrimSpace(s)
	q := containerQuery{}
	if name, n := ident(s); n > 0 && !strings.EqualFold(name, "not") && (n == len(s) || s[n] != '(') {
		q.name, s = name, strings.TrimSpace(s[n:])
	}
	q.cond = strings.NewReplacer("inline-size", "width", "block-size", "height").Replace(strings.ToLower(s))
	q.tall = strings.Contains(q.cond, "height") || strings.Contains(q.cond, "aspect-ratio") || strings.Contains(q.cond, "orientation")
	return q
}

// room is what is inside an element that is a container.
type room struct {
	w, h  float64
	known bool // there was a layout, with a box for it
	asked []answer
	units bool // a length below it is in parts of it
}

type answer struct {
	q   *containerQuery
	yes bool
}

func (q *containerQuery) holds(r *room) bool {
	return r.known && (q.cond == "" || evalMediaConditionFor(q.cond, Screen{W: r.w, H: r.h, Ratio: 1}))
}

// container finds the element that a query, or a unit for q == nil, is about,
// from n on upwards.
func container(n *dom.Node, name string, tall bool) *room {
	for ; n != nil; n = n.Up() {
		rec, _ := n.StyleRec.(*record)
		if rec == nil || rec.style == nil || rec.style.ContainerType == "" || tall && rec.style.ContainerType != "size" {
			continue
		}
		if name == "" || slices.Contains(strings.Fields(rec.style.ContainerName), name) {
			if rec.room == nil {
				rec.room = &room{}
			}
			return rec.room
		}
	}
	return nil
}

// contained reports whether all these queries hold for what is in n.
func contained(qs []containerQuery, n *dom.Node) bool {
	all := true
	for i := range qs {
		q := &qs[i]
		r := container(n, q.name, q.tall)
		if r == nil {
			return false
		}
		yes := q.holds(r)
		if !slices.ContainsFunc(r.asked, func(a answer) bool { return a.q == q }) {
			r.asked = append(r.asked, answer{q, yes})
		}
		all = all && yes
	}
	return all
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
		r := container(n, "", tall)
		if r != nil {
			r.units = true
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
func (s *Styler) contain(n *dom.Node, rec *record, old *Style) bool {
	st := rec.style
	if st.ContainerType != "" && !rec.contains {
		rec.contains = true
		top := s
		for top.outer != nil {
			top = top.outer
		}
		top.containers = append(top.containers, n)
	}
	return old != nil && (old.ContainerType != st.ContainerType || old.ContainerName != st.ContainerName)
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
		if same && !slices.ContainsFunc(r.asked, func(a answer) bool { return a.q.holds(r) != a.yes }) {
			continue
		}
		r.asked, r.units = nil, false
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
		n = n.Up()
	}
	return contained(c.in, n)
}
