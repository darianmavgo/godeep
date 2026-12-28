package content

import (
	"math"
	"slices"
	"strings"
	"time"

	"github.com/darianmavgo/gomium/web/css"
)

// The time of the motions, and the events they send: after Blink's
// core/animation (timing_calculations.cc, css/css_animations.cc).

// phase is where the time of a motion is.
type phase uint8

const (
	phaseNone phase = iota
	phaseBefore
	phaseActive
	phaseAfter
)

const (
	never              = time.Duration(math.MaxInt64)
	slack              = time.Microsecond // times that are this close are the same
	longAgo, longAfter = -longest * 2, never
)

// local is the time of m, 0 at the start of its delay.
func (m *motion) local(now time.Duration) time.Duration {
	if m.paused {
		return m.held
	}
	if m.rate == 1 {
		return now - m.start
	}
	return time.Duration(float64(now-m.start) * m.rate)
}

// at is how long m has been under way, less than 0 in its delay.
func (m *motion) at(now time.Duration) time.Duration { return m.local(now) - m.delay }

// activeSpan is when a begins to be active and when it ends that, after its delay.
func activeSpan(a *css.Animation) (from, to time.Duration) {
	whole, end := a.Whole(), a.End()
	from = max(0, min(a.Delay, end)) - a.Delay
	if to = never; whole != never {
		to = max(0, min(a.Delay+whole, end)) - a.Delay
	}
	return from, to
}

// phaseOf is the phase of a, at after its delay. back is whether its time goes
// backwards.
func phaseOf(a *css.Animation, at time.Duration, back bool) phase {
	from, to := activeSpan(a)
	switch {
	case at < from-slack || back && at <= from+slack:
		return phaseBefore
	case to != never && (at > to+slack || !back && at >= to-slack) || at == never:
		return phaseAfter
	}
	return phaseActive
}

// progress is how far a is from its first keyframe to its last, at after its
// delay. ok is false if it doesn't show then. left is whether its timing
// function is asked for what is right before that.
func progress(a *css.Animation, at time.Duration, back bool) (far float64, ok, left bool) {
	ph := phaseOf(a, at, back)
	times, _, ok := timesOf(a, at, ph)
	if !ok {
		return 0, false, false
	}
	n, far := math.Floor(times+1e-12), 0.0
	if math.IsInf(times, 1) {
		_, far = math.Modf(a.Start)
	} else if far = max(0, times-n); far < 1e-12 {
		far = 0
	}
	if far == 0 && ph != phaseBefore && a.Count != 0 && (a.Duration <= 0 || at >= a.Whole()-slack) {
		n, far = n-1, 1
	}
	on := a.Reverse == (a.Alternate && !math.IsInf(n, 1) && math.Mod(n, 2) == 1)
	if !on {
		far = 1 - far
	}
	return far, true, on && ph == phaseBefore || !on && ph == phaseAfter
}

// timesOf is how many times a is done, with a part of the last one, and the
// number of that.
func timesOf(a *css.Animation, at time.Duration, ph phase) (times, n float64, ok bool) {
	whole := a.Whole()
	switch ph {
	case phaseBefore:
		if at = max(0, at); !a.Before {
			return 0, 0, false
		}
	case phaseAfter:
		if at = max(0, min(whole, at)); !a.After {
			return 0, 0, false
		}
	}
	switch {
	case a.Duration <= 0 && ph == phaseBefore:
	case a.Duration <= 0:
		times = a.Count
	case at == never:
		times = math.Inf(1)
	default:
		times = float64(at) / float64(a.Duration)
	}
	times += a.Start
	return times, math.Floor(times + 1e-12), true
}

// ofCSS reports whether k is of a style, not of a script.
func (k motionKey) ofCSS() bool { return !strings.HasPrefix(k.name, "\x00") }

