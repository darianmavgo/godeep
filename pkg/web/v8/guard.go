package v8

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// Chromium's bindings check what a page passes to a DOM function before the
// function runs, and put its name in front of the errors it throws. Here the
// functions are host scripts (Source.Internal), and Guard gives one a
// Signature: a call from a script of the page is then checked against it. Calls
// among the host's own scripts are not.

// Signature is what the interface files say about a function, a setter or a
// constructor.
type Signature struct {
	Iface   string
	Name    string
	Kind    byte // '.' function, '=' setter, 'c' constructor, 'x' an interface without one
	Static  bool
	Promise bool // errors reject the promise that it returns
	Need    int  // arguments
	Args    []ArgType
}

// ArgType is the type of an argument as far as it is checked.
type ArgType struct {
	// Kind is 'I' interface, 'F' function, 'L' callback interface, 'O'
	// dictionary, 'E' enumeration, 'D' finite number, 'R' the same as a float, 'N' number, 'T' string, 'Q'
	// sequence, or '-' for one that isn't checked.
	Kind     byte
	Nullable bool
	Rest     bool // and all that follow
	Name     string
	Enum     []string
}

type guarded struct {
	sigs   map[*value.Function][]*Signature
	checks map[*Signature]V         // functions that check what a signature can't say
	protos map[string]*value.Object // of interfaces whose objects always inherit from it
}

// GuardClass notes that every object of the interface inherits from proto, so
// that others can be told apart.
func (iso *Isolate) GuardClass(iface string, proto *value.Object) {
	if iso.guarded.protos == nil {
		iso.guarded.protos = map[string]*value.Object{}
	}
	iso.guarded.protos[iface] = proto
}

// Guard has calls of f checked against s, if f is of a host script. A function
// that several interfaces share has a signature for each. check is
// called too, with the same this and arguments, if it is a function.
func (iso *Isolate) Guard(f *value.Function, s *Signature, check V) bool {
	ba, ok := f.Bytecode.(*ignition.BytecodeArray)
	if !ok || !ba.Internal() {
		return false
	}
	if iso.guarded.sigs == nil {
		iso.guarded.sigs = map[*value.Function][]*Signature{}
		iso.guarded.checks = map[*Signature]V{}
	}
	if slices.Contains(iso.guarded.sigs[f], s) {
		return true
	}
	ba.Guarded = true
	if check.IsCallable() {
		iso.guarded.checks[s] = check
	}
	iso.guarded.sigs[f] = append(iso.guarded.sigs[f], s)
	if (s.Kind == '.' || s.Kind == 'c') && f.NParams != s.Need { // the prelude writes optional arguments as others
		f.NParams = s.Need
		if f.Props != nil && f.Props.HasOwn("length") {
			f.Props.Define("length", value.Smi(int32(s.Need)), value.Configurable)
		}
	}
	return true
}

// AsPage has f see objects as the page's scripts do, though a host script asks for it: the
// developer tools show what console.log() is given while that runs.
func (iso *Isolate) AsPage(f func()) {
	was := iso.asPage
	iso.asPage = iso.top
	defer func() { iso.asPage = was }()
	f()
}

// FromHost reports whether what runs now was called by a host script.
func (iso *Isolate) FromHost() bool {
	c := iso.top
	if c == iso.asPage {
		return false
	}
	for c != nil && c.Fn.Bytecode == nil { // such as call and apply
		c = c.Up
	}
	return c != nil && c.Fn.Bytecode.(*ignition.BytecodeArray).Internal()
}

// signature returns what to check a call of fn against, or nil if the caller is
// not a script of the page.
func (iso *Isolate) signature(fn *value.Function, this V) *Signature {
	c := iso.top
	for c != nil && c.Fn.Bytecode == nil { // such as call and apply
		c = c.Up
	}
	if c == nil || c.Fn.Bytecode.(*ignition.BytecodeArray).Internal() {
		return nil
	}
	l := iso.guarded.sigs[fn]
	if len(l) == 0 {
		return nil
	}
	if len(l) > 1 {
		if l[0].Kind == 'c' || l[0].Kind == 'x' { // the same constructor under two names
			for _, s := range l {
				if s.Iface == fn.Name {
					return s
				}
			}
		}
		for _, s := range l {
			if p := iso.guarded.protos[s.Iface]; p != nil && inherits(this, p) {
				return s
			}
		}
	}
	return l[0]
}

