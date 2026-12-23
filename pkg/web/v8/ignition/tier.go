package ignition

import "godeep/pkg/web/v8/value"

// What the optimizing tiers call for the operations they do not specialize.

// CallError is the TypeError for calling, or constructing, v at info.PC.
func CallError(h Host, info *CallInfo, v V, construct bool) error {
	f := &frame{info: *info, ba: info.Fn.Bytecode.(*BytecodeArray)}
	if construct {
		return f.notConstructor(h, v)
	}
	return f.notCallable(h, v)
}

// This is the value of this in info's function.
func This(h Host, info *CallInfo) V {
	if !info.This.IsObject() && !info.Fn.Bytecode.(*BytecodeArray).Strict {
		info.This = CoerceThis(h, info.This)
	}
	return info.This
}

// HoleError is the ReferenceError for reading name before initialization.
func HoleError(h Host, name string) error { return throwName(h, name) }

// UnaryOp runs one of the instructions that map the accumulator to a value.
func UnaryOp(ctx Ctx, h Host, op Opcode, v V) (V, error) {
	switch op {
	case OpInc, OpDec:
		return IncDec(ctx, h, v, op == OpInc, nil)
	case OpNegate:
		return Negate(ctx, h, v)
	case OpBitwiseNot:
		return BitNot(ctx, h, v)
	case OpToNumber:
		if v.IsNumeric() {
			return v, nil
		}
		n, err := ToNumber(ctx, h, v)
		return value.NumberValue(n), err
	case OpToNumeric:
		return ToNumeric(ctx, h, v)
	case OpToString:
		if v.Kind() == value.KindString {
			return v, nil
		}
		s, err := ToStr(ctx, h, v)
		return value.FromString(s), err
	}
	return typeOf(v), nil
}

// TestOp runs one of the comparing instructions.
func TestOp(ctx Ctx, h Host, op Opcode, l, r V) (bool, error) {
	switch op {
	case OpTestEqualStrict:
		return value.StrictEqual(l, r), nil
	case OpTestEqual:
		return Looser(ctx, h, l, r)
	case OpTestIn:
		v, err := testIn(ctx, h, l, r)
		return v.Bool(), err
	case OpTestInstanceOf:
		return InstanceOf(ctx, h, l, r)
	}
	return Compare(ctx, h, op, l, r)
}

// GetPrivate reads v.#x.
func GetPrivate(ctx Ctx, h Host, v, name V) (V, error) { return getPrivate(ctx, h, v, name.Sym()) }

// SetPrivate writes v.#x.
func SetPrivate(ctx Ctx, h Host, v, name, x V) error { return setPrivate(ctx, h, v, name.Sym(), x) }
