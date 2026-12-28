package v8

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"weak"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
	"time"
)

// What developer tools see of values and scripts, as V8's inspector has it
// (src/inspector/value-mirror.cc and src/runtime/runtime-debug.cc).

// Inspector looks into the values of an Isolate.
type Inspector struct {
	*Isolate
	// Client, if set, knows the objects of the host: their subtype, "" for others,
	// and their description, "" for the usual one.
	Client func(in *Inspector, v V) (subtype, description string)
	// Named, if set, are the properties that v has of its own by what it is to the host,
	// such as the CSS properties of a style, without their values. Scripts here find
	// them in a prototype.
	Named func(in *Inspector, v V) []Property
	// Members, if set, are the names in the prototype of an interface of the host, in
	// the order in which they are listed, or nil.
	Members func(class string) []string

	describing []*value.Object
	at         *DebugFrame // where Pure looks for variables first, or nil
}

// Hidden is the Data of the objects that stand for something in a script that is
// no value: a scope, or an entry of a Map. Kind is as in "internal#scope".
type Hidden struct {
	Kind string
	Text string
	Of   V // the object that has the properties, if it isn't the one with the Hidden
}

// Location is a place in a script, from 0.
type Location struct{ Script, Line, Column int }

// Inner is one of the properties that scripts can't see, such as [[Prototype]].
type Inner struct {
	Name  string
	Value V
	At    *Location // instead of Value
}

// Property is one that scripts can see, or a private one.
type Property struct {
	Name   string
	Symbol V // undefined unless it has one for a name

	HasValue, HasGet, HasSet           bool
	Value, Get, Set                    V
	Writable, Configurable, Enumerable bool
	Own, Index                         bool
	Synthetic                          bool // Value is what a getter of the host said
	Unavailable                        bool // a variable that has no value yet
	Err                                error
}

// PropertiesOf is which properties are wanted.
type PropertiesOf struct {
	Most       int  // of the elements of an array, 0 for all
	Own        bool // not those of prototypes
	Accessors  bool // no others
	NotIndexed bool
}

// ClassName is the name of v's constructor.
func (in *Inspector) ClassName(v V) string {
	switch v.Kind() {
	case value.KindArray, value.KindFunction, value.KindObject:
	default:
		return ""
	}
	o := v.Object(in.shapes)
	if p := o.ProxyData(); p != nil && p.Host {
		at, err := ignition.GetProto(in.curCtx(), in.Isolate, v)
		if err != nil || !at.IsObject() {
			return "Object"
		}
		o = at.Object(in.shapes)
	} else if p != nil {
		if p.Far != nil {
			if home, x := in.home(v); home != nil {
				return home.ClassName(x)
			}
			return "Object"
		}
		if v.IsCallable() {
			return "Function"
		}
		return "Object"
	}
	if s, ok := o.Data.(wasmNames); ok {
		return string(s)
	}
	if h, ok := o.Data.(*Hidden); ok && (h.Kind == "scopeList" || h.Kind == "privateMethodList") {
		return "Array"
	}
	if n, ok := o.Data.(*value.Namespace); ok && n != nil {
		if n.Deferred {
			return "Deferred Module"
		}
		return "Module"
	}
	if o.IsArguments {
		return "Arguments"
	}
	if g, ok := o.Data.(*ignition.Generator); ok && g.Function() != nil { // its function made it
		n := g.Function().Name
		if d := value.FromFunc(g.Function()).Object(in.shapes).GetOwnDescriptor("name"); d != nil && d.Value.Kind() == value.KindString {
			n = d.Value.Str()
		}
		if n != "" {
			return n
		}
	}
	// The constructor that made it, though scripts may have changed the property since. One
	// of its own tells nothing: that of a prototype is what makes others.
	tag := func(p *value.Object) string {
		if d := p.GetOwnDescriptor(value.SymToStringTag.Key); d != nil && d.Value.Kind() == value.KindString {
			return d.Value.Str()
		}
		return ""
	}
	proto := false
	if d := o.GetOwnDescriptor("constructor"); d != nil && d.Value.Kind() == value.KindFunction {
		at := d.Value.Object(in.shapes).GetOwnDescriptor("prototype")
		proto = at != nil && at.Value.IsObject() && at.Value.Object(in.shapes) == o
	}
	if proto && v.Kind() == value.KindArray {
		return "Array" // that of all arrays is one
	}
	if d, ok := o.Data.(*V); ok && proto {
		switch d.Kind() {
		case value.KindString:
			return "String"
		case value.KindBool:
			return "Boolean"
		case value.KindSmi, value.KindNumber:
			return "Number"
		}
	}
	for p := o; p != nil && p.ProxyData() == nil; p = p.Proto {
		if t := tag(p); proto && t != "" {
			return t
		}
		if d := p.GetOwnDescriptor("constructor"); p != o && d != nil && d.Value.Kind() == value.KindFunction {
			// A class of the host may have another name in its script than for pages.
			if b, ok := d.Value.Fn().Bytecode.(*ignition.BytecodeArray); ok && b.Src() != nil && b.Src().Internal {
				if t := tag(p); t != "" {
					return t
				}
			}
			if n := d.Value.Fn().Name; n != "" {
				return n
			}
		}
		if t := tag(p); t != "" {
			return t
		}
	}
	switch {
	case v.Kind() == value.KindArray:
		return "Array"
	case v.Kind() == value.KindFunction:
		return "Function"
	}
	return "Object"
}

