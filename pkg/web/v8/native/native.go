// Package native runs hot loops that only work on numbers as machine code. A
// loop of a Maglev or Turboshaft graph becomes a WebAssembly module, and
// wazero, which godeep has for WebAssembly anyway, compiles that for the
// processor. So this package needs neither unsafe code nor an assembler of
// its own.
//
// The machine code has the unboxed registers of the graph, and nothing else of
// the engine. Whatever it cannot do, a guard that fails above all, it leaves to
// the interpreter of the graph: it hands back the registers and says where to
// go on. It also comes back after a while in a long loop, as a goroutine in
// machine code can be neither stopped nor preempted.
package native

import (
	"context"
	"encoding/binary"
	"math"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"

	"godeep/pkg/web/v8/maglev"
	"godeep/pkg/web/v8/value"
)

const (
	Hot  = 1 << 11 // the usual times around a loop before it is compiled
	fuel = 1 << 14 // the times around it before the interpreter has a look
	page = 1 << 16 // the memory of a module

	most = 256 // loops with machine code, each with a page

	// A loop that is left at once, again and again, is not worth entering.
	trial = 64
	worth = 8
)

// Engine compiles the loops of one isolate. Only one goroutine may use it.
type Engine struct {
	rt  wazero.Runtime
	hot int

	Compiled int // loops that have machine code
}

// New returns an Engine that compiles a loop after hot times around it, or nil
// if wazero has no compiler for the machine.
func New(ctx context.Context, hot int) (e *Engine) {
	defer func() {
		if recover() != nil {
			e = nil
		}
	}()
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigCompiler().WithMemoryLimitPages(1))
	return &Engine{rt: rt, hot: hot}
}

// Close frees the machine code.
func (e *Engine) Close(ctx context.Context) { e.rt.Close(ctx) }

type loop struct {
	ticks int
	off   bool
	fn    api.Function
	mem   []byte
	*emitter

	runs, rounds int
	stack        [1]uint64
}

// Loop runs the loop that head starts for a while, if it has machine code for
// it. It returns where the interpreter goes on, and whether that is only for it
// to look if the script is to stop.
func (e *Engine) Loop(ctx context.Context, g *maglev.Graph, head *maglev.Block, vals []value.Value, i32 []int32, f64 []float64, bools []bool) (blk *maglev.Block, at int, pause bool) {
	l, _ := head.Native.(*loop)
	if l == nil {
		l = &loop{}
		head.Native = l
	}
	if l.fn == nil {
		if l.ticks++; l.off || l.ticks < e.hot {
			return head, 0, false
		}
		if l.off = e.Compiled == most || !e.compile(ctx, g, head, l); l.off {
			return head, 0, false
		}
	}
	if l.off {
		return head, 0, false
	}
	le := binary.LittleEndian
	for _, x := range l.given {
		i, f, ok := untag(x.n.Node.Op, &vals[x.n.R0])
		if !ok {
			return head, 0, false
		}
		m := l.mem[8*(x.cell.local-firstCell+1):]
		if x.cell.rep == maglev.RepInt32 {
			le.PutUint32(m, uint32(i))
		} else {
			le.PutUint64(m, math.Float64bits(f))
		}
	}
	le.PutUint32(l.mem, fuel)
	for i, c := range l.cells {
		if c.reg < 0 {
			continue
		}
		m := l.mem[8*(i+1):]
		switch c.rep {
		case maglev.RepInt32:
			le.PutUint32(m, uint32(i32[c.reg]))
		case maglev.RepFloat64:
			le.PutUint64(m, math.Float64bits(f64[c.reg]))
		default:
			b := uint32(0)
			if bools[c.reg] {
				b = 1
			}
			le.PutUint32(m, b)
		}
	}
	if err := l.fn.CallWithStack(ctx, l.stack[:]); err != nil {
		l.off = true // nothing has changed yet
		return head, 0, false
	}
	for i, c := range l.cells {
		if !c.written {
			continue
		}
		m := l.mem[8*(i+1):]
		switch c.rep {
		case maglev.RepInt32:
			i32[c.reg] = int32(le.Uint32(m))
		case maglev.RepFloat64:
			f64[c.reg] = math.Float64frombits(le.Uint64(m))
		default:
			bools[c.reg] = le.Uint32(m) != 0
		}
	}
	left := le.Uint32(l.mem)
	if l.runs < trial {
		l.runs++
		if l.rounds += fuel - int(left); l.runs == trial && l.rounds < trial*worth {
			l.off = true
		}
	}
	x := l.exits[uint32(l.stack[0])]
	return x.blk, x.at, left == 0
}

func (e *Engine) compile(ctx context.Context, g *maglev.Graph, head *maglev.Block, l *loop) (ok bool) {
	defer func() {
		if recover() != nil { // wazero, if there is no room for the code
			ok = false
		}
	}()
	s := find(g, head)
	if s == nil {
		return false
	}
	em := &emitter{}
	bin := em.module(s)
	if 8*(len(em.cells)+1) > page {
		return false
	}
	m, err := e.rt.InstantiateWithConfig(ctx, bin, wazero.NewModuleConfig().WithName(""))
	if err != nil {
		return false
	}
	mem, ok := m.ExportedMemory("m").Read(0, page)
	if !ok {
		return false
	}
	l.fn, l.mem, l.emitter = m.ExportedFunction("f"), mem, em
	e.Compiled++
	return true
}

// untag does what the operations that check a tagged value do.
func untag(op maglev.Op, v *value.Value) (i int32, f float64, ok bool) {
	switch v.Kind() {
	case value.KindSmi:
		return v.Int(), float64(v.Int()), true
	case value.KindNumber:
		switch op {
		case maglev.OpCheckedNumberUntag:
			return 0, v.Num(), true
		case maglev.OpTruncateToInt32:
			return value.ToInt32(v.Num()), 0, true
		}
	}
	return 0, 0, false
}
