package content

import (
	"math"
	"strings"
	"time"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// motions are the page's transitions and animations. GoFar shows how one ends
// at once; its events come when they would in Chrome, since a page can be
// waiting for them to go on. Those of ::before and ::after have none yet.
type motions struct {
	heard  bool // a script has listened for such events
	run    map[motionKey]int
	last   int                    // of the values in run
	moving map[*dom.Node][]string // the animations of each element that has some
}

type motionKey struct {
	n         *dom.Node
	animation bool
	name      string // of the property or the animation
}

// startMotions begins the transitions and animations of what a restyle moved.
func (p *Page) startMotions(moves []css.Move) {
	m := &p.motions
	if p.Runtime == nil || p.JSDOM == nil || len(moves) == 0 && len(m.moving) == 0 {
		return
	}
	for _, mv := range moves {
		if len(mv.New.Motion.Animations) > 0 {
			if m.moving == nil {
				m.moving = map[*dom.Node][]string{}
			}
			if _, ok := m.moving[mv.Node]; !ok {
				m.moving[mv.Node] = nil
			}
		}
		if mv.Old == nil {
			continue
		}
		list := mv.New.Transitions(mv.Old)
		if len(list) == 0 || !p.rendered(mv.Node) {
			continue
		}
		for _, t := range list {
			k := motionKey{n: mv.Node, name: t.Prop}
			p.stopMotion(k)
			p.startMotion(k, "transition", t.Delay, t.Duration)
		}
	}
	for n, was := range m.moving {
		p.animate(n, was)
	}
}

// animate begins and stops the animations of n, which had those in was.
func (p *Page) animate(n *dom.Node, was []string) {
	m := &p.motions
	var now []css.Animation
	if st := p.Styles[n]; st != nil && st.Motion != nil && p.rendered(n) {
		now = st.Motion.Animations
	}
	has := func(name string) bool {
		for _, a := range now {
			if a.Name == name {
				return true
			}
		}
		return false
	}
	for _, name := range was {
		if !has(name) {
			p.stopMotion(motionKey{n, true, name})
		}
	}
	if len(now) == 0 {
		if st := p.Styles[n]; st == nil || st.Motion == nil || len(st.Motion.Animations) == 0 {
			delete(m.moving, n)
		} else {
			m.moving[n] = nil // they begin again when it is shown
		}
		return
	}
	names := make([]string, 0, len(now))
	for _, a := range now {
		names = append(names, a.Name)
		if !contains(was, a.Name) {
			all := time.Duration(math.MaxInt64)
			if d := float64(a.Duration) * a.Count; d < float64(24*time.Hour) {
				all = time.Duration(d)
			} else if a.Duration == 0 && !math.IsInf(a.Count, 1) {
				all = 0
			}
			p.startMotion(motionKey{n, true, a.Name}, "animation", a.Delay, all)
		}
	}
	m.moving[n] = names
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// startMotion sends the events of k at the times they are due. One that takes
// the longest time.Duration has no end.
func (p *Page) startMotion(k motionKey, kind string, delay, takes time.Duration) {
	m := &p.motions
	if m.run == nil {
		m.run = map[motionKey]int{}
	}
	m.last++
	id := m.last
	m.run[k] = id
	at := func(d time.Duration, fn func()) {
		p.Runtime.After(d, func() {
			if m.run[k] == id {
				fn()
			}
		})
	}
	if m.heard {
		begun := max(0, min(-delay, takes)).Seconds()
		if !k.animation {
			at(0, func() { p.motionEvent(k, "transitionrun", begun) })
		}
		at(delay, func() { p.motionEvent(k, kind+"start", begun) })
	}
	if takes == math.MaxInt64 {
		return
	}
	at(delay+takes, func() {
		if !p.stillMoves(k) {
			p.stopMotion(k)
			return
		}
		delete(m.run, k)
		p.motionEvent(k, kind+"end", takes.Seconds())
	})
}

// stopMotion ends k before its time, if it is under way.
func (p *Page) stopMotion(k motionKey) {
	m := &p.motions
	if _, ok := m.run[k]; !ok {
		return
	}
	delete(m.run, k)
	if !m.heard || !isConnected(k.n) {
		return
	}
	typ := "transitioncancel"
	if k.animation {
		typ = "animationcancel"
	}
	p.Runtime.After(0, func() { p.motionEvent(k, typ, 0) })
}

// stillMoves reports whether the styles, as they are now, let k reach its end.
func (p *Page) stillMoves(k motionKey) bool {
	if p.stylesDirty {
		p.RefreshStyles()
	}
	if !p.rendered(k.n) {
		return false
	}
	if k.animation {
		return true // animate stops one whose name is gone
	}
	return p.Styles[k.n].Motion.Covers(k.name)
}

// motionEvent sends an event of k, if anyone listens.
func (p *Page) motionEvent(k motionKey, typ string, elapsed float64) {
	if !p.motions.heard && !handles(k.n, "on"+typ) {
		return
	}
	_, _ = p.Runtime.Call("__motion", p.JSDOM.ID(k.n), typ, k.name, elapsed)
}

// handles reports whether n, or what it is in, has the event attribute.
func handles(n *dom.Node, attr string) bool {
	for ; n != nil; n = n.Parent {
		if n.HasAttr(attr) || strings.HasSuffix(attr, "end") && n.HasAttr("onwebkit"+attr[2:]) {
			return true
		}
	}
	return false
}

// rendered reports whether n is in the page and nothing it is in is hidden by
// display: none.
func (p *Page) rendered(n *dom.Node) bool {
	for {
		if n.Type == dom.TypeElement {
			if st := p.Styles[n]; st == nil || st.Display == "none" {
				return false
			}
		}
		if n.Parent == nil {
			if n.ShadowHost == nil {
				return n.Type == dom.TypeDocument
			}
			n = n.ShadowHost
			continue
		}
		n = n.Parent
	}
}
