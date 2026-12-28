package v8

// StackFrame is a function that runs, for the developer tools.
type StackFrame struct {
	Function     string // its name, "" if it has none
	URL          string // of the script
	Line, Column int    // from 1
	Async        bool   // it awaits what the ones before it do
	Script       int    // the script's number in this engine, as the debugger names it
	Led          int    // of the stacks that led there one by one, the number; 0: it awaits, or runs now
	Why          string // how, such as "await" or "setTimeout"
}

// across are the functions that run now, those of the other Isolates through which it came
// to this among them (Bridge), without what they await.
func (iso *Isolate) across(limit int) (l []callSite) {
	for at, c, e := iso, iso.top, iso.came; ; at, c, e = e.from, e.at, e.up {
		for ; c != nil && (e == nil || c != e.base) && len(l) < limit; c = c.Up {
			if !at.hiddenFrame(c.Fn) && !at.helps(c) {
				l = append(l, at.site(c))
			}
		}
		if e == nil {
			return l
		}
	}
}

// Outermost is the Isolate in which what runs now began: iso, or one whose script has called
// something of it.
func (iso *Isolate) Outermost() *Isolate {
	at := iso
	for e := iso.came; e != nil; e = e.up {
		at = e.from
	}
	return at
}

// StackFrames are the functions of the page that run now, at most limit, the
// innermost first. What awaits them is there unless chains are kept, which LedHere has.
func (iso *Isolate) StackFrames(limit int) []StackFrame {
	var l []StackFrame
	calls := iso.capture(limit, 0, nil)
	if iso.came != nil {
		calls = iso.across(limit)
	}
	for _, s := range calls {
		url, _, line, col := s.position()
		if line <= 0 || s.async && iso.ChainDepth() > 0 {
			continue // it's no function of a script, or the chain below has it
		}
		name := s.name()
		if name == "" {
			name = s.inferred()
		}
		if name == "" && s.inEval() {
			name = "eval"
		}
		l = append(l, StackFrame{Function: name, URL: url, Line: line, Column: col, Async: s.async, Script: s.ba().Src().ID})
	}
	return l
}
