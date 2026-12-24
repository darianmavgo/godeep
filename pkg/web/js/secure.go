package js

import (
	_ "embed"
	"strings"

	"godeep/pkg/web/v8/value"
)

// secure.txt has what Chromium's interface files mark [SecureContext]: a line
// for each interface with the members, or * for all of it. tools/idlgen writes
// it.
//
//go:embed secure.txt
var secureText string

// HideSecure takes away what a page that is no secure context doesn't have. It
// is for what a host adds later, too.
func (r *Runtime) HideSecure() {
	if !r.insecure {
		return
	}
	g := r.v8iso.Global()
	g.Define("isSecureContext", value.FromBool(false), value.DefaultFlags)
	if r.internalVal.Kind() == value.KindObject {
		r.internalVal.Obj().Set("__insecure", value.FromBool(true))
	}
	object := func(o *value.Object, key string) *value.Object {
		switch v, _ := o.Peek(key); v.Kind() {
		case value.KindObject:
			return v.Obj()
		case value.KindFunction:
			return r.v8iso.Own(v.Fn())
		}
		return nil
	}
	for s := range strings.Lines(secureText) {
		w := strings.Fields(s)
		if w[0] == "#" {
			continue
		}
		if w[1] == "*" {
			g.Delete(w[0])
			continue
		}
		from := []*value.Object{object(g, w[0])}
		if from[0] != nil {
			from = append(from, object(from[0], "prototype"))
		}
		if w[0] == "Window" || strings.HasSuffix(w[0], "GlobalScope") {
			from = append(from, g)
		}
		for _, k := range w[1:] {
			for _, o := range from {
				o.Delete(k)
			}
		}
	}
}