// Describe is the subtype and the description of an object that is no function.
func (in *Inspector) Describe(ctx Ctx, v V) (subtype, text string) {
	if v.Kind() == value.KindNull {
		return "null", "null"
	}
	if home, x := in.home(v); home != nil {
		return home.Describe(ctx, x)
	}
	o := v.Object(in.shapes)
	if in.Client != nil {
		if sub, text := in.Client(in, v); sub != "" {
			switch {
			case text != "":
			case sub == "error":
				text = in.errorText(ctx, v)
			case sub == "array":
				if n, err := ignition.GetV(ctx, in.Isolate, v, "length"); err == nil && n.Kind() == value.KindSmi {
					return sub, in.counted(v, int(n.ToNumber()))
				}
				sub, text = "", in.ClassName(v)
			default:
				sub, text = "", in.ClassName(v)
			}
			return sub, text
		}
	}
	if v.Kind() == value.KindArray {
		return "array", in.counted(v, v.Arr().Len())
	}
	if p := o.ProxyData(); p != nil && !p.Host {
		if p.Target.IsObject() {
			return "proxy", "Proxy(" + in.ClassName(p.Target) + ")"
		}
		return "proxy", "Proxy"
	}
	if o.IsError {
		return "error", in.errorText(ctx, v)
	}
	switch d := o.Data.(type) {
	case *value.Namespace:
		if d.Deferred {
			return "deferredmodule", in.ClassName(v)
		}
	case *value.JSRegExp:
		return "regexp", "/" + d.Pattern + "/" + FlagsInOrder(d.Flags)
	case *value.JSDate:
		return "date", in.asText(ctx, "Date", v)
	case *value.JSPromise:
		return "promise", in.ClassName(v)
	case *value.JSMap:
		return "map", in.counted(v, d.Len())
	case *value.JSSet:
		return "set", in.counted(v, (*value.JSMap)(d).Len())
	case *value.JSWeakMap:
		return "weakmap", in.ClassName(v)
	case *value.JSWeakSet:
		return "weakset", in.ClassName(v)
	case *collIter:
		return "iterator", in.ClassName(v)
	case *ignition.Generator:
		return "generator", in.ClassName(v)
	case *value.JSTypedArray:
		return "typedarray", in.counted(v, d.Len())
	case *value.JSArrayBuffer:
		return "arraybuffer", in.counted(v, len(d.Data))
	case *value.JSDataView:
		n, _ := d.Bounds()
		return "dataview", in.counted(v, n)
	case *wasmMemory:
		n := 0
		if b, err := ignition.GetV(ctx, in.Isolate, v, "buffer"); err == nil && b.Kind() == value.KindObject && b.Obj().ArrayBufferData() != nil {
			n = len(b.Obj().ArrayBufferData().Data) / 65536
		}
		return "webassemblymemory", in.counted(v, n)
	case *Hidden:
		switch d.Kind {
		case "scopeList", "privateMethodList":
			n, _ := o.Get("length")
			return "internal#" + d.Kind, d.Text + "[" + n.ToString() + "]"
		case "entry":
			return "internal#entry", in.entryText(ctx, o)
		case "wasmvalue":
			return d.Kind, d.Text
		}
		return "internal#" + d.Kind, d.Text
	}
	if n, ok := in.ArrayLike(v); ok {
		return "array", in.counted(v, n)
	}
	return "", in.ClassName(v)
}

// home is an Inspector of the page of v, and v as that has it, if v is of another page.
func (in *Inspector) home(v V) (*Inspector, V) {
	if !IsFar(v) {
		return nil, v
	}
	iso, x := in.ForHome(v, v)
	if iso == nil || IsFar(x) {
		return nil, v
	}
	return &Inspector{Isolate: iso, Client: in.Client, Named: in.Named, Members: in.Members}, x
}

func (in *Inspector) counted(v V, n int) string {
	return in.ClassName(v) + "(" + strconv.Itoa(n) + ")"
}

// asText is what toString of the constructor class says of v.
func (in *Inspector) asText(ctx Ctx, class string, v V) string {
	if c, ok := in.global.Get(class); ok && c.IsObject() {
		if p, ok := c.Object(in.shapes).Get("prototype"); ok && p.Kind() == value.KindObject {
			if f, ok := p.Obj().Get("toString"); ok && f.IsCallable() && in.OfHost(f) {
				if s, err := in.Call(ctx, f, v, nil); err == nil && s.Kind() == value.KindString {
					return s.Str()
				}
			}
		}
	}
	return class
}

// FlagsInOrder are those of an expression as V8 lists them.
func FlagsInOrder(f string) string {
	var b strings.Builder
	for _, c := range "dgilmsuvy" {
		if strings.ContainsRune(f, c) {
			b.WriteRune(c)
		}
	}
	return b.String()
}

// ArrayLike says how long v is if it is arguments or an object like an array: with
// functions splice, and a length of its own that isn't enumerable.
func (in *Inspector) ArrayLike(v V) (n int, ok bool) {
	if v.Kind() == value.KindArray {
		return v.Arr().Len(), true
	}
	if v.Kind() != value.KindObject || v.Obj().ProxyData() != nil {
		return 0, false
	}
	o := v.Obj()
	if h, ok := o.Data.(*Hidden); ok && !strings.HasSuffix(h.Kind, "List") {
		return 0, false
	}
	if !o.IsArguments {
		var f V
		for p := o; p != nil && p.ProxyData() == nil; p = p.Proto {
			if d := p.GetOwnDescriptor("splice"); d != nil {
				f = d.Value
				break
			}
		}
		if f.Kind() != value.KindFunction {
			return 0, false
		}
	}
	d := o.GetOwnDescriptor("length")
	if d == nil || d.IsAccessor() || d.Enumerable && !o.IsArguments {
		return 0, false
	}
	if d.Value.Kind() != value.KindSmi || d.Value.ToNumber() < 0 {
		return 0, false
	}
	return int(d.Value.ToNumber()), true
}

