package js

import (
	"context"
	_ "embed"
	"strconv"
	"strings"
	"sync"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

//go:embed fields.txt
var fieldsText string

type classField struct {
	name string
	key  string // where an object has it
	set  bool   // a page can set it
	fn   int    // the number of arguments of a function, -1 for a value
}

var classFields = sync.OnceValue(func() map[string][]classField {
	m := map[string][]classField{}
	for s := range strings.Lines(fieldsText) {
		w := strings.Fields(s)
		if len(w) == 0 || w[0] == "#" {
			continue
		}
		for _, name := range w[1:] {
			f := classField{fn: -1}
			f.name, f.set = strings.CutSuffix(name, "=")
			if n, args, ok := strings.Cut(name, "()"); ok {
				f.name = n
				f.fn, _ = strconv.Atoi(args)
			}
			f.key = fieldKey(f.name)
			m[w[0]] = append(m[w[0]], f)
		}
	}
	return m
})

// fieldKey is the key of a hidden property, which nothing lists.
func fieldKey(name string) string { return value.HiddenPrefix + "field:" + name }

// initFields gives the prelude three functions for objects that are of a class:
//
//	__fields() gives the classes their attributes (fields.txt);
//	__only(o, "Class") makes o, the only one of its class, one: its functions
//	and getters become the class's;
//	__as("Class", o) makes o one of many.
func (r *Runtime) initFields() {
	host := func(name string, f func(a []value.Value) value.Value) {
		r.v8iso.RegisterHostFunc(name, func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) { return f(a), nil })
	}
	host("__fields", func([]value.Value) value.Value {
		for class, l := range classFields() {
			if p := r.protoOf(class); p != nil {
				r.addFields(p, l)
			}
		}
		if r.dom != nil {
			r.dom.quicken()
		}
		return value.Undefined()
	})
	host("__only", func(a []value.Value) value.Value {
		if len(a) > 1 && a[0].Kind() == value.KindObject {
			if p := r.protoOf(a[1].ToString()); p != nil {
				r.become(a[0].Obj(), p, true)
			}
		}
		return arg(a, 0)
	})
	host("__mask", func(a []value.Value) value.Value { // for document.all: typeof gives "undefined"
		if v := arg(a, 0); v.Kind() == value.KindObject && v.Obj().ProxyData() != nil {
			v.Obj().ProxyData().Masked = true
		}
		return arg(a, 0)
	})
	host("__as", func(a []value.Value) value.Value {
		if len(a) > 1 && a[1].Kind() == value.KindObject {
			if p := r.protoOf(a[0].ToString()); p != nil {
				r.become(a[1].Obj(), p, false)
			}
		}
		return arg(a, 1)
	})
}

func (r *Runtime) protoOf(class string) *value.Object {
	c, _ := r.v8iso.Global().Peek(class)
	if c.Kind() != value.KindFunction {
		return nil
	}
	p, _ := r.v8iso.Own(c.Fn()).Peek("prototype")
	if p.Kind() != value.KindObject {
		return nil
	}
	return p.Obj()
}

func (r *Runtime) addFields(p *value.Object, l []classField) {
	illegal := func() error { return ignition.Throw(r.v8iso, "TypeError", "Illegal invocation") }
	held := func(this value.Value, key string) (value.Value, bool) {
		if this.Kind() != value.KindObject || this.Obj().Shape == nil {
			return value.Undefined(), false
		}
		return this.Obj().Get(key)
	}
	for _, f := range l {
		if p.HasOwn(f.name) {
			continue
		}
		if f.fn >= 0 {
			p.Define(f.name, r.v8iso.NewFunction(f.name, f.fn, func(ctx context.Context, this value.Value, a []value.Value) (value.Value, error) {
				fn, ok := held(this, f.key)
				if !ok {
					return value.Undefined(), illegal()
				}
				return r.v8iso.Call(ctx, fn, this, a)
			}), value.DefaultFlags)
			continue
		}
		a := &value.Accessor{Own: f.key, Get: r.v8iso.NewFunction("get "+f.name, 0, func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
			v, ok := held(this, f.key)
			if !ok {
				return value.Undefined(), illegal()
			}
			return v, nil
		})}
		if f.set {
			on := strings.HasPrefix(f.name, "on")
			a.Set = r.v8iso.NewFunction("set "+f.name, 1, func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
				v, old := arg(args, 0), value.Undefined()
				if !r.v8iso.FromHost() {
					var ok bool
					if old, ok = held(this, f.key); !ok {
						return value.Undefined(), illegal()
					}
				} else if this.Kind() != value.KindObject {
					return value.Undefined(), nil
				}
				if on && !v.IsObject() {
					v = value.Null()
				}
				switch {
				case v.Kind() == old.Kind(), v.Kind() == value.KindSmi && old.Kind() == value.KindNumber, v.Kind() == value.KindNumber && old.Kind() == value.KindSmi:
				case old.Kind() == value.KindString:
					s, err := ignition.ToStr(ctx, r.v8iso, v)
					if err != nil {
						return value.Undefined(), err
					}
					v = value.FromString(s)
				case old.Kind() == value.KindBool:
					v = value.FromBool(v.Truthy())
				case old.Kind() == value.KindSmi || old.Kind() == value.KindNumber:
					n, err := ignition.ToNumber(ctx, r.v8iso, v)
					if err != nil {
						return value.Undefined(), err
					}
					v = value.FromNumber(n)
				}
				this.Obj().Define(f.key, v, value.HiddenFlags)
				return value.Undefined(), nil
			})
		}
		p.Define(f.name, value.FromAccessor(a), value.Enumerable|value.Configurable|value.AccessorProp)
	}
}

// become makes o an object of the class of p. What it has itself goes where the
// class has it: values under the keys of its fields, and if it's the only one its
// functions and getters to the class.
func (r *Runtime) become(o, p *value.Object, only bool) {
	for _, k := range o.OwnKeys(true) {
		if value.IsSymbolKey(k) {
			continue
		}
		v, a := o.Peek(k)
		switch {
		case only && a != nil:
			if _, has := p.Peek(k); !p.HasOwn(k) || has != nil && has.Own != "" {
				p.Define(k, value.FromAccessor(a), value.Enumerable|value.Configurable|value.AccessorProp)
			}
		case only && v.IsCallable() && !strings.HasPrefix(k, "on"):
			if !p.HasOwn(k) {
				p.Define(k, v, value.DefaultFlags)
			}
		case a == nil && hasField(p, k):
			o.Define(fieldKey(k), v, value.HiddenFlags)
		default:
			continue
		}
		o.Delete(k)
	}
	o.Proto = p
	o.Moved()
}

// hasField reports whether the class of p has the field k.
func hasField(p *value.Object, k string) bool {
	for ; p != nil && p.Shape != nil; p = p.Proto {
		if _, a := p.Peek(k); a != nil {
			return a.Own != ""
		} else if p.HasOwn(k) {
			return true
		}
	}
	return false
}

func arg(a []value.Value, i int) value.Value {
	if i < len(a) {
		return a[i]
	}
	return value.Undefined()
}
