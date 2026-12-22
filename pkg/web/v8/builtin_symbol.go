package v8

import (
	"context"
	"fmt"

	"godeep/pkg/web/v8/value"
)

func (iso *Isolate) newSymbol(desc string) *value.Symbol {
	iso.nextSymID++
	id := iso.nextSymID
	sym := &value.Symbol{
		ID:   id,
		Desc: desc,
		Key:  fmt.Sprintf("%s%d", value.SymbolKeyPrefix, id),
	}
	iso.shapes.Symbols[sym.Key] = sym
	return sym
}

// WellKnownSymbol returns a well-known ECMAScript Symbol by short name
// (e.g. "iterator", "toStringTag", "hasInstance", "species", "toPrimitive").
func (iso *Isolate) WellKnownSymbol(name string) *value.Symbol {
	return iso.wellKnownSym[name]
}

func (iso *Isolate) installSymbol() {
	iso.symProto.Set("toString", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		if this.Kind == value.KindSymbol && this.Sym != nil {
			return value.FromString(this.Sym.String()), nil
		}
		return value.FromString("Symbol()"), nil
	}))
	iso.symProto.Set("valueOf", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		return this, nil
	}))

	symCtor := iso.newNativeCtor("Symbol", iso.symProto, func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		desc := ""
		if len(args) > 0 && args[0].Kind != value.KindUndefined {
			desc = args[0].ToString()
		}
		return value.FromSymbol(iso.newSymbol(desc)), nil
	})

	wellKnown := []string{
		"iterator",
		"asyncIterator",
		"toStringTag",
		"hasInstance",
		"species",
		"toPrimitive",
		"match",
		"matchAll",
		"replace",
		"search",
		"split",
		"unscopables",
		"isConcatSpreadable",
	}
	for _, name := range wellKnown {
		sym := iso.newSymbol("Symbol." + name)
		iso.wellKnownSym[name] = sym
		symCtor.Props.Set(name, value.FromSymbol(sym))
	}

	symCtor.Props.Set("for", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		key := "undefined"
		if len(args) > 0 {
			key = args[0].ToString()
		}
		if s, ok := iso.globalSymFor[key]; ok {
			return value.FromSymbol(s), nil
		}
		s := iso.newSymbol(key)
		iso.globalSymFor[key] = s
		return value.FromSymbol(s), nil
	}))

	symCtor.Props.Set("keyFor", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 || args[0].Kind != value.KindSymbol || args[0].Sym == nil {
			return value.Undefined(), nil
		}
		for k, s := range iso.globalSymFor {
			if s == args[0].Sym {
				return value.FromString(k), nil
			}
		}
		return value.Undefined(), nil
	}))

	iso.global.Set("Symbol", value.FromFunc(symCtor))
}
