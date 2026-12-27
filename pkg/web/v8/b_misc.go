package v8

import (
	"strings"
	"time"
	"unicode/utf8"

	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// selfHosted defines a method written in JavaScript. The code sees a few
// helpers and the original globals.
func (iso *Isolate) selfHosted(o *value.Object, name string, n int, src string) {
	var f V
	get := func() V {
		if f.Kind() != kindUndef {
			return f
		}
		prog, err := ast.ParseWith("("+src+")", ast.Options{Eval: true, Function: true, Strict: true, ExperimentalRegexp: iso.experimentalRegexp})
		if err != nil {
			panic("v8: " + name + ": " + err.Error())
		}
		c := ignition.CompileFunction(prog)
		iso.adopt(c)
		c.Name = name
		f = value.FromFunc(ignition.NewClosure(c, iso.hostedEnv()))
		return f
	}
	iso.method(o, name, n, func(ctx Ctx, this V, a []V) (V, error) { return iso.Call(ctx, get(), this, a) })
}

// hostedEnv is the scope of self-hosted code.
func (iso *Isolate) hostedEnv() *value.Env {
	if iso.hosted != nil {
		return iso.hosted
	}
	info := &value.ScopeInfo{}
	env := &value.Env{Info: info}
	add := func(name string, v V) {
		info.Names = append(info.Names, name)
		info.Consts = append(info.Consts, 1)
		info.Holes = append(info.Holes, false)
		info.Lex = append(info.Lex, true)
		env.Slots = append(env.Slots, v)
	}
	add("call", iso.fn("call", 2, func(ctx Ctx, _ V, a []V) (V, error) { return iso.Call(ctx, a[0], a[1], a[2:]) }))
	add("isCtor", iso.fn("isCtor", 1, func(_ Ctx, _ V, a []V) (V, error) { return boolv(arg(a, 0).IsConstructor()), nil }))
	add("define", iso.fn("define", 3, func(ctx Ctx, _ V, a []V) (V, error) {
		k, err := ignition.ToKey(ctx, iso, a[1])
		if err != nil {
			return V{}, err
		}
		return V{}, ignition.CreateData(ctx, iso, a[0], k, a[2])
	}))
	add("toLength", iso.fn("toLength", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		n, err := ignition.ToLength(ctx, iso, arg(a, 0))
		return intv(n), err
	}))
	iso.hosted = env
	return env
}

const uriUnreserved = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_.!~*'()"

func (iso *Isolate) encodeURI(s, keep string) (string, error) {
	const hex = "0123456789ABCDEF"
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x80 && strings.IndexByte(keep, c) >= 0 {
			b = append(b, c)
			continue
		}
		if c == 0xed && i+1 < len(s) && s[i+1] >= 0xa0 {
			return "", iso.throw("URIError", "URI malformed") // a lone surrogate
		}
		b = append(b, '%', hex[c>>4], hex[c&15])
	}
	return string(b), nil
}

func hexDigit(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c|32 >= 'a' && c|32 <= 'f':
		return int(c|32-'a') + 10
	}
	return -1
}

func hexAt(s string, i, n int) int {
	if i+n > len(s) {
		return -1
	}
	v := 0
	for k := i; k < i+n; k++ {
		d := hexDigit(s[k])
		if d < 0 {
			return -1
		}
		v = v<<4 | d
	}
	return v
}

// decodeURI leaves escapes of the characters in reserved alone.
func (iso *Isolate) decodeURI(s, reserved string) (string, error) {
	bad := func() (string, error) { return "", iso.throw("URIError", "URI malformed") }
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); {
		if s[i] != '%' {
			b = append(b, s[i])
			i++
			continue
		}
		c := hexAt(s, i+1, 2)
		if c < 0 {
			return bad()
		}
		if c < 0x80 {
			if strings.IndexByte(reserved, byte(c)) >= 0 {
				b = append(b, s[i:i+3]...)
			} else {
				b = append(b, byte(c))
			}
			i += 3
			continue
		}
		n := 0
		switch {
		case c&0xe0 == 0xc0:
			n = 2
		case c&0xf0 == 0xe0:
			n = 3
		case c&0xf8 == 0xf0:
			n = 4
		default:
			return bad()
		}
		seq := []byte{byte(c)}
		for k := 1; k < n; k++ {
			if i+3*k >= len(s) || s[i+3*k] != '%' {
				return bad()
			}
			d := hexAt(s, i+3*k+1, 2)
			if d < 0 {
				return bad()
			}
			seq = append(seq, byte(d))
		}
		if !utf8.Valid(seq) {
			return bad()
		}
		b = append(b, seq...)
		i += 3 * n
	}
	return string(b), nil
}