// inherits reports whether v is an object with proto in its prototype chain,
// or one that nothing is known about.
func inherits(v V, proto *value.Object) bool {
	if v.Kind() != value.KindObject {
		return false
	}
	for o := v.Obj(); o != nil; o = o.Proto {
		if o == proto || o.ProxyData() != nil {
			return true
		}
	}
	return false
}

func (s *Signature) prefix() string {
	switch s.Kind {
	case '.':
		return "Failed to execute '" + s.Name + "' on '" + s.Iface + "': "
	case '=':
		return "Failed to set the '" + s.Name + "' property on '" + s.Iface + "': "
	}
	return "Failed to construct '" + s.Iface + "': "
}

// callGuarded is callJS for a function that has a signature.
func (iso *Isolate) callGuarded(ctx Ctx, s *Signature, fn *value.Function, this V, args []V, newTarget V) (V, error) {
	msg, bare := iso.wrongCall(s, fn, this, args, newTarget)
	var err error
	if msg != "" {
		if !bare {
			msg = s.prefix() + msg
		}
		err = ignition.Throw(iso, "TypeError", "%s", msg)
	} else {
		var v V
		if check, ok := iso.guarded.checks[s]; ok && (s.Kind != 'c' || newTarget.Fn() == fn) {
			_, err = iso.call(ctx, check, this, args)
		}
		if err == nil {
			if v, err = iso.runJS(ctx, fn, this, args, newTarget); err == nil {
				if s.Promise && v.Kind() == value.KindUndefined {
					v = iso.NewResolvedPromise(v) // for one that has nothing to wait for, such as scrollTo
				}
				return v, nil
			}
		}
		iso.nameError(s, err)
	}
	if e, ok := err.(*ignition.JSException); ok && s.Promise {
		if iso.dbg != nil && !e.Told {
			if err := iso.dbg.rejects(ctx, nil, e.Val); err != nil {
				return V{}, err
			}
		}
		return iso.NewRejectedPromise(e.Val), nil
	}
	return V{}, err
}

// withoutNew says why the constructor can't be called as a function.
func (s *Signature) withoutNew() (msg string, bare bool) {
	if s.Kind == 'x' {
		return "Illegal constructor", true
	}
	return "Please use the 'new' operator, this DOM object constructor cannot be called as a function.", false
}

// wrongCall returns what is wrong with a call, or "", and whether that is the
// whole message.
func (iso *Isolate) wrongCall(s *Signature, fn *value.Function, this V, args []V, newTarget V) (msg string, bare bool) {
	switch s.Kind {
	case 'c':
		if newTarget.IsNullish() {
			return s.withoutNew()
		}
	case 'x':
		if newTarget.IsNullish() {
			return s.withoutNew()
		}
		if newTarget.Fn() == fn {
			return "Illegal constructor", false
		}
		return "", false
	case '.', '=':
		if !s.Static && !this.IsNullish() {
			p := iso.guarded.protos[s.Iface]
			if !this.IsObject() || p != nil && !inherits(this, p) {
				return "Illegal invocation", true
			}
		} else if !s.Static && iso.guarded.protos[s.Iface] != nil {
			return "Illegal invocation", true
		}
	}
	if len(args) < s.Need {
		if s.Need == 1 {
			return "1 argument required, but only 0 present.", false
		}
		return strconv.Itoa(s.Need) + " arguments required, but only " + strconv.Itoa(len(args)) + " present.", false
	}
	for i, a := range args {
		if i >= len(s.Args) && (len(s.Args) == 0 || !s.Args[len(s.Args)-1].Rest) {
			break
		}
		t := &s.Args[min(i, len(s.Args)-1)]
		if a.Kind() == value.KindUndefined && i >= s.Need || t.Nullable && a.IsNullish() {
			continue
		}
		if m := iso.wrongArg(t, a); m != "" {
			if m == notOfType {
				if s.Kind == '=' {
					return "Failed to convert value to '" + t.Name + "'.", false
				}
				m = "parameter " + strconv.Itoa(i+1) + " is not of type '" + t.Name + "'."
			}
			return m, false
		}
	}
	return "", false
}

