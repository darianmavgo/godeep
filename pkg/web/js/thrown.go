package js

import (
	"errors"
	"strconv"
	"strings"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// Thrown is an error that nothing has caught, for a log: what a page's own
// listeners and the console see of it is less. No script runs to find it out.
type Thrown struct {
	Kind         string // "error" or "rejection"
	Script       string // where, "" if that isn't known
	Line, Column int
	Type         string // "object", "string" and so on, for an object of its own class with that
	Name         string
	Message      string
	Stack        string
	Keys         []string // the object's own ones, with what they have
}

// thrown tells Runtime.Threw of err.
func (r *Runtime) thrown(kind string, err error) {
	if r.Threw == nil {
		return
	}
	t := Thrown{Kind: kind}
	real, home := r.v8iso.Thrown(err)
	t.Script, t.Line, t.Column = home.Where(real)
	ctx, cancel := r.taskCtx()
	defer cancel()
	var je *ignition.JSException
	if !errors.As(real, &je) {
		t.Message = err.Error()
		r.Threw(t)
		return
	}
	v := je.Val
	t.Type = v.Typeof()
	if v.Kind() != value.KindObject || v.Obj().Shape == nil {
		if !v.IsObject() {
			t.Message = shown(v)
		}
		r.Threw(t)
		return
	}
	text := func(key string) string {
		for o, n := v.Obj(), 0; o != nil && o.Shape != nil && n < 32; o, n = o.Proto, n+1 {
			if o.Shape.Lookup(key) >= 0 {
				if x, a := o.Peek(key); a == nil && !x.IsObject() {
					return shown(x)
				}
				return ""
			}
		}
		return ""
	}
	t.Name, t.Message = text("name"), text("message")
	for o := v.Obj(); o != nil && o.Shape != nil; o = o.Proto {
		if c, _ := o.Peek("constructor"); c.IsCallable() {
			if d, err := ignition.GetOwn(ctx, home, c, "name"); err == nil && d != nil && d.Value.Kind() == value.KindString {
				t.Type += " " + d.Value.Str()
			}
			break
		}
	}
	if v.Obj().IsError {
		if s, ok := v.Obj().Get("stack"); ok && s.Kind() == value.KindString {
			t.Stack = s.Str()
		}
	}
	for _, k := range v.Obj().Keys() {
		if len(t.Keys) == 20 {
			t.Keys = append(t.Keys, "…")
			break
		}
		x, a := v.Obj().Peek(k)
		if strings.HasPrefix(k, value.SymbolKeyPrefix) {
			continue
		}
		if a != nil {
			t.Keys = append(t.Keys, k+": getter")
		} else {
			t.Keys = append(t.Keys, k+": "+x.Typeof()+" "+shown(x))
		}
	}
	r.Threw(t)
}

// shown is a value that is no object as text, of a length that a log can have.
func shown(v value.Value) string {
	if v.IsObject() || v.Kind() == value.KindSymbol {
		return ""
	}
	s := v.ToString()
	if len(s) > 1000 {
		return s[:1000] + "… (" + strconv.Itoa(len(s)) + ")"
	}
	return s
}
