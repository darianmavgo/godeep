package css

import (
	"slices"

	"godeep/pkg/web/dom"
)

// subjects are elements that rules with a class on an ancestor style, so that
// a page that puts a class on its body has only those restyled.
type subjects struct {
	set  compoundSet
	wide bool // it may be anything
}

// subjectRule is what features.collect knows of the rule it is at.
type subjectRule struct {
	subject Compound // by its names only, which are looked at after the change
	wide    bool
	depends bool // something else than names is noted of the elements that it asks about
	nested  int
}

func newSubjectRule(sel *Selector) subjectRule {
	r := subjectRule{wide: true}
	if len(sel.Parts) == 0 {
		return r
	}
	r.subject = sel.Parts[len(sel.Parts)-1]
	r.subject.Pseudos = nil
	c := &r.subject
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

// addUnder notes that the rule being collected asks for class on an ancestor.
func (f *features) addUnder(class string) {
	if f.under == nil {
		f.under = map[string]*subjects{}
	}
	u := f.under[class]
	if u == nil {
		u = &subjects{}
		f.under[class] = u
	}
	// What holds for an element by its place, its state or what is in it is
	// remembered. With an ancestor in an argument, that changes with the class.
	if f.rule.wide || f.rule.nested > 0 && f.rule.depends {
		u.wide = true
	}
	if !u.wide {
		u.set.add(f.rule.subject, false, Selector{})
	}
}

func (f *features) mergeUnder(o *features) {
	for class, from := range o.under {
		if f.under == nil {
			f.under = map[string]*subjects{}
		}
		to := f.under[class]
		if to == nil {
			to = &subjects{}
			f.under[class] = to
		}
		to.wide = to.wide || from.wide
		to.set.merge(&from.set)
	}
}

// note remembers the names of n that selectors test.
func (s *Styler) note(n *dom.Node, rec *record) {
	rec.self, rec.below, rec.next, rec.rest = s.names(n)
	rec.class = n.Get("class")
}

// restyleUnder marks what is below n for the classes that it got or lost since
// it had those in was. It reports false if that may be everything.
func (s *Styler) restyleUnder(n *dom.Node, was string) bool {
	f := &s.rs.feat
	var sets []*compoundSet
	ok := true
	differ := func(a, b string) {
		eachClass(a, func(c string) {
			if f.class[c]&useBelow == 0 || dom.HasClassWord(b, c) {
				return
			}
			if u := f.under[c]; u == nil || u.wide {
				ok = false
			} else {
				sets = append(sets, &u.set)
			}
		})
	}
	now := n.Get("class")
	differ(was, now)
	differ(now, was)
	if !ok {
		return false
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
			if rec.need == restyleNone && slices.ContainsFunc(sets, func(cs *compoundSet) bool { return cs.match(c) != restyleNone }) {
				rec.need = restyleSelf
				c.MarkStyle(dom.StyleAttr)
			}
			walk(c)
		}
	}
	walk(n)
	return true
}
