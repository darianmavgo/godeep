package content

import (
	"image"
	"math"
	"slices"
	"strings"
	"time"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// motions are the page's transitions and animations. Their events come when
// they would in Chrome, also in a page that doesn't show them move: that shows
// how one ends at once. Those of ::before and ::after are left out.
type motions struct {
	heard  bool // a script has listened for such events
	shown  bool // they are seen to move
	run    map[motionKey]*motion
	of     map[*dom.Node][]*motion // those in run, by element
	moving map[*dom.Node][]string  // the animations of each element that has some

	parts []image.Rectangle // what has moved since TakeMoved
	last  time.Duration     // when they were moved on
	cost  time.Duration     // how long it takes to move and draw them
}

type motionKey struct {
	n         *dom.Node
	animation bool
	name      string // of the property or the animation
}

// motion is one of them under way, or an animation that has ended.
type motion struct {
	key          motionKey
	start        time.Duration // of its delay, on the page's clock
	delay, takes time.Duration // takes is math.MaxInt64 if it has no end
	paused       bool          // since held
	held         time.Duration

	// Of a transition:
	from, to *css.Style
	ease     css.Ease
	part     float64 // of the way that a turned back one goes, of the first one's
}

// ShowMotion makes the page show its transitions and animations as they move.
// It must be ticked then.
func (p *Page) ShowMotion() {
	if p == nil || p.motions.shown || css.ReducedMotion() {
		return
	}
	p.motions.shown = true
	for n := range p.motions.of {
		p.styler.Tick(n)
		p.stylesDirty = true
	}
	p.beginMotions()
}

// beginMotions gives a page without scripts what its motions run on, if it
// has any.
func (p *Page) beginMotions() {
	if !p.motions.shown || p.Runtime != nil || p.Doc == nil || p.styler == nil {
		return
	}
	var moves []css.Move
	found := false
	for n, st := range p.Styles {
		if st.Motion != nil {
			found = true
			moves = append(moves, css.Move{Node: n, New: st})
		}
	}
	if !found || p.EnsureJS() != nil {
		return
	}
	if p.startMotions(moves) {
		p.stylesDirty = true
	}
}

// at is how long m has been under way, less than 0 in its delay.
func (m *motion) at(now time.Duration) time.Duration {
	if m.paused {
		now = m.held
	}
	return now - m.start - m.delay
}

// far is how far a transition is, eased.
func (m *motion) far(now time.Duration) float64 {
	at := m.at(now)
	switch {
	case at < 0:
		return 0
	case at >= m.takes:
		return 1
	}
	return m.ease.At(float64(at) / float64(m.takes))
}

// animated is what an element shows (css.Styler.Animate). It begins the
// transitions of what the rules changed.
func (p *Page) animated(st css.Step) *css.Style {
	m := &p.motions
	if p.Runtime == nil || p.JSDOM == nil {
		return st.New
	}
	now := p.Runtime.Now()
	if st.Old != nil && st.Old != st.New && !st.Hidden {
		for _, t := range st.New.Transitions(st.Old) {
			k := motionKey{n: st.Node, name: t.Prop}
			was := m.run[k]
			p.stopMotion(k)
			from, part := st.Shown, 1.0
			if css.Same(t.Prop, from, st.New) {
				continue
			}
			if was != nil && css.Same(t.Prop, was.from, st.New) { // back to where it came from
				part = math.Abs(was.far(now)*was.part + 1 - was.part)
				t.Duration = time.Duration(float64(t.Duration) * part).Round(time.Microsecond)
				if t.Delay < 0 {
					t.Delay = time.Duration(float64(t.Delay) * part)
				}
			}
			p.startMotion(&motion{key: k, delay: t.Delay, takes: t.Duration, from: from, to: st.New, ease: t.Ease, part: part})
		}
	}
	if svgPart(st.Node) {
		return st.New
	}
	var out *css.Style
	own := func() *css.Style {
		if out == nil {
			c := *st.New
			out = &c
		}
		return out
	}
	for _, a := range m.of[st.Node] {
		if !a.key.animation && m.shown && a.at(now) < a.takes {
			own().Mix(a.key.name, a.from, st.New, a.far(now))
		}
	}
	if st.New.Motion != nil {
		for i := range st.New.Motion.Animations {
			a := &st.New.Motion.Animations[i]
			run := m.run[motionKey{st.Node, true, a.Name}]
			if run == nil && m.shown && !a.Before { // startMotions begins it
				continue
			}
			var far float64
			var ok bool
			if run != nil && m.shown {
				far, ok = progress(a, run.at(now))
			} else { // the end, if it stays
				far, ok = progress(a, math.MaxInt64)
				if run == nil && m.shown {
					far, ok = progress(a, -1)
				}
			}
			if ok {
				mixFrames(own(), st.New, st.Frames(a.Name), far, a.Ease)
			}
		}
	}
	if out == nil {
		return st.New
	}
	return out
}

// progress is how far a is from its first keyframe to its last, at after its
// delay. ok is false if it doesn't show then.
func progress(a *css.Animation, at time.Duration) (far float64, ok bool) {
	times := 0.0
	switch {
	case at < 0:
		if !a.Before {
			return 0, false
		}
	case a.Duration <= 0 || float64(at) >= float64(a.Duration)*a.Count:
		if !a.After || math.IsInf(a.Count, 1) {
			return 0, false
		}
		times = a.Count
	default:
		times = float64(at) / float64(a.Duration)
	}
	n := math.Floor(times)
	far = times - n
	if far == 0 && n > 0 && times == a.Count && (at < 0 || float64(at) >= float64(a.Duration)*a.Count) {
		n, far = n-1, 1
	}
	if back := a.Alternate && math.Mod(n, 2) == 1; back != a.Reverse {
		far = 1 - far
	}
	return far, true
}

// mixFrames gives out what an animation makes of the properties that its
// frames set. base is the style without it.
func mixFrames(out, base *css.Style, frames []css.Frame, far float64, ease css.Ease) {
	var done []string
	for i := range frames {
		for _, prop := range frames[i].Props {
			if slices.Contains(done, prop) {
				continue
			}
			done = append(done, prop)
			from, to := css.Frame{Style: base}, css.Frame{At: 1, Style: base}
			for _, f := range frames {
				if !slices.Contains(f.Props, prop) {
					continue
				}
				if f.At <= far {
					from = f
				} else {
					to = f
					break
				}
			}
			if from.At >= 1 {
				out.Mix(prop, from.Style, from.Style, 1)
				continue
			}
			e := ease
			if from.Eased {
				e = from.Ease
			}
			out.Mix(prop, from.Style, to.Style, e.At((far-from.At)/(to.At-from.At)))
		}
	}
}

// startMotions begins and stops the animations of what a restyle changed. It
// reports whether the page must be styled again, as they show from now on.
func (p *Page) startMotions(moves []css.Move) (again bool) {
	m := &p.motions
	if p.Runtime == nil || p.JSDOM == nil || len(moves) == 0 && len(m.moving) == 0 {
		return false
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
	}
	for n, was := range m.moving {
		if p.animate(n, was) && m.shown {
			p.styler.Tick(n)
			again = true
		}
	}
	return again
}

// animate begins and stops the animations of n, which had those in was. It
// reports whether it did.
func (p *Page) animate(n *dom.Node, was []string) (changed bool) {
	m := &p.motions
	var all, now []css.Animation
	if st := p.styler.Base(n); st != nil && st.Motion != nil && p.Styles[n] != nil {
		all = st.Motion.Animations
	}
	if len(all) == 0 {
		delete(m.moving, n)
	} else if p.rendered(n) {
		now = all
	}
	for _, name := range was {
		if !slices.ContainsFunc(now, func(a css.Animation) bool { return a.Name == name }) {
			p.stopMotion(motionKey{n, true, name})
			changed = true
		}
	}
	if len(all) == 0 {
		return changed
	}
	var names []string // none if it is hidden: they begin again when it is shown
	for i := range now {
		a := &now[i]
		names = append(names, a.Name)
		k := motionKey{n, true, a.Name}
		if run := m.run[k]; run != nil && slices.Contains(was, a.Name) {
			p.pause(run, a.Paused)
			continue
		}
		takes := time.Duration(math.MaxInt64)
		if d := float64(a.Duration) * a.Count; d < float64(24*time.Hour) {
			takes = time.Duration(d)
		} else if a.Duration == 0 && !math.IsInf(a.Count, 1) {
			takes = 0
		}
		run := &motion{key: k, delay: a.Delay, takes: takes}
		p.startMotion(run)
		p.pause(run, a.Paused)
		changed = true
	}
	m.moving[n] = names
	return changed
}

// pause stops the clock of m, or lets it go on.
func (p *Page) pause(m *motion, on bool) {
	if on == m.paused {
		return
	}
	now := p.Runtime.Now()
	if m.paused = on; on {
		m.held = now
		return
	}
	m.start += now - m.held
	p.endMotion(m)
}

// startMotion sends the events of m at the times they are due.
func (p *Page) startMotion(run *motion) {
	m := &p.motions
	k := run.key
	if m.run == nil {
		m.run, m.of = map[motionKey]*motion{}, map[*dom.Node][]*motion{}
	}
	run.start = p.Runtime.Now()
	m.run[k] = run
	m.of[k.n] = append(m.of[k.n], run)
	if m.heard {
		at := func(d time.Duration, typ string) {
			begun := max(0, min(-run.delay, run.takes)).Seconds()
			p.Runtime.After(d, func() {
				if m.run[k] == run && !run.paused {
					p.motionEvent(k, typ, begun)
				}
			})
		}
		if k.animation {
			at(run.delay, "animationstart")
		} else {
			at(0, "transitionrun")
			at(run.delay, "transitionstart")
		}
	}
	p.endMotion(run)
}

// endMotion ends run when it is due.
func (p *Page) endMotion(run *motion) {
	m := &p.motions
	k := run.key
	if run.takes == math.MaxInt64 {
		return
	}
	p.Runtime.After(max(0, run.takes-run.at(p.Runtime.Now())), func() {
		if m.run[k] != run || run.paused {
			return
		}
		if run.at(p.Runtime.Now()) < run.takes {
			return // it was held for a while, and ends later
		}
		if !p.stillMoves(k) {
			p.stopMotion(k)
			return
		}
		if m.run[k] != run {
			return
		}
		typ := "animationend"
		if !k.animation { // an animation stays, for what it shows after its end
			typ = "transitionend"
			p.dropMotion(k)
		}
		if m.shown {
			p.styler.Tick(k.n)
			p.stylesDirty = true
		}
		p.motionEvent(k, typ, run.takes.Seconds())
	})
}

func (p *Page) dropMotion(k motionKey) {
	m := &p.motions
	run := m.run[k]
	delete(m.run, k)
	if left := slices.DeleteFunc(m.of[k.n], func(o *motion) bool { return o == run }); len(left) > 0 {
		m.of[k.n] = left
	} else {
		delete(m.of, k.n)
	}
}

// stopMotion ends k before its time, if it is under way.
func (p *Page) stopMotion(k motionKey) {
	m := &p.motions
	run := m.run[k]
	if run == nil {
		return
	}
	p.dropMotion(k)
	if !m.heard || !isConnected(k.n) || k.animation && run.at(p.Runtime.Now()) >= run.takes {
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
	st := p.styler.Base(k.n)
	return st != nil && st.Motion.Covers(k.name)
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

// svgPart reports whether n is a shape in a picture, which is drawn as a whole
// and doesn't move.
func svgPart(n *dom.Node) bool {
	return n.NS != "" && !strings.EqualFold(n.Tag, "svg")
}
