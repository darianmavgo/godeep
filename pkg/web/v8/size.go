package v8

import (
	"godeep/pkg/web/v8/value"
)

// HeapSize is about how many bytes the scripts of iso hold, extra being values
// that the host holds for them. Only the goroutine of iso may ask, also while a
// script runs. It takes about a second for each few GB.
func (iso *Isolate) HeapSize(extra ...V) uint64 {
	s := &value.Sizer{}
	s.Values(extra...)
	states := []*realmState{iso.realmState}
	for _, r := range iso.realms {
		if r.state != nil && r.state != iso.realmState {
			states = append(states, r.state)
		}
	}
	for _, r := range states {
		if r.global != nil {
			s.Values(value.FromObject(r.global))
		}
		for _, c := range r.cells {
			s.Values(c.V)
		}
		s.Env(r.hosted)
	}
	// What runs now.
	s.Values(iso.regs[:iso.regTop]...)
	for _, b := range iso.fullRegs {
		s.Values(b.regs[:b.top]...)
	}
	for c := iso.top; c != nil; c = c.Up {
		c.EachValue(func(v V) { s.Values(v) })
	}
	for v := range iso.kept {
		s.Values(v)
	}
	s.Bytes += uint64(len(iso.microtasks)) * 128
	return s.Bytes
}