func (iso *Isolate) installMisc() {
	g := iso.global
	text := func(name string, f func(s string) (string, error)) {
		iso.method(g, name, 1, func(ctx Ctx, _ V, a []V) (V, error) {
			s, err := ignition.ToStr(ctx, iso, arg(a, 0))
			if err != nil {
				return V{}, err
			}
			s, err = f(s)
			return str(s), err
		})
	}
	const reserved = ";/?:@&=+$,#"
	text("decodeURI", func(s string) (string, error) { return iso.decodeURI(s, reserved) })
	text("decodeURIComponent", func(s string) (string, error) { return iso.decodeURI(s, "") })
	text("encodeURI", func(s string) (string, error) { return iso.encodeURI(s, uriUnreserved+reserved) })
	text("encodeURIComponent", func(s string) (string, error) { return iso.encodeURI(s, uriUnreserved) })
	text("escape", func(s string) (string, error) {
		const hex = "0123456789ABCDEF"
		var b []byte
		for _, u := range value.UTF16(s) {
			switch {
			case u < 128 && (u|32 >= 'a' && u|32 <= 'z' || u >= '0' && u <= '9' || strings.IndexByte("@*_+-./", byte(u)) >= 0):
				b = append(b, byte(u))
			case u < 256:
				b = append(b, '%', hex[u>>4], hex[u&15])
			default:
				b = append(b, '%', 'u', hex[u>>12], hex[u>>8&15], hex[u>>4&15], hex[u&15])
			}
		}
		return string(b), nil
	})
	text("unescape", func(s string) (string, error) {
		if strings.IndexByte(s, '%') < 0 {
			return s, nil
		}
		var b []byte
		for i := 0; i < len(s); {
			if s[i] == '%' {
				if i+1 < len(s) && s[i+1] == 'u' {
					if v := hexAt(s, i+2, 4); v >= 0 {
						b = value.AppendRune(b, rune(v))
						i += 6
						continue
					}
				} else if v := hexAt(s, i+1, 2); v >= 0 {
					b = value.AppendRune(b, rune(v))
					i += 3
					continue
				}
			}
			b = append(b, s[i])
			i++
		}
		return value.DecodeUTF16(value.EncodeUTF16(string(b))), nil
	})
	g.Define("queueMicrotask", iso.fn("queueMicrotask", 1, func(_ Ctx, _ V, a []V) (V, error) {
		fn := arg(a, 0)
		if err := iso.callable(fn); err != nil {
			return V{}, err
		}
		iso.EnqueueMicrotask(func(ctx Ctx) {
			if _, err := iso.Call(ctx, fn, V{}, nil); err != nil {
				iso.reportError(ctx, err)
			}
		})
		return V{}, nil
	}), value.DefaultFlags)
	con := iso.newObj(iso.objProto)
	consoleText := func(ctx Ctx, a []V) (string, error) {
		parts := make([]string, len(a))
		for i, v := range a {
			if v.Kind() == value.KindSymbol {
				parts[i] = v.Sym().String()
				continue
			}
			s, err := ignition.ToStr(ctx, iso, v)
			if err != nil {
				return "", err
			}
			parts[i] = s
		}
		return strings.Join(parts, " "), nil
	}
	consoleMethod := func(name string, f nativeFn) {
		con.Define(name, iso.fn(name, 0, f), value.DefaultFlags)
	}
	for _, name := range []string{"debug", "error", "info", "log", "warn", "trace", "dir"} {
		consoleMethod(name, func(ctx Ctx, _ V, a []V) (V, error) {
			s, err := consoleText(ctx, a)
			if err != nil {
				return V{}, err
			}
			iso.Console = append(iso.Console, s)
			return V{}, nil
		})
	}
	consoleMethod("assert", func(ctx Ctx, _ V, a []V) (V, error) {
		if arg(a, 0).Truthy() {
			return V{}, nil
		}
		if len(a) > 1 {
			if _, err := consoleText(ctx, a[1:]); err != nil {
				return V{}, err
			}
		}
		return V{}, iso.throw("Error", "console.assert failed")
	})
	label := func(ctx Ctx, a []V) (string, error) {
		if len(a) == 0 {
			return "default", nil
		}
		return ignition.ToStr(ctx, iso, a[0])
	}
	timers := map[string]time.Time{}
	consoleMethod("time", func(ctx Ctx, _ V, a []V) (V, error) {
		k, err := label(ctx, a)
		if err != nil {
			return V{}, err
		}
		if _, ok := timers[k]; !ok {
			timers[k] = time.Now()
		}
		return V{}, nil
	})
	consoleMethod("timeEnd", func(ctx Ctx, _ V, a []V) (V, error) {
		k, err := label(ctx, a)
		if err != nil {
			return V{}, err
		}
		delete(timers, k)
		return V{}, nil
	})
	consoleMethod("timeLog", func(ctx Ctx, _ V, a []V) (V, error) {
		if _, err := label(ctx, a); err != nil {
			return V{}, err
		}
		if len(a) > 1 {
			if _, err := consoleText(ctx, a[1:]); err != nil {
				return V{}, err
			}
		}
		return V{}, nil
	})
	consoleMethod("timeStamp", func(ctx Ctx, _ V, a []V) (V, error) {
		_, err := label(ctx, a)
		return V{}, err
	})
	g.Define("console", value.FromObject(con), value.HiddenFlags)
	iso.installDisposable()
}

