package content

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
)

// The animations that scripts start (Element.animate). The prelude's
// 25_animation.js keeps their time and has their rules; they are motions here.

// scriptRun is what a motion that a script started has besides.
type scriptRun struct {
	frames  *css.Keyframes
	ease    css.Ease // of each time that it is done
	rate    float64  // how fast its clock goes, below 0 for backwards
	done    bool     // it has ended, and shows what it left
	persist bool
	line    *scriptLine   // it follows scrolling, not the time
	lost    time.Duration // since when its element is out of the page, 0 if it isn't
}

const longest = 1000 * time.Hour

// millis is a time in ms from a script.
func millis(v any) time.Duration {
	f, _ := v.(float64)
	if i, ok := v.(int); ok {
		f = float64(i)
	} else if i, ok := v.(int64); ok {
		f = float64(i)
	}
	if math.IsNaN(f) {
		return 0
	}
	lim := float64(longest / time.Millisecond)
	return time.Duration(min(lim, max(-lim, f)) * float64(time.Millisecond))
}

func number(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	}
	return 0
}

// animateHost does what the prelude asks for: animate, which begins or changes
// an animation, animateDrop, animateCSS and animations.
func (p *Page) animateHost(op string, a []any) any {
	m := &p.motions
	arg := func(i int) any {
		if i < len(a) {
			return a[i]
		}
		return nil
	}
	word := func(i int) string { s, _ := arg(i).(string); return s }
	flag := func(i int) bool { b, _ := arg(i).(bool); return b }
	switch op {
	case "timelineNow":
		return p.motionMS()
	case "animations":
		return p.animations(toIntAny(arg(0)), flag(1))
	case "easing":
		if e, ok := css.ParseEase(word(0)); ok {
			return e.String()
		}
	case "eased":
		if e, ok := css.ParseEase(word(0)); ok {
			return e.AtSide(number(arg(1)), flag(2))
		}
		return number(arg(1))
	case "motionTold":
		return p.motionsTold(flag(0))
	case "motion":
		if run := m.byID(toIntAny(arg(0))); run != nil && run.key.ofCSS() {
			return p.motionRow(run)
		}
	case "motionSpied":
		p.spied(arg(0), flag(1))
	case "motionPace":
		return p.MotionRate()
	case "motionFrames":
		if run := m.byID(toIntAny(arg(0))); run != nil && run.key.ofCSS() {
			return p.motionFrames(run, flag(1))
		}
	case "motionFrame":
		touched := m.touched
		m.touched = nil
		for _, run := range touched {
			p.advance(run, true)
		}
	case "motionReplaced":
		return p.replaced()
	case "motionDrawn":
		n := p.JSDOM.Node(toIntAny(arg(0)))
		if p.stylesDirty || p.Styles == nil {
			p.RefreshStyles()
		}
		return n != nil && isConnected(n) && p.rendered(mover{n: n})
	case "motionCommit":
		return p.commitMotion(a)
	case "animateDrop":
		if run := m.byID(toIntAny(arg(0))); run != nil {
			if run.id = 0; run.as.ofCSS() && flag(1) { // the prelude knows
				p.stopMotion(run.key)
			} else {
				if run.as.ofCSS() && run.rate > 0 { // its effect is gone, and with that it is over
					p.phaseEvents(run, never)
				}
				p.dropMotion(run.key)
			}
			p.shows(run.key.n)
		}
	case "animateCSS":
		run := m.byID(toIntAny(arg(0)))
		if run == nil || run.script != nil {
			return false
		}
		if run.rate, run.own = number(arg(2)), run.own || flag(4); flag(3) {
			run.paused = false
			run.goFrom(p.motionNow(), millis(arg(1)))
		} else {
			run.paused, run.held = true, millis(arg(1))
		}
		run.ended = false
		m.touched = append(m.touched, run)
		p.shows(run.key.n)
		return true
	case "timelineAt":
		return p.timelineAt(a)
	case "animate":
		run := p.scriptMotion(a)
		if run == nil {
			return nil
		}
		s := run.script
		if of, _ := arg(16).([]any); len(of) == 9 {
			s.line = p.scriptLine(of)
			s.line.auto, s.line.held, s.line.far = of[6] == true, of[7] == true, number(of[8])
			if old := m.run[run.key]; old != nil && old.script != nil && old.script.line != nil {
				s.line.at, s.line.over = old.script.line.at, old.script.line.over
			}
			run.paused, run.held = true, 0 // time doesn't move it
			m.lined, m.follow.styled = true, true
		}
		p.putMotion(run)
		if run.as.ofCSS() { // its events come with the next frame
			m.touched = append(m.touched, run)
		} else {
			p.advance(run, false)
		}
		p.shows(run.key.n)
	}
	return nil
}

