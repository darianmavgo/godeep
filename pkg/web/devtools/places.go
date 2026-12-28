package devtools

import (
	"strings"
)

// EventBreakpoints stops scripts where they set a timer, write HTML and the like, as in
// Blink's InspectorEventBreakpointsAgent.

// place is setInstrumentationBreakpoint and removeInstrumentationBreakpoint, which DOMDebugger
// has too.
func (b *breaker) place(on bool) Command {
	return func(c *Call) (any, error) {
		var in struct {
			Name string `json:"eventName"`
		}
		if err := c.Bind(&in); err != nil {
			return nil, err
		}
		if in.Name == "" {
			return nil, &Error{Code: invalidParams, Message: "Event name is empty"}
		}
		if delete(b.places, in.Name); on {
			b.places[in.Name] = true
		}
		b.tell()
		return nil, nil
	}
}

func newPlaces(s *Session) Part {
	b := s.breaker()
	none := func() {
		clear(b.places)
		b.tell()
	}
	return Part{
		Commands: Commands{
			"setInstrumentationBreakpoint":    b.place(true),
			"removeInstrumentationBreakpoint": b.place(false),
			"disable":                         func(*Call) (any, error) { none(); return nil, nil },
		},
		Close: none,
	}
}

// reaches is told by content.Breaks.Place.
func (b *breaker) reaches(name, rule string) (after func()) {
	if !b.places[name] {
		return nil
	}
	data := map[string]any{"eventName": "instrumentation:" + name}
	if rule != "" {
		data["directiveText"] = rule
	}
	if name == "scriptFirstStatement" || strings.HasSuffix(name, ".callback") {
		b.s.SchedulePause("EventListener", data)
		return b.s.CancelPause
	}
	b.s.BreakProgram("EventListener", data)
	return nil
}
