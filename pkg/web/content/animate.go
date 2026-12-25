package content

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// The animations that scripts start (Element.animate). The prelude's
// 25_animation.js keeps their time and has their rules; they are motions here.

// scriptRun is what a motion that a script started has besides.
type scriptRun struct {
	a       css.Animation // how it goes on, from one frame to the next
	frames  *css.Keyframes
	ease    css.Ease // of each time that it is done
	rate    float64  // how fast its clock goes, below 0 for backwards
	after   time.Duration
	done    bool // it has ended, and shows what it left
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
		return p.Runtime.TaskMS()
	case "animations":
		return p.animations(toIntAny(arg(0)), flag(1))
	case "animateDrop":
		if run := m.byID(toIntAny(arg(0))); run != nil {
			if !run.key.animation || run.script == nil {
				p.stopMotion(run.key)
			} else {
				p.dropMotion(run.key)
			}
			p.shows(run.key.n)
		}
	case "animateCSS":
		if run := m.byID(toIntAny(arg(0))); run != nil {
			run.start, run.paused, run.ended = p.Runtime.TaskNow()-millis(arg(1)), false, false
			if !flag(3) {
				run.paused, run.held = true, p.Runtime.TaskNow()
			}
			run.byHand = run.paused
			p.endMotion(run)
			p.iterate(run)
			p.shows(run.key.n)
		}
	case "timelineAt":
		return p.timelineAt(a)
	case "animate":
		n := p.JSDOM.Node(toIntAny(arg(1)))
		if n == nil {
			return nil
		}
		id := toIntAny(arg(0))
		k := motionKey{mover: mover{n, word(2)}, animation: true, name: "\x00" + strconv.Itoa(id)}
		s := &scriptRun{rate: number(arg(12)), after: millis(arg(6)), done: flag(14), persist: flag(15)}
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
		if old := m.run[k]; old != nil && old.script.frames.Same(frames) {
			s.frames = old.script.frames
		} else {
			m.seq++
			s.frames = css.NewKeyframes("\x00"+strconv.Itoa(id)+"."+strconv.Itoa(m.seq), frames)
		}
		s.ease, _ = css.ParseEase(word(8))
		dir, fill := word(9), word(10)
		s.a = css.Animation{Duration: millis(arg(4)), Delay: millis(arg(5)), Count: number(arg(7)), Ease: css.Linear,
			Reverse: dir == "reverse" || dir == "alternate-reverse", Alternate: dir == "alternate" || dir == "alternate-reverse",
			Before: fill == "backwards" || fill == "both", After: fill == "forwards" || fill == "both"}
		run := &motion{key: k, id: id, delay: s.a.Delay, takes: s.a.Whole(), script: s}
		now, current := p.Runtime.TaskNow(), millis(arg(11))
		if flag(13) && s.rate != 0 {
			run.start = now - time.Duration(float64(current)/s.rate)
		} else {
			run.paused, run.held = true, current
		}
		if of, _ := arg(16).([]any); len(of) == 9 {
			s.line = p.scriptLine(of)
			s.line.auto, s.line.held, s.line.far = of[6] == true, of[7] == true, number(of[8])
			if old := m.run[k]; old != nil && old.script.line != nil {
				s.line.at, s.line.over = old.script.line.at, old.script.line.over
			}
			run.paused, run.held = true, 0 // time doesn't move it
			m.lined, m.follow.styled = true, true
		}
		p.putMotion(run)
		p.endMotion(run)
		if s.done {
			p.replaceOlder(run)
		}
		p.shows(n)
	}
	return nil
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

// replaceOlder takes away the ended animations of an element that show nothing
// now that run has ended too.
func (p *Page) replaceOlder(run *motion) {
	m := &p.motions
	for _, o := range append([]*motion(nil), m.of[run.key.mover]...) {
		if o == run {
			return
		}
		if o.script != nil && o.script.done && !o.script.persist && run.script.frames.Covers(o.script.frames) {
			p.dropMotion(o.key)
			p.Runtime.After(0, func() { _, _ = p.Runtime.Call("__animated", o.id, "remove") })
		}
	}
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
	now := p.Runtime.TaskNow()
	var out []any
	sortMotions(runs)
	for _, run := range runs {
		n := run.key.n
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
			out = append(out, []any{run.id, 0, "", 0, "", 0.0, false, 0.0, 0.0, 0.0})
			continue
		}
		if at := run.at(now); at >= run.takes {
			continue
		}
		if run.id == 0 {
			m.seq++
			run.id = -m.seq
		}
		kind, length, times := 2, run.takes, 1.0
		if run.key.animation {
			kind, length = 1, run.each
			if times = -1; run.takes != math.MaxInt64 && run.each > 0 {
				times = float64(run.takes) / float64(run.each)
			}
		}
		ms := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
		out = append(out, []any{run.id, p.JSDOM.ID(n), run.key.pseudo, kind, run.key.name, ms(run.at(now) + run.delay), !run.paused, ms(length), ms(run.delay), times})
	}
	return out
}

// scriptShows is what the animation run makes of an element now. ok is false if
// that is nothing.
func (p *Page) scriptShows(run *motion, st css.Step) (l layer, ok bool) {
	s := run.script
	if s.line != nil {
		a := s.a
		a.Auto = s.line.auto
		far, ok := lineProgress(&a, s.lineFar())
		return layer{frames: st.FramesOf(s.frames), far: s.ease.At(far), ease: s.a.Ease}, ok
	}
	at := run.at(p.Runtime.TaskNow())
	if !p.motions.shown && !run.paused { // its end at once, if it stays
		if at = math.MaxInt64; s.rate < 0 {
			at = -1
		}
	}
	far, ok := progress(&s.a, at)
	if s.rate < 0 && s.done && at == 0 && !s.a.Before {
		ok = false
	}
	if !ok {
		return layer{}, false
	}
	return layer{frames: st.FramesOf(s.frames), far: s.ease.At(far), ease: s.a.Ease}, true
}

// sortMotions puts runs in the order they show in: transitions, those of CSS,
// and those of scripts as they were made.
func sortMotions(runs []*motion) {
	rank := func(r *motion) int {
		switch {
		case r.script != nil:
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
		if a.script != nil {
			return cmp.Compare(a.id, b.id)
		}
		return cmp.Or(cmp.Compare(a.start, b.start), strings.Compare(a.key.name, b.key.name))
	})
}
