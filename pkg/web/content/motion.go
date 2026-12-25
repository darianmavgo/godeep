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
// how one ends at once.
type motions struct {
	heard  bool // a script has listened for such events
	shown  bool // they are seen to move
	missed bool // the page was styled before it had a runtime: what moves in it must begin yet
	run    map[motionKey]*motion
	of     map[mover][]*motion // those in run, by element
	moving map[mover][]string  // the animations of each element that has some
	follow following           // those that go as something is scrolled
	lined  bool                // a script has had one do that

	seq   int               // the last number that a motion got
	parts []image.Rectangle // what has moved since TakeMoved
	last  time.Duration     // when they were moved on

	restyled bool // parts has what else looks different since ConsumeDOMChanged
	stale    bool // and since TakeRestyled

	cost time.Duration // how long it takes to move and draw them
	step time.Duration // how long it took to move them last
}

// mover is an element, or its pseudo-element ::before or ::after.
type mover struct {
	n      *dom.Node
	pseudo string
}

type motionKey struct {
	mover
	animation bool
	name      string // of the property or the animation
}

// motion is one of them under way, or an animation that has ended.
type motion struct {
	key          motionKey
	start        time.Duration    // of its delay, on the page's clock
	delay, takes time.Duration    // takes is math.MaxInt64 if it has no end
	each         time.Duration    // of an animation, how long it takes once
	said         [3]time.Duration // delay, takes and each as the styles have them
	paused       bool             // since held
	held         time.Duration
	byHand       bool // a script has paused what CSS lets run
	ended        bool
	id           int        // by which scripts know it, 0 if they don't, less than 0 if it is of CSS
	script       *scriptRun // if a script started it

	// Of a transition:
	from, to *css.Style
	ease     css.Ease
	part     float64    // of the way that a turned back one goes, of the first one's
	text     *[2]string // instead of from and to, of a css.RestTransition
}