// OfHost says whether f is no function of the page's scripts.
func (in *Inspector) OfHost(f V) bool {
	if f.Kind() != value.KindFunction {
		return false
	}
	if f.Fn().Bound != nil {
		return false
	}
	b, ok := f.Fn().Bytecode.(*ignition.BytecodeArray)
	return !ok || b.Src() == nil || b.Src().Internal
}

// ofError is what an error has under key, unless a getter of a script is to say.
func (in *Inspector) ofError(ctx Ctx, v V, key string) (string, bool) {
	first := v.Object(in.shapes)
	for o := first; o != nil && o.ProxyData() == nil; o = o.Proto {
		d := o.GetOwnDescriptor(key)
		if d == nil {
			continue
		}
		x := d.Value
		if d.IsAccessor() {
			if o == first && (in.checks != nil || !in.OfHost(d.Get)) {
				return "", false
			}
			var err error
			if !in.OfHost(d.Get) {
				x, err = in.Call(ctx, d.Get, v, nil)
			} else {
				in.asHost(func() { x, err = in.Call(ctx, d.Get, v, nil) })
			}
			if err != nil {
				return "", false
			}
		}
		if x.Kind() != value.KindString {
			return "", false
		}
		return x.Str(), true
	}
	return "", false
}

func (in *Inspector) errorText(ctx Ctx, v V) string {
	text := in.ClassName(v)
	if n, ok := in.ofError(ctx, v, "name"); ok && n != "" && n != "Error" {
		text = n
	}
	if m, ok := in.ofError(ctx, v, "message"); ok && m != "" {
		text += ": " + m
	}
	if s, ok := in.ofError(ctx, v, "stack"); ok {
		if i := strings.Index(s, "\n    at "); i >= 0 {
			text += s[i:]
		}
	}
	return text
}

// Short leaves out the middle or the end of a text that is too long for a preview.
func Short(s string, middle bool) string {
	const room = 100
	if len(s) <= room {
		return s
	}
	u := value.UTF16(s)
	switch {
	case len(u) <= room:
		return s
	case middle:
		return value.DecodeUTF16(u[:room/2]) + "…" + value.DecodeUTF16(u[len(u)-room/2+1:])
	}
	return value.DecodeUTF16(u[:room-1]) + "…"
}

// entryText is "key => value" of an entry.
func (in *Inspector) entryText(ctx Ctx, o *value.Object) string {
	if slices.Contains(in.describing, o) {
		return in.ClassName(value.FromObject(o))
	}
	in.describing = append(in.describing, o)
	defer func() { in.describing = in.describing[:len(in.describing)-1] }()
	text := func(key string) (string, bool) {
		v, ok := o.Get(key)
		if !ok {
			return "", false
		}
		if v.Kind() == value.KindString {
			return `"` + Short(v.Str(), true) + `"`, true
		}
		return in.Text(ctx, v), true
	}
	key, two := text("key")
	val, _ := text("value")
	if two {
		return "{" + key + " => " + val + "}"
	}
	return val
}

// BigText is a BigInt as V8's GetBigIntDescription has it: a very long one in hexadecimal, as
// that takes less time.
func BigText(v V) string {
	n := v.Big()
	if n.BitLen() <= 100*1000*64 {
		return v.ToString() + "n"
	}
	if n.Sign() < 0 {
		return "-0x" + n.Text(16)[1:] + "n"
	}
	return "0x" + n.Text(16) + "n"
}

// Text is the description of any value.
func (in *Inspector) Text(ctx Ctx, v V) string {
	switch v.Kind() {
	case value.KindString:
		return v.Str()
	case value.KindBigInt:
		s := BigText(v)
		if len(s) > 100 {
			s = s[:50] + "…" + s[len(s)-49:]
		}
		return s
	case value.KindSmi, value.KindNumber:
		if n := v.ToNumber(); n == 0 && 1/n < 0 {
			return "-0"
		}
		return v.ToString()
	case value.KindSymbol:
		return "Symbol(" + v.Sym().Desc + ")"
	case value.KindFunction:
		return in.FunctionText(v.Fn())
	case value.KindArray, value.KindObject:
		_, s := in.Describe(ctx, v)
		return s
	}
	return v.ToString()
}

// FunctionText is what toString says of f.
func (in *Inspector) FunctionText(f *value.Function) string {
	if in.wasm != nil && in.wasm.byFn[f] != nil {
		if x, i := in.wasm.owner(in.wasm.byFn[f]); x != nil {
			return "function " + x.src.Wasm.Inspect().Func(i) + "() { [native code] }"
		}
	}
	if f.Builtin {
		return in.builtinSource(f)
	}
	return functionSource(f)
}

