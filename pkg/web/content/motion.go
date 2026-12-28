package content

import (
	"cmp"
	"image"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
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

	said []any // that the prelude hasn't heard: [id, how], or an event

	touched []*motion // by scripts since the last frame

	born   int                // how often the page has been styled
	covers map[mover][]string // what the animations of an element, not its transitions, set

	restyled bool // parts has what else looks different since ConsumeDOMChanged
	stale    bool // and since TakeRestyled

	line timeline
	spy  func(m *MotionInfo, made bool) // told, traced or both
	told func(m *MotionInfo, made bool) // the developer tools' panel

	traced func(m *MotionInfo) // a recording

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
	as           motionKey     // that its events are of: key, or what that was before a script cancelled it and had it play again
	a            css.Animation // how it goes on, from one frame to the next
	start        time.Duration // of its delay, on the page's clock
	delay, takes time.Duration // of a; takes is math.MaxInt64 if it has no end
	rate         float64       // how fast its time goes, below 0 for backwards
	paused       bool          // its time stands still, at held
	held         time.Duration
	own          bool // a script says whether it is paused, not the styles
	ended        bool
	quiet        bool       // a color that is only that of the text: it moves with that, and for scripts there is no transition of it
	born, index  int        // by which those of CSS are in order: when it began, and where animation-name has it
	frames       int        // those that the page had drawn when it began
	phase        phase      // that its events were sent for last
	times        float64    // and how often it had been done then
	turns        int        // see advance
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
	return len(m.of[mover{n, ""}])+len(m.of[mover{n, "::before"}])+len(m.of[mover{n, "::after"}])+len(m.of[mover{n, "::backdrop"}]) > 0
}

// animated is what an element shows (css.Styler.Animate). It begins the
// transitions of what the rules changed.
func (p *Page) animated(st css.Step) *css.Style {
	m := &p.motions
	if p.Runtime == nil || p.JSDOM == nil {
		return st.New
	}
	now, who := p.motionNow(), mover{st.Node, st.Pseudo}
	covers := p.covered(st, now)
	if st.Old != nil && st.Old != st.New && !st.Hidden {
		for _, run := range slices.Clone(m.of[who]) { // transition-property has it no longer
			if !run.key.animation && !st.New.Motion.Covers(run.key.name) {
				p.stopMotion(run.key)
			}
		}
		starts := st.New.Transitions(st.Old)
		for _, run := range slices.Clone(m.of[who]) { // it goes elsewhere now, at once
			if k := run.key; !k.animation && run.to != nil && !covers(k.name) && !css.Same(k.name, run.to, st.New, true) && !slices.ContainsFunc(starts, func(t css.Transition) bool { return t.Prop == k.name }) {
				p.stopMotion(k)
			}
		}
		for _, t := range starts {
			if covers(t.Prop) {
				continue
			}
			k := motionKey{mover: who, name: t.Prop}
			was := m.run[k]
			p.stopMotion(k)
			from, part := st.Shown, 1.0
			if css.Same(t.Prop, from, st.New, t.Discrete) {
				continue
			}
			if was != nil && was.from != nil && css.Same(t.Prop, was.from, st.New, t.Discrete) { // back to where it came from
				part = math.Abs(was.far(now)*was.part + 1 - was.part)
				t.Duration = time.Duration(float64(t.Duration) * part).Round(time.Microsecond)
				if t.Delay < 0 {
					t.Delay = time.Duration(float64(t.Delay) * part)
				}
			}
			p.startMotion(&motion{key: k, delay: t.Delay, takes: t.Duration, from: from, to: st.New, ease: t.Ease, part: part, quiet: textColor(st, t.Prop)})
		}
		for _, t := range st.RestTransitions() {
			if covers(t.Prop) {
				continue
			}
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
			p.startMotion(&motion{key: k, delay: t.Delay, takes: t.Duration, text: &[2]string{t.From, t.To}, ease: t.Ease, part: part, quiet: textColor(st, t.Prop)})
		}
	}
	return p.composed(st, now, nil, nil)
}

// textColor reports whether prop is the color of the text before and after the
// change, which it is if nothing else is said.
func textColor(st css.Step, prop string) bool {
	return prop != "color" && prop != "background-color" && strings.HasSuffix(prop, "color") &&
		st.Say(st.Old, prop) == st.Say(st.Old, "color") && st.Now(prop) == st.Now("color") && !css.Same("color", st.Old, st.New, false)
}

// covered tells of a property whether an animation of the element, not a
// transition, sets it now, or did when the element was styled last: no
// transition of it begins then.
func (p *Page) covered(st css.Step, now time.Duration) func(prop string) bool {
	m, who := &p.motions, mover{st.Node, st.Pseudo}
	was := m.covers[who]
	var is []string
	see := func(frames []css.Frame) {
		for i := range frames {
			is = append(is, frames[i].Props...)
			for _, d := range frames[i].Rest {
				is = append(is, d.Prop)
			}
		}
	}
	for _, run := range m.of[who] {
		switch {
		case run.script != nil && (run.key.animation || !run.key.ofCSS()):
			if l, ok := p.scriptShows(run, st); ok {
				see(l.frames)
			}
		case run.key.animation && run.script == nil:
			if _, ok, _ := progress(&run.a, run.at(now), run.rate < 0); ok {
				see(st.Frames(run.key.name))
			}
		}
	}
	if len(is) > 0 {
		if m.covers == nil {
			m.covers = map[mover][]string{}
		}
		m.covers[who] = is
	} else if was != nil {
		delete(m.covers, who)
	}
	return func(prop string) bool { return slices.Contains(is, prop) || slices.Contains(was, prop) }
}

