package ignition

import "godeep/pkg/web/v8/value"

// RuntimeUse is what an instruction reads and writes, for the optimizing
// compilers, which call RuntimeOp for it.
type RuntimeUse struct {
	Regs   []int32 // registers read
	Acc    bool    // reads the accumulator, which comes after the registers
	SetAcc bool    // the result goes to the accumulator
	SetReg int32   // the register it goes to, or -1
	Iter   bool    // the first three registers are an iterator, which changes
}

// Runtime reports whether RuntimeOp knows ins, and what ins uses.
func Runtime(ins *Instruction) (RuntimeUse, bool) {
	u := RuntimeUse{SetReg: -1}
	switch ins.Op {
	case OpCreateArgs, OpLdaHome, OpLdaSelf, OpLdaNewTarget, OpTemplateObject:
		u.SetAcc = true
	case OpGetSuperCtor, OpToKey:
		u.Acc, u.SetAcc = true, true
	case OpCopyDataProps, OpSetFuncName, OpSetProtoLit, OpArrayPush, OpArraySpread:
		u.Regs, u.Acc = []int32{ins.A}, true
	case OpCopyDataPropsExcept:
		for i := int32(0); i < ins.B; i++ {
			u.Regs = append(u.Regs, ins.A+i)
		}
		u.Acc, u.SetAcc = true, true
	case OpDefineMethod, OpDefineKeyed:
		u.Regs, u.Acc = []int32{ins.A, ins.B}, true
	case OpCreateClass: // the constructor is the closure in the accumulator
		if ins.B >= 0 {
			u.Regs = []int32{ins.B}
		}
		u.Acc, u.SetReg = true, ins.C+1
	case OpSetClassFields:
		u.Regs, u.Acc = []int32{ins.A, ins.A + 1}, true
	case OpRunStatics, OpDefineField, OpDefinePrivateMethod:
		u.Regs, u.Acc = []int32{ins.A}, true
	case OpStaticBlock:
		u.Acc = true
	case OpAutoAccessor:
		u.Regs = []int32{ins.A, ins.B, ins.C}
	case OpNewPrivateName:
		u.SetAcc = true
	case OpDeleteNamedProperty, OpForInNext:
		u.Regs, u.SetAcc = []int32{ins.A}, true
	case OpDeleteKeyedProperty, OpDerivedReturn:
		u.Regs, u.Acc, u.SetAcc = []int32{ins.A}, true, true
	case OpGetSuper:
		u.Regs, u.Acc, u.SetAcc = []int32{ins.A, ins.B}, true, true
	case OpForInPrepare:
		u.Acc, u.SetReg = true, ins.A
	case OpCallAnyReceiverSpread, OpConstructSpread:
		u.Regs, u.SetAcc = []int32{ins.A, ins.B}, true
	case OpCallPropertySpread:
		u.Regs, u.SetAcc = []int32{ins.A, ins.B, ins.C}, true
	case OpSuperCall:
		for i := int32(0); i < 3+max(ins.B, -ins.B); i++ {
			u.Regs = append(u.Regs, ins.A+i)
		}
		u.SetAcc = true
	case OpInitFields:
		if ins.C == 1 {
			u.Regs, u.Acc = []int32{ins.A}, true
		} else {
			u.Regs, u.Acc, u.SetAcc = []int32{ins.B}, true, true
		}
	case OpGetIterator:
		u.Regs, u.Acc, u.Iter = []int32{ins.A, ins.A + 1, ins.A + 2}, true, true
	case OpIterStep, OpForOfStep, OpIterRest:
		u.Regs, u.SetAcc, u.Iter = []int32{ins.A, ins.A + 1, ins.A + 2}, true, true
	case OpIterClose, OpIterCloseQuiet:
		u.Regs, u.Iter = []int32{ins.A, ins.A + 1, ins.A + 2}, true
	default:
		return u, false
	}
	return u, true
}