// reportError hands an exception that escaped a microtask to onerror.
func (iso *Isolate) reportError(ctx Ctx, err error) {
	exc, ok := ignition.ToException(ctx, iso, err)
	if !ok {
		return
	}
	h, herr := ignition.GetV(ctx, iso, iso.global.Self(), "onerror")
	if herr != nil || !h.IsCallable() {
		return
	}
	msg, merr := ignition.ToStr(ctx, iso, exc)
	if merr != nil {
		msg = "Uncaught"
	}
	_, _ = iso.Call(ctx, h, iso.global.Self(), []V{str("Uncaught " + msg), str(""), intv(0), intv(0), exc})
}

type disposable struct {
	v, method V
	async     bool
}

type disposeStack struct {
	list  []disposable
	async bool
	done  bool
}

// suppress combines an error of disposal with an earlier one.
func (iso *Isolate) suppress(ctx Ctx, prev error, err error) error {
	if prev == nil {
		return err
	}
	a, ok := ignition.ToException(ctx, iso, prev)
	b, ok2 := ignition.ToException(ctx, iso, err)
	if !ok || !ok2 {
		return err
	}
	e := iso.MakeError("SuppressedError", "An error was suppressed during disposal.")
	e.Obj().Define("error", b, value.HiddenFlags)
	e.Obj().Define("suppressed", a, value.HiddenFlags)
	return &ignition.JSException{Val: e, Told: true} // the debugger has been told of both
}