// scriptMotion is the motion that the prelude tells of (#row in
// 25_animation.js), nil if its element is gone. It isn't under way yet.
func (p *Page) scriptMotion(a []any) *motion {
	m := &p.motions
	arg := func(i int) any {
		if i < len(a) {
			return a[i]
		}
		return nil
	}
	word := func(i int) string { s, _ := arg(i).(string); return s }
	flag := func(i int) bool { b, _ := arg(i).(bool); return b }
	n := p.JSDOM.Node(toIntAny(arg(1)))
	if n == nil {
		return nil
	}
	id := toIntAny(arg(0))
	k := motionKey{mover: mover{n, word(2)}, animation: true, name: "\x00" + strconv.Itoa(id)}
	old := m.byID(id)
	if old != nil && old.key.mover == k.mover { // one of CSS stays in its place
		k = old.key
	} else if old != nil {
		p.dropMotion(old.key)
		old = nil
	}
	s := &scriptRun{rate: number(arg(12)), done: flag(14), persist: flag(15)}
	var frames []css.KeyframeText
	rows, _ := arg(3).([]any)
	for _, r := range rows {
		if row, _ := r.([]any); len(row) == 4 {
			text, _ := row[1].(string)
			ease, _ := row[2].(string)
			adds, _ := row[3].(string)
			frames = append(frames, css.KeyframeText{At: number(row[0]), Decls: text, Ease: ease, Adds: adds})
		}
	}
	if old != nil && old.script != nil && old.script.frames.Same(frames) {
		s.frames = old.script.frames
	} else {
		m.seq++
		s.frames = css.NewKeyframes("\x00"+strconv.Itoa(id)+"."+strconv.Itoa(m.seq), frames)
	}
	s.ease, _ = css.ParseEase(word(8))
	dir, fill := word(9), word(10)
	of := css.Animation{Duration: millis(arg(4)), Delay: millis(arg(5)), EndDelay: millis(arg(6)), Count: number(arg(7)), Start: number(arg(17)), Ease: css.Linear,
		Reverse: dir == "reverse" || dir == "alternate-reverse", Alternate: dir == "alternate" || dir == "alternate-reverse",
		Before: fill == "backwards" || fill == "both", After: fill == "forwards" || fill == "both"}
	as := k
	if name := word(18); name != "" {
		as = motionKey{k.mover, toIntAny(arg(19)) == 1, name}
	}
	run := &motion{key: k, as: as, id: id, a: of, delay: of.Delay, takes: of.Whole(), rate: s.rate, script: s}
	if old != nil {
		run.phase, run.times, run.own = old.phase, old.times, true
	}
	if flag(13) && s.rate != 0 {
		run.goFrom(p.motionNow(), millis(arg(11)))
	} else {
		run.paused, run.held = true, millis(arg(11))
	}
	return run
}

// commitMotion are the values that Animation.commitStyles() writes: name after
// value of the properties in the last of a, with what is under the animation
// that the rest of a tells of. Before the last is how far that is, or nil.
func (p *Page) commitMotion(a []any) any {
	if len(a) < 22 {
		return nil
	}
	run := p.scriptMotion(a)
	if run == nil {
		return nil
	}
	if p.stylesDirty || p.Styles == nil {
		p.RefreshStyles()
	}
	st, ok := p.styler.StepOf(run.key.n, run.key.pseudo)
	if !ok {
		return nil
	}
	of := p.composed(st, p.motionNow(), func(o *motion) bool { return o.id != run.id && (o.key.ofCSS() || !run.key.ofCSS() && o.id < run.id) }, func() []layer {
		if a[20] == nil {
			return nil
		}
		return []layer{{frames: st.FramesOf(run.script.frames), far: number(a[20]), ease: css.Linear}}
	})
	var out []any
	props, _ := a[21].([]any)
	for _, one := range props {
		if name, _ := one.(string); name != "" {
			out = append(out, name, p.styler.Computed(run.key.n, "", of, name, nil))
		}
	}
	return out
}

// shows is called when n may show something else than it does.
func (p *Page) shows(n *dom.Node) {
	if p.styler != nil {
		p.styler.Tick(n)
	}
	p.StyleChanged()
}

func (m *motions) byID(id int) *motion {
	for _, run := range m.run {
		if run.id == id && id != 0 {
			return run
		}
	}
	return nil
}

