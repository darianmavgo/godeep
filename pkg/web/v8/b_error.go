package v8

import (
	"errors"
	"fmt"
	"strings"

	"godeep/pkg/web/v8/ast"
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
	stop        int // 1 + where it has stopped for the debugger, or 0
	hidden      bool
	method      string
	of          *Isolate   // of another page, or nil
	wasm        *wasmPlace // if fn has called WebAssembly, for each function of it
}

// trace is a captured stack. The text is made when somebody asks for it.
type trace struct {
	header string
	lazy   bool // name is read again when the stack is first read
	msg    string
	sites  []callSite
	all    []callSite // for tools, which show more of them than the script does
	led    *Chain     // to the call, if somebody wants to know
	val    V
	done   bool
}

// hiddenFrame reports builtins that V8 leaves out of stack traces.
func (iso *Isolate) hiddenFrame(fn *value.Function) bool {
	if fn == nil {
		return false
	}
	if fn.Bytecode != nil {
		b, ok := fn.Bytecode.(*ignition.BytecodeArray)
		return ok && b.Src() != nil && b.Src().Internal
	}
	if fn.Bound != nil || strings.HasPrefix(fn.Name, "__") { // the host's own
		return true
	}
	if iso.hiddenFns == nil {
		iso.hiddenFns = map[*value.Function]bool{}
		add := func(o *value.Object, k string) {
			if o == nil {
				return
			}
			if v, ok := o.Get(k); ok && v.Kind() == value.KindFunction {
				iso.hiddenFns[v.Fn()] = true
			}
		}
		add(iso.funcProto, "call")
		add(iso.funcProto, "apply")
		if r, ok := iso.global.Get("Reflect"); ok && r.Kind() == value.KindObject {
			add(r.Obj(), "apply")
			add(r.Obj(), "construct")
		}
	}
	return iso.hiddenFns[fn]
}

// site is the place that c is at.
func (iso *Isolate) site(c *ignition.CallInfo) callSite {
	s := callSite{fn: c.Fn, pc: c.PC, this: c.This, ctor: c.Ctor, index: -1}
	if d := iso.dbg; d != nil && c == d.at {
		if b := breakAt(d.info(codeOf(c)), c.PC); b != nil {
			s.stop = b.At + 1
		}
	}
	return s
}

// ScriptPlace is what the innermost function of the page's own scripts is at: the script,
// and the line and column from 1. ok is false if none runs.
func (iso *Isolate) ScriptPlace() (file string, line, col int, ok bool) {
	for c := iso.top; c != nil; c = c.Up {
		if c.Fn == nil || c.Fn.Bytecode == nil || iso.hiddenFrame(c.Fn) {
			continue
		}
		s := iso.site(c)
		file, _, line, col = s.position()
		return file, line, col, line > 0
	}
	return "", 0, 0, false
}

// ScriptAt is ScriptPlace with the script itself, which has its number then.
func (iso *Isolate) ScriptAt() (s *Script, line, col int) {
	for c := iso.top; c != nil; c = c.Up {
		if c.Fn == nil || c.Fn.Bytecode == nil || iso.hiddenFrame(c.Fn) {
			continue
		}
		at := iso.site(c)
		if b := at.ba(); b != nil && b.Src() != nil {
			_, _, line, col = at.position()
			iso.numbered(b.Src())
			return b.Src(), line, col
		}
		break
	}
	return nil, 0, 0
}

// helps reports whether c is a function of the engine that one of the host's own scripts
// helps reports whether w is at a function of the engine that one of the host's own scripts
// has called: in a browser there is C++ in its place, which stacks don't show.
func (w walk) helps() bool {
	if w.c.Fn == nil || w.c.Fn.Bytecode != nil {
		return false
	}
	w.up()
	return w.c != nil && w.c.Fn != nil && w.c.Fn.Bytecode != nil && w.iso.hiddenFrame(w.c.Fn)
}

