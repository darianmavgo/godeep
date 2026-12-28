package interpreter

import "github.com/tetratelabs/wazero/experimental"

// Frames implements experimental.Walker (godeep).
func (ce *callEngine) Frames() (l []experimental.Frame) {
	for i := len(ce.frames) - 1; i >= 0 && len(l) < 30; i-- {
		p := ce.frames[i].f.parent
		if p.hostFn != nil || p.source.NameSection == nil {
			continue
		}
		n := p.index - p.source.ImportFunctionCount
		f := experimental.Frame{Module: p.source.NameSection.ModuleName, Index: uint32(n)}
		if pc := ce.frames[i].pc; pc < uint64(len(p.offsetsInWasmBinary)) {
			f.Offset = p.offsetsInWasmBinary[pc] - p.source.CodeSection[n].BodyOffsetInCodeSection
		}
		l = append(l, f)
	}
	return l
}

// Trapped implements experimental.Walker (godeep).
func (ce *callEngine) Trapped() []experimental.Frame { return ce.trapped }