// Properties are those of v and of its prototypes, those of v first. Getters of the
// host are asked for their values; no script of the page runs.
func (in *Inspector) Properties(ctx Ctx, v V, of PropertiesOf) ([]Property, error) {
	var out []Property
	seen := map[string]bool{}
	from := v
	if v.Kind() == value.KindObject {
		if h, ok := v.Obj().Data.(*Hidden); ok {
			if h.Of.IsObject() {
				from = h.Of
			}
			if h.Kind == "scopeList" || h.Kind == "privateMethodList" {
				seen["length"] = true
			}
		}
	}
	if in.Named != nil && !of.Accessors {
		for _, p := range in.Named(in, from) {
			k := p.Name
			_, index := value.ParseIndex(k)
			if index && of.NotIndexed || seen[k] {
				continue
			}
			got, err := ignition.Get(ctx, in.Isolate, from, k, from)
			if err != nil {
				return out, err
			}
			seen[k] = true
			p.Own, p.Index = true, index
			if got.Kind() == value.KindUndefined { // there are names without a property
				p.Writable, p.Enumerable, p.Configurable = false, false, false
			} else {
				p.HasValue, p.Value = true, got
			}
			out = append(out, p)
		}
	}
	moved := map[string]*ignition.Desc{} // what belongs in a prototype further up
	own := true
	for at := from; at.IsObject(); own = false {
		if !own && of.Own {
			break
		}
		o := at.Object(in.shapes)
		if ofPage(o) {
			break
		}
		most := math.MaxInt
		if of.NotIndexed {
			most = 0
		} else if own && of.Most > 0 {
			most = of.Most
		}
		keys, err := ignition.FirstKeys(ctx, in.Isolate, at, most)
		if err != nil {
			return out, err
		}
		keys = in.inOrder(ctx, at, keys, moved, own)
		type one struct {
			key  string
			desc *ignition.Desc
			err  error
		}
		var first, rest []one
		for _, k := range keys {
			if seen[k] {
				continue
			}
			_, index := value.ParseIndex(k)
			if _, named := o.Data.(wasmNames); index && (of.NotIndexed || named) {
				continue
			}
			seen[k] = true
			d, err := ignition.GetOwn(ctx, in.Isolate, at, k)
			if m := moved[k]; m != nil {
				if d != nil {
					m.Enumerable = d.Enumerable
				}
				d, err = m, nil
				delete(moved, k)
			}
			if err == nil && d == nil {
				continue
			}
			// Then come the ones for in would find, and the others last.
			if index || err == nil && d.Enumerable && !value.IsSymbolKey(k) {
				first = append(first, one{k, d, err})
			} else {
				rest = append(rest, one{k, d, err})
			}
		}
		for _, x := range append(first, rest...) {
			p := Property{Name: x.key, Own: own, Err: x.err}
			_, p.Index = value.ParseIndex(x.key)
			if value.IsSymbolKey(x.key) {
				p.Symbol = ignition.KeyValue(in.Isolate, x.key)
				p.Name = p.Symbol.ToString()
			}
			accessor := false
			if d := x.desc; d != nil {
				p.Configurable, p.Enumerable, p.Writable = d.Configurable, d.Enumerable, d.Writable
				if accessor = d.IsAccessor(); accessor && unavailable(o, x.key) {
					accessor, p.Writable, p.Unavailable = false, true, true
				} else if accessor {
					p.HasGet, p.Get, p.HasSet, p.Set = true, d.Get, true, d.Set
					if in.OfHost(d.Get) && !in.ofWasm(d.Get) && x.key != "__proto__" && !in.observable(o, x.key) {
						if got, err := in.Call(ctx, d.Get, from, nil); err == nil {
							if pr := promiseOf(got); pr != nil && pr.State == value.PromiseRejected {
								pr.Handled = true
							} else {
								p.HasValue, p.Value, p.HasGet, p.HasSet, p.Synthetic = true, got, false, false, true
							}
						}
					}
				} else {
					p.HasValue, p.Value = true, d.Value
				}
			}
			if of.Accessors && !accessor {
				continue
			}
			out = append(out, p)
		}
		if at, err = ignition.GetProto(ctx, in.Isolate, at); err != nil {
			return out, err
		}
	}
	return out, nil
}

// unavailable says whether key is a variable without a value yet, in a scope (V8's
// value_unavailable_accessor).
func unavailable(o *value.Object, key string) bool {
	if o == nil || o.Shape == nil || o.ProxyData() != nil {
		return false
	}
	i := o.Shape.Lookup(key)
	return i >= 0 && o.Slots[i].Kind() == value.KindAccessor && o.Slots[i].Acc().Unavailable
}

// ofPage says whether o is a Proxy of the page, whose functions tools don't call.
func ofPage(o *value.Object) bool {
	p := o.ProxyData()
	return p != nil && p.Far == nil && !p.Host
}

func promiseOf(v V) *value.JSPromise {
	if v.Kind() != value.KindObject {
		return nil
	}
	return v.Obj().PromiseData()
}

// observable says whether to ask for the property changes something: the body of
// a Request or Response is made when somebody wants it.
func (in *Inspector) observable(o *value.Object, key string) bool {
	if key != "body" {
		return false
	}
	n := in.ClassName(value.FromObject(o))
	if n == "Request" || n == "Response" {
		return true
	}
	for _, name := range []string{"Request", "Response"} { // the page may have its own
		if f, err := ignition.GetV(in.Context(), in.Isolate, in.global.Self(), name); err == nil && f.IsObject() && !in.OfHost(f) {
			if is, err := ignition.InstanceOf(in.Context(), in.Isolate, value.FromObject(o), f); err == nil && is {
				return true
			}
		}
	}
	return false
}

// Private are the fields and accessors with a # that v has.
func (in *Inspector) Private(v V, accessors bool) (out []Property) {
	in.eachPrivate(v, func(name string, x V, method bool) {
		switch {
		case method:
		case x.Kind() == value.KindAccessor:
			a := x.Acc()
			out = append(out, Property{Name: name, Own: true, HasGet: a.Get.IsCallable(), Get: a.Get, HasSet: a.Set.IsCallable(), Set: a.Set})
		case !accessors:
			out = append(out, Property{Name: name, Own: true, HasValue: true, Value: x})
		}
	})
	return out
}