// advance sends the events of run for where it is, and comes back when that is
// next another phase, another time that it is done, or its end. due is whether
// it was waited for: the styles may be looked at then.
func (p *Page) advance(run *motion, due bool) {
	m, k := &p.motions, run.key
	if m.run[k] != run || run.script != nil && run.script.line != nil {
		return
	}
	run.turns++
	token := run.turns
	again := func(wait time.Duration) {
		wait, ok := p.motionWait(wait)
		if !ok {
			return
		}
		p.Runtime.After(wait, func() {
			if m.run[k] == run && run.turns == token {
				p.advance(run, true)
			}
		})
	}
	at, back := run.at(p.motionNow()), run.rate < 0
	from, to := activeSpan(&run.a)
	last := to // of its own time
	if run.script != nil {
		if last = run.a.End(); last != never {
			last -= run.delay
		}
	}
	over := !run.paused && !run.ended && (run.rate > 0 && last != never && at >= last-slack || back && at <= -run.delay+slack)
	if over && !due {
		again(0)
		return
	}
	if over && k.ofCSS() && !p.stillMoves(k) {
		p.stopMotion(k)
		return
	}
	if m.run[k] != run {
		return
	}
	p.phaseEvents(run, at)
	if over {
		p.over(run)
		return
	}
	if run.paused || run.rate == 0 {
		return
	}
	next, found := time.Duration(0), false
	see := func(edge time.Duration) {
		if edge == never || !back && edge <= at+slack || back && edge >= at-slack {
			return
		}
		if !found || !back && edge < next || back && edge > next {
			next, found = edge, true
		}
	}
	see(from)
	see(to)
	see(last)
	see(-run.delay)
	often := run.a.Duration > 0 && run.takes > run.a.Duration && run.as.ofCSS() && (m.heard || handles(k.n, "onanimationiteration"))
	if often && at >= from-slack && (at < to || to == never) {
		_, off := math.Modf(run.a.Start)
		each, shift := run.a.Duration, time.Duration(off*float64(run.a.Duration))
		n := (at + shift + slack) / each
		if back {
			n = (at + shift - slack) / each
		} else {
			n++
		}
		see(n*each - shift)
	}
	if !found {
		return
	}
	wait := time.Duration(math.Ceil(float64(next-at) / run.rate))
	if often && run.a.Duration < motionFrame && next != to && next != from { // once in a frame is enough
		wait = max(wait, motionFrame)
	}
	again(max(0, wait))
}

// phaseEvents sends the events of run for what it has gone to, at after its
// delay, since the last time.
func (p *Page) phaseEvents(run *motion, at time.Duration) {
	k := run.as
	a := run.a
	a.Before, a.After = true, true
	ph := phaseOf(&a, at, run.rate < 0)
	_, n, _ := timesOf(&a, at, ph)
	was, before := run.phase, run.times
	run.phase, run.times = ph, n
	if !k.ofCSS() || was == ph && before == n {
		return
	}
	_, to := activeSpan(&a)
	begun, ended := max(0, min(-run.delay, run.takes)), run.takes
	if to != never {
		ended = max(0, min(to, run.takes))
	}
	send := func(typ string, d time.Duration) { p.motionEvent(k, typ, d.Seconds()) }
	early := was == phaseNone || was == phaseBefore
	if !k.animation {
		if was == phaseNone {
			send("transitionrun", max(0, -run.delay))
		}
		switch {
		case early && ph >= phaseActive:
			send("transitionstart", max(0, -run.delay))
		case was == phaseAfter && ph < phaseAfter:
			send("transitionstart", run.a.Duration)
		}
		switch {
		case ph == phaseAfter && was != phaseAfter:
			send("transitionend", run.a.Duration)
		case ph == phaseBefore && was >= phaseActive:
			send("transitionend", max(0, -run.delay))
		}
		return
	}
	switch {
	case early && ph >= phaseActive:
		send("animationstart", begun)
	case was == phaseAfter && ph < phaseAfter:
		send("animationstart", ended)
	}
	switch {
	case ph != was && ph == phaseAfter:
		send("animationend", ended)
	case ph == phaseBefore && was >= phaseActive:
		send("animationend", begun)
	case ph == was && ph == phaseActive && p.rendered(k.mover):
		if before > n {
			n++
		}
		send("animationiteration", time.Duration(n*float64(run.a.Duration)))
	}
}