const notOfType = "type"

func (iso *Isolate) wrongArg(t *ArgType, a V) string {
	switch t.Kind {
	case 'I':
		if p := iso.guarded.protos[t.Name]; !a.IsObject() || p != nil && !inherits(a, p) {
			return notOfType
		}
	case 'F':
		if !a.IsCallable() {
			return notOfType
		}
	case 'L':
		if !a.IsObject() {
			return notOfType
		}
	case 'O':
		if !a.IsObject() && !a.IsNullish() {
			return "The provided value is not of type '" + t.Name + "'."
		}
	case 'Q':
		if !a.IsObject() {
			return "The provided value cannot be converted to a sequence."
		}
	case 'E':
		if s := a.ToString; !a.IsObject() && a.Kind() != value.KindSymbol && !slices.Contains(t.Enum, s()) {
			return "The provided value '" + s() + "' is not a valid enum value of type " + t.Name + "."
		}
	case 'T':
		if a.Kind() == value.KindSymbol {
			return "Cannot convert a Symbol value to a string"
		}
	case 'N':
		if a.Kind() == value.KindSymbol {
			return "Cannot convert a Symbol value to a number"
		}
	case 'D', 'R':
		if a.Kind() == value.KindSymbol {
			return "Cannot convert a Symbol value to a number"
		}
		if !a.IsObject() && a.Kind() != value.KindBigInt {
			if f := a.ToNumber(); math.IsNaN(f) || math.IsInf(f, 0) {
				if t.Kind == 'R' {
					return "The provided float value is non-finite."
				}
				return "The provided double value is non-finite."
			}
		}
	}
	return ""
}

// hasName reports whether a message starts with the name of a function already.
func hasName(msg string) bool {
	rest, ok := strings.CutPrefix(msg, "Failed to ")
	return ok && (strings.HasPrefix(rest, "execute '") || strings.HasPrefix(rest, "construct '") || strings.HasPrefix(rest, "set "))
}

// nameError puts the function's name in front of the message of an error that
// a host script has thrown. What functions of the page throw stays as it is.
func (iso *Isolate) nameError(s *Signature, err error) {
	e, ok := err.(*ignition.JSException)
	// The reason of an AbortSignal was made before.
	if s.Name == "throwIfAborted" {
		return
	}
	if !ok || e.Code == nil || !e.Code.Internal() || e.Val.Kind() != value.KindObject || !e.Val.Obj().IsError {
		return
	}
	o := e.Val.Obj()
	m, _ := o.Peek("message")
	if m.Kind() != value.KindString {
		return
	}
	msg := m.Str()
	if hasName(msg) || msg == "Illegal invocation" ||
		strings.HasSuffix(msg, " is not a function") {
		return
	}
	msg = s.prefix() + msg
	o.Define("message", str(msg), value.HiddenFlags)
	if t := traceOf(o); t != nil && !t.done {
		t.header = strings.TrimSuffix(t.header, m.Str()) + msg
		t.msg = msg
	}
}

// Own returns the object with f's own properties.
func (iso *Isolate) Own(f *value.Function) *value.Object { return f.Own(iso.shapes) }

// SetProto has o inherit from proto, unless that would make a circle.
func (iso *Isolate) SetProto(o, proto *value.Object) bool {
	ok, err := ignition.SetProto(iso.curCtx(), iso, o.Self(), proto.Self())
	return ok && err == nil
}
