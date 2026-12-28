package css

import (
	"slices"
	"strings"

	"godeep/pkg/web/dom"
)

// about is what a rule styles, by its names: that is what to look for below
// an element that a condition of the rule came or ceased to hold for. So a page
// that puts a class on its body has only the elements restyled that rules with
// that class are about.
type about struct {
	c    *Compound // without pseudo-classes, whose answers may have changed too
	wide bool      // it may be anything
	// media is when the rule counts, "" for always.
	media string
}

// subjectRule is what features.collect knows of the rule that it is at.
type subjectRule struct {
	about
	depends bool // something is noted of elements that it asks about besides their names
	around  bool // in an argument that is about other elements too
}

func newSubjectRule(sel *Selector) subjectRule {
	if len(sel.Parts) == 0 {
		return subjectRule{about: about{wide: true}}
	}
	c := sel.Parts[len(sel.Parts)-1]
	c.Pseudos = nil
	r := subjectRule{about: about{c: &c}}
	r.wide = c.ID == "" && len(c.Classes) == 0 && len(c.Attrs) == 0 && (c.Tag == "" || c.Tag == "*") ||
		slices.Contains(sel.Combs, combSlotted) || slices.Contains(sel.Combs, combPart)
	var look func(sel *Selector)
	look = func(sel *Selector) {
		for i := range sel.Parts {
			for j := range sel.Parts[i].Pseudos {
				p := &sel.Parts[i].Pseudos[j]
				r.wide = r.wide || isHost(p)
				r.depends = r.depends || isMoving(p) || isEmpty(p) || isHas(p) || isState(p)
				for k := range p.Args {
					look(&p.Args[k])
				}
			}
		}
	}
	look(sel)
	return r
}

// of is what is to be restyled for the condition being collected. What holds
// for an element by its place, its state or what is in it is remembered. If
// that is about an ancestor too, as in :is(.a .b:first-child), it changes with
// the ancestor, so all is looked at again.
func (r *subjectRule) of() about {
	return about{r.c, r.wide || r.around && r.depends, r.media}
}

// subjects are those of several rules.
type subjects struct {
	list []about
	wide bool
	in   []string // the media queries that others are wide in
}

func (l *subjects) add(of about) {
	if of.wide && of.media != "" && !l.wide {
		if !slices.Contains(l.in, of.media) {
			l.in = append(l.in, of.media)
		}
		return
	}
	if l.wide = l.wide || of.wide; l.wide {
		l.list = nil
		return
	}
	l.list = append(l.list, of)
}

// addUnder notes that the rule being collected asks for name on an ancestor.
func (f *features) addUnder(name string, u featUse) {
	if u&useBelow == 0 {
		return
	}
	l := f.under[name]
	if l == nil {
		l = &subjects{}
		if f.under == nil {
			f.under = map[string]*subjects{}
		}
		f.under[name] = l
	}
	l.add(f.rule.of())
}

func (f *features) mergeUnder(o *features) {
	for name, from := range o.under {
		to := f.under[name]
		if to == nil {
			to = &subjects{}
			if f.under == nil {
				f.under = map[string]*subjects{}
			}
			f.under[name] = to
		}
		if from.wide {
			to.add(about{wide: true})
		}
		for _, m := range from.in {
			to.add(about{wide: true, media: m})
		}
		for _, of := range from.list {
			to.add(of)
		}
	}
}

// was is what an element had that selectors test on an ancestor.
type was struct {
	class string
	attrs []nameValue // the others
	state dom.State
	named string // the states of its own
}

func statesOf(n *dom.Node) string {
	if n.Own == nil {
		return ""
	}
	return strings.Join(n.Own.States, "\x00")
}

type nameValue struct{ name, value string }

// remember fills w for n as it is.
func (s *Styler) remember(n *dom.Node, w *was) {
	f := &s.rs.feat
	w.class, w.state, w.attrs, w.named = "", n.State, nil, statesOf(n)
	for k, v := range n.Attr {
		if k == "class" {
			w.class = n.FoldName(v)
		}
		if f.attr[k]&useBelow != 0 || k == "id" && f.id[n.FoldName(v)]&useBelow != 0 {
			w.attrs = append(w.attrs, nameValue{k, v})
		}
	}
}