// capture records the call stack, leaving out everything above and including
// function skip, or the first drop frames.
func (iso *Isolate) capture(limit, drop int, skip *value.Function) []callSite {
	w := iso.walk()
	if skip != nil {
		x := w
		for x.c != nil && x.c.Fn != skip {
			x.up()
		}
		if x.c != nil {
			x.up()
			w, drop = x, 0
		} else if drop == 0 {
			return nil
		}
	}
	for ; drop > 0 && w.c != nil; drop-- {
		w.up()
	}
	var l []callSite
	p, of := w.iso.jobPromise, w.iso
	for ; w.c != nil && len(l) < limit; w.up() {
		if w.iso != of {
			p, of = w.iso.jobPromise, w.iso
		}
		c := w.c
		if of.hiddenFrame(c.Fn) || w.helps() {
			continue
		}
		if in, ok := of.wasmSites(c); ok || len(in) > 0 {
			for i := range in {
				if in[i].of = nil; of != iso {
					in[i].of = of
				}
			}
			l = append(l, in[:min(len(in), limit-len(l))]...)
			if ok || len(l) == limit {
				continue
			}
		}
		l = append(l, w.site(iso))

		if c.Up == of.jobBase && c.Promise != nil {
			p = c.Promise
		}
	}
	// Then come the functions that await the result of this job.
	if of == iso {
		of = nil
	}
	for n := 0; p != nil && len(l) < limit && n < 10000; n++ {
		waiter := p.Waiter
		if w, ok := waiter.(waiters); ok && len(w) == 1 {
			waiter = w[0]
		}
		switch w := waiter.(type) {
		case *ignition.CallInfo:
			l = append(l, callSite{fn: w.Fn, pc: w.PC, this: w.This, async: true, index: -1, of: of})
			p = w.Promise
		case promiseLink:
			if w.fn != nil {
				l = append(l, callSite{fn: w.fn, this: value.FromFunc(iso.promiseCtor), async: true, index: int(w.i), of: of})
			}
			p = w.next
		default:
			p = nil
		}
	}
	// The first strict frame hides getFunction and getThis of itself and of
	// every frame below it.
	poisoned := false
	for i := range l {
		s := &l[i]
		if s.index >= 0 || s.wasm != nil {
			continue
		}
		if s.of != nil { // its objects are no good here
			s.hidden = true
			continue
		}
		if s.fn != nil && s.fn.Strict {
			poisoned = true
		}
		s.hidden = poisoned
	}
	return l
}

// captureBoth is capture, and what of it a tool wants to know.
func (iso *Isolate) captureBoth(limit, drop int, skip *value.Function) (l, all []callSite) {
	if iso.thrownFrom <= limit {
		l = iso.capture(limit, drop, skip)
		return l, l[:min(iso.thrownFrom, len(l))]
	}
	all = iso.capture(iso.thrownFrom, drop, skip)
	return all[:min(limit, len(all))], all
}

func (iso *Isolate) toplevel(s *callSite) bool {
	if s.wasm != nil {
		return false
	}
	iso = iso.ours(s)
	if b := s.ba(); b != nil && b.Src() != nil && b.Src().Typed && b.IsEval {
		return true
	}
	return s.this.IsNullish() || s.this.Kind() == value.KindHole || s.this.Kind() == value.KindObject && s.this.Obj() == iso.globalOf(s.fn)
}

