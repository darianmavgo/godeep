package v8

import (
	"fmt"
	"runtime"
	"strings"

	"godeep/pkg/web/v8/ignition"
)

// contain, deferred where the host enters the engine, turns a Go panic, which
// is a bug in the engine, into a JavaScript error: a page must not be able to
// take its process down, or, on bare metal, the machine. Deeper calls let the
// panic pass, so that the script that hit the bug ends as a whole.
// depth is how deep the calls nested on entry.
func (iso *Isolate) contain(depth int, err *error) {
	if depth > 0 {
		return
	}
	iso.contained(recover(), err)
	iso.dropped()
}

func (iso *Isolate) contained(r any, err *error) {
	if r == nil {
		return
	}
	iso.top, iso.depth, iso.slots, iso.joining = nil, 0, 0, nil
	for len(iso.fullRegs) > 0 {
		clear(iso.regs[:iso.regTop])
		iso.lessRegs()
	}
	clear(iso.regs[:iso.regTop])
	iso.regTop = 0
	*err = ignition.Throw(iso, "Error", "internal error in the JavaScript engine: %v (%s)", r, panicSite())
}

// panicSite names the innermost functions of this module on a panicking stack.
func panicSite() string {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs)])
	var out []string
	for len(out) < 4 {
		f, more := frames.Next()
		if strings.HasPrefix(f.Function, "godeep/") && !strings.Contains(f.File, "contain.go") {
			out = append(out, fmt.Sprintf("%s:%d", f.File[strings.LastIndexByte(f.File, '/')+1:], f.Line))
		}
		if !more {
			break
		}
	}
	return strings.Join(out, " < ")
}
