package devtools

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/v8/ignition"
	"github.com/darianmavgo/gomium/web/v8/value"
)

// Custom formatters: a page, or a library that it uses, says with devtoolsFormatters how
// the console shows its objects (V8's custom-preview.cc). A formatter gives JsonML: arrays of
// a tag's name, its attributes and what is in it. ["object", {object: x}] is another object.

// customPreview is what a formatter made of an object.
type customPreview struct {
	Header string `json:"header"` // JsonML
	// Body is the id of a function that gives the rest once somebody opens it.
	Body string `json:"bodyGetterId,omitempty"`
}

const formatDeep = 20 // elements and objects in each other

// formatting is one use of the formatters.
type formatting struct {
	w     *world
	group string
	left  *budget
	deep  int  // how much further objects in objects go
	spent bool // left didn't last
}

// nested says how an object in what a formatter made is told.
type nested struct {
	config value.Value
	f      *formatting
}

// A malformed is what is wrong with what a formatter made.
type malformed string

func (m malformed) Error() string { return string(m) }

var errSpent = malformed("JSONML is too large")

func (f *formatting) take(values, characters int) error {
	if f.left.take(values, characters) != nil {
		*f.left, f.spent = budget{}, true
		return errSpent
	}
	return nil
}

// failed tells the console that a formatter didn't work. The clients of other sessions
// have formatters of their own.
func (w *world) failed(err error) {
	ctx := w.in.Context()
	var je *ignition.JSException
	var bad malformed
	s := ""
	switch {
	case ctx.Err() != nil:
		return // the script was ended
	case errors.As(err, &bad):
		s = "Uncaught " + string(bad)
	case errors.As(err, &je):
		s = w.in.Uncaught(ctx, err)
	default:
		return
	}
	w.by.said(w, &js.Message{Type: "error", Args: []value.Value{value.FromString("Custom Formatter Failed: " + s)}, Time: time.Now()}, false)
}

// custom has the page's formatters show v. in is set for an object in what one of them made.
// It is nil if none does.
func (w *world) custom(v value.Value, group string, in *nested) *customPreview {
	f := &formatting{w: w, group: group, left: &budget{100_000, 10_000_000}, deep: formatDeep}
	config := value.Undefined()
	if in != nil {
		f.left, f.deep, config = in.f.left, in.f.deep, in.config
	}
	p, err := f.custom(v, config)
	if err != nil {
		w.failed(err)
	}
	if in != nil && f.spent {
		in.f.spent = true
	}
	return p
}

func (f *formatting) custom(v, config value.Value) (*customPreview, error) {
	w := f.w
	ctx, h := w.in.Context(), w.in.Isolate
	all, err := ignition.GetV(ctx, h, w.self(), "devtoolsFormatters")
	if err != nil || all.Kind() != value.KindArray {
		return nil, err
	}
	for i := 0; i < all.Arr().Len(); i++ {
		by, err := ignition.GetIdx(ctx, h, all, i)
		if err != nil {
			return nil, err
		}
		if !by.IsObject() {
			return nil, malformed("formatter should be an Object")
		}
		header, err := ignition.GetV(ctx, h, by, "header")
		if err != nil {
			return nil, err
		}
		if !header.IsCallable() {
			return nil, malformed("header should be a Function")
		}
		made, err := h.Call(ctx, header, by, []value.Value{v, config})
		if err != nil {
			return nil, err
		}
		if made.Kind() != value.KindArray {
			continue
		}
		has, err := ignition.GetV(ctx, h, by, "hasBody")
		if err != nil {
			return nil, err
		}
		if !has.IsCallable() {
			continue
		}
		body, err := h.Call(ctx, has, by, []value.Value{v, config})
		if err != nil {
			return nil, err
		}
		b, err := f.whole(made)
		if b == nil {
			return nil, err
		}
		p := &customPreview{Header: string(b)}
		if body.Truthy() {
			p.Body = w.bind(w.bodyGetter(v, by, config, f.group), f.group)
		}
		return p, nil
	}
	return nil, nil
}