func (s *callSite) typeName() string {
	switch s.this.Kind() {
	case value.KindUndefined, value.KindNull, value.KindHole:
		return ""
	case value.KindFunction:
		f := s.this.Fn()
		if f.Name != "" {
			return f.Name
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
		if s.this.Obj().ProxyData() != nil {
			return "Proxy"
		}
		o := s.this.Obj()
		if p := o.Proto; p != nil && p.ProxyData() == nil {
			// What a function without a superclass has made is named after that, whatever its tag.
			if d := p.GetOwnDescriptor("constructor"); d != nil && !d.IsAccessor() && d.Value.Kind() == value.KindFunction {
				f := d.Value.Fn()
				if b, ok := f.Bytecode.(*ignition.BytecodeArray); ok && !b.IsDerived && f.Name != "" && f.Name != "Object" {
					return f.Name
				}
			}
		}
		for p := o; p != nil && p.ProxyData() == nil; p = p.Proto {
			if d := p.GetOwnDescriptor(value.SymToStringTag.Key); d != nil && !d.IsAccessor() && d.Value.Kind() == value.KindString {
				return d.Value.Str()
			}
			if p == o { // a prototype is no instance of its own constructor
				continue
			}
			if d := p.GetOwnDescriptor("constructor"); d != nil && !d.IsAccessor() && d.Value.Kind() == value.KindFunction {
				if n := d.Value.Fn().Name; n != "" && n != "Object" {
					return n
				}
			}
		}
		if o.Data == nil {
			return "Object"
		}
		return ignition.CtorName(o)
	}
	return "Object"
}

// inferredMethod finds the property of the receiver that holds an anonymous
// function, as V8 does when it prints a stack frame.
func (iso *Isolate) inferredMethod(s *callSite) string {
	iso = iso.ours(s)
	var o *value.Object
	switch s.this.Kind() {
	case value.KindObject:
		o = s.this.Obj()
	case value.KindFunction:
		o = s.this.Object(iso.shapes)
	case value.KindArray:
		o = iso.arrProto
	case value.KindString:
		o = iso.strProto
	case value.KindSmi, value.KindNumber:
		o = iso.numProto
	case value.KindBool:
		o = iso.boolProto
	default:
		return ""
	}
	is := func(p *value.Object, k string) bool {
		i := p.Shape.Lookup(k)
		return i >= 0 && p.Slots[i].Kind() == value.KindFunction && p.Slots[i].Fn() == s.fn
	}
	own := s.fn.Name
	if own == "" {
		own = s.inferred()
		own = own[strings.LastIndexByte(own, '.')+1:]
	}
	if own != "" {
		for p, depth := o, 0; p != nil && depth < 10 && p.ProxyData() == nil; p, depth = p.Proto, depth+1 {
			if p.Shape.Lookup(own) >= 0 {
				if is(p, own) {
					s.method = own
					return own
				}
				break
			}
		}
	}
	found := ""
	for depth := 0; o != nil && depth < 10 && o.ProxyData() == nil; depth++ {
		for _, k := range o.OwnKeys(false) {
			if value.IsSymbolKey(k) || k == found || !is(o, k) {
				continue
			}
			if found != "" { // it has two names
				return ""
			}
			found = k
		}
		o = o.Proto
	}
	if found != "" {
		s.method = found
		return found
	}
	return s.method
}

func (s *callSite) name() string {
	if s.wasm != nil {
		n, _ := s.wasm.src.Wasm.Inspect().FuncName(s.wasm.fn)
		return n
	}
	if s.fn.Name == "<script>" {
		return ""
	}
	if p := s.fn.Props; p != nil {
		if d := p.GetOwnDescriptor("name"); d != nil && d.Value.Kind() == value.KindString {
			return d.Value.Str()
		}
	}
	return s.fn.Name
}

// inferred names an anonymous function after what it was assigned to, such
// as Foo.bar for Foo.prototype.bar = function() {}.
func (s *callSite) inferred() string {
	b := s.ba()
	if b == nil || b.Src() == nil || b.IsEval || b.Name == "<script>" || b.Start() > len(b.Src().Text) {
		return ""
	}
	before := b.Src().Text[:b.Start()]
	before, ok := strings.CutSuffix(strings.TrimRight(before, " \t\r\n("), "=")
	if !ok {
		return ""
	}
	before = strings.TrimRight(before, " \t\r\n")
	i := len(before)
	for i > 0 && (before[i-1] == '.' || before[i-1] == '$' || before[i-1] == '_' || before[i-1] >= 0x80 ||
		before[i-1]|0x20 >= 'a' && before[i-1]|0x20 <= 'z' || before[i-1] >= '0' && before[i-1] <= '9') {
		i--
	}
	name := strings.ReplaceAll(strings.TrimPrefix(before[i:], "this."), ".prototype.", ".")
	if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") {
		return ""
	}
	return name
}

