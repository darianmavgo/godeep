// Package sparkplug implements Tier 1 of the V8 pipeline: a fast, single-pass,
// non-optimizing baseline compiler. It fuses the sequences of bytecodes that
// loops and small functions are made of into one instruction each. Every
// instruction keeps its place, so a jump into the middle of a fused sequence,
// an exception handler, OSR and deoptimization all find the code they expect.
package sparkplug

import (
	"context"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// Code is a Sparkplug-compiled function.
type Code struct {
	Bytecode *ignition.BytecodeArray
	Ops      []ignition.Instruction // parallel to Bytecode.Code
	FusedCnt int                    // count of fused sequences
}

// Compile makes a single linear pass over Ignition bytecode.
func Compile(ba *ignition.BytecodeArray) *Code {
	c := &Code{Bytecode: ba, Ops: append([]ignition.Instruction(nil), ba.Code...)}
	in := ba.Code
	for i := range in {
		if f, ok := fuse(in[i:]); ok {
			c.Ops[i] = f
			c.FusedCnt++
		}
	}
	return c
}

func fuse(in []ignition.Instruction) (ignition.Instruction, bool) {
	none := ignition.Instruction{}
	if len(in) < 2 {
		return none, false
	}
	a, b := &in[0], &in[1]
	switch {
	case (a.Op == ignition.OpLdaSmi || a.Op == ignition.OpLdaZero) && b.Op == ignition.OpStar:
		imm := a.A
		if a.Op == ignition.OpLdaZero {
			imm = 0
		}
		return ignition.Instruction{Op: ignition.OpFusedLoadSmi, A: imm, C: b.A, FBSlot: -1}, true
	case a.Op == ignition.OpGetNamedProperty && b.Op == ignition.OpStar:
		return ignition.Instruction{Op: ignition.OpFusedGetNamed, A: a.A, B: a.B, C: b.A, FBSlot: a.FBSlot}, true
	case a.Op != ignition.OpLdar:
		return none, false
	case b.Op == ignition.OpReturn:
		return ignition.Instruction{Op: ignition.OpFusedReturn, A: a.A, FBSlot: -1}, true
	case b.Op == ignition.OpStar:
		return ignition.Instruction{Op: ignition.OpFusedMov, A: a.A, B: b.A, FBSlot: -1}, true
	case b.Op == ignition.OpGetKeyedProperty:
		return ignition.Instruction{Op: ignition.OpFusedGetKeyed, A: b.A, B: a.A, FBSlot: -1}, true
	case len(in) < 3:
		return none, false
	}
	c := &in[2]
	f := ignition.Instruction{A: b.A, B: a.A, C: c.A, FBSlot: b.FBSlot}
	switch {
	case c.Op == ignition.OpStar:
		switch b.Op {
		case ignition.OpAdd:
			f.Op = ignition.OpFusedAdd
		case ignition.OpSub:
			f.Op = ignition.OpFusedSub
		case ignition.OpMul:
			f.Op = ignition.OpFusedMul
		case ignition.OpAddSmi:
			f.Op = ignition.OpFusedAddSmi
		case ignition.OpSubSmi:
			f.Op, f.A = ignition.OpFusedAddSmi, -b.A
		case ignition.OpInc:
			f.Op, f.A = ignition.OpFusedAddSmi, 1
		case ignition.OpDec:
			f.Op, f.A = ignition.OpFusedAddSmi, -1
		default:
			return none, false
		}
	case c.Op == ignition.OpJumpIfFalse:
		switch b.Op {
		case ignition.OpTestLessThan:
			f.Op = ignition.OpFusedLess
		case ignition.OpTestLessThanOrEqual:
			f.Op = ignition.OpFusedLessEqual
		default:
			return none, false
		}
	default:
		return none, false
	}
	return f, true
}

// Install makes calls of the function run c.
func (c *Code) Install() { c.Bytecode.Fast = c.Ops }

// Run executes the code from its start.
func Run(ctx context.Context, host ignition.Host, fn *value.Function, code *Code, this value.Value, args []value.Value) (value.Value, error) {
	code.Install()
	return ignition.Run(ctx, host, fn, this, args)
}