// composed is st.New with what the motions of the element make of it at now. If
// only is set, it says which of them count, and top is what lies on them.
func (p *Page) composed(st css.Step, now time.Duration, only func(*motion) bool, top func() []layer) *css.Style {
	m, who := &p.motions, mover{st.Node, st.Pseudo}
	runs := m.of[who]
	if only != nil {
		runs = slices.DeleteFunc(slices.Clone(runs), func(a *motion) bool { return !only(a) })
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
			if run == nil && m.shown && (!a.Before || slices.Contains(m.moving[who], a.Name)) { // startMotions begins it, or a script has cancelled it
				continue
			}
			if run != nil && (run.script != nil || only != nil && !only(run)) { // it is among those of scripts
				continue
			}
			at, back := never, false // the end, if it stays
			if run != nil && (m.shown || run.paused) {
				at, back = run.at(now), run.rate < 0
			} else if m.shown {
				at = longAgo
			}
			far, ok, _ := progress(a, at, back)
			if ok {
				layers = append(layers, layer{st.Frames(a.Name), far, a.Ease, a.Adds})
			}
		}
	}
	for _, a := range runs {
		if a.script != nil {
			if l, ok := p.scriptShows(a, st); ok {
				layers = append(layers, l)
			}
		}
	}
	if top != nil {
		layers = append(layers, top()...)
	}
	var on []*motion // transitions of values that are text
	for _, a := range runs {
		if a.text != nil && a.script == nil && m.shown && a.at(now) < a.takes {
			on = append(on, a)
		}
	}
	base := st.With(otherDecls(st, layers, on, now))
	out := *base
	mixes := false
	for _, a := range runs {
		if !a.key.animation && a.text == nil && a.script == nil && m.shown && a.at(now) < a.takes {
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
	if slices.ContainsFunc(m.covers[who], css.Stacks) || slices.ContainsFunc(runs, func(a *motion) bool { return !a.key.animation && a.script == nil && css.Stacks(a.key.name) }) {
		out.Isolated = true // also while it shows what it would without them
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
	m.born++
	var gone []*motion // what is hidden, or gone, doesn't move
	for k, run := range m.run {
		if !k.animation && !p.rendered(k.mover) {
			gone = append(gone, run)
		}
	}
	sortMotions(gone)
	for _, run := range gone {
		k := run.key
		p.stopMotion(k)
		if m.shown {
			p.styler.Tick(k.n)
			again = true
		}
	}
	if len(moves) == 0 && len(m.moving) == 0 {
		return again
	}
	for _, mv := range moves {
		for _, pseudo := range [...]string{"", "::before", "::after", "::backdrop"} {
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
	movers := slices.Collect(maps.Keys(m.moving))
	slices.SortFunc(movers, func(a, b mover) int { // their events come in this order
		if a.n == b.n {
			return cmp.Compare(partOrder(a.pseudo), partOrder(b.pseudo))
		}
		return treeOrder(a.n, b.n)
	})
	for _, who := range movers {
		if p.animate(who, m.moving[who]) && m.shown {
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
		st, ok := p.styler.StepOf(who.n, who.pseudo)
		now = slices.DeleteFunc(slices.Clone(all), func(a css.Animation) bool { return ok && !st.HasKeyframes(a.Name) })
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
			run.index = i
			if run.script == nil && !sameTiming(a, &run.a) {
				run.a, run.delay, run.takes = *a, a.Delay, a.Whole()
				run.ended = run.ended && run.at(p.motionNow()) >= run.takes
				p.advance(run, false)
				changed = true
			}
			if !run.own && run.script == nil {
				p.pause(run, a.Paused)
			}
			if run.id != 0 && (run.own || run.script != nil || m.spy != nil) {
				m.tell(p, run.id, "style")
			}
			continue
		}
		run := &motion{key: k, a: *a, delay: a.Delay, takes: a.Whole(), index: i}
		p.startMotion(run)
		p.pause(run, a.Paused)
		changed = true
	}
	m.moving[who] = names
	return changed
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
	m.of[k.mover] = append(slices.Clone(m.of[k.mover]), run)
	if run.script != nil {
		sortMotions(m.of[k.mover])
	}
}

// hearMotions is called when a script listens for the events of motions.
func (p *Page) hearMotions() {
	m := &p.motions
	if m.heard {
		return
	}
	m.heard = true
	for k, run := range m.run {
		if k.animation {
			p.advance(run, false)
		}
	}
}

// sameTiming reports whether a and b take the same times.
func sameTiming(a, b *css.Animation) bool {
	return a.Duration == b.Duration && a.Delay == b.Delay && a.Count == b.Count && a.Reverse == b.Reverse && a.Alternate == b.Alternate && a.Before == b.Before && a.After == b.After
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
			if st == nil || st.Display == "none" && p.motions.run[motionKey{mover: mover{n: n}, name: "display"}] == nil { // whose transition shows it until its end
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
