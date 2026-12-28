package maglev

import (
	"context"
	"math"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// Run executes a compiled Maglev function.
func Run(ctx context.Context, host ignition.Host, fn *value.Function, code *Code, this value.Value, args []value.Value) (value.Value, error) {
	return Exec(ctx, host, &ignition.CallInfo{Fn: fn, This: this}, code.Graph, args)
}

// Exec runs the graph as the call described by info. If any speculative guard
// fails (Smi tag check, Int32 overflow, Hidden Class CheckMaps, or Polymorphic
// IC miss), it reconstructs the exact Ignition frame and continues there.
func Exec(ctx context.Context, host ignition.Host, info *ignition.CallInfo, g *Graph, args []value.Value) (value.Value, error) {
	info.Args = args
	if err := host.Enter(info); err != nil {
		return value.Value{}, err
	}
	vals := host.Regs(g.NumValRegs)
	pool := host.Frames()
	scr := pool.Scratch()
	v, err := exec(ctx, host, info, g, scr, vals, args)
	pool.PutScratch(scr)
	host.FreeRegs(vals)
	host.Leave(info)
	return v, err
}

func exec(ctx context.Context, host ignition.Host, info *ignition.CallInfo, g *Graph, scr *ignition.Scratch, vals, args []value.Value) (value.Value, error) {
	fn := info.Fn
	ba := g.Bytecode
	// Small functions keep their unboxed registers in scr.
	i32, f64, bools := scr.I32[:], scr.F64[:], scr.Bool[:]
	if g.NumI32Regs > len(i32) {
		i32 = ignition.Room(&scr.MoreI32, g.NumI32Regs)
	}
	if g.NumF64Regs > len(f64) {
		f64 = ignition.Room(&scr.MoreF64, g.NumF64Regs)
	}
	if g.NumBoolReg > len(bools) {
		bools = ignition.Room(&scr.MoreBool, g.NumBoolReg)
	}

	env := fn.ClosureEnv
	if e := info.Entry; e != nil {
		env = e.Env
		scr.Tries = append(scr.Tries[:0], e.Handlers...)
	}
	var (
		fail error // what node at has thrown
		at   *Node
	)
	it := &scr.Iter
	loops := 0
	var (
		code  = g.Run
		pc    int  // of the instruction after n
		taken bool // which way branch n goes
	)
	for {
		n := &code[pc]
		pc++
		switch n.Op {
		case OpNop:
		case OpParam:
			idx := int(n.Imm)
			if ba.RestParam && idx == len(ba.Params)-1 {
				var rest []value.Value
				if len(args) > idx {
					rest = append(rest, args[idx:]...)
				}
				vals[n.Reg] = value.FromArray(value.NewArray(rest, host.ArrayProto()))
			} else if idx < len(args) {
				vals[n.Reg] = args[idx]
			} else {
				vals[n.Reg] = value.Value{}
			}
		case OpLoadThis:
			if info.This.Kind() == value.KindObject {
				vals[n.Reg] = info.This
				continue
			}
			vals[n.Reg] = ignition.This(host, info)
		case OpEntryReg:
			vals[n.Reg] = info.Entry.Regs[n.Imm]
		case OpLoadSlot:
			v := vals[n.R0].Fn().ClosureEnv.At(n.Imm).Slots[n.Slot]
			if v.Kind() >= value.KindHole && n.Name != "" {
				if v = v.Deref(); v.Kind() == value.KindHole {
					return bail(ctx, host, info, g, n.Node, env, vals, i32, f64, bools, args, scr.Tries)
				}
			}
			vals[n.Reg] = v
		case OpStoreSlot:
			s := &vals[n.R1].Fn().ClosureEnv.At(n.Imm).Slots[n.Slot]
			if s.Kind() == value.KindHole && n.Name != "" {
				return bail(ctx, host, info, g, n.Node, env, vals, i32, f64, bools, args, scr.Tries)
			}
			*s = vals[n.R0]
		case OpLoadBySymbol:
			v, ok := ignition.BySymbol(host, &vals[n.R0], &vals[n.R1])
			if !ok {
				return bail(ctx, host, info, g, n.Node, env, vals, i32, f64, bools, args, scr.Tries)
			}
			vals[n.Reg] = v
		case OpLoadLength:
			switch o := &vals[n.R0]; o.Kind() {
			case value.KindArray:
				vals[n.Reg] = value.NumberValue(float64(o.Arr().Len()))
			case value.KindString:
				vals[n.Reg] = value.Smi(int32(o.StrLen()))
			default:
				if n.CalleeTarget == nil {
					return deopt(ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
				}
				return bail(ctx, host, info, g, n.Node, env, vals, i32, f64, bools, args, scr.Tries)
			}
		case OpLoadGetter:
			f := ignition.GetterOf(&vals[n.R0], n.Name, n.IC)
			if f.Kind() != value.KindFunction {
				return bail(ctx, host, info, g, n.Node, env, vals, i32, f64, bools, args, scr.Tries)
			}
			vals[n.Reg] = f
		case OpLoadElement:
			o, i := &vals[n.R0], int(i32[n.R1])
			if o.Kind() == value.KindArray {
				if l := o.Arr().Elements; i >= 0 && i < len(l) && l[i].Kind() != value.KindHole {
					vals[n.Reg] = l[i]
					continue
				}
			}
			v, ok := ignition.Element(o, i)
			if !ok {
				return deopt(ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
			}
			vals[n.Reg] = v
		case OpBail:
			return bail(ctx, host, info, g, n.Node, env, vals, i32, f64, bools, args, scr.Tries)
		case OpExit:
			return resume(ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
		case OpConstInt32:
			i32[n.Reg] = n.Imm
		case OpConstFloat64:
			f64[n.Reg] = n.F64
		case OpConstTagged:
			vals[n.Reg] = g.Consts[n.Slot]
		case OpConstBool:
			bools[n.Reg] = n.Imm != 0

		case OpCheckedSmiUntag:
			switch n.InRep {
			case RepInt32:
				i32[n.Reg] = i32[n.R0]
			case RepFloat64:
				f := f64[n.R0]
				i := int32(f)
				if float64(i) != f || i == 0 && math.Signbit(f) {
					return deopt(ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
				}
				i32[n.Reg] = i
			case RepTagged:
				v := &vals[n.R0]
				if v.Kind() != value.KindSmi {
					return deopt(ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
				}
				i32[n.Reg] = v.Int()
			default:
				return deopt(ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
			}

		case OpCheckedNumberUntag:
			switch n.InRep {
			case RepInt32:
				f64[n.Reg] = float64(i32[n.R0])
			case RepFloat64:
				f64[n.Reg] = f64[n.R0]
			default:
				if n.InRep == RepTagged {
					if v := &vals[n.R0]; v.Kind() == value.KindSmi {
						f64[n.Reg] = float64(v.Int())
						continue
					} else if v.Kind() == value.KindNumber {
						f64[n.Reg] = v.Num()
						continue
					}
				}
				return deopt(ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
			}

		case OpTruncateToInt32:
			switch n.InRep {
			case RepInt32:
				i32[n.Reg] = i32[n.R0]
			case RepFloat64:
				i32[n.Reg] = value.ToInt32(f64[n.R0])
			default:
				if n.InRep == RepTagged {
					if v := &vals[n.R0]; v.Kind() == value.KindSmi {
						i32[n.Reg] = v.Int()
						continue
					} else if v.Kind() == value.KindNumber {
						i32[n.Reg] = value.ToInt32(v.Num())
						continue
					}
				}
				return deopt(ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
			}

		case OpCheckMaps:
			v := &vals[n.R0]
			if v.Kind() != value.KindObject || v.Obj().Shape.ID != n.ShapeID {
				return shapeMiss(*v, ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
			}
		case OpCheckMapsLoad:
			v := &vals[n.R0]
			if v.Kind() != value.KindObject || v.Obj().Shape.ID != n.ShapeID {
				return shapeMiss(*v, ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
			}
			n = &code[pc]
			pc++
			vals[n.Reg] = v.Obj().Slots[n.Slot]
		case OpCheckMapsStore:
			v := &vals[n.R0]
			if v.Kind() != value.KindObject || v.Obj().Shape.ID != n.ShapeID {
				return shapeMiss(*v, ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
			}
			n = &code[pc]
			pc++
			v.Obj().Slots[n.Slot] = vals[n.R1]
		case OpCheckFunction:
			v := &vals[n.R0]
			if f := v.Fn(); f == nil || f != n.CalleeTarget && !f.SameCode(n.CalleeTarget) {
				return deopt(ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
			}

		case OpInt32ToTagged:
			vals[n.Reg] = value.Smi(i32[n.R0])
		case OpFloat64ToTagged:
			vals[n.Reg] = value.NumberValue(f64[n.R0])
		case OpBoolToTagged:
			vals[n.Reg] = value.FromBool(bools[n.R0])
		case OpInt32ToFloat64:
			f64[n.Reg] = float64(i32[n.R0])

		case OpInt32AddWithOverflow:
			s := int64(i32[n.R0]) + int64(i32[n.R1])
			if s != int64(int32(s)) {
				return deopt(ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
			}
			i32[n.Reg] = int32(s)
		case OpInt32SubWithOverflow:
			s := int64(i32[n.R0]) - int64(i32[n.R1])
			if s != int64(int32(s)) {
				return deopt(ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
			}
			i32[n.Reg] = int32(s)
		case OpInt32MulWithOverflow:
			a, b := i32[n.R0], i32[n.R1]
			s := int64(a) * int64(b)
			if s != int64(int32(s)) || s == 0 && a|b < 0 {
				return deopt(ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
			}
			i32[n.Reg] = int32(s)
		case OpInt32Mod:
			a, b := i32[n.R0], i32[n.R1]
			if b == 0 {
				return deopt(ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
			}
			r := int32(int64(a) % int64(b))
			if r == 0 && a < 0 {
				return deopt(ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
			}
			i32[n.Reg] = r
		case OpInt32AddImmWithOverflow:
			s := int64(i32[n.R0]) + int64(n.Imm)
			if s != int64(int32(s)) {
				return deopt(ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
			}
			i32[n.Reg] = int32(s)
		case OpInt32SubImmWithOverflow:
			s := int64(i32[n.R0]) - int64(n.Imm)
			if s != int64(int32(s)) {
				return deopt(ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
			}
			i32[n.Reg] = int32(s)
		case OpInt32MulImmWithOverflow:
			a := i32[n.R0]
			s := int64(a) * int64(n.Imm)
			if s != int64(int32(s)) || s == 0 && a|n.Imm < 0 {
				return deopt(ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
			}
			i32[n.Reg] = int32(s)
		case OpInt32NegateWithOverflow:
			v := i32[n.R0]
			if v == 0 || v == math.MinInt32 {
				return deopt(ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
			}
			i32[n.Reg] = -v

		case OpInt32BitAnd:
			i32[n.Reg] = i32[n.R0] & i32[n.R1]
		case OpInt32BitOr:
			i32[n.Reg] = i32[n.R0] | i32[n.R1]
		case OpInt32BitXor:
			i32[n.Reg] = i32[n.R0] ^ i32[n.R1]
		case OpInt32BitNot:
			i32[n.Reg] = ^i32[n.R0]
		case OpInt32Shl:
			i32[n.Reg] = i32[n.R0] << (uint32(i32[n.R1]) & 31)
		case OpInt32Shr:
			i32[n.Reg] = i32[n.R0] >> (uint32(i32[n.R1]) & 31)
		case OpInt32UShr:
			f64[n.Reg] = float64(uint32(i32[n.R0]) >> (uint32(i32[n.R1]) & 31))

		case OpFloat64Add:
			f64[n.Reg] = f64[n.R0] + f64[n.R1]
		case OpFloat64Sub:
			f64[n.Reg] = f64[n.R0] - f64[n.R1]
		case OpFloat64Mul:
			f64[n.Reg] = f64[n.R0] * f64[n.R1]
		case OpFloat64Div:
			f64[n.Reg] = f64[n.R0] / f64[n.R1]
		case OpFloat64Mod:
			f64[n.Reg] = math.Mod(f64[n.R0], f64[n.R1])
		case OpFloat64Pow:
			f64[n.Reg] = value.Pow(f64[n.R0], f64[n.R1])
		case OpFloat64Negate:
			f64[n.Reg] = -f64[n.R0]

		case OpInt32LessThan:
			bools[n.Reg] = i32[n.R0] < i32[n.R1]
		case OpInt32LessEqual:
			bools[n.Reg] = i32[n.R0] <= i32[n.R1]
		case OpInt32GreaterThan:
			bools[n.Reg] = i32[n.R0] > i32[n.R1]
		case OpInt32GreaterEqual:
			bools[n.Reg] = i32[n.R0] >= i32[n.R1]
		case OpInt32Equal:
			bools[n.Reg] = i32[n.R0] == i32[n.R1]
		case OpInt32EqualBranch:
			is := i32[n.R0] == i32[n.R1]
			bools[n.Reg] = is
			n, taken = &code[pc], is
			goto branch
		case OpInt32LessThanBranch:
			is := i32[n.R0] < i32[n.R1]
			bools[n.Reg] = is
			n, taken = &code[pc], is
			goto branch
		case OpFloat64LessThan:
			bools[n.Reg] = f64[n.R0] < f64[n.R1]
		case OpFloat64LessEqual:
			bools[n.Reg] = f64[n.R0] <= f64[n.R1]
		case OpFloat64GreaterThan:
			bools[n.Reg] = f64[n.R0] > f64[n.R1]
		case OpFloat64GreaterEqual:
			bools[n.Reg] = f64[n.R0] >= f64[n.R1]
		case OpFloat64Equal:
			bools[n.Reg] = f64[n.R0] == f64[n.R1]

		case OpLoadTaggedField:
			vals[n.Reg] = vals[n.R0].Obj().Slots[n.Slot]
		case OpStoreTaggedField:
			vals[n.R0].Obj().Slots[n.Slot] = vals[n.R1]
		case OpLoadPolymorphicField, OpStorePolymorphicField:
			v := &vals[n.R0]
			slot := -1
			if v.Kind() == value.KindObject {
				for i := range n.Poly {
					if e := &n.Poly[i]; e.ShapeID == v.Obj().Shape.ID {
						slot = int(e.Slot)
						break
					}
				}
			}
			if slot < 0 {
				return shapeMiss(*v, ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, scr.Tries)
			}
			if n.Op == OpLoadPolymorphicField {
				vals[n.Reg] = v.Obj().Slots[slot]
			} else {
				v.Obj().Slots[slot] = vals[n.R1]
			}

		case OpCreateObject:
			vals[n.Reg] = value.FromObject(value.NewObjectFor(n.Imm, host.Shapes(), host.ObjectProto()))
		case OpCreateArray:
			vals[n.Reg] = value.FromArray(value.NewArray(gather(vals, n.Args), host.ArrayProto()))
		case OpCloneArray:
			vals[n.Reg] = value.FromArray(value.NewArray(append([]value.Value(nil), n.ConstVal.Arr().Elements...), host.ArrayProto()))
		case OpCreateRegExp:
			v, err := host.NewRegExp(ba.Names[n.Imm], ba.Names[n.Slot])
			if err != nil {
				fail, at = err, n.Node
				goto thrown
			}
			vals[n.Reg] = v
		case OpCreateClosure:
			vals[n.Reg] = value.FromFunc(ignition.NewClosure(ba.SubFuncs[n.Imm], env))
		case OpDefineNamed:
			ignition.DefineNamed(vals[n.R0].Obj(), n.Name, vals[n.R1], n.IC)

		case OpGetKeyed:
			o := &vals[n.R0]
			if n.InRep == RepInt32 && o.Kind() == value.KindArray {
				if i := int(i32[n.R1]); i >= 0 && i < len(o.Arr().Elements) {
					if e := &o.Arr().Elements[i]; e.Kind() != value.KindHole {
						vals[n.Reg] = *e
						continue
					}
				}
			}
			info.PC = n.PC
			v, err := ignition.GetKeyed(ctx, host, *o, key(n, vals, i32, f64, bools))
			if err != nil {
				fail, at = err, n.Node
				goto thrown
			}
			vals[n.Reg] = v
		case OpSetKeyed:
			o := &vals[n.R0]
			x := vals[n.R2]
			if n.InRep == RepInt32 && o.Kind() == value.KindArray {
				if i := int(i32[n.R1]); i >= 0 && i < len(o.Arr().Elements) && o.Arr().Plain() {
					if e := &o.Arr().Elements[i]; e.Kind() != value.KindHole {
						*e = x
						continue
					}
				}
			}
			info.PC = n.PC
			if err := ignition.SetKeyed(ctx, host, *o, key(n, vals, i32, f64, bools), x, n.Strict); err != nil {
				fail, at = err, n.Node
				goto thrown
			}

		case OpLoadGlobal:
			info.PC = n.PC
			v, err := ignition.LoadGlobal(ctx, host, n.Name, !n.Strict, n.IC)
			if err != nil {
				fail, at = err, n.Node
				goto thrown
			}
			vals[n.Reg] = v
		case OpStoreGlobal:
			info.PC = n.PC
			if err := ignition.StoreGlobal(ctx, host, n.Name, vals[n.R0], n.Strict, n.IC); err != nil {
				fail, at = err, n.Node
				goto thrown
			}
		case OpPushEnv:
			env = value.NewEnv(env, ba.Scopes[n.Imm])
		case OpPopEnv:
			env = env.Parent
		case OpCopyEnv:
			env = env.Copy()
		case OpLoadContext:
			v := env.At(n.Imm).Slots[n.Slot]
			if v.Kind() >= value.KindHole && n.Name != "" {
				if v = v.Deref(); v.Kind() == value.KindHole {
					info.PC = n.PC
					fail, at = ignition.HoleError(host, n.Name), n.Node
					goto thrown
				}
			}
			vals[n.Reg] = v
		case OpStoreContext:
			s := &env.At(n.Imm).Slots[n.Slot]
			if s.Kind() == value.KindHole && n.Name != "" {
				info.PC = n.PC
				fail, at = ignition.HoleError(host, n.Name), n.Node
				goto thrown
			}
			*s = vals[n.R0]
		case OpThrowIfHole:
			if vals[n.R0].Kind() == value.KindHole {
				info.PC = n.PC
				fail, at = ignition.HoleError(host, n.Name), n.Node
				goto thrown
			}
		case OpGetPrivate:
			info.PC = n.PC
			v, err := ignition.GetPrivate(ctx, host, vals[n.R0], vals[n.R1])
			if err != nil {
				fail, at = err, n.Node
				goto thrown
			}
			vals[n.Reg] = v
		case OpSetPrivate:
			info.PC = n.PC
			if err := ignition.SetPrivate(ctx, host, vals[n.R0], vals[n.R1], vals[n.R2]); err != nil {
				fail, at = err, n.Node
				goto thrown
			}

		case OpLogicalNot:
			if n.InRep == RepBool {
				bools[n.Reg] = !bools[n.R0]
			} else {
				bools[n.Reg] = !truthy(n, vals, i32, f64, bools)
			}
		case OpTypeOfIs:
			bools[n.Reg] = vals[n.R0].Typeof() == n.Name
		case OpTypeOf, OpGenericUnary:
			info.PC = n.PC
			v, err := ignition.UnaryOp(ctx, host, ignition.Opcode(n.Imm), vals[n.R0])
			if err != nil {
				fail, at = err, n.Node
				goto thrown
			}
			vals[n.Reg] = v
		case OpGenericBinary:
			info.PC = n.PC
			v, err := ignition.BinaryOp(ctx, host, ignition.Opcode(n.Imm), vals[n.R0], vals[n.R1])
			if err != nil {
				fail, at = err, n.Node
				goto thrown
			}
			vals[n.Reg] = v
		case OpGenericCompare, OpGenericCompareBranch:
			a := &vals[n.R0]
			var b *value.Value
			if n.Slot != 0 {
				b = &g.Consts[n.R1]
			} else {
				b = &vals[n.R1]
			}
			is := false
			if n.Imm == int32(ignition.OpTestEqualStrict) && (a.Kind() != b.Kind() && !a.IsNumeric() || a.Kind() <= value.KindNull) {
				is = a.Kind() == b.Kind()
			} else {
				info.PC = n.PC
				var err error
				if is, err = ignition.TestOp(ctx, host, ignition.Opcode(n.Imm), *a, *b); err != nil {
					fail, at = err, n.Node
					goto thrown
				}
			}
			bools[n.Reg] = is
			if n.Op == OpGenericCompareBranch {
				n, taken = &code[pc], is
				goto branch
			}
		case OpGenericLoadNamed:
			info.PC = n.PC
			v, err := ignition.LoadNamed(ctx, host, vals[n.R0], n.Name, n.IC)
			if err != nil {
				fail, at = err, n.Node
				goto thrown
			}
			vals[n.Reg] = v
		case OpGenericStoreNamed:
			info.PC = n.PC
			if err := ignition.StoreNamed(ctx, host, vals[n.R0], n.Name, vals[n.R1], n.Strict, n.IC); err != nil {
				fail, at = err, n.Node
				goto thrown
			}

		case OpRequireObject:
			if vals[n.R0].IsNullish() {
				info.PC = n.PC
				fail, at = ignition.NotDestructurable(host, info, vals[n.R0]), n.Node
				goto thrown
			}
		case OpEnterTry:
			scr.Tries = append(scr.Tries, ignition.Handler{PC: n.Imm, Env: env})
		case OpLeaveTry:
			scr.Tries = scr.Tries[:len(scr.Tries)-1]
		case OpIterReg:
			vals[n.Reg] = it[n.Imm]
		case OpRuntime:
			if n.Slot == IterStep {
				if a, i := vals[n.R0].Arr(), vals[n.R1]; a != nil && i.Kind() == value.KindSmi {
					if i := int(i.Int()); i < len(a.Elements) && a.Elements[i].Kind() != value.KindHole && !vals[n.R2].Bool() {
						it[1], it[2] = value.Smi(int32(i)+1), value.FromBool(false)
						vals[n.Reg] = a.Elements[i]
						continue
					}
				}
			}
			info.PC = n.PC
			a := host.Regs(len(n.Args))
			for i, r := range n.Args {
				a[i] = vals[r]
			}
			v, err := ignition.RuntimeOp(ctx, host, info, env, args, a)
			if n.Slot != 0 {
				copy(it[:], a)
			}
			host.FreeRegs(a)
			if err != nil {
				fail, at = err, n.Node
				goto thrown
			}
			vals[n.Reg] = v

		case OpCall, OpCallMethod, OpConstruct:
			info.PC = n.PC
			var this value.Value
			callee, in := vals[n.R0], n.Args[1:]
			if n.Op == OpCallMethod {
				this, callee, in = callee, vals[n.R1], in[1:]
			}
			var v value.Value
			var err error
			a := host.Regs(len(in))
			for i, r := range in {
				a[i] = vals[r]
			}
			if f := callee.Fn(); f != nil && n.Op != OpConstruct {
				if f.Native != nil && f.Quick == nil {
					if g, to, list, ok := ignition.Passed(host, f, this, a); ok {
						if len(a) == 0 || len(list) != len(a)-1 || len(list) > 0 && &list[0] != &a[1] { // not in a
							host.FreeRegs(a)
							a = host.Regs(len(list))
							copy(a, list)
							list = a
						}
						f, callee, this = g, this, to
						if cba, ok := f.Bytecode.(*ignition.BytecodeArray); ok && cba.Top != nil && (!cba.Guarded || ignition.InternalFn(info.Fn)) && !f.IsClass && f.Realm == info.Fn.Realm {
							v, err = call(ctx, host, f, cba, this, list, false)
						} else {
							v, err = host.Call(ctx, callee, this, list)
						}
						host.FreeRegs(a)
						if err != nil {
							fail, at = err, n.Node
							goto thrown
						}
						vals[n.Reg] = v
						continue
					}
				} else if f.Quick != nil {
					if v, ok := f.Quick(this, a); ok {
						host.FreeRegs(a)
						vals[n.Reg] = v
						continue
					}
				} else if cba, ok := f.Bytecode.(*ignition.BytecodeArray); ok && cba.Top != nil && (!cba.Guarded || ignition.InternalFn(info.Fn)) && !f.IsClass && f.Realm == info.Fn.Realm {
					v, err := call(ctx, host, f, cba, this, a, false)
					host.FreeRegs(a)
					if err != nil {
						fail, at = err, n.Node
						goto thrown
					}
					vals[n.Reg] = v
					continue
				}
			}
			if f := callee.Fn(); f != nil && n.Op == OpConstruct && f.Fields == nil && !f.IsDerived && f.Realm == info.Fn.Realm {
				if cba, ok := f.Bytecode.(*ignition.BytecodeArray); ok && cba.Top != nil && (!cba.Guarded || ignition.InternalFn(info.Fn)) && f.IsCtor() {
					if o := ignition.NewThis(host, f); o != nil {
						this = value.FromObject(o)
						v, err = call(ctx, host, f, cba, this, a, true)
						host.FreeRegs(a)
						if err != nil {
							fail, at = err, n.Node
							goto thrown
						}
						if !v.IsObject() {
							v = this
							ignition.Constructed(f, v)
						}
						vals[n.Reg] = v
						continue
					}
				}
			}
			switch {
			case n.Op == OpConstruct && !callee.IsConstructor():
				err = ignition.CallError(host, info, callee, true)
			case n.Op == OpConstruct:
				v, err = host.Construct(ctx, callee, a, callee)
			case !callee.IsCallable():
				err = ignition.CallError(host, info, callee, false)
			default:
				v, err = host.Call(ctx, callee, this, a)
			}
			host.FreeRegs(a)
			if err != nil {
				fail, at = err, n.Node
				goto thrown
			}
			vals[n.Reg] = v

		case OpBranchIfTrue:
			if n.InRep == RepBool {
				taken = bools[n.R0]
			} else {
				taken = truthy(n, vals, i32, f64, bools)
			}
			goto branch
		case OpBranchIfNullish:
			taken = vals[n.R0].IsNullish()
			goto branch
		case OpBranchIfUndefined:
			taken = vals[n.R0].Kind() == value.KindUndefined
			goto branch
		case OpJump:
			taken = true
			goto branch
		case OpJumpLoop:
			if loops++; loops&0x3ff == 0 {
				if err := host.Check(ctx); err != nil {
					fail, at = err, n.Node
					goto thrown
				}
			}
			if g.Native != nil {
				n.T.move(vals, i32, f64, bools)
				b, i, pause := g.Native.Loop(ctx, g, n.T.Block, vals, i32, f64, bools)
				pc = b.Start + i
				if pause {
					if err := host.Check(ctx); err != nil {
						fail, at = err, code[pc].Node
						goto thrown
					}
				}
				continue
			}
			taken = true
			goto branch
		case OpReturn:
			return vals[n.R0], nil
		case OpThrow:
			info.PC = n.PC
			fail, at = ignition.ThrowOf(host, g.Bytecode, n.PC, vals[n.R0]), n.Node
			goto thrown
		case OpEnd:
			return value.Value{}, nil
		}
		continue

	branch:
		if taken {
			if n.R1 >= 0 {
				pc = int(n.R1)
				continue
			}
			n.T.move(vals, i32, f64, bools)
			pc = n.T.Block.Start
		} else {
			if n.R2 >= 0 {
				pc = int(n.R2)
				continue
			}
			n.F.move(vals, i32, f64, bools)
			pc = n.F.Block.Start
		}
		continue

	thrown:
		if je, ok := fail.(*ignition.JSException); ok {
			je.Locate(g.Bytecode, at.PC)
		}
		if len(scr.Tries) == 0 || at.Deopt == nil {
			return value.Value{}, fail
		}
		return catch(ctx, host, info, g, at, fail, append([]ignition.Handler(nil), scr.Tries...), it, vals, i32, f64, bools, args)
	}
}

// move fills the Phis of the target.
func (e *Edge) move(vals []value.Value, i32 []int32, f64 []float64, bools []bool) {
	for i := range e.Moves {
		switch m := &e.Moves[i]; m.Rep {
		case RepInt32:
			i32[m.Dst] = i32[m.Src]
		case RepFloat64:
			f64[m.Dst] = f64[m.Src]
		case RepBool:
			bools[m.Dst] = bools[m.Src]
		default:
			vals[m.Dst] = vals[m.Src]
		}
	}
}

// ExecAt runs g, which starts at a loop, for the frame that info.Entry
// describes. The error is ignition.Moved if the frame is to go on, with the state
// that is then in there.
func ExecAt(ctx context.Context, host ignition.Host, info *ignition.CallInfo, g *Graph) (value.Value, error) {
	vals := host.Regs(g.NumValRegs)
	pool := host.Frames()
	scr := pool.Scratch()
	v, err := exec(ctx, host, info, g, scr, vals, info.Entry.Args)
	pool.PutScratch(scr)
	host.FreeRegs(vals)
	return v, err
}

// call calls fn, whose code is cba, in its Turboshaft code. With ctor, it is for new.
func call(ctx context.Context, host ignition.Host, fn *value.Function, cba *ignition.BytecodeArray, this value.Value, args []value.Value, ctor bool) (value.Value, error) {
	if fn.Feedback == nil {
		fn.Feedback = cba.Feedback
	}
	fn.Feedback.InvocationCount++
	fn.CurrentTier = value.TierTurboshaft
	info, err := host.EnterCall(fn, this, args)
	if err != nil {
		return value.Value{}, err
	}
	if info.Ctor = ctor; ctor {
		info.NewTarget = value.FromFunc(fn)
	}
	g := cba.Top.(*Graph)
	vals := host.Regs(g.NumValRegs)
	pool := host.Frames()
	scr := pool.Scratch()
	v, err := exec(ctx, host, info, g, scr, vals, args)
	pool.PutScratch(scr)
	host.FreeRegs(vals)
	host.LeaveCall(info)
	return v, err
}

// deopt gives up on the optimized code: it continues in Ignition with the
// state that d describes.
func deopt(ctx context.Context, host ignition.Host, info *ignition.CallInfo, g *Graph, d *DeoptInfo, env *value.Env, vals []value.Value, i32 []int32, f64 []float64, bools []bool, args []value.Value, tries []ignition.Handler) (value.Value, error) {
	ignition.NoteDeopt(info.Fn, g, d.Reason)
	return resume(ctx, host, info, g, d, env, vals, i32, f64, bools, args, tries)
}

// bail makes a call in Ignition that the inlined body with n can't finish.
func bail(ctx context.Context, host ignition.Host, info *ignition.CallInfo, g *Graph, n *Node, env *value.Env, vals []value.Value, i32 []int32, f64 []float64, bools []bool, args []value.Value, tries []ignition.Handler) (value.Value, error) {
	ignition.NoteBail(info.Fn, g, n.CalleeTarget)
	return resume(ctx, host, info, g, n.Deopt, env, vals, i32, f64, bools, args, tries)
}

// shapeMiss is deopt for a property access that met v.
func shapeMiss(v value.Value, ctx context.Context, host ignition.Host, info *ignition.CallInfo, g *Graph, d *DeoptInfo, env *value.Env, vals []value.Value, i32 []int32, f64 []float64, bools []bool, args []value.Value, tries []ignition.Handler) (value.Value, error) {
	if d.Site == nil {
		return deopt(ctx, host, info, g, d, env, vals, i32, f64, bools, args, tries)
	}
	ignition.NoteShapeMiss(info.Fn, g, d.Reason, d.Site, v)
	return resume(ctx, host, info, g, d, env, vals, i32, f64, bools, args, tries)
}

// resume goes on in Ignition from the state that d describes.
func resume(ctx context.Context, host ignition.Host, info *ignition.CallInfo, g *Graph, d *DeoptInfo, env *value.Env, vals []value.Value, i32 []int32, f64 []float64, bools []bool, args []value.Value, tries []ignition.Handler) (value.Value, error) {
	acc, regs := state(host, g, d, vals, i32, f64, bools)
	info.PC = d.BytecodePC
	return goOn(ctx, host, info, ignition.FrameState{PC: d.BytecodePC, Acc: acc, Regs: regs, Args: args, Env: env, Handlers: append([]ignition.Handler(nil), tries...)})
}

// goOn is ignition.RunFromFrame, or leaves that to the frame that the code was
// entered from.
func goOn(ctx context.Context, host ignition.Host, info *ignition.CallInfo, st ignition.FrameState) (value.Value, error) {
	if info.Entry != nil {
		*info.Entry = st
		return value.Value{}, ignition.Moved
	}
	return ignition.RunFromFrame(ctx, host, info, st)
}

// catch runs the handler of the innermost try, and what follows it, in Ignition:
// node n has thrown err.
func catch(ctx context.Context, host ignition.Host, info *ignition.CallInfo, g *Graph, n *Node, err error, tries []ignition.Handler, it *[3]value.Value, vals []value.Value, i32 []int32, f64 []float64, bools []bool, args []value.Value) (value.Value, error) {
	v, ok := ignition.ToException(ctx, host, err)
	if !ok {
		return value.Value{}, err
	}
	if je, ok := err.(*ignition.JSException); ok {
		host.Frames().Catch(je)
	}
	_, regs := state(host, g, n.Deopt, vals, i32, f64, bools)
	if n.Op == OpRuntime && n.Slot != 0 {
		copy(regs[g.Bytecode.Code[n.PC].A:], it[:])
	}
	h := tries[len(tries)-1]
	return goOn(ctx, host, info, ignition.FrameState{PC: int(h.PC), Acc: v, Regs: regs, Args: args, Env: h.Env, Handlers: tries[:len(tries)-1]})
}

// state reads the accumulator and the registers that d describes.
func state(host ignition.Host, g *Graph, d *DeoptInfo, vals []value.Value, i32 []int32, f64 []float64, bools []bool) (value.Value, []value.Value) {
	made := map[int]value.Value{}
	var read func(id int) value.Value
	read = func(id int) value.Value {
		if id < 0 {
			return value.Value{}
		}
		for _, v := range d.Virtual {
			if v.Node == id {
				o, ok := made[id]
				if !ok {
					o = value.FromObject(value.NewObject(host.Shapes(), host.ObjectProto()))
					made[id] = o
					for i, k := range v.Keys {
						o.Obj().Set(k, read(v.Vals[i]))
					}
				}
				return o
			}
		}
		n := g.AllNodes[id]
		switch n.Op {
		case OpConstInt32:
			return value.Smi(n.Imm)
		case OpConstFloat64:
			return value.NumberValue(n.F64)
		case OpConstBool:
			return value.FromBool(n.Imm != 0)
		case OpConstTagged:
			return *n.ConstVal
		}
		switch n.Rep {
		case RepInt32:
			return value.Smi(i32[n.Reg])
		case RepFloat64:
			return value.NumberValue(f64[n.Reg])
		case RepBool:
			return value.FromBool(bools[n.Reg])
		default:
			return vals[n.Reg]
		}
	}
	regs := make([]value.Value, len(d.RegNodes))
	for i, id := range d.RegNodes {
		regs[i] = read(id)
	}
	return read(d.AccNode), regs
}

func gather(vals []value.Value, in []int32) []value.Value {
	l := make([]value.Value, len(in))
	for i, r := range in {
		l[i] = vals[r]
	}
	return l
}

// key is the second input of a keyed access.
func key(n *Ins, vals []value.Value, i32 []int32, f64 []float64, bools []bool) value.Value {
	switch n.InRep {
	case RepInt32:
		return value.Smi(i32[n.R1])
	case RepFloat64:
		return value.NumberValue(f64[n.R1])
	case RepBool:
		return value.FromBool(bools[n.R1])
	}
	return vals[n.R1]
}

// truthy is the first input as a condition.
func truthy(n *Ins, vals []value.Value, i32 []int32, f64 []float64, bools []bool) bool {
	switch n.InRep {
	case RepInt32:
		return i32[n.R0] != 0
	case RepFloat64:
		return f64[n.R0] != 0 && f64[n.R0] == f64[n.R0]
	case RepBool:
		return bools[n.R0]
	}
	return vals[n.R0].Truthy()
}