func (s *callSite) ba() *ignition.BytecodeArray {
	b, _ := s.fn.Bytecode.(*ignition.BytecodeArray)
	return b
}

// position returns the script, line and column of the frame.
func (s *callSite) position() (file string, offset, line, col int) {
	if s.wasm != nil {
		return s.wasm.src.Name, s.wasm.at, 1, s.wasm.at + 1
	}
	b := s.ba()
	if b == nil || b.Src() == nil {
		return "", 0, 0, 0
	}
	if s.stop > 0 {
		line, col = b.Src().Own(s.stop - 1)
		return b.Src().Name, s.stop - 1, line, col
	}
	file, offset, _, _ = position(b, s.pc)
	line, col = b.Src().Own(min(offset, len(b.Src().Text)))
	return file, offset, line, col
}

// position is the place in the document of the script, which messages have.
func position(b *ignition.BytecodeArray, pc int) (file string, offset, line, col int) {
	src := b.Src()
	start := b.Where(pc)
	line, col = src.Line(min(start, len(src.Text)))
	return src.Name, start, line, col
}

// Where says where err was thrown: the script, and the line and column in it.
// All are empty if that is not known.
func (iso *Isolate) Where(err error) (script string, line, col int) {
	var se *ast.SyntaxError
	if errors.As(err, &se) {
		return se.File, se.Line, se.Col
	}
	var je *ignition.JSException
	if !errors.As(err, &je) {
		return "", 0, 0
	}
	if je.At != nil {
		return je.At.Script, je.At.Line, je.At.Col
	}
	if b := je.Code; b != nil && b.Src() != nil && !b.Src().Internal {
		script, _, line, col = position(b, je.PC)
		return script, line, col
	}
	// An error knows where it was made.
	if o := je.Val.Obj(); je.Val.Kind() == value.KindObject && o != nil {
		if t := traceOf(o); t != nil {
			for i := range t.sites {
				if s := &t.sites[i]; s.ba() != nil && !iso.hiddenFrame(s.fn) {
					script, at, _, _ := s.position()
					line, col = s.ba().Src().Line(min(at, len(s.ba().Src().Text)))
					return script, line, col
				}
			}
		}
	}
	return "", 0, 0
}

// Caught returns v as the exception that a script has just caught, with where
// it was thrown.
func (iso *Isolate) Caught(v V) *ignition.JSException { return iso.frames.Caught(v) }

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

func (s *callSite) inEval() bool {
	b := s.ba()
	if b == nil {
		return false
	}
	return b.IsEval || b.Src() != nil && (b.Src().FromEval || b.Src().EvalOrigin != "")
}

func (s *callSite) evalOrigin() string {
	b := s.ba()
	if b == nil || b.Src() == nil {
		return ""
	}
	return b.Src().EvalOrigin
}

// evalOrigin describes the call that is compiling eval code.
func (iso *Isolate) evalOrigin() string {
	c := iso.top
	for c != nil && (c.Fn == nil || c.Fn.Bytecode == nil) {
		c = c.Up
	}
	if c == nil {
		return "eval"
	}
	s := iso.site(c)
	fn := s.name()
	if b := s.ba(); fn == "" || b != nil && b.IsEval {
		fn = "<anonymous>"
	}
	file, _, line, col := s.position()
	if s.stop > 0 && s.pc == 0 {
		line, col = s.ba().Src().Own(0) // V8 takes the offset 0 in the code for one in the source
	}
	loc := "<anonymous>"
	if line > 0 {
		loc = fmt.Sprintf("%s:%d:%d", file, line, col)
	}
	if o := s.evalOrigin(); o != "" {
		loc = o
	}
	return "eval at " + fn + " (" + loc + ")"
}

