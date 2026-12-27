package v8

import (
	"errors"
	"strings"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/regexp"
	"godeep/pkg/web/v8/value"
)

func init() {
	ast.CheckRegExp = regexp.Check
	ast.CheckExperimentalRegExp = func(pattern, flags string) error { return regexp.CheckWith(pattern, flags, true) }
}

// regExpState is what the isolate keeps for RegExp.
type regExpState struct {
	cache   map[string]*regexp.Program // by flags, "/" and pattern
	shape   *value.Shape               // of an instance without extra properties
	proto   *value.Shape               // of an unmodified RegExp.prototype
	slots   []V                        // and its values
	species *value.Accessor

	// The last match, for RegExp.$1 and the like.
	in   *regexp.Input
	caps []int32
	last V
}

func (iso *Isolate) compileRegExp(pattern, flags string) (*regexp.Program, error) {
	key := flags + "/" + pattern
	if p := iso.re.cache[key]; p != nil {
		return p, nil
	}
	f, ok := regexp.ParseFlagsWith(flags, iso.experimentalRegexp)
	if !ok {
		return nil, iso.throw("SyntaxError", "Invalid flags supplied to RegExp constructor '%s'", flags)
	}
	p, err := regexp.Compile(pattern, f)
	if err != nil {
		return nil, iso.throw("SyntaxError", "Invalid regular expression: /%s/%s: %s", pattern, flags, err)
	}
	p.SetSource(pattern, flags)
	if len(iso.re.cache) >= 1000 {
		clear(iso.re.cache)
	}
	iso.re.cache[key] = p
	return p, nil
}

func (iso *Isolate) initRegExp(o *value.Object, pattern, flags string) error {
	p, err := iso.compileRegExp(pattern, flags)
	if err != nil {
		return err
	}
	o.Data = &value.JSRegExp{Pattern: pattern, Flags: flags, Prog: p}
	return nil
}

func (iso *Isolate) allocRegExp(proto *value.Object) *value.Object {
	o := iso.newObj(proto)
	o.Shape = iso.re.shape
	o.Slots = []V{value.Smi(0)}
	if iso.checks != nil {
		iso.checks.makes(value.FromObject(o))
	}
	return o
}

// NewRegExp makes a RegExp object.
func (iso *Isolate) NewRegExp(pattern, flags string) (V, error) {
	o := iso.allocRegExp(iso.regExpProto)
	return value.FromObject(o), iso.initRegExp(o, pattern, flags)
}

func (iso *Isolate) regExpCreate(ctx Ctx, p V, flags string) (V, error) {
	s := ""
	if p.Kind() != kindUndef {
		var err error
		if s, err = ignition.ToStr(ctx, iso, p); err != nil {
			return V{}, err
		}
	}
	return iso.NewRegExp(s, flags)
}

// plainRegExp returns the object if scripts have not changed how it or
// RegExp.prototype behave.
func (iso *Isolate) plainRegExp(v V) *value.Object {
	if v.Kind() != value.KindObject || v.Obj().RegExpData() == nil || v.Obj().Shape != iso.re.shape || v.Obj().Proto != iso.regExpProto || v.Obj().Slots[0].Kind() != value.KindSmi {
		return nil
	}
	p := iso.regExpProto
	if p.Shape != iso.re.proto {
		return nil
	}
	for i := range p.Slots {
		if a, b := &p.Slots[i], &iso.re.slots[i]; a.Fn() != b.Fn() || a.Acc() != b.Acc() {
			return nil
		}
	}
	return v.Obj()
}

func (iso *Isolate) runRegExp(ctx Ctx, p *regexp.Program, in *regexp.Input, s V, at int) ([]int32, error) {
	c, err := p.Exec(ctx, in, at)
	if errors.Is(err, regexp.ErrStack) {
		err = iso.tooDeep()
	} else if re, ok := err.(*regexp.Error); ok {
		err = iso.throw("SyntaxError", "Invalid regular expression: /%s/%s: %s", p.Source, p.FlagText, re.Error())
	}
	if c != nil {
		iso.re.in, iso.re.last = in, s
		iso.re.caps = append(iso.re.caps[:0], c...)
	}
	return c, err
}

func capture(in *regexp.Input, c []int32, i int) V {
	if c[2*i] < 0 || c[2*i+1] < 0 {
		return V{}
	}
	return str(in.Slice(int(c[2*i]), int(c[2*i+1])))
}