// RuntimeOp executes the instruction at info.PC of a function that runs in
// optimized code. in holds what Runtime says that it reads. OpForInNext gives
// undefined at the end; OpForOfStep then has set the iterator's third register.
func RuntimeOp(ctx Ctx, h Host, info *CallInfo, env *value.Env, args, in []V) (v V, err error) {
	ba := info.Fn.Bytecode.(*BytecodeArray)
	ins := &ba.Code[info.PC]
	var acc V
	if len(in) > 0 {
		acc = in[len(in)-1]
	}
	// text is for the helpers that tell the source text of an error.
	text := func() *frame { return &frame{info: *info, ba: ba, env: env, args: args} }
	switch ins.Op {
	case OpCreateArgs:
		return text().arguments(h, ins.A), nil
	case OpLdaHome:
		if o := info.Fn.HomeObj; o != nil {
			v = o.Self()
		}
	case OpLdaSelf:
		v = value.FromFunc(info.Fn)
	case OpLdaNewTarget:
		v = info.NewTarget
	case OpTemplateObject:
		v = templateObject(h, ba.Templates[ins.A])
	case OpGetSuperCtor:
		return GetProto(ctx, h, acc)
	case OpToKey:
		switch acc.Kind() {
		case value.KindString, value.KindSmi:
		case value.KindSymbol:
			h.Shapes().Symbols[acc.Sym().Key] = acc.Sym()
		default:
			k, err := ToKey(ctx, h, acc)
			if err != nil {
				return V{}, err
			}
			return KeyValue(h, k), nil
		}
		return acc, nil
	case OpCopyDataProps:
		err = CopyData(ctx, h, in[0].Obj(), acc, nil)
	case OpCopyDataPropsExcept:
		return copyExcept(ctx, h, in[:len(in)-1], acc)
	case OpSetFuncName:
		setFuncName(h, acc, in[0], ins.B)
	case OpSetProtoLit:
		if acc.IsObject() || acc.Kind() == value.KindNull {
			in[0].Obj().Proto = acc.Object(h.Shapes())
		}
	case OpArrayPush:
		a := in[0].Arr()
		a.Elements = append(a.Elements, acc)
	case OpArraySpread:
		a := in[0].Arr()
		if acc.Kind() == value.KindArray && h.PlainArrayIteration(acc.Arr()) && acc.Arr().Dense() {
			a.Elements = append(a.Elements, acc.Arr().Elements...)
			break
		}
		a.Elements, err = text().spread(ctx, h, a.Elements, acc)
	case OpDefineMethod:
		err = defineMethod(ctx, h, in[0], in[1], acc, ins.C)
	case OpCreateClass:
		super := value.Hole()
		if ins.B >= 0 {
			super = in[0]
		}
		_, v, err = text().createClass(ctx, h, acc.Fn(), super)
	case OpSetClassFields:
		acc.Fn().HomeObj = in[1].Obj()
		in[0].Fn().Fields = acc.Fn()
	case OpRunStatics:
		acc.Fn().HomeObj = in[0].Fn().Own(h.Shapes())
		_, err = h.Call(ctx, acc, in[0], nil)
	case OpStaticBlock:
		acc.Fn().HomeObj = info.Fn.HomeObj
		_, err = h.Call(ctx, acc, info.This, nil)
	case OpDefineField:
		err = defineField(ctx, h, info.This, in[0], acc, ins.B == 1)
	case OpDefinePrivateMethod:
		err = definePrivateMethod(ctx, h, info.Fn.HomeObj, info.This, in[0].Sym(), acc, ins.B)
	case OpAutoAccessor:
		err = autoAccessor(ctx, h, in[0], in[1], in[2].Sym())
	case OpNewPrivateName:
		v = newPrivateName(h, ba, ins)
	case OpDefineKeyed:
		var k string
		if k, err = ToKey(ctx, h, in[1]); err == nil {
			in[0].Obj().Define(k, acc, value.DefaultFlags)
		}
	case OpDeleteNamedProperty:
		return deleteProp(ctx, h, in[0], ba.Names[ins.B], ins.C == 1)
	case OpDeleteKeyedProperty:
		return deleteKeyed(ctx, h, in[0], acc, ins.C == 1)
	case OpGetSuper:
		return getSuper(ctx, h, in[0], acc, in[1])
	case OpForInPrepare:
		o, err := forInPrepare(ctx, h, acc)
		if err != nil {
			return V{}, err
		}
		return value.FromObject(o), nil
	case OpForInNext:
		k, ok, err := forInNext(ctx, h, in[0].Obj().Data.(*forIn))
		if !ok {
			k = V{}
		}
		return k, err
	case OpGetIterator:
		in[2] = value.FromBool(false)
		if acc.Kind() == value.KindArray && ins.B == 0 && h.PlainArrayIteration(acc.Arr()) {
			in[0], in[1] = acc, value.Smi(0)
			break
		}
		in[0], in[1], err = text().iterator(ctx, h, acc)
	case OpIterStep, OpForOfStep:
		if ins.C == 1 && in[1].Kind() != value.KindSmi {
			return V{}, iterSkip(ctx, h, in)
		}
		v, _, err = iterStep(ctx, h, in)
	case OpIterRest:
		return iterRest(ctx, h, in)
	case OpIterClose, OpIterCloseQuiet:
		err = iterEnd(ctx, h, in, ins.Op == OpIterCloseQuiet)
	case OpCallAnyReceiverSpread:
		if !in[0].IsCallable() {
			return V{}, text().notCallable(h, in[0])
		}
		return h.Call(ctx, in[0], V{}, in[1].Arr().Elements)
	case OpCallPropertySpread:
		if !in[1].IsCallable() {
			return V{}, text().notCallable(h, in[1])
		}
		return h.Call(ctx, in[1], in[0], in[2].Arr().Elements)
	case OpConstructSpread:
		if !in[0].IsConstructor() {
			return V{}, text().notConstructor(h, in[0])
		}
		return h.Construct(ctx, in[0], in[1].Arr().Elements, in[0])
	case OpSuperCall:
		a := in[3:]
		if ins.B < 0 {
			a = a[0].Arr().Elements
		}
		return superConstruct(ctx, h, in[1], in[0].Fn(), a, in[2])
	case OpInitFields:
		if ins.C == 1 {
			return V{}, InitFields(ctx, h, in[0].Fn(), acc)
		}
		if acc.Kind() != value.KindHole {
			return V{}, Throw(h, "ReferenceError", "Super constructor may only be called once")
		}
		return in[0], nil
	case OpDerivedReturn:
		switch {
		case in[0].IsObject():
			return in[0], nil
		case in[0].Kind() != value.KindUndefined:
			return V{}, badDerivedReturn(h, info, false)
		case acc.Kind() == value.KindHole:
			return V{}, badDerivedReturn(h, info, true)
		}
		return acc, nil
	}
	return v, err
}

// newPrivateName makes the name for one evaluation of a class.
func newPrivateName(h Host, ba *BytecodeArray, ins *Instruction) V {
	s := h.Shapes().NewPrivateKey(ba.Names[ins.A], ba.src != nil && ba.src.Internal)
	switch ins.B {
	case 1:
		s.Brand = "an instance of class " + ba.Names[ins.C]
	case 2:
		s.Brand = "class " + ba.Names[ins.C]
	}
	return value.FromSymbol(s)
}

// NotDestructurable is the error of the OpRequireObject at info.PC.
func NotDestructurable(h Host, info *CallInfo, v V) error {
	ba := info.Fn.Bytecode.(*BytecodeArray)
	f := &frame{info: *info, ba: ba}
	return f.notDestructurable(h, v, &ba.Code[info.PC])
}

// copyExcept makes an object of the properties of v but those named by keys.
func copyExcept(ctx Ctx, h Host, keys []V, v V) (V, error) {
	except := make(map[string]bool, len(keys))
	for _, k := range keys {
		s, _ := ToKey(ctx, h, k)
		except[s] = true
	}
	o := value.NewObject(h.Shapes(), h.ObjectProto())
	err := CopyData(ctx, h, o, v, except)
	return value.FromObject(o), err
}