func (iso *Isolate) siteString(s *callSite) string {
	if s.wasm != nil {
		return s.wasm.siteString()
	}
	file, _, line, col := s.position()
	loc := file
	if loc == "" {
		loc = "<anonymous>"
	}
	if line > 0 {
		loc = fmt.Sprintf("%s:%d:%d", loc, line, col)
	}
	if o := s.evalOrigin(); o != "" {
		loc = o + ", " + loc
	}
	fn := s.name()
	if fn == "" {
		fn = s.inferred()
	}
	switch {
	case s.index >= 0:
		return fmt.Sprintf("async Promise.%s (index %d)", fn, s.index)
	case s.async:
		if fn == "" {
			return "async " + loc
		}
		return "async " + fn + " (" + loc + ")"
	case s.ctor:
		if fn == "" {
			fn = "<anonymous>"
		}
		return "new " + fn + " (" + loc + ")"
	case !iso.toplevel(s):
		t := s.typeName()
		m := iso.inferredMethod(s)
		alias := ""
		accessor := strings.HasPrefix(fn, "get ") || strings.HasPrefix(fn, "set ")
		if accessor {
			t = ""
		} else if fn == "" {
			fn = m
		} else if m != "" && m != fn && !strings.HasSuffix(fn, "."+m) {
			alias = " [as " + m + "]"
		}
		switch {
		case fn == "" && t != "":
			fn = t + ".<anonymous>"
		case fn == "":
			fn = "<anonymous>"
		case t != "" && t != fn && fn[0] != '#' && isIdent(fn):
			fn = t + "." + fn
		}
		fn += alias
		return fn + " (" + loc + ")"
	case fn == "":
		if s.inEval() {
			return "eval (" + loc + ")"
		}
		return loc
	case fn == "anonymous" && s.inEval():
		return "eval (" + loc + ")"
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
	if d == nil || !d.Value.IsNumeric() || d.Value.Kind() == value.KindBigInt {
		return -1
	}
	n := d.Value.ToNumber()
	if n != n || n <= 0 {
		return 0
	}
	if n >= maxFrames {
		return maxFrames
	}
	return int(n)
}

func (iso *Isolate) formatTrace(ctx Ctx, o V, t *trace) (V, error) {
	if t.done {
		return t.val, nil
	}
	t.done = true
	if t.lazy && ctx != nil {
		n := "Error"
		if v, err := ignition.GetV(ctx, iso, o, "name"); err == nil && v.Kind() != kindUndef {
			if s, err := ignition.ToStr(ctx, iso, v); err == nil {
				n = s
			}
		}
		switch {
		case n == "":
			t.header = t.msg
		case t.msg == "":
			t.header = n
		default:
			t.header = n + ": " + t.msg
		}
	}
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

func traceOf(o *value.Object) *trace {
	if t, ok := o.Data.(tracer); ok {
		return t.stackTrace()
	}
	return nil
}

func (t *trace) stackTrace() *trace { return t }

// addStack gives o its stack property.
func (iso *Isolate) addStack(o *value.Object, header string, sites, all []callSite) {
	t := &trace{header: header, sites: sites, all: all, led: iso.LedHere()}
	if o.Data == nil {
		o.Data = t
		o.Define("stack", value.FromAccessor(iso.stackAccessor()), value.Configurable|value.AccessorProp)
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
	drop := 0
	if name == ignition.EarlyError {
		name, drop = "SyntaxError", 1
	}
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
		sites, all := iso.captureBoth(n, drop, nil)
		iso.addStack(o, header, sites, all)
	}
	o.Define("message", str(msg), value.HiddenFlags)
	return value.FromObject(o)
}

// errorString implements Error.prototype.toString.
func (iso *Isolate) errorString(ctx Ctx, this V) (string, error) {
	get := func(k, def string) (string, error) {
		v, err := ignition.GetV(ctx, iso, this, k)
		if err != nil || v.Kind() == kindUndef {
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
		if this.Kind() != value.KindObject {
			return V{}, nil
		}
		o := this.Obj()
		if o.ProxyData() != nil {
			return V{}, nil
		}
		if t, ok := o.Data.(tracer); ok {
			return iso.formatTrace(ctx, o.Self(), t.stackTrace())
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
			if nt.Kind() == kindUndef {
				nt = value.FromFunc(self)
			}
			o, err := iso.newFrom(ctx, nt, proto)
			if err != nil {
				return V{}, err
			}
			o.IsError = true
			var sites, all []callSite
			limit := iso.stackLimit()
			if limit >= 0 {
				var skip *value.Function
				if nt.Kind() == value.KindFunction {
					skip = nt.Fn()
				}
				sites, all = iso.captureBoth(limit, 1, skip)
			}
			if limit >= 0 {
				o.Data = &trace{sites: sites, all: all, led: iso.LedHere()}
				o.Define("stack", value.FromAccessor(iso.stackAccessor()), value.Configurable|value.AccessorProp)
			} else if iso.thrownFrom > 0 {
				_, all = iso.captureBoth(0, 1, nil)
				o.Data = &trace{all: all, led: iso.LedHere()}
			}
			if m := arg(a, msgAt); m.Kind() != kindUndef {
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
				t.lazy = true
				if m, err := ignition.GetV(ctx, iso, value.FromObject(o), "message"); err == nil && m.Kind() != kindUndef {
					t.msg, _ = ignition.ToStr(ctx, iso, m)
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
	iso.defineError = define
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
		if real, home := iso.realOf(o); home != iso { // of another frame: it gets the text, as this page has made it
			skip, drop := (*value.Function)(nil), 1
			if f := arg(a, 1); f.Kind() == value.KindFunction {
				skip, drop = f.Fn(), 0
			}
			header, err := iso.errorString(ctx, o)
			if err != nil {
				header = ignition.Describe(real)
			}
			text, err := iso.formatTrace(ctx, o, &trace{header: header, sites: iso.capture(limit, drop, skip)})
			if err != nil {
				return V{}, err
			}
			ok, err := ignition.DefineOwn(ctx, iso, o, "stack", value.PropDesc{HasValue: true, Value: text, Writable: true, HasWritable: true, HasEnumerable: true, Configurable: true, HasConfigurable: true})
			if err == nil && !ok {
				err = iso.typeError("Cannot define property stack, object is not extensible")
			}
			return V{}, err
		}
		x := o.Object(iso.shapes)
		if x.NoExt && !x.HasOwn("stack") {
			return V{}, iso.typeError("Cannot define property stack, object is not extensible")
		}
		var skip *value.Function
		drop := 1
		if f := arg(a, 1); f.Kind() == value.KindFunction {
			skip, drop = f.Fn(), 0
		}
		header, err := iso.errorString(ctx, o)
		if err != nil {
			header = ignition.Describe(o)
		}
		t := &trace{header: header, sites: iso.capture(limit, drop, skip), led: iso.LedHere()}
		// The trace belongs to the property, so that objects with other data
		// can have one as well.
		owner := func(this V) bool {
			return this.Kind() == value.KindObject && this.Obj() == x
		}
		get := iso.fn("stack", 0, func(ctx Ctx, this V, _ []V) (V, error) {
			if !owner(this) {
				return V{}, nil
			}
			return iso.formatTrace(ctx, o, t)
		})
		set := iso.fn("stack", 1, func(_ Ctx, this V, a []V) (V, error) {
			if owner(this) {
				t.val, t.done = arg(a, 0), true
			}
			return V{}, nil
		})
		x.Define("stack", value.FromAccessor(&value.Accessor{Get: get, Set: set}), value.Configurable|value.AccessorProp)
		return V{}, nil
	})
	iso.method(c, "isError", 1, func(_ Ctx, _ V, a []V) (V, error) {
		v := arg(a, 0)
		return boolv(v.Kind() == value.KindObject && v.Obj().IsError), nil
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
	bad := func(Ctx, V, []V) (V, error) { return V{}, iso.throw("Error", "Not supported") }
	cs := iso.fn("CallSite", 0, bad)
	cs.Fn().New = func(Ctx, V, []V) (V, error) { return V{}, iso.throw("Error", "Not supported") }
	cs.Fn().Own(iso.shapes).Define("prototype", p.Self(), 0)
	p.Define("constructor", cs, value.HiddenFlags)
	def := func(name string, f func(s *callSite) V) {
		iso.method(p, name, 0, func(_ Ctx, this V, _ []V) (V, error) {
			if this.Kind() == value.KindObject {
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
	def("getEvalOrigin", func(s *callSite) V {
		if o := s.evalOrigin(); o != "" {
			return str(o)
		}
		return V{}
	})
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
	enclosing := func(s *callSite) (int, int) {
		if s.wasm != nil {
			return 1, s.wasm.start()
		}
		b := s.ba()
		if b == nil || b.Src() == nil {
			return 0, 0
		}
		if b.Name == "<script>" || b.IsEval {
			_, _, l, c := s.position()
			return l, c
		}
		return b.Src().Own(b.Start())
	}
	def("getEnclosingLineNumber", func(s *callSite) V { l, _ := enclosing(s); return intv(l) })
	def("getEnclosingColumnNumber", func(s *callSite) V { _, c := enclosing(s); return intv(c) })
	def("getPromiseIndex", func(s *callSite) V {
		if s.index < 0 {
			return value.Null()
		}
		return intv(s.index)
	})
	def("getFunction", func(s *callSite) V {
		if s.wasm != nil {
			return intv(int(s.wasm.fn))
		}
		if s.index >= 0 {
			return value.FromFunc(s.fn)
		}
		if s.fn.Strict || s.hidden {
			return V{}
		}
		if ba, ok := s.fn.Bytecode.(*ignition.BytecodeArray); ok && (ba.Name == "<script>" || ba.IsEval) {
			return V{}
		}
		return value.FromFunc(s.fn)
	})
	def("getThis", func(s *callSite) V {
		if s.wasm != nil {
			return value.FromObject(s.wasm.in.self)
		}
		if s.fn.Strict || s.hidden {
			return V{}
		}
		return s.this
	})
	def("getFunctionName", func(s *callSite) V { return orNull(s.name()) })
	def("getMethodName", func(s *callSite) V {
		if s.wasm != nil || iso.toplevel(s) {
			return value.Null()
		}
		n := s.fn.Name
		if rest, ok := strings.CutPrefix(n, "get "); ok {
			n = rest
		} else if rest, ok := strings.CutPrefix(n, "set "); ok {
			n = rest
		}
		return orNull(n)
	})
	def("getTypeName", func(s *callSite) V {
		if s.wasm != nil || iso.toplevel(s) || s.ctor {
			return value.Null()
		}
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
	def("isEval", func(s *callSite) V { return boolv(s.inEval()) })
	def("isNative", func(s *callSite) V { return boolv(false) })
	def("isPromiseAll", func(s *callSite) V { return boolv(s.index >= 0 && s.fn.Name == "all") })
	def("isToplevel", func(s *callSite) V { return boolv(iso.toplevel(s)) })
	def("toString", func(s *callSite) V { return str(iso.siteString(s)) })
}

// Uncaught is what the "error" event says about err, which nothing has caught.
// Unlike a stack trace, it asks an object that is no error for its string.
func (iso *Isolate) Uncaught(ctx Ctx, err error) string {
	err, iso = iso.Thrown(err)
	var je *ignition.JSException
	if !errors.As(err, &je) {
		return err.Error()
	}
	switch v := je.Val; {
	case v.Kind() == value.KindString:
		return "Uncaught " + v.Str()
	case v.Kind() == value.KindObject && v.Obj().IsError:
		// A name that is computed is not asked for.
		for p := v.Obj(); p != nil; p = p.Proto {
			d := p.GetOwnDescriptor("name")
			if d != nil && d.IsAccessor() {
				if m, ok := v.Obj().Get("message"); ok {
					return "Uncaught " + m.ToString()
				}
			}
			if d != nil {
				break
			}
		}
	case v.Kind() == value.KindObject && v.Obj().ProxyData() != nil:
	case v.IsObject():
		s, err := ignition.ToStr(ctx, iso, v)
		if err != nil {
			return "Uncaught exception"
		}
		return "Uncaught " + s
	}
	return err.Error()
}
