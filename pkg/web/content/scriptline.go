package content

import (
	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
)

// The timelines that scripts make: ScrollTimeline and ViewTimeline. The
// prelude's 25_animation.js has the objects; they are found as those of CSS.

// scriptLine is what an animation of a script follows in place of the time.
type scriptLine struct {
	of       *dom.Node // what scrolls, or what goes through it; nil: it stands still
	line     css.Timeline
	from, to css.RangeEnd
	at       lineAt
	auto     bool    // the animation is as long as the range
	held     bool    // paused, at
	far      float64 // from 0 to 1, or this much further on than the timeline
	over     bool    // it was at its end when that was looked at last
}

// scriptLine reads what the prelude says of one: the element, whether that is
// the subject of a ViewTimeline, whether it is the horizontal axis, the insets,
// and the ends of the range.
func (p *Page) scriptLine(a []any) *scriptLine {
	if len(a) < 6 {
		return nil
	}
	word := func(i int) string { s, _ := a[i].(string); return s }
	l := &scriptLine{of: p.JSDOM.Node(toIntAny(a[0]))}
	l.line.Kind, l.line.Of = css.LineScroll, "self"
	if a[1] == true {
		l.line.Kind = css.LineView
		l.line.Inset, _ = css.ParseInset(word(3))
	}
	l.line.Across = a[2] == true
	l.from, _ = css.ParseRangeEnd(word(4))
	l.to, _ = css.ParseRangeEnd(word(5))
	return l
}

// way is how far it is, with the layout as it is now.
func (p *Page) wayOf(l *scriptLine) way {
	if l.of == nil || !isConnected(l.of) || p.lastBox == nil {
		return way{}
	}
	size := 16.0
	if st := p.Styles[l.of]; st != nil {
		size = st.FontSize
	}
	return p.alongLine(l.of, l.line, l.from, l.to, size)
}

// timelineAt answers a script: where a timeline is, and where the range begins
// and ends on it, in percent, and the offsets of a ViewTimeline in px. Then the
// element that scrolls, 0 for that of the window.
func (p *Page) timelineAt(a []any) any {
	l := p.scriptLine(a)
	if l == nil {
		return nil
	}
	p.boxIndex() // brings the layout up to date
	w := p.wayOf(l)
	if !w.on || w.c1 <= w.c0 {
		return []any{false, 0.0, 0.0, 0.0, 0.0, 0.0, p.JSDOM.ID(w.in)}
	}
	part := func(v float64) float64 { return 100 * (v - w.c0) / (w.c1 - w.c0) }
	return []any{true, part(w.at), part(w.a0), part(w.a1), w.c0, w.c1, p.JSDOM.ID(w.in)}
}

// followScripts looks at where the animations of scripts are that follow
// scrolling, and tells of those that came to their end or left it.
func (p *Page) followScripts() (moved bool) {
	for _, run := range p.motions.run {
		s := run.script
		if s == nil || s.line == nil {
			continue
		}
		l := s.line
		at := p.wayOf(l).lineAt
		if !sameLines([]lineAt{at}, []lineAt{l.at}) {
			p.styler.Tick(run.key.n)
			moved = true
		}
		if at.on && !l.at.on {
			p.motions.tell(p, run.id, "line")
		}
		l.at = at
		if l.held {
			continue
		}
		f := s.lineFar()
		if over := at.on && (s.rate > 0 && f.far >= 1 || s.rate < 0 && f.far >= 1); over != l.over {
			l.over = over
			how := "back"
			if over {
				how = "there"
			}
			p.motions.tell(p, run.id, how)
		}
	}
	return moved
}

// lineFar is where the animation is in itself, by where its timeline is.
func (s *scriptRun) lineFar() lineAt {
	at := s.line.at
	switch {
	case s.line.held:
		return lineAt{on: true, far: s.line.far}
	case s.rate < 0:
		at.far = (1-at.far)*-s.rate + s.line.far
		at.last = false
	default:
		at.far = at.far*s.rate + s.line.far
	}
	return at
}
