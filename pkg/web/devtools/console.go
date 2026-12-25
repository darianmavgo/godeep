package devtools

import (
	"godeep/pkg/web/content"
	"godeep/pkg/web/js"
)

// Console: the older way to hear of console messages, as texts only
// (V8's v8-console-agent-impl.cc).

func init() { Register("Console", newOldConsole) }

type oldConsole struct {
	s    *Session
	on   bool
	stop func()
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
	if o.stop != nil {
		o.stop()
		o.stop = nil
	}
}

var oldLevels = map[string]string{"debug": "debug", "count": "debug", "timeEnd": "debug", "error": "error", "assert": "error", "warning": "warning", "info": "info"}

func (o *oldConsole) begin() {
	p := o.s.page
	if p == nil || p.EnsureJS() != nil {
		return
	}
	tell := func(m *js.Message) {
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
	before, stop := p.Runtime.Watch(&js.Watcher{Said: tell, Revoked: func(*js.Message) {}})
	o.stop = stop
	for _, m := range before {
		tell(m)
	}
}