// bodyGetter is a function that has the formatter by show what is in v.
func (w *world) bodyGetter(v, by, config value.Value, group string) value.Value {
	return w.in.NewFunction("", 0, func(ctx context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
		h := w.in.Isolate
		f := &formatting{w: w, group: group, left: &budget{100_000, 10_000_000}, deep: formatDeep}
		x, err := func() (value.Value, error) {
			body, err := ignition.GetV(ctx, h, by, "body")
			if err != nil {
				return value.Undefined(), err
			}
			if !body.IsCallable() {
				return value.Undefined(), malformed("body should be a Function")
			}
			made, err := h.Call(ctx, body, by, []value.Value{v, config})
			switch {
			case err != nil || made.Kind() == value.KindNull:
				return made, err
			case made.Kind() != value.KindArray:
				return value.Undefined(), malformed("body should return an Array")
			}
			b, err := f.whole(made)
			if b == nil {
				return value.Undefined(), err
			}
			return h.ParseJSON(ctx, string(b))
		}()
		if err != nil {
			w.failed(err)
			return value.Undefined(), ctx.Err()
		}
		return x, nil
	})
}

// whole is the JsonML that a formatter made. Without an error it is nil if an object in it
// can't be told, which was said then.
func (f *formatting) whole(made value.Value) ([]byte, error) {
	before := f.left.characters
	b, err := f.element(made, f.deep)
	if b == nil {
		return nil, err
	}
	if n := len(b) - (before - f.left.characters); n > 0 {
		if err := f.take(0, n); err != nil {
			return nil, err
		}
	}
	return b, nil
}

// element is an array of JsonML, with ids for the objects in it.
func (f *formatting) element(v value.Value, deep int) ([]byte, error) {
	ctx, h := f.w.in.Context(), f.w.in.Isolate
	n := v.Arr().Len()
	if n == 0 {
		return []byte("[]"), nil
	}
	if deep <= 0 {
		return nil, malformed("Too deep hierarchy of inlined custom previews")
	}
	tag, err := ignition.GetIdx(ctx, h, v, 0)
	switch {
	case err != nil:
		return nil, err
	case isProxy(tag):
		return nil, errProxy
	case tag.Kind() != value.KindString:
		return nil, malformed("tag name must be a string")
	case tag.Str() == "object":
		return f.object(v, deep)
	}
	if err := f.take(n-1, 0); err != nil {
		return nil, err
	}
	if err := f.take(0, tag.StrLen()); err != nil {
		return nil, err
	}
	b := append([]byte{'['}, text(tag.Str())...)
	for i := 1; i < n; i++ {
		x, err := ignition.GetIdx(ctx, h, v, i)
		if err != nil {
			return nil, err
		}
		e, err := f.part(x, deep-1)
		if e == nil {
			return nil, err
		}
		b = append(append(b, ','), e...)
	}
	return append(b, ']'), nil
}

var errProxy = malformed("Proxy values are not allowed in JSONML")

func isProxy(v value.Value) bool {
	if v.Kind() != value.KindObject {
		return false
	}
	_, ok := v.Obj().Data.(*value.JSProxy)
	return ok
}

