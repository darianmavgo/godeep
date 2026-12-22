package v8

import (
	"context"
	"math"
	"math/big"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

func (iso *Isolate) toBigInt(v value.Value) (*big.Int, error) {
	switch v.Kind {
	case value.KindBigInt:
		if v.Big == nil {
			return new(big.Int), nil
		}
		return new(big.Int).Set(v.Big), nil
	case value.KindBool:
		if v.Bool {
			return big.NewInt(1), nil
		}
		return big.NewInt(0), nil
	case value.KindString:
		bi, ok := value.ParseBigIntString(v.Str)
		if !ok {
			return nil, &ignition.JSException{Val: iso.MakeError("SyntaxError", "Cannot convert "+v.Str+" to a BigInt")}
		}
		return bi, nil
	case value.KindSmi:
		return big.NewInt(int64(v.Int)), nil
	case value.KindNumber:
		if math.IsNaN(v.Num) || math.IsInf(v.Num, 0) || math.Trunc(v.Num) != v.Num {
			return nil, &ignition.JSException{Val: iso.MakeError("RangeError", "The number cannot be converted to a BigInt because it is not an integer")}
		}
		bf := new(big.Float).SetPrec(256).SetFloat64(v.Num)
		bi, _ := bf.Int(nil)
		return bi, nil
	default:
		return nil, &ignition.JSException{Val: iso.MakeError("TypeError", "Cannot convert "+v.ToString()+" to a BigInt")}
	}
}

func (iso *Isolate) installBigInt() {
	bp := iso.bigIntProto
	if symTag := iso.wellKnownSym["toStringTag"]; symTag != nil {
		bp.Set(symTag.Key, value.FromString("BigInt"))
	}
	bp.Set("toString", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindBigInt {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "BigInt.prototype.toString requires that 'this' be a BigInt")}
		}
		radix := 10
		if len(args) > 0 && args[0].Kind != value.KindUndefined {
			radix = int(args[0].ToInt32())
			if radix < 2 || radix > 36 {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("RangeError", "toString() radix argument must be between 2 and 36")}
			}
		}
		b := this.Big
		if b == nil {
			b = new(big.Int)
		}
		return value.FromString(b.Text(radix)), nil
	}))
	bp.Set("valueOf", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		if this.Kind != value.KindBigInt {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "BigInt.prototype.valueOf requires that 'this' be a BigInt")}
		}
		return this, nil
	}))
	bp.Set("toLocaleString", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		if this.Kind != value.KindBigInt {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "BigInt.prototype.toLocaleString requires that 'this' be a BigInt")}
		}
		return value.FromString(this.ToString()), nil
	}))

	// BigInt is callable as a conversion function, NOT constructible with `new`.
	bigFn := &value.Function{
		Name:  "BigInt",
		Proto: bp,
		Props: value.NewObject(iso.shapes, iso.funcProto),
		Native: func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
			// When invoked via `new BigInt(...)`, `this` is a freshly constructed Object with Proto == bp.
			if this.Kind == value.KindObject && this.Obj != nil && this.Obj.Proto == bp {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "BigInt is not a constructor")}
			}
			var arg value.Value
			if len(args) > 0 {
				arg = args[0]
			} else {
				arg = value.Undefined()
			}
			bi, err := iso.toBigInt(arg)
			if err != nil {
				return value.Undefined(), err
			}
			return value.FromBigInt(bi), nil
		},
	}
	bp.DefineProperty("constructor", value.PropDesc{
		HasValue: true, Value: value.FromFunc(bigFn),
		Writable: true, Enumerable: false, Configurable: true,
	})

	bigFn.Props.Set("asUintN", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 2 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "BigInt.asUintN requires 2 arguments")}
		}
		bits := int(args[0].ToInt32())
		if bits < 0 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("RangeError", "Invalid value: not (convertible to) a safe integer")}
		}
		bi, err := iso.toBigInt(args[1])
		if err != nil {
			return value.Undefined(), err
		}
		if bits == 0 {
			return value.FromBigInt(new(big.Int)), nil
		}
		mod := new(big.Int).Lsh(big.NewInt(1), uint(bits))
		res := new(big.Int).Mod(bi, mod)
		return value.FromBigInt(res), nil
	}))

	bigFn.Props.Set("asIntN", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) < 2 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "BigInt.asIntN requires 2 arguments")}
		}
		bits := int(args[0].ToInt32())
		if bits < 0 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("RangeError", "Invalid value: not (convertible to) a safe integer")}
		}
		bi, err := iso.toBigInt(args[1])
		if err != nil {
			return value.Undefined(), err
		}
		if bits == 0 {
			return value.FromBigInt(new(big.Int)), nil
		}
		mod := new(big.Int).Lsh(big.NewInt(1), uint(bits))
		half := new(big.Int).Lsh(big.NewInt(1), uint(bits-1))
		res := new(big.Int).Mod(bi, mod)
		if res.Cmp(half) >= 0 {
			res.Sub(res, mod)
		}
		return value.FromBigInt(res), nil
	}))

	iso.global.Set("BigInt", value.FromFunc(bigFn))
}
