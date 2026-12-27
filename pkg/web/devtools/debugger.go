package devtools

// Debugger: scripts, breakpoints and steps (V8's v8-debugger-agent-impl.cc).

func init() { Register("Debugger", newDebugger) }

type debugger struct {
	s  *Session
	on bool
}

func newDebugger(s *Session) Part {
	d := &debugger{s: s}
	return Part{Commands: Commands{
		"enable":  func(*Call) (any, error) { d.on = true; return map[string]any{"debuggerId": "1.1"}, nil },
		"disable": func(*Call) (any, error) { d.on = false; return nil, nil },
	}}
}
