package devtools

import (
	"slices"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/js"
)

// Console: the older way to hear of console messages, as texts only
// (V8's v8-console-agent-impl.cc).

func init() { Register("Console", newOldConsole) }

type oldConsole struct {
	s    *Session
	on   bool
	stop []func()
}

func newOldConsole(s *Session) Part {
	o := &oldConsole{s: s}
	return Part{
		Commands: Commands{
			"enable": func(*Call) (any, error) {
				if !o.on {
					o.on = true
					o.begin()
				}
				return nil, nil
			},
			"disable":       func(*Call) (any, error) { o.on = false; o.leave(); return nil, nil },
			"clearMessages": func(*Call) (any, error) { return nil, nil },
		},
		Page: func(*content.Page) {
			o.leave()
			if o.on {
				o.begin()
			}
		},
		Close: o.leave,
	}
}

func (o *oldConsole) leave() {
	for _, f := range o.stop {
		f()
	}
	o.stop = nil
}

var oldLevels = map[string]string{"debug": "debug", "count": "debug", "timeEnd": "debug", "error": "error", "assert": "error", "warning": "warning", "info": "info"}

func (o *oldConsole) begin() {
	p := o.s.page
	if p == nil || p.EnsureJS() != nil {
		return
	}
	tell := func(p *content.Page, m *js.Message) {
		if m.Type == "" {
			return // of an error only Runtime tells
		}
		level := oldLevels[m.Type]
		if level == "" {
			level = "log"
		}
		e := map[string]any{"source": "console-api", "level": level, "text": m.Text}
		if len(m.Frames) > 0 {
			f := m.Frames[0]
			e["url"], e["line"], e["column"] = p.Runtime.URLOf(f.Script), f.Line+1, f.Column+1
		}
		o.s.Event("Console.messageAdded", map[string]any{"message": e})
	}
	// What was said before comes in order of time, from all frames.
	type line struct {
		p *content.Page
		m *js.Message
	}
	var before []line
	in := map[*content.Page]func(){}
	hear := func(p *content.Page) {
		l, stop := p.Runtime.Watch(&js.Watcher{Said: func(m *js.Message) { tell(p, m) }, Revoked: func(*js.Message) {}})
		in[p] = stop
		for _, m := range l {
			before = append(before, line{p, m})
		}
	}
	say := func() {
		slices.SortStableFunc(before, func(a, b line) int { return a.m.Time.Compare(b.m.Time) })
		for _, l := range before {
			tell(l.p, l.m)
		}
		before = nil
	}
	hear(p)
	first := true
	unwatch := p.WatchEngines(func(sub *content.Page, came bool) {
		if stop := in[sub]; stop != nil {
			stop()
			delete(in, sub)
		}
		if came {
			if hear(sub); !first {
				say()
			}
		}
	})
	first = false
	say()
	o.stop = append(o.stop, unwatch, func() {
		for _, stop := range in {
			stop()
		}
	})
}
