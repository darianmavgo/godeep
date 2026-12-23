package value

import (
	"math"
	"math/big"
	"testing"
)

// Numbers share their bits with the kinds of all other values, so each has to
// come back as it went in.
func TestValueRoundTrip(t *testing.T) {
	for _, f := range []float64{0, math.Copysign(0, -1), 1.5, -1.5, math.MaxFloat64, -math.MaxFloat64, math.SmallestNonzeroFloat64, math.Inf(1), math.Inf(-1)} {
		if v := FromNumber(f); v.Kind() != KindNumber || math.Float64bits(v.Num()) != math.Float64bits(f) {
			t.Errorf("%v became %v of kind %v", f, v.Num(), v.Kind())
		}
	}
	for _, b := range []uint64{0x7ff8000000000000, 0x7ff0000000000001, 0xfff8000000000000, 0xffffffffffffffff} {
		if v := FromNumber(math.Float64frombits(b)); v.Kind() != KindNumber || v.Num() == v.Num() {
			t.Errorf("NaN %x became %v of kind %v", b, v.Num(), v.Kind())
		}
	}
	for _, n := range []int32{0, 1, -1, math.MaxInt32, math.MinInt32} {
		if v := Smi(n); v.Kind() != KindSmi || v.Int() != n || v.Bool() {
			t.Errorf("%d became %d of kind %v", n, v.Int(), v.Kind())
		}
	}
	for _, s := range []string{"", "a", "\x7f", "é", "ab", "日本"} {
		if v := FromString(s); v.Kind() != KindString || v.Str() != s || v.StrLen() != UTF16Len(s) || v.StrASCII() != IsASCII(s) {
			t.Errorf("%q became %q of kind %v, length %d", s, v.Str(), v.Kind(), v.StrLen())
		}
	}
	o, a, f, y, c := &Object{}, &Array{}, &Function{}, &Symbol{}, &Accessor{}
	for _, x := range []struct {
		v    Value
		kind Kind
		ok   bool
	}{
		{Value{}, KindUndefined, true}, {Null(), KindNull, true}, {Hole(), KindHole, true},
		{FromBool(true), KindBool, FromBool(true).Bool()}, {FromBool(false), KindBool, !FromBool(false).Bool()},
		{FromObject(o), KindObject, FromObject(o).Obj() == o}, {FromArray(a), KindArray, FromArray(a).Arr() == a},
		{FromFunc(f), KindFunction, FromFunc(f).Fn() == f}, {FromSymbol(y), KindSymbol, FromSymbol(y).Sym() == y},
		{FromAccessor(c), KindAccessor, FromAccessor(c).Acc() == c}, {FromObject(nil), KindObject, FromObject(nil).Obj() == nil},
		{FromBigInt(big.NewInt(7)), KindBigInt, FromBigInt(big.NewInt(7)).Big().Int64() == 7},
		{Ref(&Value{}), KindRef, Ref(&Value{}).Deref() == Value{}},
	} {
		if x.v.Kind() != x.kind || !x.ok || x.v.Kind() != KindString && x.v.Str() != "" || x.kind != KindArray && x.v.Arr() != nil {
			t.Errorf("a value of kind %v has kind %v, right contents: %v", x.kind, x.v.Kind(), x.ok)
		}
	}
}