// builtinExec implements RegExpBuiltinExec up to making the result: it
// returns the captures or nil.
func (iso *Isolate) builtinExec(ctx Ctx, r V, in *regexp.Input, s V) ([]int32, *regexp.Program, error) {
	o := r.Obj()
	p := o.RegExpData().Prog.(*regexp.Program)
	li := o.Slots[0]
	last := max(int(li.Int()), 0)
	if li.Kind() != value.KindSmi {
		var err error
		if last, err = ignition.ToLength(ctx, iso, li); err != nil {
			return nil, nil, err
		}
		p = o.RegExpData().Prog.(*regexp.Program)
	}
	state := p.Flags.Global || p.Flags.Sticky
	if !state {
		last = 0
	}
	set := func(n int) error {
		if o.Shape == iso.re.shape {
			o.Slots[0] = intv(n)
			return nil
		}
		return ignition.Put(ctx, iso, r, "lastIndex", intv(n))
	}
	if last > in.Len() || last < 0 {
		return nil, p, set(0)
	}
	c, err := iso.runRegExp(ctx, p, in, s, last)
	if err != nil {
		return nil, p, err
	}
	if c == nil {
		if state {
			err = set(0)
		}
		return nil, p, err
	}
	if state {
		err = set(int(c[1]))
	}
	return c, p, err
}

// matchResult makes the array that exec returns.
func (iso *Isolate) matchResult(p *regexp.Program, in *regexp.Input, s V, c []int32) V {
	l := make([]V, p.NCap)
	for i := range l {
		l[i] = capture(in, c, i)
	}
	a := value.NewArray(l, iso.arrProto)
	o := a.Own()
	o.Set("index", value.Smi(c[0]))
	o.Set("input", s)
	named := func(f func(i int) V) V {
		if len(p.Names) == 0 {
			return V{}
		}
		g := iso.newObj(nil)
		for _, n := range p.Names {
			v := V{}
			for _, i := range n.Index {
				if c[2*i] >= 0 {
					v = f(i)
				}
			}
			g.Set(n.Name, v)
		}
		return value.FromObject(g)
	}
	o.Set("groups", named(func(i int) V { return l[i] }))
	if p.Flags.Indices {
		pair := func(i int) V {
			if c[2*i] < 0 {
				return V{}
			}
			return iso.array([]V{value.Smi(c[2*i]), value.Smi(c[2*i+1])})
		}
		il := make([]V, p.NCap)
		for i := range il {
			il[i] = pair(i)
		}
		ia := value.NewArray(il, iso.arrProto)
		ia.Own().Set("groups", named(func(i int) V { return il[i] }))
		o.Set("indices", value.FromArray(ia))
	}
	return value.FromArray(a)
}

// regExpExec implements RegExpExec: it calls the object's own exec.
func (iso *Isolate) regExpExec(ctx Ctx, r V, in *regexp.Input, s V) (V, error) {
	if iso.plainRegExp(r) == nil {
		ex, err := ignition.GetV(ctx, iso, r, "exec")
		if err != nil {
			return V{}, err
		}
		if ex.IsCallable() && ex.Fn() != iso.intr["RegExpExec"].Fn() {
			v, err := iso.Call(ctx, ex, r, []V{s})
			if err == nil && !v.IsObject() && v.Kind() != value.KindNull {
				err = iso.typeError("RegExp exec method returned something other than an Object or null")
			}
			return v, err
		}
		if r.Kind() != value.KindObject || r.Obj().RegExpData() == nil {
			return V{}, iso.incompatible("RegExp.prototype.exec", r)
		}
	}
	c, p, err := iso.builtinExec(ctx, r, in, s)
	if err != nil {
		return V{}, err
	}
	if c == nil {
		return value.Null(), nil
	}
	return iso.matchResult(p, in, s, c), nil
}

// escapeSource makes a pattern that can stand between slashes.
func escapeSource(s string) string {
	if s == "" {
		return "(?:)"
	}
	if !strings.ContainsAny(s, "/\n\r\u2028\u2029") {
		return s
	}
	var b strings.Builder
	class, esc := false, false
	for _, c := range s {
		nl := ""
		switch c {
		case '\n':
			nl = "n"
		case '\r':
			nl = "r"
		case 0x2028:
			nl = "u2028"
		case 0x2029:
			nl = "u2029"
		}
		if nl != "" {
			if !esc {
				b.WriteByte('\\')
			}
			b.WriteString(nl)
			esc = false
			continue
		}
		if esc {
			esc = false
		} else {
			switch c {
			case '\\':
				esc = true
			case '[':
				class = true
			case ']':
				class = false
			case '/':
				if !class {
					b.WriteByte('\\')
				}
			}
		}
		b.WriteRune(c)
	}
	return b.String()
}

// advance implements AdvanceStringIndex for an object's lastIndex.
func (iso *Isolate) advance(ctx Ctx, r V, in *regexp.Input, uni bool) error {
	li, err := ignition.GetV(ctx, iso, r, "lastIndex")
	if err != nil {
		return err
	}
	n, err := ignition.ToLength(ctx, iso, li)
	if err != nil {
		return err
	}
	return ignition.Put(ctx, iso, r, "lastIndex", intv(in.Next(n, uni)))
}