// ShowMotion makes the page show its transitions and animations as they move.
// It must be ticked then.
func (p *Page) ShowMotion() {
	if p != nil && !p.moving.live { // also when less is to move: Chromium does the same
		p.moving.live, p.moving.stale = true, true
	}
	if p == nil || p.motions.shown || css.ReducedMotion() {
		return
	}
	p.motions.shown = true
	for mv := range p.motions.of {
		p.styler.Tick(mv.n)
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
	if p.motions.missed {
		_ = p.EnsureJS() // which has the page styled again, and that begins them
	}
}

// at is how long m has been under way, less than 0 in its delay.
func (m *motion) at(now time.Duration) time.Duration {
	if m.paused {
		now = m.held
	}
	if m.script != nil {
		if m.paused {
			return m.held - m.delay
		}
		return time.Duration(float64(now-m.start)*m.script.rate) - m.delay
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

// hasMotion reports whether something of n moves, or is held on its way.
func (p *Page) hasMotion(n *dom.Node) bool {
	m := &p.motions
	if len(m.of) == 0 {
		return false
	}
	return len(m.of[mover{n, ""}])+len(m.of[mover{n, "::before"}])+len(m.of[mover{n, "::after"}]) > 0
}

// animated is what an element shows (css.Styler.Animate). It begins the
// transitions of what the rules changed.
func (p *Page) animated(st css.Step) *css.Style {
	m := &p.motions
	if p.Runtime == nil || p.JSDOM == nil {
		return st.New
	}
	now, who := p.Runtime.TaskNow(), mover{st.Node, st.Pseudo}
	if st.Old != nil && st.Old != st.New && !st.Hidden {
		for _, run := range slices.Clone(m.of[who]) { // transition-property has it no longer
			if !run.key.animation && run.script == nil && !st.New.Motion.Covers(run.key.name) {
				p.stopMotion(run.key)
			}
		}
		for _, t := range st.New.Transitions(st.Old) {
			k := motionKey{mover: who, name: t.Prop}
			was := m.run[k]
			p.stopMotion(k)
			from, part := st.Shown, 1.0
			if css.Same(t.Prop, from, st.New, t.Discrete) {
				continue
			}
			if was != nil && css.Same(t.Prop, was.from, st.New, t.Discrete) { // back to where it came from
				part = math.Abs(was.far(now)*was.part + 1 - was.part)
				t.Duration = time.Duration(float64(t.Duration) * part).Round(time.Microsecond)
				if t.Delay < 0 {
					t.Delay = time.Duration(float64(t.Delay) * part)
				}
			}
			p.startMotion(&motion{key: k, delay: t.Delay, takes: t.Duration, from: from, to: st.New, ease: t.Ease, part: part})
		}
		for _, t := range st.RestTransitions() {
			k := motionKey{mover: who, name: t.Prop}
			was, part := m.run[k], 1.0
			p.stopMotion(k)
			if was != nil && was.text != nil && was.text[0] == t.To {
				part = math.Abs(was.far(now)*was.part + 1 - was.part)
				t.Duration = time.Duration(float64(t.Duration) * part).Round(time.Microsecond)
				if t.Delay < 0 {
					t.Delay = time.Duration(float64(t.Delay) * part)
				}
			}
			p.startMotion(&motion{key: k, delay: t.Delay, takes: t.Duration, text: &[2]string{t.From, t.To}, ease: t.Ease, part: part})
		}
	}
	var layers []layer
	if follows := 0; st.New.Motion != nil {
		for i := range st.New.Motion.Animations {
			a := &st.New.Motion.Animations[i]
			if a.Line.Kind != css.LineTime {
				if is := m.follow.of[who]; follows < len(is) && is[follows].name == a.Name {
					if far, ok := lineProgress(a, is[follows]); ok {
						layers = append(layers, layer{st.Frames(a.Name), far, a.Ease, a.Adds})
					}
				}
				follows++
				continue
			}
			run := m.run[motionKey{who, true, a.Name}]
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
				layers = append(layers, layer{st.Frames(a.Name), far, a.Ease, a.Adds})
			}
		}
	}
	for _, a := range m.of[who] {
		if a.script != nil {
			if l, ok := p.scriptShows(a, st); ok {
				layers = append(layers, l)
			}
		}
	}
	var on []*motion // transitions of values that are text
	for _, a := range m.of[who] {
		if a.text != nil && m.shown && a.at(now) < a.takes {
			on = append(on, a)
		}
	}
	base := st.With(otherDecls(st, layers, on, now))
	out := *base
	mixes := false
	for _, a := range m.of[who] {
		if !a.key.animation && a.text == nil && m.shown && a.at(now) < a.takes {
			out.Mix(a.key.name, a.from, st.New, a.far(now))
			mixes = true
		}
	}
	for _, l := range layers {
		if slices.ContainsFunc(l.frames, func(f css.Frame) bool { return len(f.Props) > 0 }) {
			mixFrames(&out, l)
			mixes = true
		}
	}
	if !mixes {
		return base
	}
	return &out
}

// layer is one animation of an element at a time: how far it is from the first
// of its frames to the last. adds is whether frames that don't say so
// themselves add to what is there without it.
type layer struct {
	frames []css.Frame
	far    float64
	ease   css.Ease
	adds   bool
}

// otherDecls are the declarations that the transitions on their way at now, and
// then the layers with the Rest of their frames, give.
func otherDecls(st css.Step, layers []layer, on []*motion, now time.Duration) string {
	var names []string
	var vals map[string]string
	st.Moved = map[string]string{}
	refers := false // a keyframe has a variable, which may move too
	for _, l := range layers {
		for i := range l.frames {
			refers = refers || slices.ContainsFunc(l.frames[i].Rest, func(d css.Decl) bool {
				return strings.HasPrefix(d.Prop, "--") && strings.Contains(d.Value, "var(")
			})
		}
	}
again:
	names, vals = nil, map[string]string{}
	st.Below = vals
	for _, a := range on {
		names = append(names, a.key.name)
		vals[a.key.name] = st.MixRest(a.key.name, a.text[0], a.text[1], a.far(now))
	}
	for _, l := range layers {
		var done []string
		for i := range l.frames {
			for j := range l.frames[i].Rest {
				prop := l.frames[i].Rest[j].Prop
				if slices.Contains(done, prop) {
					continue
				}
				done = append(done, prop)
				from, to, part := l.around(css.Frame{}, func(f css.Frame) bool {
					return slices.ContainsFunc(f.Rest, func(d css.Decl) bool { return d.Prop == prop })
				})
				v := st.RestValue(prop, from, to, [2]bool{l.addsTo(from), l.addsTo(to)}, part)
				if v == "" {
					continue
				}
				if _, ok := vals[prop]; !ok {
					names = append(names, prop)
				}
				vals[prop] = v
			}
		}
	}
	if len(names) == 0 {
		return ""
	}
	if refers {
		refers, st.Moved = false, vals
		goto again
	}
	var out strings.Builder
	for _, name := range names {
		out.WriteString(name + ":" + vals[name] + ";")
	}
	return out.String()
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

// around are the two frames that l is between, of those for which sets is true,
// and how far it is from one to the other. base stands for a missing first or
// last one.
func (l layer) around(base css.Frame, sets func(css.Frame) bool) (from, to css.Frame, part float64) {
	var of []css.Frame
	for _, f := range l.frames {
		if sets(f) {
			of = append(of, f)
		}
	}
	if of[0].At > 0 {
		base.At = 0
		of = append([]css.Frame{base}, of...)
	}
	if of[len(of)-1].At < 1 {
		base.At = 1
		of = append(of, base)
	}
	i := 0
	for i < len(of)-2 && of[i+1].At <= l.far {
		i++
	}
	from, to, part = of[i], of[min(i+1, len(of)-1)], 1
	if to.At > from.At {
		part = (l.far - from.At) / (to.At - from.At)
	} else if l.far < to.At {
		part = 0
	}
	e := l.ease
	if from.Eased {
		e = from.Ease
	}
	if part >= 0 && part <= 1 { // else the timing function of the whole goes too far
		part = e.At(part)
	}
	return from, to, part
}

// addsTo reports whether f adds to what is there without l.
func (l layer) addsTo(f css.Frame) bool {
	if f.Adds != "" && f.Adds != "auto" {
		return f.Adds == "add" || f.Adds == "accumulate"
	}
	return l.adds
}

// mixFrames gives out, which is what there is without l, what the frames of l
// set.
func mixFrames(out *css.Style, l layer) {
	under := *out
	base := &under
	onTop := func(prop string, f css.Frame) *css.Style {
		if f.Style == base || !l.addsTo(f) {
			return f.Style
		}
		sum := *f.Style
		if !sum.Plus(prop, base, f.Style) {
			return f.Style
		}
		return &sum
	}
	var done []string
	for i := range l.frames {
		for _, prop := range l.frames[i].Props {
			if slices.Contains(done, prop) {
				continue
			}
			done = append(done, prop)
			from, to, part := l.around(css.Frame{Style: base}, func(f css.Frame) bool { return slices.Contains(f.Props, prop) })
			out.Mix(prop, onTop(prop, from), onTop(prop, to), part)
		}
	}
}

// startMotions begins and stops the animations of what a restyle changed. It
// reports whether the page must be styled again, as they show from now on.
func (p *Page) startMotions(moves []css.Move) (again bool) {
	m := &p.motions
	if p.Runtime == nil || p.JSDOM == nil {
		m.missed = m.missed || len(moves) > 0
		return false
	}
	if m.missed { // a page is shown before its scripts run, and is styled for that
		m.missed = false
		moves = nil
		for n := range p.Styles {
			if st := p.styler.Base(n); st != nil && st.Moves() {
				moves = append(moves, css.Move{Node: n, New: st})
			}
		}
	}
	if len(moves) == 0 && len(m.moving) == 0 {
		return false
	}
	for _, mv := range moves {
		for _, pseudo := range [...]string{"", "::before", "::after"} {
			st := mv.New.Part(pseudo)
			if st == nil || st.Motion == nil || len(st.Motion.Animations) == 0 {
				continue
			}
			if m.moving == nil {
				m.moving = map[mover][]string{}
			}
			if who := (mover{mv.Node, pseudo}); m.moving[who] == nil {
				m.moving[who] = nil
			}
		}
	}
	for who, was := range m.moving {
		if p.animate(who, was) && m.shown {
			p.styler.Tick(who.n)
			again = true
		}
	}
	return again
}

// animate begins and stops the animations of who, which had those in was. It
// reports whether it did.
func (p *Page) animate(who mover, was []string) (changed bool) {
	m := &p.motions
	var all, now []css.Animation
	if st := p.styler.Base(who.n).Part(who.pseudo); st != nil && st.Motion != nil && p.Styles[who.n] != nil {
		all = st.Motion.Animations
	}
	if len(all) == 0 {
		delete(m.moving, who)
	} else if p.rendered(who) {
		now = all
	}
	for _, name := range was {
		if !slices.ContainsFunc(now, func(a css.Animation) bool { return a.Name == name }) {
			p.stopMotion(motionKey{who, true, name})
			changed = true
		}
	}
	if len(all) == 0 {
		return changed
	}
	var names []string // none if it is hidden: they begin again when it is shown
	for i := range now {
		a := &now[i]
		if a.Line.Kind != css.LineTime {
			continue // Page.follow looks after it
		}
		names = append(names, a.Name)
		k := motionKey{who, true, a.Name}
		if run := m.run[k]; slices.Contains(was, a.Name) {
			if run == nil { // a script has cancelled it
				continue
			}
			if said := [3]time.Duration{a.Delay, a.Whole(), a.Duration}; run.script == nil && said != run.said {
				run.said, run.delay, run.takes, run.each = said, a.Delay, a.Whole(), a.Duration
				run.ended = run.ended && run.at(p.Runtime.TaskNow()) >= run.takes
				p.endMotion(run)
				p.iterate(run)
				changed = true
			}
			if run.byHand = run.byHand && !a.Paused; !run.byHand {
				p.pause(run, a.Paused)
			}
			continue
		}
		run := &motion{key: k, delay: a.Delay, takes: a.Whole(), each: a.Duration, said: [3]time.Duration{a.Delay, a.Whole(), a.Duration}}
		p.startMotion(run)
		p.pause(run, a.Paused)
		changed = true
	}
	m.moving[who] = names
	return changed
}

// pause stops the clock of m, or lets it go on.
func (p *Page) pause(m *motion, on bool) {
	if on == m.paused {
		return
	}
	now := p.Runtime.TaskNow()
	if m.paused = on; on {
		m.held = now
		return
	}
	m.start += now - m.held
	p.endMotion(m)
	p.iterate(m)
}

// startMotion sends the events of m at the times they are due.
func (p *Page) startMotion(run *motion) {
	m := &p.motions
	k := run.key
	run.start = p.Runtime.TaskNow()
	p.putMotion(run)
	if m.heard {
		at := func(d time.Duration, typ string) {
			begun := max(0, min(-run.delay, run.takes)).Seconds()
			p.Runtime.After(d, func() {
				if m.run[k] == run && (d <= 0 || !run.paused) { // it had begun before it was held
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
	p.iterate(run)
}

// putMotion adds run to those under way, in place of the one with its key.
func (p *Page) putMotion(run *motion) {
	m, k := &p.motions, run.key
	if m.run == nil {
		m.run, m.of = map[motionKey]*motion{}, map[mover][]*motion{}
	}
	was := m.run[k]
	m.run[k] = run
	if i := slices.Index(m.of[k.mover], was); was != nil && i >= 0 {
		m.of[k.mover][i] = run
		return
	}
	m.of[k.mover] = append(m.of[k.mover], run)
}

// hearMotions is called when a script listens for the events of motions.
func (p *Page) hearMotions() {
	m := &p.motions
	if m.heard {
		return
	}
	m.heard = true
	for k, run := range m.run {
		if !handles(k.n, "onanimationiteration") { // else it is told already
			p.iterate(run)
		}
	}
}

// iterate tells the page each time that the animation run begins anew.
func (p *Page) iterate(run *motion) {
	m := &p.motions
	if run.each <= 0 || run.takes <= run.each || run.paused || !m.heard && !handles(run.key.n, "onanimationiteration") {
		return
	}
	at := run.at(p.Runtime.TaskNow())
	next := (max(0, at)/run.each + 1) * run.each
	if at < 0 {
		next = run.each
	}
	if next >= run.takes {
		return
	}
	wait := next - at
	if run.each < motionFrame { // once in a frame is enough
		wait = max(wait, motionFrame)
	}
	p.Runtime.After(wait, func() {
		at := run.at(p.Runtime.TaskNow())
		if m.run[run.key] != run || run.paused || at < next || at >= run.takes {
			return // if it was held for a while, that has asked again
		}
		p.iterate(run)
		if p.rendered(run.key.mover) {
			p.motionEvent(run.key, "animationiteration", (at / run.each * run.each).Seconds())
		}
	})
}

// endMotion ends run when it is due.
func (p *Page) endMotion(run *motion) {
	m := &p.motions
	k := run.key
	if run.script != nil {
		p.endScripted(run)
		return
	}
	if run.takes == math.MaxInt64 {
		return
	}
	p.Runtime.After(max(0, run.takes-run.at(p.Runtime.TaskNow())), func() {
		if m.run[k] != run || run.paused || run.ended {
			return
		}
		if run.at(p.Runtime.TaskNow()) < run.takes {
			return // it was held for a while, and ends later
		}
		if !p.stillMoves(k) {
			p.stopMotion(k)
			return
		}
		if m.run[k] != run {
			return
		}
		run.ended = true
		if run.id != 0 {
			_, _ = p.Runtime.Call("__animated", run.id, "end")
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

// endScripted ends run, which a script started, when it is due.
func (p *Page) endScripted(run *motion) {
	m, s := &p.motions, run.script
	if run.paused || s.rate > 0 && run.takes == math.MaxInt64 {
		return
	}
	left := func() time.Duration { // of real time
		if s.rate < 0 {
			return time.Duration(float64(run.at(p.Runtime.TaskNow())+run.delay) / -s.rate)
		}
		return time.Duration(float64(run.takes+s.after-run.at(p.Runtime.TaskNow())) / s.rate)
	}
	p.Runtime.After(max(0, left()), func() {
		if m.run[run.key] == run {
			_, _ = p.Runtime.Call("__animated", run.id, "end")
		}
	})
}

func (p *Page) dropMotion(k motionKey) {
	m := &p.motions
	run := m.run[k]
	delete(m.run, k)
	if left := slices.DeleteFunc(m.of[k.mover], func(o *motion) bool { return o == run }); len(left) > 0 {
		m.of[k.mover] = left
	} else {
		delete(m.of, k.mover)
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
	if run.id < 0 && !run.ended {
		p.Runtime.After(0, func() { _, _ = p.Runtime.Call("__animated", run.id, "cancel") })
	}
	if !m.heard || !isConnected(k.n) || k.animation && run.at(p.Runtime.TaskNow()) >= run.takes {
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
	if !p.rendered(k.mover) {
		return false
	}
	if k.animation {
		return true // animate stops one whose name is gone
	}
	st := p.styler.Base(k.n).Part(k.pseudo)
	return st != nil && st.Motion.Covers(k.name)
}

// motionEvent sends an event of k, if anyone listens.
func (p *Page) motionEvent(k motionKey, typ string, elapsed float64) {
	if !p.motions.heard && !handles(k.n, "on"+typ) {
		return
	}
	_, _ = p.Runtime.Call("__motion", p.JSDOM.ID(k.n), typ, k.name, elapsed, k.pseudo)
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

// rendered reports whether who is in the page and nothing it is in is hidden
// by display: none.
func (p *Page) rendered(who mover) bool {
	n := who.n
	if p.Styles[n].Part(who.pseudo) == nil {
		return false
	}
	for {
		if n.Type == dom.TypeElement {
			st := p.Styles[n]
			if n == who.n && st != nil { // its own animation doesn't end itself
				st = p.styler.Base(n)
			}
			if st == nil || st.Display == "none" {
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

// svgPart reports whether n is a shape in a picture, which is drawn as a
// whole.
func svgPart(n *dom.Node) bool {
	return n.NS != "" && !strings.EqualFold(n.Tag, "svg")
}
