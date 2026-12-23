package v8

import (
	"fmt"
	"strings"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// callSite is one captured stack frame.
type callSite struct {
	fn          *value.Function
	pc          int
	this        V
	ctor, async bool
	index       int // of the promise in a combinator, or -1
}

// trace is a captured stack. The text is made when somebody asks for it.
type trace struct {
	header string
	sites  []callSite
	val    V
	done   bool
}

// capture records the call stack, leaving out everything above and including
// function skip, or the first drop frames.
func (iso *Isolate) capture(limit, drop int, skip *value.Function) []callSite {
	c := iso.top
	if skip != nil {
		x := c
		for x != nil && x.Fn != skip {
			x = x.Up
		}
		if x != nil {
			c, drop = x.Up, 0
		} else if drop == 0 {
			return nil
		}
	}
	for ; drop > 0 && c != nil; drop-- {
		c = c.Up
	}
	var l []callSite
	p := iso.jobPromise
	for ; c != nil && len(l) < limit; c = c.Up {
		l = append(l, callSite{c.Fn, c.PC, c.This, c.Ctor, false, -1})
		if c.Up == iso.jobBase && c.Promise != nil {
			p = c.Promise
		}
	}
	// Then come the functions that await the result of this job.
	for n := 0; p != nil && len(l) < limit && n < 10000; n++ {
		switch w := p.Waiter.(type) {
		case *ignition.CallInfo:
			l = append(l, callSite{w.Fn, w.PC, w.This, false, true, -1})
			p = w.Promise
		case promiseLink:
			if w.fn != nil {
				l = append(l, callSite{w.fn, 0, value.FromFunc(iso.promiseCtor), false, true, w.i})
			}
			p = w.next
		default:
			p = nil
		}
	}
	return l
}

func (iso *Isolate) toplevel(s *callSite) bool {
	return s.this.IsNullish() || s.this.Kind == value.KindHole || s.this.Kind == value.KindObject && s.this.Obj() == iso.global
}

func (s *callSite) typeName() string {
	switch s.this.Kind {
	case value.KindUndefined, value.KindNull, value.KindHole:
		return ""
	case value.KindFunction:
		if s.this.Fn().IsClass || s.this.Fn().New != nil {
			return s.this.Fn().Name
		}
		return "Function"
	case value.KindArray:
		return "Array"
	case value.KindString:
		return "String"
	case value.KindSmi, value.KindNumber:
		return "Number"
	case value.KindBool:
		return "Boolean"
	case value.KindObject:
		return ignition.CtorName(s.this.Obj())
	}
	return "Object"
}

func (s *callSite) name() string {
	if s.fn.Name == "<script>" {
		return ""
	}
	return s.fn.Name
}

func (s *callSite) ba() *ignition.BytecodeArray {
	b, _ := s.fn.Bytecode.(*ignition.BytecodeArray)
	return b
}

// position returns the script, line and column of the frame.
func (s *callSite) position() (file string, offset, line, col int) {
	b := s.ba()
	if b == nil || b.Src() == nil {
		return "", 0, 0, 0
	}
	src := b.Src()
	start, end, _ := b.Pos(s.pc)
	if s.pc < len(b.Code) && end <= len(src.Text) {
		switch b.Code[s.pc].Op {
		case ignition.OpCallProperty, ignition.OpCallPropertySpread:
			// The name of the method.
			i := end
			for i > start && identByte(src.Text[i-1]) {
				i--
			}
			if i > start && i < end {
				start = i
			}
		case ignition.OpConstruct, ignition.OpConstructSpread:
			if i := strings.LastIndex(src.Text[:start], "new"); i >= 0 && strings.TrimSpace(src.Text[i+3:start]) == "" {
				start = i
			}
		}
	}
	line, col = src.Line(min(start, len(src.Text)))
	return src.Name, start, line, col
}

func identByte(c byte) bool {
	return c == '_' || c == '$' || c == '#' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func isIdent(s string) bool {
	for i := 0; i < len(s); i++ {
		if !identByte(s[i]) || i == 0 && s[i] >= '0' && s[i] <= '9' {
			return false
		}
	}
	return s != ""
}

func (iso *Isolate) siteString(s *callSite) string {
	file, _, line, col := s.position()
	loc := file
	if loc == "" {
		loc = "<anonymous>"
	}
	if line > 0 {
		loc = fmt.Sprintf("%s:%d:%d", loc, line, col)
	}
	fn := s.name()
	switch {
	case s.index >= 0:
		return fmt.Sprintf("async Promise.%s (index %d)", fn, s.index)
	case s.async:
		if fn == "" {
			fn = "<anonymous>"
		}
		return "async " + fn + " (" + loc + ")"
	case s.ctor:
		if fn == "" {
			fn = "<anonymous>"
		}
		return "new " + fn + " (" + loc + ")"
	case !iso.toplevel(s):
		t := s.typeName()
		switch {
		case fn == "" && t != "":
			fn = t + ".<anonymous>"
		case fn == "":
			fn = "<anonymous>"
		case t != "" && t != fn && isIdent(strings.TrimPrefix(fn, "#")):
			fn = t + "." + fn
		}
		return fn + " (" + loc + ")"
	case fn == "":
		return loc
	}
	return fn + " (" + loc + ")"
}

func (iso *Isolate) errorCtor() *value.Object {
	c, _ := iso.errProto.Get("constructor")
	return c.Object(iso.shapes)
}

// stackLimit is Error.stackTraceLimit, or -1 if stacks are not wanted.
func (iso *Isolate) stackLimit() int {
	c := iso.errorCtor()
	if c == nil {
		return 10
	}
	d := c.GetOwnDescriptor("stackTraceLimit")
	if d == nil || !d.Value.IsNumeric() || d.Value.Kind == value.KindBigInt {
		return -1
	}
	return min(max(int(d.Value.ToNumber()), 0), maxFrames)
}

func (iso *Isolate) formatTrace(ctx Ctx, o V, t *trace) (V, error) {
	if t.done {
		return t.val, nil
	}
	t.done = true
	if c := iso.errorCtor(); c != nil && !iso.preparing && ctx != nil {
		if f, ok := c.Get("prepareStackTrace"); ok && f.IsCallable() {
			sites := make([]V, len(t.sites))
			for i := range t.sites {
				s := iso.newObj(iso.protos["CallSite"])
				s.Data = &t.sites[i]
				sites[i] = value.FromObject(s)
			}
			iso.preparing = true
			v, err := iso.Call(ctx, f, c.Self(), []V{o, iso.array(sites)})
			iso.preparing = false
			t.val = v
			return v, err
		}
	}
	var b strings.Builder
	b.WriteString(t.header)
	for i := range t.sites {
		b.WriteString("\n    at ")
		b.WriteString(iso.siteString(&t.sites[i]))
	}
	t.val = str(b.String())
	return t.val, nil
}

type tracer interface{ stackTrace() *trace }

func (t *trace) stackTrace() *trace { return t }

// addStack gives o its stack property.
func (iso *Isolate) addStack(o *value.Object, header string, sites []callSite) {
	t := &trace{header: header, sites: sites}
	if o.Data == nil {
		o.Data = t
		o.Define("stack", V{Kind: value.KindAccessor, Ref: iso.stackAccessor()}, value.Configurable|value.AccessorProp)
		return
	}
	v, _ := iso.formatTrace(nil, o.Self(), t)
	o.Define("stack", v, value.HiddenFlags)
}

func (iso *Isolate) stackAccessor() *value.Accessor {
	return &value.Accessor{Get: iso.intr["stackGet"], Set: iso.intr["stackSet"]}
}

// MakeError constructs a JS Error (or TypeError/ReferenceError/RangeError/SyntaxError)
// object with a V8-formatted `.stack` trace.
func (iso *Isolate) MakeError(name, msg string) V {
	proto := iso.errProtos[name]
	if proto == nil {
		proto, name = iso.errProto, "Error"
	}
	o := iso.newObj(proto)
	o.IsError = true
	header := name
	if msg != "" {
		header += ": " + msg
	}
	if n := iso.stackLimit(); n >= 0 {
		iso.addStack(o, header, iso.capture(n, 0, nil))
	}
	o.Define("message", str(msg), value.HiddenFlags)
	return value.FromObject(o)
}

// errorString implements Error.prototype.toString.
func (iso *Isolate) errorString(ctx Ctx, this V) (string, error) {
	get := func(k, def string) (string, error) {
		v, err := ignition.GetV(ctx, iso, this, k)
		if err != nil || v.Kind == kindUndef {
			return def, err
		}
		return ignition.ToStr(ctx, iso, v)
	}
	n, err := get("name", "Error")
	if err != nil {
		return "", err
	}
	m, err := get("message", "")
	switch {
	case err != nil:
		return "", err
	case n == "":
		return m, nil
	case m == "":
		return n, nil
	}
	return n + ": " + m, nil
}

func (iso *Isolate) installErrors() {
	iso.intr["stackGet"] = iso.fn("stack", 0, func(ctx Ctx, this V, _ []V) (V, error) {
		for o := this.Object(iso.shapes); o != nil; o = o.Proto {
			if t, ok := o.Data.(tracer); ok {
				return iso.formatTrace(ctx, o.Self(), t.stackTrace())
			}
		}
		return V{}, nil
	})
	iso.intr["stackSet"] = iso.fn("stack", 1, func(_ Ctx, this V, a []V) (V, error) {
		if o := this.Object(iso.shapes); o != nil {
			if t, ok := o.Data.(tracer); ok {
				t.stackTrace().val, t.stackTrace().done = arg(a, 0), true
			} else {
				o.Define("stack", arg(a, 0), value.DefaultFlags)
			}
		}
		return V{}, nil
	})
	var base *value.Function
	define := func(name string, n int, proto *value.Object, init func(ctx Ctx, o *value.Object, a []V) error) {
		msgAt := n - 1
		var self *value.Function
		mk := func(ctx Ctx, nt V, a []V) (V, error) {
			if nt.Kind == kindUndef {
				nt = value.FromFunc(self)
			}
			o, err := iso.newFrom(ctx, nt, proto)
			if err != nil {
				return V{}, err
			}
			o.IsError = true
			var sites []callSite
			limit := iso.stackLimit()
			if limit >= 0 {
				var skip *value.Function
				if nt.Kind == value.KindFunction {
					skip = nt.Fn()
				}
				sites = iso.capture(limit, 1, skip)
			}
			if limit >= 0 {
				o.Data = &trace{sites: sites}
				o.Define("stack", V{Kind: value.KindAccessor, Ref: iso.stackAccessor()}, value.Configurable|value.AccessorProp)
			}
			if m := arg(a, msgAt); m.Kind != kindUndef {
				s, err := ignition.ToStr(ctx, iso, m)
				if err != nil {
					return V{}, err
				}
				o.Define("message", str(s), value.HiddenFlags)
			}
			if opt := arg(a, msgAt+1); opt.IsObject() {
				has, err := ignition.Has(ctx, iso, opt, "cause")
				if err != nil {
					return V{}, err
				}
				if has {
					c, err := ignition.GetV(ctx, iso, opt, "cause")
					if err != nil {
						return V{}, err
					}
					o.Define("cause", c, value.HiddenFlags)
				}
			}
			if init != nil {
				if err := init(ctx, o, a); err != nil {
					return V{}, err
				}
			}
			if t, ok := o.Data.(*trace); ok {
				t.header, err = iso.errorString(ctx, value.FromObject(o))
				if err != nil {
					t.header = name
				}
			}
			return value.FromObject(o), nil
		}
		self = iso.ctor(name, n, proto, func(ctx Ctx, _ V, a []V) (V, error) { return mk(ctx, V{}, a) }, mk)
		proto.Define("name", str(name), value.HiddenFlags)
		proto.Define("message", str(""), value.HiddenFlags)
		iso.errProtos[name] = proto
		if base == nil {
			base = self
		} else {
			self.Own(iso.shapes).Proto = base.Own(iso.shapes)
		}
	}
	define("Error", 1, iso.errProto, nil)
	for _, n := range []string{"EvalError", "RangeError", "ReferenceError", "SyntaxError", "TypeError", "URIError"} {
		define(n, 1, iso.newObj(iso.errProto), nil)
	}
	define("AggregateError", 2, iso.newObj(iso.errProto), func(ctx Ctx, o *value.Object, a []V) error {
		l, err := ignition.List(ctx, iso, arg(a, 0))
		if err == nil {
			o.Define("errors", iso.array(l), value.HiddenFlags)
		}
		return err
	})
	define("SuppressedError", 3, iso.newObj(iso.errProto), func(_ Ctx, o *value.Object, a []V) error {
		o.Define("error", arg(a, 0), value.HiddenFlags)
		o.Define("suppressed", arg(a, 1), value.HiddenFlags)
		return nil
	})
	c := base.Own(iso.shapes)
	c.Define("stackTraceLimit", value.Smi(10), value.DefaultFlags)
	iso.method(c, "captureStackTrace", 2, func(ctx Ctx, _ V, a []V) (V, error) {
		o := arg(a, 0)
		if !o.IsObject() {
			return V{}, iso.typeError("Invalid object passed to captureStackTrace")
		}
		limit := iso.stackLimit()
		if limit < 0 {
			return V{}, nil
		}
		x := o.Object(iso.shapes)
		if x.NoExt && !x.HasOwn("stack") {
			return V{}, iso.typeError("Cannot define property stack, object is not extensible")
		}
		var skip *value.Function
		drop := 1
		if f := arg(a, 1); f.Kind == value.KindFunction {
			skip, drop = f.Fn(), 0
		}
		header, err := iso.errorString(ctx, o)
		if err != nil {
			header = ignition.Describe(o)
		}
		t := &trace{header: header, sites: iso.capture(limit, drop, skip)}
		// The trace belongs to the property, so that objects with other data
		// can have one as well.
		get := iso.fn("stack", 0, func(ctx Ctx, _ V, _ []V) (V, error) { return iso.formatTrace(ctx, o, t) })
		set := iso.fn("stack", 1, func(_ Ctx, _ V, a []V) (V, error) { t.val, t.done = arg(a, 0), true; return V{}, nil })
		x.Define("stack", V{Kind: value.KindAccessor, Ref: &value.Accessor{Get: get, Set: set}}, value.Configurable|value.AccessorProp)
		return V{}, nil
	})
	iso.method(c, "isError", 1, func(_ Ctx, _ V, a []V) (V, error) {
		v := arg(a, 0)
		return boolv(v.Kind == value.KindObject && v.Obj().IsError), nil
	})
	iso.method(iso.errProto, "toString", 0, func(ctx Ctx, this V, _ []V) (V, error) {
		if !this.IsObject() {
			return V{}, iso.incompatible("Error.prototype.toString", this)
		}
		s, err := iso.errorString(ctx, this)
		return str(s), err
	})
	iso.installCallSite()
}

func (iso *Isolate) installCallSite() {
	p := iso.newObj(iso.objProto)
	iso.protos["CallSite"] = p
	def := func(name string, f func(s *callSite) V) {
		iso.method(p, name, 0, func(_ Ctx, this V, _ []V) (V, error) {
			if this.Kind == value.KindObject {
				if s, ok := this.Obj().Data.(*callSite); ok {
					return f(s), nil
				}
			}
			return V{}, iso.typeError("CallSite method %s expects CallSite as receiver", name)
		})
	}
	orNull := func(s string) V {
		if s == "" {
			return value.Null()
		}
		return str(s)
	}
	def("getColumnNumber", func(s *callSite) V {
		if _, _, l, c := s.position(); l > 0 {
			return intv(c)
		}
		return value.Null()
	})
	def("getLineNumber", func(s *callSite) V {
		if _, _, l, _ := s.position(); l > 0 {
			return intv(l)
		}
		return value.Null()
	})
	def("getPosition", func(s *callSite) V { _, o, _, _ := s.position(); return intv(o) })
	def("getEvalOrigin", func(s *callSite) V { return V{} })
	file := func(s *callSite) V {
		f, _, _, _ := s.position()
		if f == "" {
			return V{}
		}
		return str(f)
	}
	def("getFileName", file)
	def("getScriptNameOrSourceURL", file)
	def("getScriptHash", func(*callSite) V { return str("") })
	def("getEnclosingLineNumber", func(s *callSite) V { _, _, l, _ := s.position(); return intv(l) })
	def("getEnclosingColumnNumber", func(s *callSite) V { _, _, _, c := s.position(); return intv(c) })
	def("getPromiseIndex", func(s *callSite) V {
		if s.index < 0 {
			return value.Null()
		}
		return intv(s.index)
	})
	def("getFunction", func(s *callSite) V {
		if s.fn.Strict {
			return V{}
		}
		return value.FromFunc(s.fn)
	})
	def("getThis", func(s *callSite) V {
		if s.fn.Strict {
			return V{}
		}
		return s.this
	})
	def("getFunctionName", func(s *callSite) V { return orNull(s.name()) })
	def("getMethodName", func(s *callSite) V {
		if iso.toplevel(s) {
			return value.Null()
		}
		return orNull(s.fn.Name)
	})
	def("getTypeName", func(s *callSite) V {
		if t := s.typeName(); t != "" {
			return str(t)
		}
		if s.fn.Strict {
			return value.Null()
		}
		return str("Object")
	})
	def("isAsync", func(s *callSite) V { return boolv(s.async) })
	def("isConstructor", func(s *callSite) V { return boolv(s.ctor) })
	def("isEval", func(s *callSite) V { b := s.ba(); return boolv(b != nil && b.IsEval) })
	def("isNative", func(s *callSite) V { return boolv(s.ba() == nil) })
	def("isPromiseAll", func(s *callSite) V { return boolv(s.index >= 0 && s.fn.Name == "all") })
	def("isToplevel", func(s *callSite) V { return boolv(iso.toplevel(s)) })
	def("toString", func(s *callSite) V { return str(iso.siteString(s)) })
}