// note remembers the names of n that selectors test.
func (s *Styler) note(n *dom.Node, rec *record) {
	rec.self, rec.below, rec.next = s.names(n)
	s.remember(n, &rec.was)
}

// renamed marks what is below n for the names and states that it got or lost.
// It reports false if that may be everything.
func (s *Styler) renamed(n *dom.Node, w *was) bool {
	f := &s.rs.feat
	var of []*about
	ok, idle := true, false
	add := func(name string) {
		l := f.under[name]
		if l == nil || l.wide || slices.ContainsFunc(l.in, s.mediaHolds) {
			ok = false
			return
		}
		idle = idle || len(l.in) > 0
		for i := range l.list {
			of = append(of, &l.list[i])
		}
	}
	classes := func(a, b string) {
		eachClass(a, func(c string) {
			if f.class[c]&useBelow != 0 && !dom.HasClassWord(b, c) {
				add("." + c)
			}
		})
	}
	now := n.ClassNames()
	classes(w.class, now)
	classes(now, w.class)

	attr := func(name, value string) {
		if f.attr[name]&useBelow != 0 {
			if alwaysAttrs[name]&useBelow != 0 {
				ok = false // also without a selector
				return
			}
			add("[" + name)
		}
		if id := n.FoldName(value); name == "id" && f.id[id]&useBelow != 0 {
			add("#" + id)
		}
	}
	for _, a := range w.attrs {
		if v, has := n.Attr[a.name]; !has || v != a.value {
			attr(a.name, a.value)
		}
	}
	for k, v := range n.Attr {
		if !slices.Contains(w.attrs, nameValue{k, v}) {
			attr(k, v)
		}
	}
	changed := n.State ^ w.state
	if statesOf(n) != w.named {
		changed |= dom.Named
	}
	f.eachState(n, changed, func(sc *stateCompound) {
		if sc.u&useBelow != 0 {
			of = append(of, &sc.of)
		}
	})
	if ok && idle && len(of) == 0 {
		return true // only rules in media queries that don't hold ask for it
	}
	return ok && s.restyleSubjects(n, of)
}

// mediaHolds reports whether the rules of the media query m count now. Another answer has
// everything restyled.
func (s *Styler) mediaHolds(m string) bool {
	i := slices.Index(s.rs.media, m)
	return i < 0 || i >= len(s.mediaOn) || s.mediaOn[i]
}

// moved marks what is below n for the conditions about its siblings.
func (s *Styler) moved(n *dom.Node) bool {
	var of []*about
	s.rs.feat.moved.each(n, func(list []looseCompound) {
		for i := range list {
			if lc := &list[i]; lc.below && matchCompound(&lc.c, n, nil) {
				of = append(of, &lc.of)
			}
		}
	})
	return s.restyleSubjects(n, of)
}

// restyleSubjects marks what is below n and in of. It reports false if that may
// be everything.
func (s *Styler) restyleSubjects(n *dom.Node, of []*about) bool {
	if len(of) == 0 || slices.ContainsFunc(of, func(o *about) bool { return o.wide }) {
		return false
	}
	var set compoundSet
	for _, o := range of {
		set.add(*o.c, false, Selector{}, about{})
	}
	var walk func(n *dom.Node)
	walk = func(n *dom.Node) {
		for _, c := range n.Children {
			if c.Type != dom.TypeElement {
				continue
			}
			rec := s.rec(c)
			if rec == nil || c.StyleMarks&dom.StyleNew != 0 || rec.need == restyleTree {
				continue // all of it is done anyway
			}
			if rec.need == restyleNone && set.match(c) != restyleNone {
				rec.need = restyleSelf
				c.MarkStyle(dom.StyleAttr)
			}
			walk(c)
		}
	}
	walk(n)
	return true
}