func (in *Inspector) eachPrivate(v V, each func(name string, x V, method bool)) {
	o := v.Object(in.shapes)
	if v.Kind() == value.KindFunction && v.Fn().Props == nil || o == nil || o.Shape == nil || o.ProxyData() != nil {
		return
	}
	for _, k := range o.Shape.AllKeys() {
		name, ok := value.PrivateName(k)
		if !ok {
			continue
		}
		i := o.Shape.Lookup(k)
		each(name, o.Slots[i], o.Slots[i].Kind() == value.KindFunction && o.Shape.Flags(i)&value.Writable == 0)
	}
}

func (in *Inspector) hidden(kind, text string) *value.Object {
	o := value.NewObject(in.shapes, nil)
	o.Data = &Hidden{Kind: kind, Text: text}
	return o
}

func (in *Inspector) list(kind, text string, l []V) V {
	o := in.hidden(kind, text)
	for i, v := range l {
		o.Set(strconv.Itoa(i), v)
	}
	o.Define("length", value.Smi(int32(len(l))), value.Writable)
	return value.FromObject(o)
}

// weakEntries has add told of those of m, which are with the keys: only a look at all that
// the scripts hold finds them.
func (in *Inspector) weakEntries(m *value.JSWeakMap, add func(k, v V)) {
	in.reach(&value.Sizer{In: m, Keyed: add}, nil)
}

// Entry is one of a collection.
type Entry struct {
	Key    V
	HasKey bool
	Value  V
}

// Entries are those of a collection, or what is left for an iterator of one. ok is
// false for other objects. There are no more than most of them, if that isn't 0.
func (in *Inspector) Entries(v V, most int) (l []Entry, more, ok bool) {
	if v.Kind() != value.KindObject {
		return nil, false, false
	}
	add := func(e Entry) bool {
		if most > 0 && len(l) == most {
			more = true
			return false
		}
		l = append(l, e)
		return true
	}
	walk := func(it *value.MapIter, kind iterKind, set bool) {
		for {
			k, x, ok := it.Next()
			if !ok {
				return
			}
			e := Entry{Value: x}
			switch {
			case kind == iterEntries && set:
				e = Entry{Key: k, HasKey: true, Value: k}
			case kind == iterEntries:
				e = Entry{Key: k, HasKey: true, Value: x}
			case set || kind == iterKeys:
				e.Value = k
			}
			if !add(e) {
				return
			}
		}
	}
	switch d := v.Obj().Data.(type) {
	case *value.JSMap:
		walk(d.Iter(), iterEntries, false)
	case *value.JSSet:
		walk((*value.JSMap)(d).Iter(), iterValues, true)
	case *collIter:
		if d.it != nil {
			at := *d.it
			walk(&at, d.kind, d.set)
		}
	case *value.JSWeakMap:
		in.weakEntries(d, func(k, x V) { add(Entry{Key: k, HasKey: true, Value: x}) })
	case *value.JSWeakSet:
		in.weakEntries(d.JSWeakMap, func(k, _ V) { add(Entry{Value: k}) })
	default:
		return nil, false, false
	}
	return l, more, true
}

