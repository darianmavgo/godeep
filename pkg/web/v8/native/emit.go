package native

import (
	"encoding/binary"
	"math"

	"godeep/pkg/web/v8/maglev"
)

// WebAssembly instructions (Core Specification 2.0, 5.4).
const (
	wUnreachable = 0x00
	wBlock       = 0x02
	wLoop        = 0x03
	wIf          = 0x04
	wElse        = 0x05
	wEnd         = 0x0b
	wBr          = 0x0c
	wBrIf        = 0x0d
	wGet         = 0x20
	wSet         = 0x21
	wTee         = 0x22
	wI32Load     = 0x28
	wF64Load     = 0x2b
	wI32Store    = 0x36
	wF64Store    = 0x39
	wI32Const    = 0x41
	wI64Const    = 0x42
	wF64Const    = 0x44
	wI32Eqz      = 0x45
	wI32Eq       = 0x46
	wI32Ne       = 0x47
	wI32LtS      = 0x48
	wI32GtS      = 0x4a
	wI32LeS      = 0x4c
	wI32GeS      = 0x4e
	wI64Eqz      = 0x50
	wI64Ne       = 0x52
	wI64LtS      = 0x53
	wF64Eq       = 0x61
	wF64Ne       = 0x62
	wF64Lt       = 0x63
	wF64Gt       = 0x64
	wF64Le       = 0x65
	wF64Ge       = 0x66
	wI32Add      = 0x6a
	wI32Sub      = 0x6b
	wI32RemS     = 0x6f
	wI32And      = 0x71
	wI32Or       = 0x72
	wI32Xor      = 0x73
	wI32Shl      = 0x74
	wI32ShrS     = 0x75
	wI32ShrU     = 0x76
	wI64Mul      = 0x7e
	wI64RemS     = 0x81
	wF64Abs      = 0x99
	wF64Neg      = 0x9a
	wF64Add      = 0xa0
	wF64Sub      = 0xa1
	wF64Mul      = 0xa2
	wF64Div      = 0xa3
	wI32Wrap     = 0xa7
	wI64ExtendS  = 0xac
	wF64OfI32    = 0xb7
	wF64OfU32    = 0xb8
	wF64OfI64    = 0xb9
	wI64OfBits   = 0xbd
	wSatPrefix   = 0xfc
	satI32F64    = 2
	satI64F64    = 6
	tI32         = 0x7f
	tI64         = 0x7e
	tF64         = 0x7c
	tNone        = 0x40
)

