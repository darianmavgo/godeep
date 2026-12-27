package v8

import (
	"strings"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// Place is where a script is, or where a function begins, for the developer tools.
type Place struct {
	Function  string
	Script    string // its address; "" for one without
	Line, Col int    // from 1
	ID        int    // the script's number, 0 if it has none
}

// PlaceOf says where the page's function fn is written: at its parameters, as V8 has it.
// ok is false for a function of the browser.
func (iso *Isolate) PlaceOf(fn *value.Function) (p Place, ok bool) {
	for fn != nil && fn.Bound != nil && fn.Bytecode == nil {
		in := fn.Bound.Target
		if in.Kind() != value.KindFunction {
			return p, false
		}
		fn = in.Fn()
	}
	if fn == nil {
		return p, false
	}
	b, _ := fn.Bytecode.(*ignition.BytecodeArray)
	if b == nil || b.Src() == nil || b.Src().Internal {
		return p, false
	}
	src, at := b.Src(), b.Start()
	if !b.IsArrow && at < len(src.Text) {
		at += max(strings.IndexByte(src.Text[at:], '('), 0)
	}
	s := callSite{fn: fn, index: -1}
	p.Function, p.Script, p.ID = s.name(), src.Name, src.ID
	p.Line, p.Col = src.Line(min(at, len(src.Text)))
	return p, true
}

// Places are the functions of the page that run, the innermost first.
func (iso *Isolate) Places(most int) []Place {
	var l []Place
	for w := iso.walk(); w.c != nil && len(l) < most; w.up() {
		c := w.c
		if c.Fn == nil || c.Fn.Bytecode == nil || w.iso.hiddenFrame(c.Fn) {
			continue
		}
		s := callSite{fn: c.Fn, pc: c.PC, this: c.This, ctor: c.Ctor, index: -1}
		p := Place{Function: s.name()}
		p.Script, _, p.Line, p.Col = s.position()
		if b, _ := c.Fn.Bytecode.(*ignition.BytecodeArray); b != nil && b.Src() != nil {
			p.ID = b.Src().ID
		}
		l = append(l, p)
	}
	return l
}

// Waiting reports whether there are microtasks.
func (iso *Isolate) Waiting() int { return len(iso.microtasks) }