// Inside are the properties that only tools see.
func (in *Inspector) Inside(ctx Ctx, v V) (l []Inner) {
	add := func(name string, x V) { l = append(l, Inner{Name: "[[" + name + "]]", Value: x}) }
	text := func(name, s string) { add(name, value.FromString(s)) }
	o := v.Object(in.shapes)
	if o == nil {
		return nil
	}
	var fn *value.Function
	if v.Kind() == value.KindFunction {
		fn = v.Fn()
		if at := in.LocationOf(fn); at != nil {
			l = append(l, Inner{Name: "[[FunctionLocation]]", At: at})
		}
		if fn.IsGenerator {
			add("IsGenerator", value.FromBool(true))
		}
	}
	gen, _ := o.Data.(*ignition.Generator)
	if gen != nil {
		at := in.LocationOf(gen.Function())
		if gen.Begun() {
			at = in.locate(gen.At())
		}
		if at != nil {
			l = append(l, Inner{Name: "[[GeneratorLocation]]", At: at})
		}
	}
	h, _ := o.Data.(*Hidden)
	if p := o.ProxyData(); p == nil && o.Proto != nil && h == nil {
		add("Prototype", o.Proto.Self())
	} else if p != nil && p.Far != nil { // it is another page's
		if at, err := ignition.GetProto(ctx, in.Isolate, v); err == nil && at.IsObject() {
			add("Prototype", at)
		}
	}
	switch d := o.Data.(type) {
	case *value.JSProxy:
		if d.Far != nil || d.Host {
			break
		}
		handler, target := d.Handler, d.Target
		if d.Revoked {
			handler, target = value.Null(), value.Null()
		}
		add("Handler", handler)
		add("Target", target)
		add("IsRevoked", value.FromBool(d.Revoked))
	case *value.JSPromise:
		text("PromiseState", [...]string{"pending", "fulfilled", "rejected"}[d.State])
		if d.State == value.PromisePending {
			add("PromiseResult", value.Undefined())
		} else {
			add("PromiseResult", d.Result)
		}
	case *V:
		add("PrimitiveValue", *d)
	case *weakRef:
		add("WeakRefTarget", d.to.Value())
	case *value.JSArrayBuffer:
		view := func(name string, size int) {
			if len(d.Data)%size == 0 {
				if c, ok := in.global.Get(name); ok && c.IsCallable() {
					if a, err := in.Construct(ctx, c, []V{v}, c); err == nil {
						add(name, a)
					}
				}
			}
		}
		if d.Detached {
			add("IsDetached", value.FromBool(true))
			break
		}
		view("Int8Array", 1)
		view("Uint8Array", 1)
		view("Int16Array", 2)
		view("Int32Array", 4)
		add("ArrayBufferByteLength", value.FromInt64(int64(len(d.Data))))
		add("ArrayBufferData", value.FromInt64(d.Number(&in.buffers)))
	case *wasmInstance:
		if d.live != nil {
			in.wasmParts(d.live, func(name string, v V) { add(strings.ToUpper(name[:1])+name[1:], v) })
		}
	case *wasmTable:
		if a, ok := in.wasmEntries(d); ok {
			add("Entries", a)
		}
	case *wasmModule:
		add("Exports", d.exportList(in.Isolate))
		add("Imports", d.importList(in.Isolate))
	case *collIter:
		add("IteratorHasMore", value.FromBool(in.hasMore(d)))
		add("IteratorIndex", value.FromInt64(int64(in.passed(d))))
		text("IteratorKind", [...]string{iterKeys: "keys", iterValues: "values", iterEntries: "entries"}[d.kind])
	}
	if gen != nil {
		text("GeneratorState", gen.State())
		if f := gen.Function(); f != nil {
			add("GeneratorFunction", value.FromFunc(f))
			this := gen.This()
			if ba, ok := f.Bytecode.(*ignition.BytecodeArray); ok && !ba.Strict {
				this = ignition.CoerceThis(in.Isolate, this)
			}
			add("GeneratorReceiver", this)
		}
		if c := gen.Waiting(); c != nil && !in.OfHost(value.FromFunc(c.Fn)) {
			add("Scopes", in.waitingScopes(c))
		}
	}
	if fn != nil && fn.Bound != nil {
		add("TargetFunction", fn.Bound.Target)
		add("BoundThis", fn.Bound.This)
		add("BoundArgs", value.FromArray(value.NewArray(slices.Clone(fn.Bound.Args), in.arrProto)))
	}
	if es, _, ok := in.Entries(v, 0); ok {
		var vals []V
		for _, e := range es {
			x := in.hidden("entry", "")
			if e.HasKey {
				x.Set("key", e.Key)
			}
			x.Set("value", e.Value)
			vals = append(vals, value.FromObject(x))
		}
		a := value.NewArray(vals, nil)
		a.Tree = in.shapes
		add("Entries", value.FromArray(a))
	}
	if fn != nil && fn.Bytecode != nil && !in.OfHost(v) {
		add("Scopes", in.scopes(in.ScopesOf(fn.ClosureEnv)))
	}
	var methods []V
	in.eachPrivate(v, func(name string, x V, method bool) {
		if method {
			m := in.hidden("privateMethod", in.FunctionText(x.Fn()))
			m.Set("name", value.FromString(name))
			m.Set("value", x)
			methods = append(methods, value.FromObject(m))
		}
	})
	if len(methods) > 0 {
		add("PrivateMethods", in.list("privateMethodList", "PrivateMethods", methods))
	}
	return l
}

func (in *Inspector) hasMore(d *collIter) bool {
	if d.it == nil {
		return false
	}
	at := *d.it
	_, _, ok := at.Next()
	return ok
}

func (in *Inspector) passed(d *collIter) int {
	if d.it == nil {
		return 0
	}
	return d.it.Passed()
}

// Scope is one that a function sees.
type Scope struct {
	Type   string // global, local, with, closure, catch, block, script, eval or module
	Name   string // of the function that has it
	Object V      // what is in it: for with and global the object itself, else a copy
	env    *value.Env
}

var scopeTitles = map[string]string{"global": "Global", "local": "Local", "with": "With Block", "closure": "Closure",
	"catch": "Catch", "block": "Block", "script": "Script", "eval": "Eval", "module": "Module"}

// ScopesOf are the scopes from env on, the innermost first.
func (in *Inspector) ScopesOf(env *value.Env) (l []Scope) {
	for e := env; e != nil; e = e.Parent {
		if e.With != nil {
			l = append(l, Scope{Type: "with", Object: *e.With, env: e})
			continue
		}
		if e.Info == nil {
			continue
		}
		o := value.NewObject(in.shapes, nil)
		more := e.Info.Kind == value.ModuleScope && len(l) > 0 && l[len(l)-1].Type == "module" // a module has several, which are shown as one
		if more {
			o = l[len(l)-1].Object.Obj()
		}
		n := 0
		put := func(name string, v V) {
			if name == "" || name[0] == '.' || name[0] == '*' || name[0] == '#' {
				return
			}
			v = v.Deref()
			if n++; v.Kind() == value.KindHole {
				in.lacks(o, name)
				return
			}
			o.Set(name, v)
		}
		for i, name := range e.Info.Names {
			if i < len(e.Slots) {
				put(name, e.Slots[i])
			}
		}
		for name, v := range e.Dyn {
			put(name, v)
		}
		if n == 0 || more {
			continue
		}
		s := Scope{Type: "block", Name: e.Info.Of, Object: value.FromObject(o), env: e}
		switch e.Info.Kind {
		case value.FunctionScope:
			s.Type = "closure"
		case value.CatchScope:
			s.Type = "catch"
		case value.ModuleScope:
			s.Type, s.Name = "module", ""
		case value.EvalScope:
			s.Type = "eval"
		}
		l = append(l, s)
	}
	if len(in.cells) > 0 {
		o := value.NewObject(in.shapes, nil)
		n := 0
		for _, name := range in.LexicalNames() {
			if v := in.cells[name].V; v.Kind() != value.KindHole {
				o.Set(name, v)
			} else {
				in.lacks(o, name)
			}
			n++
		}
		if n > 0 {
			l = append(l, Scope{Type: "script", Object: value.FromObject(o)})
		}
	}
	return append(l, Scope{Type: "global", Object: in.global.Self()})
}