// over is the end of run.
func (p *Page) over(run *motion) {
	m, k := &p.motions, run.key
	if run.script != nil {
		m.tell(p, run.id, "end")
		return
	}
	run.ended = true
	if run.id != 0 {
		m.tell(p, run.id, "end")
	}
	if !k.animation { // an animation stays, for what it shows after its end
		p.dropMotion(k)
	}
	if m.shown {
		p.styler.Tick(k.n)
		p.stylesDirty = true
	}
}

// tell has the prelude hear of the motion id: end, cancel, remove, there, back
// or line. It asks for it, at the latest with the next frame.
func (m *motions) tell(p *Page, id int, how string) { m.say(p, []any{id, how}) }

func (m *motions) say(p *Page, what []any) {
	if m.said = append(m.said, what); len(m.said) == 1 {
		p.Runtime.After(0, func() { _, _ = p.Runtime.Call("__motionTold") })
	}
}

// pause stops the time of m, or lets it go on.
func (p *Page) pause(m *motion, on bool) {
	if on == m.paused {
		return
	}
	now := p.motionNow()
	if on {
		m.held, m.paused = m.local(now), true
	} else {
		m.paused = false
		m.goFrom(now, m.held)
	}
	p.advance(m, false)
}

// goFrom sets when m began so that its time is local now.
func (m *motion) goFrom(now, local time.Duration) {
	if m.start = now; m.rate != 0 {
		m.start = now - time.Duration(float64(local)/m.rate)
	}
}

// startMotion begins run now.
func (p *Page) startMotion(run *motion) {
	run.as = run.key
	run.start, run.rate, run.frames = p.motionNow(), 1, p.Runtime.Frames()
	if !run.key.animation {
		run.a = css.Animation{Duration: run.takes, Delay: run.delay, Count: 1, Ease: run.ease, Before: true}
	}
	if !run.key.animation {
		run.born = p.motions.born + 1
	}
	p.putMotion(run)
	if p.motions.spy != nil && !run.quiet {
		p.motions.seq++
		run.id = -p.motions.seq
		p.motions.tell(p, run.id, "new")
	}
	p.advance(run, false)
}

// fresh reports whether no frame has come since run began: for scripts it still
// waits for that.
func (p *Page) fresh(run *motion) bool {
	return run.frames == p.Runtime.Frames() && !run.own && p.motionNow()-run.start < motionFrame && run.script == nil
}

// stopMotion ends k before its time, if it is under way.
func (p *Page) stopMotion(k motionKey) {
	m := &p.motions
	run := m.run[k]
	if run == nil {
		return
	}
	p.dropMotion(k)
	if run.quiet {
		return
	}
	if run.id < 0 && run.script == nil {
		m.say(p, []any{run.id, "cancel", p.motionFrames(run, true)})
	} else if run.id < 0 {
		m.tell(p, run.id, "cancel")
	}
	if k = run.as; run.phase == phaseNone || run.phase == phaseAfter || !k.ofCSS() {
		return
	}
	local := run.local(p.motionNow())
	if k.animation {
		p.motionEvent(k, "animationcancel", local.Seconds())
		return
	}
	p.motionEvent(k, "transitioncancel", max(0, min(run.takes, local-run.delay)).Seconds())
}

// motionEvent sends an event of k, if anyone listens.
func (p *Page) motionEvent(k motionKey, typ string, elapsed float64) {
	if run := p.motions.run[k]; run != nil && run.quiet {
		return
	}
	if p.motions.heard || handles(k.n, "on"+typ) {
		p.motions.say(p, []any{typ, p.JSDOM.ID(k.n), k.name, elapsed, k.pseudo})
	}
}

