package v8

import (
	"slices"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// inOrder puts the names in a prototype of the host in the order of Members. Those
// that its interface doesn't have, but one that it inherits from, go to moved and are
// listed there.
func (in *Inspector) inOrder(ctx Ctx, at V, keys []string, moved map[string]*ignition.Desc, own bool) []string {
	if in.Members == nil || at.Kind() != value.KindObject {
		return keys
	}
	if own { // of the global object, whose members are its own
		if at.Obj() != in.Isolate.global {
			return keys
		}
		l := in.Members("=" + in.ClassName(at))
		rank := make(map[string]int, len(l))
		for i, k := range l {
			rank[k] = i - len(l)
		}
		keys = slices.Clone(keys)
		slices.SortStableFunc(keys, func(a, b string) int { return rank[a] - rank[b] })
		return keys
	}
	name := in.interfaceOf(ctx, at)
	members := in.Members(name)
	if members == nil && (name != "" || !in.behind(ctx, at)) {
		return keys
	}
	rank := make(map[string]int, len(members))
	for i, k := range members {
		rank[k] = i + 1
	}
	var l []string
	for _, k := range keys {
		if rank[k] == 0 && k != "constructor" && k != value.SymToStringTag.Key && in.inherited(ctx, at, k) {
			if moved[k] == nil {
				if d, err := ignition.GetOwn(ctx, in.Isolate, at, k); err == nil && d != nil {
					moved[k] = d
				}
			}
			continue
		}
		l = append(l, k)
	}
	last := func(k string) int { // the constructor, and then the symbols
		switch n := rank[k]; {
		case n > 0:
			return n
		case !value.IsSymbolKey(k):
			return len(members) + 1
		case k == value.SymToStringTag.Key:
			return len(members) + 2
		}
		return len(members) + 3
	}
	slices.SortStableFunc(l, func(a, b string) int { return last(a) - last(b) })
	return l
}

// interfaceOf is the interface of the host that at is the prototype of, or "".
func (in *Inspector) interfaceOf(ctx Ctx, at V) string {
	d, err := ignition.GetOwn(ctx, in.Isolate, at, "constructor")
	if err != nil || d == nil || d.IsAccessor() || !in.OfHost(d.Value) {
		return ""
	}
	d, err = ignition.GetOwn(ctx, in.Isolate, at, value.SymToStringTag.Key)
	if err != nil || d == nil || d.Value.Kind() != value.KindString {
		return ""
	}
	return d.Value.Str()
}

// Interface is the one of the host that v is an object of, or "".
func (in *Inspector) Interface(ctx Ctx, v V) string {
	for v.Kind() == value.KindObject && !ofPage(v.Obj()) {
		up, err := ignition.GetProto(ctx, in.Isolate, v)
		if err != nil || !up.IsObject() {
			break
		}
		if name := in.interfaceOf(ctx, up); in.Members(name) != nil {
			return name
		}
		v = up
	}
	return ""
}

// inherited reports whether an interface that at's inherits from has a member k, and
// lists it.
func (in *Inspector) inherited(ctx Ctx, at V, k string) bool {
	for {
		up, err := ignition.GetProto(ctx, in.Isolate, at)
		if err != nil || !up.IsObject() || ofPage(up.Object(in.shapes)) {
			return false
		}
		at = up
		if d, err := ignition.GetOwn(ctx, in.Isolate, at, k); err == nil && d != nil && (value.IsSymbolKey(k) || slices.Contains(in.Members(in.interfaceOf(ctx, at)), k)) {
			return true
		}
	}
}

// HostField is what the private member name (with its #) of a class of the host is in
// v, or undefined. No script of a page can make one.
func (in *Inspector) HostField(v V, name string) V {
	if v.Kind() == value.KindObject && v.Obj().Shape != nil && v.Obj().ProxyData() == nil {
		for _, k := range v.Obj().Shape.AllKeys() {
			if value.IsHostKey(k, name) {
				return v.Obj().Slots[v.Obj().Shape.Lookup(k)]
			}
		}
	}
	return value.Undefined()
}

// behind reports whether at, which has no constructor, is what the host puts before the
// prototype of an interface for some of its objects.
func (in *Inspector) behind(ctx Ctx, at V) bool {
	up, err := ignition.GetProto(ctx, in.Isolate, at)
	if err != nil || !up.IsObject() || in.Members(in.interfaceOf(ctx, up)) == nil {
		return false
	}
	keys := at.Object(in.shapes).Shape
	if keys == nil {
		return false
	}
	for _, k := range keys.AllKeys() {
		d := at.Object(in.shapes).GetOwnDescriptor(k)
		if d == nil {
			continue
		}
		if k == "constructor" || !in.OfHost(d.Value) && !in.OfHost(d.Get) {
			return false
		}
	}
	return true
}