// waitingScopes are the scopes of a generator that waits, and those its function was made in
// (V8Debugger::generatorScopes).
func (in *Inspector) waitingScopes(c *ignition.CallInfo) V {
	var l []Scope
	d := in.dbg
	if d == nil {
		d = &Debugger{iso: in.Isolate, scripts: map[*Script]*debugScript{}}
	}
	for _, s := range d.frame(c).Scopes(in) {
		if s.Type == "local" || !s.Empty {
			l = append(l, s.Scope)
		}
		if s.Type == "local" {
			break
		}
	}
	return in.scopes(append(l, in.ScopesOf(c.Fn.ClosureEnv)...))
}

func (in *Inspector) scopes(all []Scope) V {
	var l []V
	for i, s := range all {
		text := scopeTitles[s.Type]
		switch s.Type {
		case "catch":
			s.Name = ""
		case "with":
			for _, x := range all[i:] {
				if s.Name == "" {
					s.Name = x.Name
				}
			}
		}
		if s.Name != "" {
			text += " (" + s.Name + ")"
		}
		o := in.hidden("scope", text)
		o.Data.(*Hidden).Of = s.Object
		l = append(l, value.FromObject(o))
	}
	return in.list("scopeList", "Scopes", l)
}

// LexicalNames are those of the let, const and class of scripts, which are no
// properties of the global object, in the order of their declarations.
func (in *Inspector) LexicalNames() []string {
	var l []string
	for name := range in.cells {
		l = append(l, name)
	}
	slices.SortFunc(l, func(a, b string) int { return cmp.Compare(in.cells[a].Order, in.cells[b].Order) })
	return l
}

// Script is one that has run, or is about to.
type Script = ignition.Source

// Numbers are the last ones that were given to scripts, and to what a debugger names.
type Numbers struct {
	script, breakpoint, function, chain int
	now                                 time.Time
}

// CountWith has the numbers go on from those of n, which other engines count with too: those
// of a page and of the frames in it. It is for an engine that has run none of the page's
// scripts yet.
func (iso *Isolate) CountWith(n *Numbers) { iso.numbers = n }

// Now is the time, and later than it was ever told before: the clock of some systems stands
// still for longer than a script needs for two messages.
func (iso *Isolate) Now() time.Time {
	now := time.Now()
	if next := iso.numbers.now.Add(time.Microsecond); now.Before(next) {
		now = next
	}
	iso.numbers.now = now
	return now
}

// numbered gives src its number and keeps it for Scripts as long as it is in use.
func (iso *Isolate) numbered(src *Script) {
	if src.ID != 0 {
		return
	}
	if src.Internal { // V8 numbers those too, but has them in its snapshot
		iso.lastHidden--
		src.ID = iso.lastHidden
		return
	}
	iso.numbers.script = max(iso.numbers.script, 2) + 1
	src.ID = iso.numbers.script
	if len(iso.sources) == cap(iso.sources) {
		iso.sources = slices.DeleteFunc(iso.sources, func(p weak.Pointer[Script]) bool { return p.Value() == nil })
	}
	iso.sources = append(iso.sources, weak.Make(src))
	iso.hold(src)
}

// hold keeps the last short scripts though nothing uses them any more: one without
// functions is done when it has run, and tools that are opened later list it all the same
// (in V8 its compilation cache has it). It costs little, as the document has the text too.
func (iso *Isolate) hold(src *Script) {
	const most = 256 << 10 // of their text
	if src.FromEval || src.Caller != nil || src.Of != nil || len(src.Text) > most/4 {
		return
	}
	iso.ran = append(iso.ran, src)
	if iso.ranSize += len(src.Text) + 256; iso.ranSize <= most {
		return
	}
	n := 0
	for i, s := range slices.Backward(iso.ran) {
		if n+len(s.Text)+256 > most*3/4 { // not one by one, which would take long
			iso.ran, iso.ranSize = append(iso.ran[:0:0], iso.ran[i+1:]...), n
			return
		}
		n += len(s.Text) + 256
	}
}

// Scripts are those of the page that are in use, in the order they came.
func (iso *Isolate) Scripts() (l []*Script) {
	for _, p := range iso.sources {
		if s := p.Value(); s != nil && !s.Internal {
			nameWasm(s)
			l = append(l, s)
		}
	}
	return l
}

// Script is the one with that number, or nil.
func (iso *Isolate) Script(id int) *Script {
	for _, p := range iso.sources {
		if s := p.Value(); s != nil && s.ID == id {
			return s
		}
	}
	return nil
}

func (in *Inspector) locate(f *value.Function, pc int) *Location {
	b, ok := f.Bytecode.(*ignition.BytecodeArray)
	if !ok || b.Src() == nil || b.Src().Internal {
		return nil
	}
	_, _, line, col := position(b, pc)
	return &Location{b.Src().ID, line - 1, col - 1}
}

// LocationOf is where f begins, at its parameters or, for an event attribute, its code, or nil if it is of no script.
func (in *Inspector) LocationOf(f *value.Function) *Location { return locationOf(f) }

// paramsAt is where the parameters of a function begin, after its name, which may be
// computed: [name()]() {}. It is 0 if there are none.
func paramsAt(text string) int {
	depth, quote := 0, byte(0)
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '[':
			depth++
		case c == ']':
			depth--
		case depth > 0 && (c == '"' || c == '\'' || c == '`'):
			quote = c
		case c == '(' && depth <= 0:
			return i
		}
	}
	return max(strings.IndexByte(text, '('), 0)
}

