package js

import (
	_ "embed"
	"strings"
	"sync"

	"godeep/pkg/web/v8"
	"godeep/pkg/web/v8/value"
)

// idl.txt is what Chromium's interface files say about the functions that a
// page can call. tools/idlgen writes it. Below the line of an interface, its
// name and what it inherits from, come lines such as
//
//	.2 insertBefore INode INode?
//
// for a function (.), a setter (=) or a constructor (c), with s if it is static
// and p if it returns a promise, the number of arguments it needs, its name and
// the types that are checked (v8.ArgType), with * before one that repeats.
//
//go:embed idl.txt
var idlText string

type idlIface struct {
	name   string
	parent string
	known  bool // all its objects inherit from its prototype, as Node and what inherits from it
	sigs   []*v8.Signature
}

var idl = sync.OnceValue(parseIDL)

func parseIDL() (l []*idlIface) {
	enums := map[string][]string{}
	if i := strings.Index(idlText, "\nenum "); i >= 0 {
		for s := range strings.Lines(idlText[i+1:]) {
			name, vals, _ := strings.Cut(strings.TrimSpace(s[len("enum "):]), " ")
			enums[name] = strings.Split(vals, "|")
		}
	}
	parent := map[string]string{}
	var f *idlIface
	for s := range strings.Lines(idlText) {
		s = strings.TrimRight(s, "\r\n")
		switch {
		case strings.HasPrefix(s, "#"):
			continue
		case strings.HasPrefix(s, "enum "):
			s = ""
		}
		if s == "" {
			break
		}
		if strings.HasSuffix(s, " queueMicrotask F") {
			continue // has a message of its own
		}
		if s[0] != ' ' {
			f = &idlIface{}
			f.name, s, _ = strings.Cut(s, " ")
			f.parent = s
			parent[f.name] = s
			l = append(l, f)
			continue
		}
		w := strings.Split(s[1:], " ")
		sig := &v8.Signature{Iface: f.name, Name: w[1], Kind: w[0][0]}
		for _, c := range w[0][1:] {
			switch {
			case c == 's':
				sig.Static = true
			case c == 'p':
				sig.Promise = true
			default:
				sig.Need = sig.Need*10 + int(c-'0')
			}
		}
		for _, t := range w[2:] {
			var a v8.ArgType
			t, a.Rest = strings.CutPrefix(t, "*")
			t, a.Nullable = strings.CutSuffix(t, "?")
			a.Kind, a.Name = t[0], t[1:]
			switch a.Kind {
			case 'E':
				a.Enum = enums[a.Name]
			case 'F':
				a.Name = "Function"
			case 'L':
				a.Name = "Object"
			}
			if sig.Kind == '=' && strings.IndexByte("EFLO", a.Kind) >= 0 {
				a.Kind = '-' // setters take or ignore any value
			}
			sig.Args = append(sig.Args, a)
		}
		f.sigs = append(f.sigs, sig)
	}
	for _, f := range l {
		for n := f.name; n != ""; n = parent[n] {
			f.known = f.known || n == "Node" || n == "AudioNode" || n == "BaseAudioContext" || n == "AudioParam" || n == "AudioBuffer" || n == "AudioListener"
		}
	}
	return l
}

// Added tells of interfaces that the page's host has defined after the prelude,
// so that calls of their functions are checked too.
func (r *Runtime) Added(ifaces ...string) {
	only := map[string]bool{}
	var names []value.Value
	for _, n := range ifaces {
		only[n] = true
		names = append(names, value.FromString(n))
	}
	r.callInternal("__markClasses", names...)
	r.HideSecure()
	r.guardFunctions(only)
}

// guardFunctions has the functions of the prelude check what a page passes.
// If only is given, just those interfaces are looked at.
func (r *Runtime) guardFunctions(only map[string]bool) {
	g := r.v8iso.Global()
	part := func(name string) *value.Object {
		if r.internalVal.Kind() == value.KindObject {
			if v, _ := r.internalVal.Obj().Peek(name); v.Kind() == value.KindObject {
				return v.Obj()
			}
		}
		return &value.Object{}
	}
	// These are the page's for good. Chromium has getters for them, which would
	// cost every use of document.
	if _, a := g.Peek("document"); a == nil {
		for _, k := range locked {
			if v, a := g.Peek(k); a == nil && v.IsObject() {
				g.Define(k, v, value.Enumerable)
			}
		}
		for _, k := range []string{"closed", "history", "localStorage", "sessionStorage", "indexedDB", "crypto", "caches", "navigator", "customElements"} {
			if v, a := g.Peek(k); a == nil && g.HasOwn(k) {
				g.Define(k, v, value.Enumerable|value.Configurable)
			}
		}
	}
	r.classes(only)
	if only == nil {
		r.constants()
	}
	checks, singles := part("__checks"), part("__singles")
	has := func(o *value.Object, key string) value.Value {
		if o.Shape == nil {
			return value.Undefined()
		}
		v, _ := o.Peek(key)
		return v
	}
	for _, f := range idl() {
		if only != nil && !only[f.name] {
			continue
		}
		c, _ := g.Peek(f.name)
		single := has(singles, f.name)
		var proto, class *value.Object
		if c.Kind() == value.KindFunction && c.Fn().Props != nil {
			class = c.Fn().Props
			if pv, _ := class.Peek("prototype"); pv.Kind() == value.KindObject {
				proto = pv.Obj()
			}
		}
		if proto == nil {
			if single.Kind() != value.KindObject {
				continue
			}
			proto, class = single.Obj(), single.Obj()
		}
		if f.known {
			r.v8iso.GuardClass(f.name, proto)
		}
		made := false
		for _, s := range f.sigs {
			o := proto
			if s.Static {
				o = class
			}
			if v, a := o.Peek(s.Name); s.Kind != 'c' && !v.IsCallable() && a == nil && single.Kind() == value.KindObject {
				o = single.Obj()
			}
			var fn value.Value
			switch s.Kind {
			case 'c':
				fn, made = c, true
			case '=':
				if _, a := o.Peek(s.Name); a != nil {
					fn = a.Set
				}
			default:
				fn, _ = o.Peek(s.Name)
			}
			if f.name == "Window" && fn.Kind() != value.KindFunction && s.Kind == '.' {
				fn, _ = g.Peek(s.Name)
			}
			if fn.Kind() == value.KindFunction {
				key := s.Iface + "." + s.Name
				if s.Kind == 'c' {
					key = "new " + s.Iface
				} else if s.Kind == '=' {
					key = "=" + key
				}
				r.v8iso.Guard(fn.Fn(), s, has(checks, key))
			}
		}
		if !made && c.Kind() == value.KindFunction {
			r.v8iso.Guard(c.Fn(), &v8.Signature{Iface: f.name, Kind: 'x'}, value.Undefined())
		}
	}
}

// locked are the properties of window that a page can't replace.
var locked = []string{"window", "document", "top"}

// Unlock lets the global object of a worker, which starts as a window's, lose
// what only windows have.
func (r *Runtime) Unlock() {
	g := r.v8iso.Global()
	for _, k := range locked {
		if v, a := g.Peek(k); a == nil && g.HasOwn(k) {
			g.Define(k, v, value.DefaultFlags)
		}
	}
}
