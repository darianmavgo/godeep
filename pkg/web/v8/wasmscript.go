package v8

import (
	"bytes"
	"fmt"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/wasmbin"
)

// wasmScript gives m its script, which the tools know it by. The same module at the same
// address has one script. later is for a module that has no script waiting for it when it is
// done.
func (iso *Isolate) wasmScript(m *wasmModule, url string, later bool) {
	for _, p := range iso.sources {
		if s := p.Value(); s != nil && s.Wasm != nil && s.From == url && bytes.Equal(s.Wasm.Raw, m.m.Raw) {
			m.script = s
			break
		}
	}
	if m.script == nil {
		m.script = &Script{Name: url, From: url, Wasm: m.m, Realm: iso.realm()}
		iso.numbered(m.script)
	}
	if iso.dbg == nil {
		return
	}
	nameWasm(m.script)
	if !later {
		iso.dbg.compiled(m.script)
		return
	}
	iso.microtasks = append(iso.microtasks, func(Ctx) {
		if iso.dbg != nil {
			iso.dbg.compiled(m.script)
		}
	})
}

// nameWasm names a module that has no address. That reads all of it, so it is done when
// somebody asks.
func nameWasm(s *Script) {
	if s.Wasm == nil || s.Name != "" {
		return
	}
	x := s.Wasm.Inspect()
	if s.Name = "wasm://wasm/"; x.Name != "" {
		s.Name += x.Name + "-"
	}
	s.Name += fmt.Sprintf("%08x", x.Hash())
}

// WasmFrom tells where the module that is compiled next comes from.
func (iso *Isolate) WasmFrom(url string) { iso.wasmURL = url }

// breakableWasm is WasmScript::GetPossibleBreakpoints.
func breakableWasm(m *wasmbin.Module, from Spot, to *Spot) (l []BreakAt, ok bool) {
	if from.Line != 0 || to != nil && (to.Line != 0 || to.Column < from.Column) {
		return nil, false
	}
	x := m.Inspect()
	if len(x.Bodies) == 0 {
		return nil, false
	}
	end := x.Bodies[len(x.Bodies)-1].To
	if from.Column > end {
		return nil, false
	}
	if to != nil {
		end = to.Column
	}
	for i, b := range x.Bodies {
		if b.To <= from.Column || b.From >= end {
			continue
		}
		for _, at := range x.Breakable(i) {
			if at >= from.Column && at < end {
				l = append(l, BreakAt{Spot{Column: at}, ignition.BreakStatement})
			}
		}
	}
	return l, true
}
