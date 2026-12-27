package devtools

import "godeep/pkg/web/content"

// Inspector says what becomes of the tab itself (content's inspector_handler.cc).

func init() { Register("Inspector", newInspectorPart) }

func newInspectorPart(s *Session) Part {
	told := func() {
		if s.crashed {
			s.Event("Inspector.targetCrashed", fields{})
		}
	}
	s.onCrash = told
	return Part{
		Commands: Commands{
			"enable":  func(*Call) (any, error) { told(); return nil, nil },
			"disable": func(*Call) (any, error) { return nil, nil },
		},
		Page: func(p *content.Page) {
			if p != nil && s.crashed {
				s.crashed = false
				s.Event("Inspector.targetReloadedAfterCrash", fields{})
			}
		},
	}
}

// Crashed tells s that the page of the tab has crashed. Shows, called after it with no
// page and later with another one, says the rest. The tab calls it from any goroutine.
func (s *Session) Crashed() {
	for _, c := range append(s.same(), s) {
		c.target.Do(func(*content.Page) {
			if !c.over && !c.crashed {
				c.crashed = true
				if c.onCrash != nil { // one with the tab has no such part
					c.onCrash()
				}
			}
		})
	}
}