func (iso *Isolate) installDisposable() {
	for _, async := range []bool{false, true} {
		name, sym, run := "DisposableStack", value.SymDispose, "dispose"
		if async {
			name, sym, run = "AsyncDisposableStack", value.SymAsyncDispose, "disposeAsync"
		}
		p := iso.newObj(iso.objProto)
		iso.ctor(name, 0, p, nil, func(ctx Ctx, nt V, _ []V) (V, error) {
			o, err := iso.newFrom(ctx, nt, p)
			if err != nil {
				return V{}, err
			}
			o.Data = &disposeStack{async: async}
			return value.FromObject(o), nil
		})
		this := func(m string, v V) (*disposeStack, error) {
			if v.Kind() == value.KindObject {
				if s, ok := v.Obj().Data.(*disposeStack); ok && s.async == async {
					return s, nil
				}
			}
			return nil, iso.incompatible(name+".prototype."+m, v)
		}
		open := func(m string, v V) (*disposeStack, error) {
			s, err := this(m, v)
			if err == nil && s.done {
				err = iso.throw("ReferenceError", "Cannot add values to a disposed stack!")
			}
			return s, err
		}
		iso.method(p, "adopt", 2, func(_ Ctx, t V, a []V) (V, error) {
			s, err := open("adopt", t)
			if err != nil {
				return V{}, err
			}
			if err := iso.callable(arg(a, 1)); err != nil {
				return V{}, err
			}
			v, fn := a[0], a[1]
			s.list = append(s.list, disposable{method: iso.fn("", 0, func(ctx Ctx, _ V, _ []V) (V, error) {
				return iso.Call(ctx, fn, V{}, []V{v})
			})})
			return v, nil
		})
		iso.method(p, "defer", 1, func(_ Ctx, t V, a []V) (V, error) {
			s, err := open("defer", t)
			if err != nil {
				return V{}, err
			}
			if err := iso.callable(arg(a, 0)); err != nil {
				return V{}, err
			}
			s.list = append(s.list, disposable{method: a[0]})
			return V{}, nil
		})
		iso.getter(p, "disposed", "disposed", func(_ Ctx, t V, _ []V) (V, error) {
			s, err := this("disposed", t)
			if err != nil {
				return V{}, err
			}
			return boolv(s.done), nil
		})
		iso.method(p, "move", 0, func(_ Ctx, t V, _ []V) (V, error) {
			s, err := open("move", t)
			if err != nil {
				return V{}, err
			}
			o := iso.newObj(p)
			o.Data = &disposeStack{async: async, list: s.list}
			s.list, s.done = nil, true
			return value.FromObject(o), nil
		})
		iso.method(p, "use", 1, func(ctx Ctx, t V, a []V) (V, error) {
			s, err := open("use", t)
			if err != nil {
				return V{}, err
			}
			v := arg(a, 0)
			if v.IsNullish() {
				if async {
					s.list = append(s.list, disposable{})
				}
				return v, nil
			}
			if !v.IsObject() {
				return V{}, iso.typeError("%s is not an object", ignition.Describe(v))
			}
			m, err := iso.disposeMethod(ctx, v, async)
			if err != nil {
				return V{}, err
			}
			s.list = append(s.list, disposable{v, m, async})
			return v, nil
		})
		var f V
		if !async {
			f = iso.method(p, run, 0, func(ctx Ctx, t V, _ []V) (V, error) {
				s, err := this(run, t)
				if err != nil || s.done {
					return V{}, err
				}
				s.done = true
				l := s.list
				s.list = nil
				var failed error
				for i := len(l) - 1; i >= 0; i-- {
					if _, err := iso.Call(ctx, l[i].method, l[i].v, nil); err != nil {
						failed = iso.suppress(ctx, failed, err)
					}
				}
				return V{}, failed
			})
		} else {
			f = iso.method(p, run, 0, func(ctx Ctx, t V, _ []V) (V, error) {
				o := iso.newPromise()
				res, rej := iso.resolvers(o)
				s, err := this(run, t)
				if err != nil {
					e, _ := ignition.ToException(ctx, iso, err)
					rej(ctx, e)
					return value.FromObject(o), nil
				}
				if s.done {
					res(ctx, V{})
					return value.FromObject(o), nil
				}
				s.done = true
				l := s.list
				s.list = nil
				iso.disposeAsync(ctx, l, nil, func(ctx Ctx, err error) {
					if err == nil {
						res(ctx, V{})
					} else if e, ok := ignition.ToException(ctx, iso, err); ok {
						rej(ctx, e)
					}
				})
				return value.FromObject(o), nil
			})
		}
		p.Define(sym.Key, f, value.HiddenFlags)
		iso.tag(p, name)
	}
}

// disposeMethod returns the method that disposes of v.
func (iso *Isolate) disposeMethod(ctx Ctx, v V, async bool) (V, error) {
	key := value.SymDispose.Key
	if async {
		m, err := ignition.GetMethod(ctx, iso, v, value.SymAsyncDispose.Key)
		if err != nil || m.Kind() != kindUndef {
			return m, err
		}
		if m, err = ignition.GetMethod(ctx, iso, v, key); err != nil {
			return V{}, err
		}
		if m.Kind() != kindUndef {
			// What a synchronous method returns is not awaited.
			return iso.fn("", 0, func(ctx Ctx, this V, _ []V) (V, error) {
				_, err := iso.Call(ctx, m, this, nil)
				return V{}, err
			}), nil
		}
	} else {
		m, err := ignition.GetMethod(ctx, iso, v, key)
		if err != nil || m.Kind() != kindUndef {
			return m, err
		}
	}
	return V{}, iso.typeError("Symbol(%s) is not a function", map[bool]string{false: "Symbol.dispose", true: "Symbol.asyncDispose"}[async])
}

// disposeAsync disposes of l from its end, waiting for each.
func (iso *Isolate) disposeAsync(ctx Ctx, l []disposable, failed error, done func(ctx Ctx, err error)) {
	waited, need := false, false
	for len(l) > 0 {
		d := l[len(l)-1]
		l = l[:len(l)-1]
		if d.method.Kind() == kindUndef {
			need = true
			continue
		}
		r, err := iso.Call(ctx, d.method, d.v, nil)
		if err == nil {
			rest := l
			if err = iso.Await(ctx, r, nil, func(ctx Ctx, v V, rejected bool) {
				f := failed
				if rejected {
					f = iso.suppress(ctx, f, &ignition.JSException{Val: v})
				}
				iso.disposeAsync(ctx, rest, f, done)
			}); err == nil {
				return
			}
		}
		waited = true
		failed = iso.suppress(ctx, failed, err)
	}
	if need && !waited {
		if iso.Await(ctx, V{}, nil, func(ctx Ctx, _ V, _ bool) { done(ctx, failed) }) == nil {
			return
		}
	}
	done(ctx, failed)
}