func (iso *Isolate) installRegExp() {
	p := iso.regExpProto
	iso.re.cache = map[string]*regexp.Program{}
	tmp := iso.newObj(p)
	tmp.Define("lastIndex", value.Smi(0), value.Writable)
	iso.re.shape = tmp.Shape
	iso.re.in, iso.re.last = regexp.NewInput(str("")), str("")
	iso.re.caps = []int32{0, 0}

	var ctor *value.Function
	mk := func(ctx Ctx, nt V, a []V) (V, error) {
		x, fl := arg(a, 0), arg(a, 1)
		isRe, err := iso.isRegExp(ctx, x)
		if err != nil {
			return V{}, err
		}
		if nt.Kind() == kindUndef {
			nt = value.FromFunc(ctor)
			if isRe && fl.Kind() == kindUndef {
				c, err := ignition.GetV(ctx, iso, x, "constructor")
				if err != nil || value.StrictEqual(c, nt) {
					return x, err
				}
			}
		}
		pat := x
		if x.Kind() == value.KindObject && x.Obj().RegExpData() != nil {
			pat = str(x.Obj().RegExpData().Pattern)
			if fl.Kind() == kindUndef {
				fl = str(x.Obj().RegExpData().Flags)
			}
		} else if isRe {
			if pat, err = ignition.GetV(ctx, iso, x, "source"); err != nil {
				return V{}, err
			}
			if fl.Kind() == kindUndef {
				if fl, err = ignition.GetV(ctx, iso, x, "flags"); err != nil {
					return V{}, err
				}
			}
		}
		proto, err := ignition.ProtoFromCtor(ctx, iso, nt, p)
		if err != nil {
			return V{}, err
		}
		o := iso.allocRegExp(proto)
		ps, fs := "", ""
		if pat.Kind() != kindUndef {
			if ps, err = ignition.ToStr(ctx, iso, pat); err != nil {
				return V{}, err
			}
		}
		if fl.Kind() != kindUndef {
			if fs, err = ignition.ToStr(ctx, iso, fl); err != nil {
				return V{}, err
			}
		}
		return value.FromObject(o), iso.initRegExp(o, ps, fs)
	}
	ctor = iso.ctor("RegExp", 2, p, func(ctx Ctx, _ V, a []V) (V, error) { return mk(ctx, V{}, a) }, mk)
	iso.species(ctor)
	c := ctor.Own(iso.shapes)
	iso.method(c, "escape", 1, func(_ Ctx, _ V, a []V) (V, error) {
		if arg(a, 0).Kind() != value.KindString {
			return V{}, iso.typeError("%s is not a string", ignition.Describe2(arg(a, 0)))
		}
		return str(escapeRegExp(a[0].Str())), nil
	})
	legacy := func(key string, f func() V, names ...string) {
		get := iso.fn("get "+key, 0, func(Ctx, V, []V) (V, error) { return f(), nil })
		set := iso.fn("set "+key, 1, func(ctx Ctx, _ V, a []V) (V, error) {
			if key == "input" {
				s, err := ignition.ToStr(ctx, iso, arg(a, 0))
				if err != nil {
					return V{}, err
				}
				iso.re.last = str(s)
			}
			return V{}, nil
		})
		for _, n := range append([]string{key}, names...) {
			c.Define(n, value.FromAccessor(&value.Accessor{Get: get, Set: set}), value.Configurable|value.AccessorProp)
		}
	}
	legacy("input", func() V { return iso.re.last }, "$_")
	legacy("lastMatch", func() V { return capture(iso.re.in, iso.re.caps, 0) }, "$&")
	legacy("lastParen", func() V {
		if n := len(iso.re.caps) / 2; n > 1 {
			if v := capture(iso.re.in, iso.re.caps, n-1); v.Kind() != kindUndef {
				return v
			}
		}
		return str("")
	}, "$+")
	legacy("leftContext", func() V { return str(iso.re.in.Slice(0, int(iso.re.caps[0]))) }, "$`")
	legacy("rightContext", func() V { return str(iso.re.in.Slice(int(iso.re.caps[1]), iso.re.in.Len())) }, "$'")
	for i := 1; i < 10; i++ {
		legacy("$"+string(rune('0'+i)), func() V {
			if 2*i < len(iso.re.caps) {
				if v := capture(iso.re.in, iso.re.caps, i); v.Kind() != kindUndef {
					return v
				}
			}
			return str("")
		})
	}

	iso.intr["RegExpExec"] = iso.method(p, "exec", 1, func(ctx Ctx, this V, a []V) (V, error) {
		if this.Kind() != value.KindObject || this.Obj().RegExpData() == nil {
			return V{}, iso.incompatible("RegExp.prototype.exec", this)
		}
		sv, err := ignition.ToStrV(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		in := regexp.NewInput(sv)
		c, pr, err := iso.builtinExec(ctx, this, in, sv)
		if err != nil {
			return V{}, err
		}
		if c == nil {
			return value.Null(), nil
		}
		return iso.matchResult(pr, in, sv, c), nil
	})
	getters := map[string]func(Ctx, V, []V) (V, error){}
	getters["source"] = func(_ Ctx, this V, _ []V) (V, error) {
		if this.Kind() == value.KindObject {
			if d := this.Obj().RegExpData(); d != nil {
				return str(escapeSource(d.Pattern)), nil
			}
			if this.Obj() == p {
				return str("(?:)"), nil
			}
		}
		return V{}, iso.typeError("RegExp.prototype.source getter called on non-RegExp object")
	}
	flags := []struct {
		c    byte
		name string
	}{{'d', "hasIndices"}, {'g', "global"}, {'i', "ignoreCase"}, {'l', "linear"}, {'m', "multiline"}, {'s', "dotAll"}, {'u', "unicode"}, {'v', "unicodeSets"}, {'y', "sticky"}}
	for _, f := range flags {
		getters[f.name] = func(_ Ctx, this V, _ []V) (V, error) {
			if this.Kind() == value.KindObject {
				if d := this.Obj().RegExpData(); d != nil {
					return boolv(strings.IndexByte(d.Flags, f.c) >= 0), nil
				}
				if this.Obj() == p {
					return V{}, nil
				}
			}
			if !this.IsObject() {
				return V{}, iso.typeError("RegExp.prototype.%s getter called on non-object %s", f.name, ignition.Describe2(this))
			}
			return V{}, iso.typeError("RegExp.prototype.%s getter called on non-RegExp object", f.name)
		}
	}
	getters["flags"] = func(ctx Ctx, this V, _ []V) (V, error) {
		if !this.IsObject() {
			return V{}, iso.typeError("RegExp.prototype.flags getter called on non-object %s", ignition.Describe2(this))
		}
		var b []byte
		for _, f := range flags {
			if f.name == "linear" && !iso.experimentalRegexp {
				continue
			}
			v, err := ignition.GetV(ctx, iso, this, f.name)
			if err != nil {
				return V{}, err
			}
			if v.Truthy() {
				b = append(b, f.c)
			}
		}
		return str(string(b)), nil
	}
	for _, name := range []string{"dotAll", "flags", "global", "hasIndices", "ignoreCase", "multiline", "source", "sticky", "unicode", "unicodeSets", "linear"} { // as in V8
		if name != "linear" || iso.experimentalRegexp {
			iso.getter(p, name, name, getters[name])
		}
	}
	def := func(name string, n int, sym *value.Symbol, f func(ctx Ctx, this V, in *regexp.Input, s V, a []V) (V, error)) {
		g := func(ctx Ctx, this V, a []V) (V, error) {
			if !this.IsObject() {
				k := name
				if sym != nil {
					k = "@@" + strings.TrimPrefix(sym.Desc, "Symbol.")
				}
				return V{}, iso.incompatible("RegExp.prototype."+k, this)
			}
			s, err := ignition.ToStrV(ctx, iso, arg(a, 0))
			if err != nil {
				return V{}, err
			}
			return f(ctx, this, regexp.NewInput(s), s, a)
		}
		if sym != nil {
			iso.symMethod(p, sym, "["+sym.Desc+"]", n, g)
		} else {
			iso.method(p, name, n, g)
		}
	}
	iso.method(p, "compile", 2, func(ctx Ctx, this V, a []V) (V, error) {
		if this.Kind() != value.KindObject || this.Obj().RegExpData() == nil {
			return V{}, iso.incompatible("RegExp.prototype.compile", this)
		}
		x, fl := arg(a, 0), arg(a, 1)
		var ps, fs string
		var err error
		if x.Kind() == value.KindObject && x.Obj().RegExpData() != nil {
			if fl.Kind() != kindUndef {
				return V{}, iso.typeError("Cannot supply flags when constructing one RegExp from another")
			}
			ps, fs = x.Obj().RegExpData().Pattern, x.Obj().RegExpData().Flags
		} else {
			if x.Kind() != kindUndef {
				if ps, err = ignition.ToStr(ctx, iso, x); err != nil {
					return V{}, err
				}
			}
			if fl.Kind() != kindUndef {
				if fs, err = ignition.ToStr(ctx, iso, fl); err != nil {
					return V{}, err
				}
			}
		}
		if err := iso.initRegExp(this.Obj(), ps, fs); err != nil {
			return V{}, err
		}
		return this, ignition.Put(ctx, iso, this, "lastIndex", value.Smi(0))
	})
	iso.method(p, "toString", 0, func(ctx Ctx, this V, _ []V) (V, error) {
		if !this.IsObject() {
			return V{}, iso.incompatible("RegExp.prototype.toString", this)
		}
		out := "/"
		for i, k := range []string{"source", "flags"} {
			v, err := ignition.GetV(ctx, iso, this, k)
			if err != nil {
				return V{}, err
			}
			s, err := ignition.ToStr(ctx, iso, v)
			if err != nil {
				return V{}, err
			}
			if out += s; i == 0 {
				out += "/"
			}
		}
		return str(out), nil
	})
	def("test", 1, nil, func(ctx Ctx, this V, in *regexp.Input, s V, _ []V) (V, error) {
		if iso.plainRegExp(this) != nil {
			c, _, err := iso.builtinExec(ctx, this, in, s)
			return boolv(c != nil), err
		}
		v, err := iso.regExpExec(ctx, this, in, s)
		return boolv(err == nil && v.Kind() != value.KindNull), err
	})
	flagsOf := func(ctx Ctx, r V) (string, error) {
		if o := iso.plainRegExp(r); o != nil {
			return o.RegExpData().Flags, nil
		}
		v, err := ignition.GetV(ctx, iso, r, "flags")
		if err != nil {
			return "", err
		}
		return ignition.ToStr(ctx, iso, v)
	}
	isUni := func(f string) bool { return strings.ContainsAny(f, "uv") }
	// each calls f with every match of an unmodified global expression.
	each := func(ctx Ctx, o *value.Object, in *regexp.Input, s V, f func(c []int32) error) error {
		pr := o.RegExpData().Prog.(*regexp.Program)
		o.Slots[0] = value.Smi(0)
		uni := pr.Flags.Unicode || pr.Flags.UnicodeSets
		for at := 0; at <= in.Len(); {
			c, err := iso.runRegExp(ctx, pr, in, s, at)
			if err != nil || c == nil {
				return err
			}
			if at = int(c[1]); c[1] == c[0] {
				at = in.Next(at, uni)
			}
			if err := f(c); err != nil {
				return err
			}
		}
		return nil
	}
	def("", 1, value.SymMatch, func(ctx Ctx, this V, in *regexp.Input, s V, _ []V) (V, error) {
		fl, err := flagsOf(ctx, this)
		if err != nil {
			return V{}, err
		}
		if !strings.Contains(fl, "g") {
			return iso.regExpExec(ctx, this, in, s)
		}
		var l []V
		if o := iso.plainRegExp(this); o != nil {
			err = each(ctx, o, in, s, func(c []int32) error { l = append(l, capture(in, c, 0)); return nil })
		} else {
			if err := ignition.Put(ctx, iso, this, "lastIndex", value.Smi(0)); err != nil {
				return V{}, err
			}
			for {
				r, err := iso.regExpExec(ctx, this, in, s)
				if err != nil {
					return V{}, err
				}
				if r.Kind() == value.KindNull {
					break
				}
				v, err := ignition.GetV(ctx, iso, r, "0")
				if err != nil {
					return V{}, err
				}
				m, err := ignition.ToStr(ctx, iso, v)
				if err != nil {
					return V{}, err
				}
				l = append(l, str(m))
				if m == "" {
					if err := iso.advance(ctx, this, in, isUni(fl)); err != nil {
						return V{}, err
					}
				}
			}
		}
		if err != nil {
			return V{}, err
		}
		if len(l) == 0 {
			return value.Null(), nil
		}
		return iso.array(l), nil
	})
	type matchIter struct {
		r           V
		in          *regexp.Input
		s           V
		global, uni bool
		done        bool
	}
	ip := iso.newObj(iso.shapes.IterProto)
	iso.method(ip, "next", 0, func(ctx Ctx, this V, _ []V) (V, error) {
		var it *matchIter
		if this.Kind() == value.KindObject {
			it, _ = this.Obj().Data.(*matchIter)
		}
		if it == nil {
			return V{}, iso.incompatible("%RegExpStringIterator%.prototype.next", this)
		}
		if it.done {
			return ignition.IterResult(iso, V{}, true), nil
		}
		r, err := iso.regExpExec(ctx, it.r, it.in, it.s)
		if err != nil || r.Kind() == value.KindNull {
			it.done = true
			if err != nil {
				return V{}, err
			}
			return ignition.IterResult(iso, V{}, true), nil
		}
		if !it.global {
			it.done = true
			return ignition.IterResult(iso, r, false), nil
		}
		v, err := ignition.GetV(ctx, iso, r, "0")
		if err != nil {
			return V{}, err
		}
		m, err := ignition.ToStr(ctx, iso, v)
		if err == nil && m == "" {
			err = iso.advance(ctx, it.r, it.in, it.uni)
		}
		return ignition.IterResult(iso, r, false), err
	})
	iso.tag(ip, "RegExp String Iterator")
	// clone makes the copy that split and matchAll work on.
	clone := func(ctx Ctx, this V, flags string) (V, error) {
		k, err := iso.speciesCtor(ctx, this)
		if err != nil {
			return V{}, err
		}
		if k.Kind() == kindUndef {
			k = value.FromFunc(ctor)
		}
		return iso.Construct(ctx, k, []V{this, str(flags)}, V{})
	}
	def("", 1, value.SymMatchAll, func(ctx Ctx, this V, in *regexp.Input, s V, _ []V) (V, error) {
		fv, err := ignition.GetV(ctx, iso, this, "flags")
		if err != nil {
			return V{}, err
		}
		fl, err := ignition.ToStr(ctx, iso, fv)
		if err != nil {
			return V{}, err
		}
		m, err := clone(ctx, this, fl)
		if err != nil {
			return V{}, err
		}
		li, err := ignition.GetV(ctx, iso, this, "lastIndex")
		if err != nil {
			return V{}, err
		}
		n, err := ignition.ToLength(ctx, iso, li)
		if err != nil {
			return V{}, err
		}
		if err := ignition.Put(ctx, iso, m, "lastIndex", intv(n)); err != nil {
			return V{}, err
		}
		o := iso.newObj(ip)
		o.Data = &matchIter{r: m, in: in, s: s, global: strings.Contains(fl, "g"), uni: isUni(fl)}
		return value.FromObject(o), nil
	})
	def("", 2, value.SymReplace, func(ctx Ctx, this V, in *regexp.Input, s V, a []V) (V, error) {
		rep := arg(a, 1)
		fn := rep.IsCallable()
		rs := ""
		if !fn {
			var err error
			if rs, err = ignition.ToStr(ctx, iso, rep); err != nil {
				return V{}, err
			}
		}
		fl, err := flagsOf(ctx, this)
		if err != nil {
			return V{}, err
		}
		global := strings.Contains(fl, "g")
		var b strings.Builder
		at := 0
		if o := iso.plainRegExp(this); o != nil {
			pr := o.RegExpData().Prog.(*regexp.Program)
			one := func(c []int32) error {
				pos, end := int(c[0]), int(c[1])
				b.WriteString(in.Slice(at, pos))
				at = end
				if !fn && strings.IndexByte(rs, '$') < 0 {
					b.WriteString(rs)
					return nil
				}
				m := capture(in, c, 0)
				caps := make([]V, 0, pr.NCap+3)
				if fn {
					caps = append(caps, m)
				}
				for i := 1; i < pr.NCap; i++ {
					caps = append(caps, capture(in, c, i))
				}
				groups := V{}
				if len(pr.Names) > 0 {
					groups, _ = iso.matchResult(pr, in, s, c).Arr().Own().Get("groups")
				}
				var t string
				if fn {
					args := append(caps, intv(pos), s)
					if groups.Kind() != kindUndef {
						args = append(args, groups)
					}
					if len(args) > 65525 {
						return iso.throw("RangeError", "Too many arguments in function call (only 65525 allowed)")
					}
					v, err := iso.Call(ctx, rep, V{}, args)
					if err == nil {
						t, err = ignition.ToStr(ctx, iso, v)
					}
					if err != nil {
						return err
					}
				} else if t, err = iso.substitute(ctx, m, s, pos, caps, groups, rs); err != nil {
					return err
				}
				b.WriteString(t)
				if b.Len() > maxStringLen {
					return iso.throw("RangeError", "Invalid string length")
				}
				return nil
			}
			if global {
				// All matches are found before the first call.
				if fn {
					var l []int32
					err = each(ctx, o, in, s, func(c []int32) error { l = append(l, c...); return nil })
					for n := 2 * pr.NCap; err == nil && len(l) > 0; l = l[n:] {
						err = one(l[:n:n])
					}
				} else {
					err = each(ctx, o, in, s, one)
				}
			} else {
				var c []int32
				if c, _, err = iso.builtinExec(ctx, this, in, s); err == nil && c != nil {
					err = one(append([]int32(nil), c...))
				}
			}
			if err != nil {
				return V{}, err
			}
			if at == 0 && b.Len() == 0 {
				return s, nil
			}
			b.WriteString(in.Slice(at, in.Len()))
			return joinParts(true, b.String()), nil
		}
		if global {
			if err := ignition.Put(ctx, iso, this, "lastIndex", value.Smi(0)); err != nil {
				return V{}, err
			}
		}
		var results []V
		for {
			r, err := iso.regExpExec(ctx, this, in, s)
			if err != nil {
				return V{}, err
			}
			if r.Kind() == value.KindNull {
				break
			}
			results = append(results, r)
			if !global {
				break
			}
			v, err := ignition.GetV(ctx, iso, r, "0")
			if err != nil {
				return V{}, err
			}
			m, err := ignition.ToStr(ctx, iso, v)
			if err != nil {
				return V{}, err
			}
			if m == "" {
				if err := iso.advance(ctx, this, in, isUni(fl)); err != nil {
					return V{}, err
				}
			}
		}
		for _, r := range results {
			n, err := ignition.LengthOf(ctx, iso, r)
			if err != nil {
				return V{}, err
			}
			var caps []V
			index := 0.0
			for i := 0; i < max(n, 1); i++ {
				v, err := ignition.GetIdx(ctx, iso, r, i)
				if err != nil {
					return V{}, err
				}
				if v.Kind() != kindUndef || i == 0 {
					t, err := ignition.ToStr(ctx, iso, v)
					if err != nil {
						return V{}, err
					}
					v = str(t)
				}
				caps = append(caps, v)
				if i == 0 {
					x, err := ignition.GetV(ctx, iso, r, "index")
					if err != nil {
						return V{}, err
					}
					f, err := ignition.ToInt(ctx, iso, x)
					if err != nil {
						return V{}, err
					}
					index = min(max(f, 0), float64(in.Len()))
				}
			}
			pos := int(index)
			groups, err := ignition.GetV(ctx, iso, r, "groups")
			if err != nil {
				return V{}, err
			}
			var t string
			if fn {
				args := append(append([]V(nil), caps...), intv(pos), s)
				if groups.Kind() != kindUndef {
					args = append(args, groups)
				}
				if len(args) > 65525 {
					return V{}, iso.throw("RangeError", "Too many arguments in function call (only 65525 allowed)")
				}
				v, err := iso.Call(ctx, rep, V{}, args)
				if err != nil {
					return V{}, err
				}
				if t, err = ignition.ToStr(ctx, iso, v); err != nil {
					return V{}, err
				}
			} else {
				if groups.Kind() != kindUndef {
					if groups, err = ignition.ToObj(iso, groups); err != nil {
						return V{}, err
					}
				}
				if t, err = iso.substitute(ctx, caps[0], s, pos, caps[1:], groups, rs); err != nil {
					return V{}, err
				}
			}
			if pos >= at {
				b.WriteString(in.Slice(at, pos))
				b.WriteString(t)
				at = min(pos+caps[0].StrLen(), in.Len())
			}
		}
		b.WriteString(in.Slice(at, in.Len()))
		return joinParts(true, b.String()), nil
	})
	def("", 1, value.SymSearch, func(ctx Ctx, this V, in *regexp.Input, s V, _ []V) (V, error) {
		if o := iso.plainRegExp(this); o != nil {
			c, err := iso.runRegExp(ctx, o.RegExpData().Prog.(*regexp.Program), in, s, 0)
			if err != nil || c == nil {
				return value.Smi(-1), err
			}
			return value.Smi(c[0]), nil
		}
		old, err := ignition.GetV(ctx, iso, this, "lastIndex")
		if err != nil {
			return V{}, err
		}
		if !value.SameValue(old, value.Smi(0)) {
			if err := ignition.Put(ctx, iso, this, "lastIndex", value.Smi(0)); err != nil {
				return V{}, err
			}
		}
		r, err := iso.regExpExec(ctx, this, in, s)
		if err != nil {
			return V{}, err
		}
		cur, err := ignition.GetV(ctx, iso, this, "lastIndex")
		if err != nil {
			return V{}, err
		}
		if !value.SameValue(cur, old) {
			if err := ignition.Put(ctx, iso, this, "lastIndex", old); err != nil {
				return V{}, err
			}
		}
		if r.Kind() == value.KindNull {
			return value.Smi(-1), nil
		}
		return ignition.GetV(ctx, iso, r, "index")
	})
	def("", 2, value.SymSplit, func(ctx Ctx, this V, in *regexp.Input, s V, a []V) (V, error) {
		limit := func() (uint32, error) {
			if arg(a, 1).Kind() == kindUndef {
				return 1<<32 - 1, nil
			}
			f, err := ignition.ToNumber(ctx, iso, a[1])
			return uint32(value.ToInt32(f)), err
		}
		var l []V
		// The valueOf of a limit can change the expression, so then every step
		// is done in its order.
		if o := iso.plainRegExp(this); o != nil && iso.ctorIsPlain(ctor) && arg(a, 1).Kind() != value.KindObject {
			// V8's split does not update the legacy RegExp statics.
			savedIn, savedLast := iso.re.in, iso.re.last
			savedCaps := append([]int32(nil), iso.re.caps...)
			defer func() {
				iso.re.in, iso.re.last, iso.re.caps = savedIn, savedLast, savedCaps
			}()
			pr := o.RegExpData().Prog.(*regexp.Program)
			if pr.Flags.Sticky {
				var err error
				if pr, err = iso.compileRegExp(o.RegExpData().Pattern, strings.Replace(o.RegExpData().Flags, "y", "", 1)); err != nil {
					return V{}, err
				}
			}
			lim, err := limit()
			if err != nil {
				return V{}, err
			}
			if lim == 0 {
				return iso.array(nil), nil
			}
			n := in.Len()
			if n == 0 {
				c, err := iso.runRegExp(ctx, pr, in, s, 0)
				if err != nil || c != nil {
					return iso.array(nil), err
				}
				return iso.array([]V{s}), nil
			}
			uni := pr.Flags.Unicode || pr.Flags.UnicodeSets
			from := 0
			for at := 0; at < n; {
				c, err := iso.runRegExp(ctx, pr, in, s, at)
				if err != nil {
					return V{}, err
				}
				if c == nil || int(c[0]) >= n {
					break
				}
				if int(c[1]) == from || c[1] == c[0] && int(c[0]) == from {
					at = in.Next(max(at, int(c[0])), uni)
					continue
				}
				l = append(l, str(in.Slice(from, int(c[0]))))
				if uint32(len(l)) == lim {
					return iso.array(l), nil
				}
				for i := 1; i < pr.NCap; i++ {
					l = append(l, capture(in, c, i))
					if uint32(len(l)) == lim {
						return iso.array(l), nil
					}
				}
				from = int(c[1])
				at = from
				if c[0] == c[1] {
					at = in.Next(at, uni)
				}
			}
			return iso.array(append(l, str(in.Slice(from, n)))), nil
		}
		k, err := iso.speciesCtor(ctx, this)
		if err != nil {
			return V{}, err
		}
		if k.Kind() == kindUndef {
			k = value.FromFunc(ctor)
		}
		fv, err := ignition.GetV(ctx, iso, this, "flags")
		if err != nil {
			return V{}, err
		}
		fl, err := ignition.ToStr(ctx, iso, fv)
		if err != nil {
			return V{}, err
		}
		nf := fl
		if !strings.Contains(fl, "y") {
			nf += "y"
		}
		r, err := iso.Construct(ctx, k, []V{this, str(nf)}, V{})
		if err != nil {
			return V{}, err
		}
		lim, err := limit()
		if err != nil {
			return V{}, err
		}
		if lim == 0 {
			return iso.array(nil), nil
		}
		n := in.Len()
		if n == 0 {
			z, err := iso.regExpExec(ctx, r, in, s)
			if err != nil {
				return V{}, err
			}
			if z.Kind() != value.KindNull {
				return iso.array(nil), nil
			}
			return iso.array([]V{s}), nil
		}
		from := 0
		for at := 0; at < n; {
			if err := ignition.Put(ctx, iso, r, "lastIndex", intv(at)); err != nil {
				return V{}, err
			}
			z, err := iso.regExpExec(ctx, r, in, s)
			if err != nil {
				return V{}, err
			}
			e := from
			if z.Kind() != value.KindNull {
				li, err := ignition.GetV(ctx, iso, r, "lastIndex")
				if err != nil {
					return V{}, err
				}
				if e, err = ignition.ToLength(ctx, iso, li); err != nil {
					return V{}, err
				}
				e = min(e, n)
			}
			if e == from {
				at = in.Next(at, isUni(fl))
				continue
			}
			l = append(l, str(in.Slice(from, at)))
			if uint32(len(l)) == lim {
				return iso.array(l), nil
			}
			from = e
			cn, err := ignition.LengthOf(ctx, iso, z)
			if err != nil {
				return V{}, err
			}
			for i := 1; i < cn; i++ {
				v, err := ignition.GetIdx(ctx, iso, z, i)
				if err != nil {
					return V{}, err
				}
				l = append(l, v)
				if uint32(len(l)) == lim {
					return iso.array(l), nil
				}
			}
			at = from
		}
		return iso.array(append(l, str(in.Slice(from, n)))), nil
	})
	iso.re.proto = p.Shape
	iso.re.slots = append([]V(nil), p.Slots...)
	cp := c.Shape.Lookup(value.SymSpecies.Key)
	iso.re.species = c.Slots[cp].Acc()
}

// ctorIsPlain reports whether RegExp[Symbol.species] is the original.
func (iso *Isolate) ctorIsPlain(ctor *value.Function) bool {
	c := ctor.Own(iso.shapes)
	i := c.Shape.Lookup(value.SymSpecies.Key)
	return i >= 0 && c.Slots[i].Acc() == iso.re.species
}

// escapeRegExp implements RegExp.escape.
func escapeRegExp(s string) string {
	const hex = "0123456789abcdef"
	var b []byte
	for i := 0; i < len(s); {
		r, n := value.DecodeRune(s[i:])
		first := i == 0
		i += n
		alnum := r >= '0' && r <= '9' || r|32 >= 'a' && r|32 <= 'z'
		switch {
		case first && alnum:
			b = append(b, '\\', 'x', hex[r>>4], hex[r&15])
		case strings.ContainsRune("^$\\.*+?()[]{}|/", r):
			b = append(b, '\\', byte(r))
		case r == '\t':
			b = append(b, '\\', 't')
		case r == '\n':
			b = append(b, '\\', 'n')
		case r == '\v':
			b = append(b, '\\', 'v')
		case r == '\f':
			b = append(b, '\\', 'f')
		case r == '\r':
			b = append(b, '\\', 'r')
		case r < 256 && (strings.ContainsRune(",-=<>#&!%:;@~'`\"", r) || value.IsSpace(r)):
			b = append(b, '\\', 'x', hex[r>>4], hex[r&15])
		case value.IsSpace(r) || r >= 0xd800 && r < 0xe000:
			b = append(b, '\\', 'u', hex[r>>12], hex[r>>8&15], hex[r>>4&15], hex[r&15])
		default:
			b = value.AppendRune(b, r)
		}
	}
	return string(b)
}
