package wazevo

import (
	"unsafe"

	"github.com/tetratelabs/wazero/experimental"
)

// Frames implements experimental.Walker (godeep).
func (c *callEngine) Frames() (l []experimental.Frame) {
	if c.execCtx.stackPointerBeforeGoCall == nil {
		return nil
	}
	addrs := []uintptr{uintptr(unsafe.Pointer(c.execCtx.goCallReturnAddress))}
	addrs = unwindStack(uintptr(unsafe.Pointer(c.execCtx.stackPointerBeforeGoCall)), c.execCtx.framePointerBeforeGoCall, c.stackTop, addrs)
	for _, addr := range addrs[:len(addrs)-1] { // the last is the trampoline
		cm := c.parent.parent.parent.compiledModuleOfAddr(addr)
		if cm == nil || cm.module.NameSection == nil {
			continue
		}
		i := cm.functionIndexOf(addr)
		f := experimental.Frame{Module: cm.module.NameSection.ModuleName, Index: uint32(i)}
		if at := cm.getSourceOffset(addr); at > 0 {
			f.Offset = at - cm.module.CodeSection[i].BodyOffsetInCodeSection
		}
		l = append(l, f)
	}
	return l
}

// Trapped implements experimental.Walker (godeep).
func (c *callEngine) Trapped() []experimental.Frame { return c.trapped }
