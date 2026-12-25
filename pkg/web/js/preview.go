package js

import (
	"context"
	"strconv"
	"strings"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

const (
	previewRoom  = 10000 // characters of one value
	previewDepth = 16
)

// initPreview registers __preview, which gives what the console shows of an
// object, or true for a proxy if a second argument asks whether it is one. It
// runs no script: a page could tell from its getters that it is being watched.
func (r *Runtime) initPreview() {
	r.v8iso.RegisterHostFunc("__preview", func(ctx context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) == 0 {
			return value.Undefined(), nil
		}
		if len(a) > 1 {
			return value.FromBool(a[0].Kind() == value.KindObject && a[0].Obj().ProxyData() != nil), nil
		}
		p := previewer{r: r, ctx: ctx}
		p.value(a[0], true)
		return value.FromString(p.b.String()), nil
	})
	r.v8iso.RegisterHostFunc("__plain", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) == 0 {
			return value.Undefined(), nil
		}
		return value.FromString(r.plain(a[0])), nil
	})
}

type previewer struct {
	r      *Runtime
	ctx    context.Context
	b      strings.Builder
	within []any
}

func (p *previewer) full() bool { return p.b.Len() > previewRoom }

// enter notes that what follows is in o. It is false if it already was.
func (p *previewer) enter(o any) bool {
	if len(p.within) >= previewDepth {
		return false
	}
	for _, w := range p.within {
		if w == o {
			return false
		}
	}
	p.within = append(p.within, o)
	return true
}

func (p *previewer) leave() { p.within = p.within[:len(p.within)-1] }

// value writes v like JSON.
func (p *previewer) value(v value.Value, top bool) {
	switch k := v.Kind(); {
	case k == value.KindString:
		p.b.WriteString(strconv.Quote(cut(v.Str(), previewRoom)))
	case k == value.KindArray:
		arr := v.Arr()
		if !p.enter(arr) {
			p.b.WriteString("[…]")
			return
		}
		p.b.WriteByte('[')
		for i := range arr.Len() {
			if i > 0 {
				p.b.WriteByte(',')
			}
			if p.full() {
				p.b.WriteString("…")
				break
			}
			if e, ok := arr.GetOwn(i); ok && e.Kind() != value.KindAccessor && !e.IsCallable() && e.Kind() != value.KindUndefined && e.Kind() != value.KindSymbol {
				p.value(e, false)
			} else {
				p.b.WriteString("null")
			}
		}
		p.b.WriteByte(']')
		p.leave()
	case k == value.KindObject:
		p.object(v.Obj(), top)
	case k == value.KindBigInt:
		p.b.WriteString(v.ToString() + "n")
	default:
		p.b.WriteString(v.ToString())
	}
}

func (p *previewer) object(o *value.Object, top bool) {
	if o.ProxyData() != nil {
		p.b.WriteString("[object Object]")
		return
	}
	if n, ok := o.Data.(*dom.Node); ok {
		name := n.Tag
		if name == "" {
			name = "node"
		}
		p.b.WriteString("<" + strings.ToLower(name) + ">")
		return
	}
	if o.IsError {
		p.error(o, top)
		return
	}
	if !p.enter(o) {
		p.b.WriteString("{…}")
		return
	}
	defer p.leave()
	p.b.WriteByte('{')
	first := true
	for _, k := range o.OwnKeys(false) {
		d := o.GetOwnDescriptor(k)
		if d == nil || d.IsAccessor() || d.Value.IsCallable() || d.Value.Kind() == value.KindUndefined || d.Value.Kind() == value.KindSymbol {
			continue
		}
		if !first {
			p.b.WriteByte(',')
		}
		first = false
		if p.full() {
			p.b.WriteString("…")
			break
		}
		p.b.WriteString(strconv.Quote(k) + ":")
		p.value(d.Value, false)
	}
	p.b.WriteByte('}')
}

// error writes the name and the message that o has now, and where it was made.
func (p *previewer) error(o *value.Object, top bool) {
	name, msg := plainText(o, "name"), plainText(o, "message")
	header := name
	if msg != "" {
		header += ": " + msg
	}
	if !top {
		p.b.WriteString(header)
		return
	}
	stack := ""
	if d := o.GetOwnDescriptor("stack"); d != nil {
		own := d.IsAccessor() && d.Get.Kind() == value.KindFunction && d.Get.Fn().Native != nil // the engine's
		if v := d.Value; !d.IsAccessor() && v.Kind() == value.KindString {
			stack = v.Str()
		} else if own {
			if v, err := p.r.v8iso.Call(p.ctx, d.Get, value.FromObject(o), nil); err == nil && v.Kind() == value.KindString {
				stack = v.Str()
			}
		}
	}
	if strings.HasPrefix(stack, header) {
		p.b.WriteString(stack)
		return
	}
	p.b.WriteString(header)
	for i, l := range strings.Split(stack, "\n") { // it has the name and message that the error was made with
		if t := strings.TrimLeft(l, " "); t != l && strings.HasPrefix(t, "at ") {
			p.b.WriteString("\n" + strings.Join(strings.Split(stack, "\n")[i:], "\n"))
			break
		}
	}
}

// plainText is the text that o has or inherits as key, "" if a getter says it.
func plainText(o *value.Object, key string) string {
	for ; o != nil && o.ProxyData() == nil; o = o.Proto {
		if d := o.GetOwnDescriptor(key); d != nil {
			if !d.IsAccessor() && d.Value.Kind() == value.KindString {
				return d.Value.Str()
			}
			return ""
		}
	}
	return ""
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

// plain is what V8 calls v in a message that it makes without running scripts
// (Object::NoSideEffectsToString).
func (r *Runtime) plain(v value.Value) string {
	switch v.Kind() {
	case value.KindFunction:
		return v.Fn().Source()
	case value.KindArray:
		return "[object Array]"
	case value.KindObject:
	default:
		return v.ToString()
	}
	o := v.Obj()
	if o.IsError {
		name, msg := plainText(o, "name"), plainText(o, "message")
		if name != "" && msg != "" {
			name += ": "
		}
		return name + msg
	}
	name := ignition.CtorName(o)
	if o.ProxyData() != nil {
		return "#<" + name + ">"
	}
	is := func(key string, ok func(*value.Object, *value.PropDesc) bool) bool {
		for p := o; p != nil && p.ProxyData() == nil; p = p.Proto {
			if d := p.GetOwnDescriptor(key); d != nil {
				return ok(p, d)
			}
		}
		return false
	}
	if is("toString", func(p *value.Object, _ *value.PropDesc) bool { return p == r.v8iso.ObjectProto() }) &&
		is("constructor", func(_ *value.Object, d *value.PropDesc) bool { return d.Value.IsCallable() }) {
		return "#<" + name + ">"
	}
	if tag := plainText(o, value.SymToStringTag.Key); tag != "" {
		name = tag
	}
	return "[object " + name + "]"
}