func uleb(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

func sleb(b []byte, v int64) []byte {
	for {
		x := byte(v & 0x7f)
		if v >>= 7; v == 0 && x&0x40 == 0 || v == -1 && x&0x40 != 0 {
			return append(b, x)
		}
		b = append(b, x|0x80)
	}
}

// cell is a register of the graph in the local variables of the function and
// in its memory.
type cell struct {
	local   int
	written bool
	rep     maglev.Rep
	reg     int
}

type place struct {
	rep maglev.Rep
	reg int
}

// given is what a check of a tagged value yields. As the loop makes no tagged
// values, that is always the same, and found before the loop starts.
type given struct {
	n    *maglev.Ins
	cell *cell
}

// exit is where the interpreter goes on: at instruction at of blk.
type exit struct {
	blk *maglev.Block
	at  int
}

type emitter struct {
	code  []byte
	cells []*cell // the memory has them in this order, after the fuel
	regs  map[place]*cell
	given []given
	exits []exit

	labels []any // blocks, loops, or nil, from the outside in
	blk    *maglev.Block
	at     int
}

// Local variables that are not cells.
const (
	lExit = iota
	lFuel
	lInt
	lLong
	lLong2
	firstCell
)

const outside = "outside" // the label that ends the function

func (e *emitter) op(b ...byte) { e.code = append(e.code, b...) }

func (e *emitter) get(l int) { e.code = uleb(append(e.code, wGet), uint64(l)) }
func (e *emitter) set(l int) { e.code = uleb(append(e.code, wSet), uint64(l)) }
func (e *emitter) tee(l int) { e.code = uleb(append(e.code, wTee), uint64(l)) }

func (e *emitter) int(v int64) { e.code = sleb(append(e.code, wI32Const), v) }
func (e *emitter) float(f float64) {
	e.code = binary.LittleEndian.AppendUint64(append(e.code, wF64Const), math.Float64bits(f))
}

func (e *emitter) newCell(rep maglev.Rep, reg int) *cell {
	c := &cell{local: firstCell + len(e.cells), rep: rep, reg: reg}
	e.cells = append(e.cells, c)
	return c
}

func (e *emitter) cell(rep maglev.Rep, reg int) *cell {
	c := e.regs[place{rep, reg}]
	if c == nil {
		c = e.newCell(rep, reg)
		e.regs[place{rep, reg}] = c
	}
	return c
}

func (e *emitter) load(rep maglev.Rep, reg int32) { e.get(e.cell(rep, int(reg)).local) }

func (e *emitter) store(rep maglev.Rep, reg int) {
	c := e.cell(rep, reg)
	c.written = true
	e.set(c.local)
}

// open starts a block, loop or if that label stands for.
func (e *emitter) open(op byte, label any) {
	e.op(op, tNone)
	e.labels = append(e.labels, label)
}

func (e *emitter) end() {
	e.op(wEnd)
	e.labels = e.labels[:len(e.labels)-1]
}

func (e *emitter) br(label any) bool {
	for i := len(e.labels) - 1; i >= 0; i-- {
		if e.labels[i] == label {
			e.code = uleb(append(e.code, wBr), uint64(len(e.labels)-1-i))
			return true
		}
	}
	return false
}

// leave goes back to the interpreter, which does the current instruction. The
// instruction must not have changed anything yet.
func (e *emitter) leave() {
	x := exit{e.blk, e.at}
	i := len(e.exits) - 1
	if i < 0 || e.exits[i] != x {
		e.exits = append(e.exits, x)
		i++
	}
	e.int(int64(i))
	e.set(lExit)
	e.br(outside)
}

// leaveIf leaves if the condition on the stack is true.
func (e *emitter) leaveIf() {
	e.open(wIf, nil)
	e.leave()
	e.end()
}

func (e *emitter) loop(s *shape) {
	e.open(wLoop, s)
	for i := len(s.items) - 1; i > 0; i-- {
		e.open(wBlock, s.items[i].head())
	}
	for i, it := range s.items {
		if i > 0 {
			e.end()
		}
		if it.loop != nil {
			e.loop(it.loop)
		} else {
			e.block(it.blk)
		}
	}
	e.end()
}

func (i item) head() *maglev.Block {
	if i.loop != nil {
		return i.loop.head
	}
	return i.blk
}

func (e *emitter) block(b *maglev.Block) {
	e.blk = b
	for i := range b.Code {
		e.at = i
		e.ins(&b.Code[i])
	}
}

// jump follows an edge, or leaves if the loop does not have its target.
func (e *emitter) jump(edge *maglev.Edge) {
	var to any
	for i := len(e.labels) - 1; i >= 0 && to == nil; i-- {
		switch l := e.labels[i].(type) {
		case *shape:
			if l.head == edge.Block {
				to = l
			}
		case *maglev.Block:
			if l == edge.Block {
				to = l
			}
		}
	}
	if to == nil || !moves(edge) {
		e.leave()
		return
	}
	for _, m := range edge.Moves {
		e.load(m.Rep, int32(m.Src))
		e.store(m.Rep, m.Dst)
	}
	e.br(to)
}

// truthy leaves the first input as a condition on the stack.
func (e *emitter) truthy(n *maglev.Ins) {
	e.load(n.InRep, n.R0)
	if n.InRep == maglev.RepFloat64 { // neither zero nor NaN
		e.op(wF64Abs)
		e.float(0)
		e.op(wF64Gt)
	}
}

var direct = map[maglev.Op]struct {
	in, out maglev.Rep
	op      byte
}{
	maglev.OpInt32BitAnd: {maglev.RepInt32, maglev.RepInt32, wI32And},
	maglev.OpInt32BitOr:  {maglev.RepInt32, maglev.RepInt32, wI32Or},
	maglev.OpInt32BitXor: {maglev.RepInt32, maglev.RepInt32, wI32Xor},
	maglev.OpInt32Shl:    {maglev.RepInt32, maglev.RepInt32, wI32Shl},
	maglev.OpInt32Shr:    {maglev.RepInt32, maglev.RepInt32, wI32ShrS},

	maglev.OpFloat64Add: {maglev.RepFloat64, maglev.RepFloat64, wF64Add},
	maglev.OpFloat64Sub: {maglev.RepFloat64, maglev.RepFloat64, wF64Sub},
	maglev.OpFloat64Mul: {maglev.RepFloat64, maglev.RepFloat64, wF64Mul},
	maglev.OpFloat64Div: {maglev.RepFloat64, maglev.RepFloat64, wF64Div},

	maglev.OpInt32LessThan:       {maglev.RepInt32, maglev.RepBool, wI32LtS},
	maglev.OpInt32LessEqual:      {maglev.RepInt32, maglev.RepBool, wI32LeS},
	maglev.OpInt32GreaterThan:    {maglev.RepInt32, maglev.RepBool, wI32GtS},
	maglev.OpInt32GreaterEqual:   {maglev.RepInt32, maglev.RepBool, wI32GeS},
	maglev.OpInt32Equal:          {maglev.RepInt32, maglev.RepBool, wI32Eq},
	maglev.OpFloat64LessThan:     {maglev.RepFloat64, maglev.RepBool, wF64Lt},
	maglev.OpFloat64LessEqual:    {maglev.RepFloat64, maglev.RepBool, wF64Le},
	maglev.OpFloat64GreaterThan:  {maglev.RepFloat64, maglev.RepBool, wF64Gt},
	maglev.OpFloat64GreaterEqual: {maglev.RepFloat64, maglev.RepBool, wF64Ge},
	maglev.OpFloat64Equal:        {maglev.RepFloat64, maglev.RepBool, wF64Eq},
}

func (e *emitter) ins(n *maglev.Ins) {
	const i32, f64, boolean = maglev.RepInt32, maglev.RepFloat64, maglev.RepBool
	if d, ok := direct[n.Node.Op]; ok {
		e.load(d.in, n.R0)
		e.load(d.in, n.R1)
		e.op(d.op)
		e.store(d.out, n.Node.Reg)
		return
	}
	reg := n.Node.Reg
	// result stores the Int32 in lInt.
	result := func() {
		e.get(lInt)
		e.store(i32, reg)
	}
	second := func() {
		switch n.Node.Op {
		case maglev.OpInt32AddImmWithOverflow, maglev.OpInt32SubImmWithOverflow, maglev.OpInt32MulImmWithOverflow:
			e.int(int64(n.Imm))
		default:
			e.load(i32, n.R1)
		}
	}
	if n.InRep == maglev.RepTagged && len(n.Args) > 0 {
		out := i32
		if n.Node.Op == maglev.OpCheckedNumberUntag {
			out = f64
		}
		c := e.newCell(out, -1)
		e.given = append(e.given, given{n, c})
		e.get(c.local)
		e.store(out, reg)
		return
	}
	switch n.Node.Op {
	case maglev.OpNop:
	case maglev.OpConstInt32:
		e.int(int64(n.Imm))
		e.store(i32, reg)
	case maglev.OpConstBool:
		e.int(int64(n.Imm))
		e.store(boolean, reg)
	case maglev.OpConstFloat64:
		e.float(n.F64)
		e.store(f64, reg)

	case maglev.OpInt32ToFloat64:
		e.load(i32, n.R0)
		e.op(wF64OfI32)
		e.store(f64, reg)
	case maglev.OpCheckedNumberUntag:
		if e.load(n.InRep, n.R0); n.InRep == i32 {
			e.op(wF64OfI32)
		}
		e.store(f64, reg)
	case maglev.OpCheckedSmiUntag:
		if n.InRep == i32 {
			e.load(i32, n.R0)
			e.store(i32, reg)
			return
		}
		e.load(f64, n.R0)
		e.op(wSatPrefix, satI32F64)
		e.tee(lInt)
		e.op(wF64OfI32)
		e.load(f64, n.R0)
		e.op(wF64Ne)
		e.get(lInt) // -0
		e.op(wI32Eqz)
		e.load(f64, n.R0)
		e.op(wI64OfBits, wI64Const, 0, wI64LtS, wI32And, wI32Or)
		e.leaveIf()
		result()
	case maglev.OpTruncateToInt32:
		if n.InRep == i32 {
			e.load(i32, n.R0)
			e.store(i32, reg)
			return
		}
		e.load(f64, n.R0)
		e.op(wF64Abs)
		e.float(1 << 63)
		e.op(wF64Ge)
		e.leaveIf()
		e.load(f64, n.R0)
		e.op(wSatPrefix, satI64F64, wI32Wrap)
		e.store(i32, reg)

	case maglev.OpInt32AddWithOverflow, maglev.OpInt32AddImmWithOverflow:
		e.load(i32, n.R0)
		second()
		e.op(wI32Add)
		e.tee(lInt)
		e.load(i32, n.R0)
		if n.Node.Op == maglev.OpInt32AddImmWithOverflow {
			if n.Imm >= 0 {
				e.op(wI32LtS)
			} else {
				e.op(wI32GtS)
			}
		} else { // the sum has another sign than both
			e.op(wI32Xor)
			e.get(lInt)
			second()
			e.op(wI32Xor, wI32And, wI32Const, 0, wI32LtS)
		}
		e.leaveIf()
		result()
	case maglev.OpInt32SubWithOverflow, maglev.OpInt32SubImmWithOverflow:
		e.load(i32, n.R0)
		second()
		e.op(wI32Sub)
		e.set(lInt)
		e.load(i32, n.R0)
		second()
		e.op(wI32Xor)
		e.load(i32, n.R0)
		e.get(lInt)
		e.op(wI32Xor, wI32And, wI32Const, 0, wI32LtS)
		e.leaveIf()
		result()
	case maglev.OpInt32MulWithOverflow, maglev.OpInt32MulImmWithOverflow:
		e.load(i32, n.R0)
		e.op(wI64ExtendS)
		second()
		e.op(wI64ExtendS, wI64Mul)
		e.tee(lLong)
		e.op(wI32Wrap)
		e.tee(lInt)
		e.op(wI64ExtendS)
		e.get(lLong)
		e.op(wI64Ne)
		e.get(lInt) // -0
		e.op(wI32Eqz)
		e.load(i32, n.R0)
		second()
		e.op(wI32Or, wI32Const, 0, wI32LtS, wI32And, wI32Or)
		e.leaveIf()
		result()
	case maglev.OpInt32Mod:
		e.load(i32, n.R1)
		e.op(wI32Eqz)
		e.leaveIf()
		e.load(i32, n.R0)
		e.load(i32, n.R1)
		e.op(wI32RemS)
		e.tee(lInt)
		e.op(wI32Eqz)
		e.load(i32, n.R0)
		e.op(wI32Const, 0, wI32LtS, wI32And)
		e.leaveIf()
		result()
	case maglev.OpInt32NegateWithOverflow:
		e.load(i32, n.R0) // 0 and the least number have no other bits
		e.int(math.MaxInt32)
		e.op(wI32And, wI32Eqz)
		e.leaveIf()
		e.int(0)
		e.load(i32, n.R0)
		e.op(wI32Sub)
		e.store(i32, reg)
	case maglev.OpInt32BitNot:
		e.load(i32, n.R0)
		e.int(-1)
		e.op(wI32Xor)
		e.store(i32, reg)
	case maglev.OpInt32UShr:
		e.load(i32, n.R0)
		e.load(i32, n.R1)
		e.op(wI32ShrU, wF64OfU32)
		e.store(f64, reg)

	case maglev.OpFloat64Negate:
		e.load(f64, n.R0)
		e.op(wF64Neg)
		e.store(f64, reg)
	case maglev.OpFloat64Mod:
		// Integers that a float64 has exactly; the interpreter does the rest.
		for i, r := range []int32{n.R0, n.R1} {
			e.load(f64, r)
			e.op(wSatPrefix, satI64F64)
			e.tee(lLong + i)
			e.op(wF64OfI64)
			e.load(f64, r)
			e.op(wF64Ne)
			e.load(f64, r)
			e.op(wF64Abs)
			e.float(1 << 53)
			e.op(wF64Gt, wI32Or)
			e.leaveIf()
		}
		e.get(lLong2)
		e.op(wI64Eqz)
		e.leaveIf()
		e.get(lLong)
		e.get(lLong2)
		e.op(wI64RemS)
		e.tee(lLong2)
		e.op(wI64Eqz) // -0, also of -0
		e.load(f64, n.R0)
		e.op(wI64OfBits, wI64Const, 0, wI64LtS, wI32And)
		e.leaveIf()
		e.get(lLong2)
		e.op(wF64OfI64)
		e.store(f64, reg)

	case maglev.OpLogicalNot:
		e.truthy(n)
		e.op(wI32Eqz)
		e.store(boolean, reg)
	case maglev.OpBranchIfTrue:
		e.truthy(n)
		e.open(wIf, nil)
		e.jump(n.T)
		e.end()
		e.jump(n.F)
	case maglev.OpJump:
		e.jump(n.T)
	case maglev.OpJumpLoop:
		// Now and then the interpreter looks if the script is to stop.
		e.get(lFuel)
		e.op(wI32Const, 1, wI32Sub)
		e.tee(lFuel)
		e.op(wI32Eqz)
		e.leaveIf()
		e.jump(n.T)
	}
}

// module writes a module with the loop as its only function, which returns the
// number of the exit it took.
func (e *emitter) module(s *shape) []byte {
	e.regs = map[place]*cell{}
	e.open(wBlock, outside)
	e.loop(s)
	e.op(wUnreachable)
	e.end()
	body := e.code

	mem := func(op byte, rep maglev.Rep, i int) { // i counts 8 bytes
		align := byte(2)
		if rep == maglev.RepFloat64 {
			align = 3
		}
		e.code = uleb(append(e.code, op, align), uint64(8*i))
	}
	e.code = nil
	decl := []byte{3, tI32, 2, tI64}
	for _, c := range e.cells {
		if t := byte(tI32); c.rep == maglev.RepFloat64 {
			decl = append(decl, 1, tF64)
		} else {
			decl = append(decl, 1, t)
		}
	}
	e.code = append(uleb(e.code, uint64(2+len(e.cells))), decl...)
	e.int(0)
	mem(wI32Load, maglev.RepInt32, 0)
	e.set(lFuel)
	for i, c := range e.cells {
		e.int(0)
		if c.rep == maglev.RepFloat64 {
			mem(wF64Load, c.rep, i+1)
		} else {
			mem(wI32Load, c.rep, i+1)
		}
		e.set(c.local)
	}
	e.code = append(e.code, body...)
	e.int(0)
	e.get(lFuel)
	mem(wI32Store, maglev.RepInt32, 0)
	for i, c := range e.cells {
		if c.written {
			e.int(0)
			e.get(c.local)
			if c.rep == maglev.RepFloat64 {
				mem(wF64Store, c.rep, i+1)
			} else {
				mem(wI32Store, c.rep, i+1)
			}
		}
	}
	e.get(lExit)
	e.op(wEnd)

	m := []byte("\x00asm\x01\x00\x00\x00")
	section := func(id byte, b []byte) { m = append(uleb(append(m, id), uint64(len(b))), b...) }
	section(1, []byte{1, 0x60, 0, 1, tI32})
	section(3, []byte{1, 0})
	section(5, []byte{1, 0, 1})
	section(7, append([]byte{2, 1, 'f', 0, 0, 1, 'm', 2}, 0))
	section(10, append(uleb([]byte{1}, uint64(len(e.code))), e.code...))
	return m
}