// object is ["object", {object: x, config: y}]: x as the protocol has it.
func (f *formatting) object(v value.Value, deep int) ([]byte, error) {
	ctx, h := f.w.in.Context(), f.w.in.Isolate
	if v.Arr().Len() != 2 {
		return nil, malformed("object tag should have 2 elements")
	}
	if err := f.take(1, 0); err != nil {
		return nil, err
	}
	with, err := ignition.GetIdx(ctx, h, v, 1)
	switch {
	case err != nil:
		return nil, err
	case !with.IsObject():
		return nil, malformed("attributes should be an Object")
	case isProxy(with):
		return nil, errProxy
	}
	x, err := ignition.GetV(ctx, h, with, "object")
	switch {
	case err != nil:
		return nil, err
	case x.Kind() == value.KindUndefined:
		return nil, malformed(`obligatory attribute "object" isn't specified`)
	case x.Kind() == value.KindString:
		if err := f.take(0, x.StrLen()); err != nil {
			return nil, err
		}
	}
	config, err := ignition.GetV(ctx, h, with, "config")
	if err != nil {
		return nil, err
	}
	was := f.deep
	f.deep = deep - 1
	o, err := f.w.remoteIn(x, f.group, idOnly, &nested{config, f})
	f.deep = was
	switch {
	case ctx.Err() != nil:
		return nil, nil
	case err == nil && !f.spent && f.left.take(0, len(o.ClassName)+len(o.Description)+len(o.Unserializable)) != nil:
		*f.left, f.spent = budget{}, true
		return nil, errSpent
	case f.spent:
		return nil, nil // which was said
	case err != nil:
		return nil, malformed("cannot wrap value")
	}
	b, err := json.Marshal(o)
	if err != nil {
		return nil, malformed("cannot wrap value")
	}
	return append(append([]byte(`["object",`), b...), ']'), nil
}

// part is what an element has in it, or one of its attributes.
func (f *formatting) part(v value.Value, deep int) ([]byte, error) {
	ctx, h := f.w.in.Context(), f.w.in.Isolate
	switch {
	case isProxy(v):
		return nil, errProxy
	case v.Kind() == value.KindArray:
		return f.element(v, deep)
	case v.IsCallable():
		return []byte("null"), nil
	}
	switch v.Kind() {
	case value.KindUndefined, value.KindNull, value.KindSymbol:
		return []byte("null"), nil
	case value.KindBool:
		return []byte(v.ToString()), nil
	case value.KindNumber, value.KindSmi:
		n := v.ToNumber()
		if n == 0 {
			return []byte("0"), nil // -0 too
		}
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return []byte("null"), nil
		}
		return json.Marshal(n)
	case value.KindString:
		if err := f.take(0, v.StrLen()); err != nil {
			return nil, err
		}
		return text(v.Str()), nil
	case value.KindObject:
	default:
		return nil, malformed("Cannot serialize value in JSONML")
	}
	if deep <= 0 {
		return nil, malformed("Too deep hierarchy of inlined custom previews")
	}
	keys, err := ignition.OwnKeys(ctx, h, v)
	if err != nil {
		return nil, err
	}
	names := keys[:0:0]
	for _, k := range keys {
		if value.IsSymbolKey(k) {
			continue
		}
		d, err := ignition.GetOwn(ctx, h, v, k)
		if err != nil {
			return nil, err
		}
		if d != nil && d.Enumerable {
			names = append(names, k)
		}
	}
	if err := f.take(len(names), 0); err != nil {
		return nil, err
	}
	b := []byte{'{'}
	for _, k := range names {
		if d, err := ignition.GetOwn(ctx, h, v, k); err != nil || d == nil { // a getter took it away
			if err != nil {
				return nil, err
			}
			continue
		}
		x, err := ignition.GetV(ctx, h, v, k)
		if err != nil {
			return nil, err
		}
		if x.Kind() == value.KindUndefined || x.Kind() == value.KindSymbol || x.IsCallable() && !isProxy(x) {
			continue
		}
		if err := f.take(0, value.FromString(k).StrLen()); err != nil {
			return nil, err
		}
		e, err := f.part(x, deep-1)
		if e == nil {
			return nil, err
		}
		if len(b) > 1 {
			b = append(b, ',')
		}
		b = append(append(append(b, text(k)...), ':'), e...)
	}
	return append(b, '}'), nil
}

func (r *scripts) customize(c *Call) (any, error) {
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := need(c, "enabled"); err != nil {
		return nil, err
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if !r.on {
		return nil, errRuntimeOff
	}
	r.formats = in.Enabled
	return nil, nil
}