// replaced takes away the ended animations of scripts whose properties all have
// a later one that has ended too, as Blink's RemoveReplacedAnimations does, and
// returns their ids.
func (p *Page) replaced() any {
	m := &p.motions
	var gone []int
	for _, runs := range m.of {
		of := slices.DeleteFunc(slices.Clone(runs), func(r *motion) bool { return r.script == nil || !r.script.done || r.key.ofCSS() })
		if len(of) < 2 {
			continue
		}
		sortMotions(of)
		set := map[string]bool{}
		for _, r := range slices.Backward(of) {
			over := !r.script.persist
			for _, prop := range r.script.frames.Props() {
				over = over && set[prop]
				set[prop] = true
			}
			if over {
				gone = append(gone, r.id)
			}
		}
	}
	slices.Sort(gone)
	out := make([]any, len(gone))
	for i, id := range gone {
		run := m.byID(id)
		p.dropMotion(run.key)
		p.shows(run.key.n)
		out[i] = id
	}
	return out
}

// animations are the motions of the node id, or the page, and with below those
// of what is in it, as the prelude's list reads them.
func (p *Page) animations(id int, below bool) any {
	m := &p.motions
	if p.stylesDirty || p.Styles == nil {
		p.RefreshStyles()
	}
	top := p.JSDOM.Node(id)
	var runs []*motion
	for _, of := range m.of {
		runs = append(runs, of...)
	}
	var out []any
	sortMotions(runs)
	for _, run := range runs {
		n := run.key.n
		if run.quiet {
			continue
		}
		if n != top || run.key.pseudo != "" && !below {
			if !below {
				continue
			}
			for up := n; id != 0 && up != top; up = up.Parent {
				if up == nil {
					n = nil
					break
				}
			}
			if n == nil || !isConnected(n) {
				continue
			}
		}
		if run.script != nil {
			out = append(out, []any{run.id, 0, "", 0})
			continue
		}
		if run.id == 0 {
			m.seq++
			run.id = -m.seq
		}
		out = append(out, p.motionRow(run))
	}
	return out
}

// scriptShows is what the animation run makes of an element now. ok is false if
// that is nothing.
func (p *Page) scriptShows(run *motion, st css.Step) (l layer, ok bool) {
	s := run.script
	if s.line != nil {
		a := run.a
		a.Auto = s.line.auto
		far, ok := lineProgress(&a, s.lineFar())
		return layer{frames: st.FramesOf(s.frames), far: s.ease.At(far), ease: css.Linear}, ok
	}
	at := run.at(p.motionNow())
	if !p.motions.shown && !run.paused { // its end at once, if it stays
		if at = never; s.rate < 0 {
			at = longAgo
		}
	}
	far, ok, left := progress(&run.a, at, s.rate < 0)
	if !ok {
		return layer{}, false
	}
	return layer{frames: st.FramesOf(s.frames), far: s.ease.AtSide(far, left), ease: css.Linear}, true
}

func partOrder(pseudo string) int { return slices.Index([]string{"", "::before", "::after", "::backdrop"}, pseudo) }

// treeOrder is less than 0 if a comes before b, which is another node.
func treeOrder(a, b *dom.Node) int {
	up := func(n *dom.Node) (path []*dom.Node) {
		for ; n != nil; n = n.Above() {
			path = append(path, n)
		}
		slices.Reverse(path)
		return path
	}
	x, y := up(a), up(b)
	for i := 0; i < len(x) && i < len(y); i++ {
		if x[i] == y[i] {
			continue
		}
		if x[i].Parent == nil || y[i].Parent == nil { // a shadow tree is before the children
			if x[i].Parent == nil {
				return -1
			}
			return 1
		}
		of := x[i].Parent.Children
		return cmp.Compare(slices.Index(of, x[i]), slices.Index(of, y[i]))
	}
	return cmp.Compare(len(x), len(y))
}

// sortMotions puts runs in the order they show in: transitions, those of CSS,
// and those of scripts as they were made.
func sortMotions(runs []*motion) {
	rank := func(r *motion) int {
		switch {
		case r.script != nil && !r.key.ofCSS():
			return 2
		case r.key.animation:
			return 1
		}
		return 0
	}
	slices.SortFunc(runs, func(a, b *motion) int {
		if c := cmp.Compare(rank(a), rank(b)); c != 0 {
			return c
		}
		if !a.key.ofCSS() {
			if a.id < 0 && b.id < 0 { // once of CSS
				return cmp.Compare(b.id, a.id)
			}
			return cmp.Compare(a.id, b.id)
		}
		if a.key.n != b.key.n {
			return treeOrder(a.key.n, b.key.n)
		}
		return cmp.Or(cmp.Compare(partOrder(a.key.pseudo), partOrder(b.key.pseudo)), cmp.Compare(a.born, b.born), cmp.Compare(a.index, b.index), strings.Compare(a.key.name, b.key.name))
	})
}