func locationOf(f *value.Function) *Location {
	b, ok := f.Bytecode.(*ignition.BytecodeArray)
	if !ok || b.Src() == nil || b.Src().Internal {
		return nil
	}
	at := b.Start()
	text := f.Source()
	if f.IsClass { // that is all of the class; its constructor may be further in
		text = b.Src().Text[min(at, len(b.Src().Text)):]
	}
	if !f.IsArrow && !(f.IsClass && strings.HasPrefix(text, "class")) {
		at += paramsAt(text)
	}
	at = max(at, b.Src().Body)
	line, col := b.Src().Own(min(at, len(b.Src().Text)))
	return &Location{b.Src().ID, line - 1, col - 1}
}

// Frame is a function that runs.
type Frame struct {
	Function     string
	Script       *Script
	Line, Column int      // from 0
	Of           *Isolate // whose function it is
}

func (iso *Isolate) framesOf(sites []callSite) (l []Frame) {
	for i := range sites {
		s := &sites[i]
		if s.wasm != nil {
			l = append(l, Frame{s.wasm.src.Wasm.Inspect().Func(s.wasm.fn), s.wasm.src, 0, s.wasm.at, iso.ours(s)})
			continue
		}
		b := s.ba()
		if b == nil || b.Src() == nil {
			continue
		}
		name := s.name()
		if name == "" {
			name = s.inferred()
		}
		if name == "" && s.inEval() {
			name = "eval" // CallSiteInfo::GetFunctionName
		}
		_, _, line, col := s.position()
		l = append(l, Frame{name, b.Src(), line - 1, col - 1, iso.ours(s)})
	}
	return l
}

// PageFrames are the functions of the page's scripts that run now, the innermost first.
func (iso *Isolate) PageFrames(most int) []Frame { return iso.framesOf(iso.captureRunning(most)) }

// captureRunning is capture without the functions that wait for this job.
func (iso *Isolate) captureRunning(most int) (l []callSite) {
	for w := iso.walk(); w.c != nil && len(l) < most; w.up() {
		if w.c.Fn == nil {
			continue
		}
		if in, ok := w.iso.wasmSites(w.c); ok || len(in) > 0 {
			for i := range in {
				if w.iso != iso {
					in[i].of = w.iso
				}
			}
			l = append(l, in[:min(len(in), most-len(l))]...)
			if ok || len(l) == most {
				continue
			}
		}
		if w.c.Fn.Bytecode == nil || w.iso.hiddenFrame(w.c.Fn) {
			continue
		}
		l = append(l, w.site(iso))
	}
	return l
}

// Fault is where err comes from: the script, or nil, the line and column from 0, and
// the functions that ran and what led to them, which are only known of an Error.
func (iso *Isolate) Fault(err error) (src *Script, line, col int, frames []Frame, led *Chain) {
	err, iso = iso.Thrown(err)
	var se *ast.SyntaxError
	if errors.As(err, &se) {
		return nil, se.Line - 1, max(se.Col-1, 0), nil, nil
	}
	var je *ignition.JSException
	if !errors.As(err, &je) {
		return nil, 0, 0, nil, nil
	}
	t, _ := je.Stack.(*trace)
	if o := je.Val.Obj(); je.Val.Kind() == value.KindObject && o != nil && traceOf(o) != nil {
		t = traceOf(o)
	}
	if t != nil {
		var sites []callSite
		all := t.sites
		if len(t.all) > 0 {
			all = t.all
		}
		for _, s := range all {
			if s.wasm != nil || s.fn != nil && s.fn.Bytecode != nil && !s.async && !iso.hiddenFrame(s.fn) {
				sites = append(sites, s)
			}
		}
		frames, led = iso.framesOf(sites), t.led.alive()
	}
	if iso.thrownFrom == 0 {
		defer func() { frames, led = nil, nil }()
	}
	if je.At == nowhere {
		return &Script{ID: 1}, -1, -1, frames, led // V8's empty script
	}
	if je.At != nil && je.At.Source != nil {
		return je.At.Source, je.At.Line - 1, je.At.Col - 1, frames, led
	}
	if b := je.Code; b != nil && b.Src() != nil && !b.Src().Internal {
		_, _, line, col = position(b, je.PC)
		return b.Src(), line - 1, col - 1, frames, led
	}
	if len(frames) > 0 {
		return frames[0].Script, frames[0].Line, frames[0].Column, frames, led
	}
	if je.At != nil {
		return nil, je.At.Line - 1, je.At.Col - 1, nil, nil
	}
	return nil, 0, 0, nil, nil
}

// KeepThrown has Fault know up to n functions of the stack that a value which is no error
// was thrown with; 0 is none.
func (iso *Isolate) KeepThrown(n int) { iso.thrownFrom = n }

// Context is that of the call that runs, for what tools ask; between two it is that of the
// latest, unless that has ended.
func (iso *Isolate) Context() Ctx {
	if iso.top == nil && iso.ctx != nil && iso.ctx.Err() != nil {
		return context.Background()
	}
	return iso.curCtx()
}

// IsNop reports whether v is a function that does nothing, by its code
// (Function::Experimental_IsNopFunction).
func (iso *Isolate) IsNop(v V) bool {
	if v.Kind() != value.KindFunction {
		return false
	}
	ba, ok := v.Fn().Bytecode.(*ignition.BytecodeArray)
	if !ok {
		return false
	}
	if ba.Compiled == nil {
		ba.Prepare()
	}
	return ba.Compiled != nil && len(ba.Code) > 1 && ba.Code[0].Op == ignition.OpLdaUndefined && ba.Code[1].Op == ignition.OpReturn
}