// motionsTold is what the prelude hasn't heard yet.
func (p *Page) motionsTold(flush bool) any {
	m := &p.motions
	if flush && (p.stylesDirty || p.Styles == nil) {
		p.RefreshStyles()
	}
	var out, rest []any
	var made []*motion
	for _, one := range m.said {
		row, _ := one.([]any)
		switch id, _ := row[0].(int); {
		case m.spy == nil:
			out = append(out, one)
		case row[1] == "new":
			if run := m.byID(id); run != nil {
				made = append(made, run)
			}
		case row[1] == "cancel":
			out = append(out, one)
		default:
			rest = append(rest, one)
		}
	}
	sortMotions(made)
	for _, run := range made {
		out = append(out, []any{run.id, "new"})
	}
	m.said = nil
	return append(out, rest...)
}

// styled is the animation of the styles that run is, nil if it is none.
func (p *Page) styled(run *motion) *css.Animation {
	k := run.key
	if !k.animation || !k.ofCSS() || p.styler == nil {
		return nil
	}
	st := p.styler.Base(k.n).Part(k.pseudo)
	if st == nil || st.Motion == nil {
		return nil
	}
	i := slices.IndexFunc(st.Motion.Animations, func(a css.Animation) bool { return a.Name == k.name })
	if i < 0 {
		return nil
	}
	return &st.Motion.Animations[i]
}

// motionRow is what the prelude reads of run, one of CSS.
func (p *Page) motionRow(run *motion) []any {
	k, a, kind := run.key, run.a, 2
	paused, ease := run.paused, a.Ease.String()
	if k.animation {
		kind, ease = 1, "linear"
		if of := p.styled(run); of != nil {
			a, paused = *of, of.Paused
		}
	}
	adds := "replace"
	if a.Adds {
		adds = "add"
	}
	ms := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
	fresh, at := p.fresh(run), 0.0 // it begins with the frame to come
	if !fresh {
		at = ms(run.local(p.motionNow()))
	}
	count, way, fill := a.Count, "normal", "none"
	if math.IsInf(count, 1) {
		count = -1
	}
	switch {
	case a.Alternate && a.Reverse:
		way = "alternate-reverse"
	case a.Alternate:
		way = "alternate"
	case a.Reverse:
		way = "reverse"
	}
	switch {
	case a.Before && a.After:
		fill = "both"
	case a.Before:
		fill = "backwards"
	case a.After:
		fill = "forwards"
	}
	return []any{run.id, p.JSDOM.ID(k.n), k.pseudo, kind, k.name, at, !paused, fresh, ms(a.Duration), ms(a.Delay), count, way, fill, ease, adds}
}

// motionFrames are the keyframes of run, one of CSS, as the prelude reads them.
// With raw they are no more than the style sheets say.
func (p *Page) motionFrames(run *motion, raw bool) any {
	if p.styler == nil {
		return nil
	}
	k := run.key
	st, ok := p.styler.StepOf(k.n, k.pseudo)
	if !ok {
		return nil
	}
	if !k.animation {
		from, to := "", ""
		if run.text != nil {
			from, to = run.text[0], run.text[1]
		} else if run.from != nil && run.to != nil {
			from, to = st.Say(run.from, k.name), st.Say(run.to, k.name)
		}
		return []any{[]any{0.0, "linear", "", k.name, from}, []any{1.0, "linear", "", k.name, to}}
	}
	a := p.styled(run)
	if a == nil {
		a = &run.a
	}
	out := []any{}
	for _, f := range st.AnimationFrames(k.name, a.Ease, raw) {
		adds := f.Adds
		if adds == "auto" {
			adds = ""
		}
		row := []any{f.At, f.Ease, adds}
		for _, prop := range f.Props {
			row = append(row, prop, f.Vals[prop])
		}
		out = append(out, row)
	}
	return out
}
